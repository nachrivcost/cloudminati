// Package secrets stores credentials with envelope encryption: AES-256-GCM with one data key (DEK)
// per secret, wrapped by a key-encryption key (KEK) that never reaches the database.
package secrets

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/store"
)

// KeyLen is the length of a KEK and of a DEK.
const KeyLen = 32

var (
	// ErrNoKEK means no key is configured, so secrets cannot be written or read.
	ErrNoKEK = errors.New("no key-encryption key configured: set CLOUDMINATI_KEK_FILE (or CLOUDMINATI_KEK)")
	// ErrNotFound means the credential does not exist.
	ErrNotFound = errors.New("credential not found")
)

// Key is a KEK with its fingerprint, which is what the database stores.
type Key struct {
	ID  string
	key []byte
}

// ParseKey decodes a base64 KEK of KeyLen bytes.
func ParseKey(s string) (Key, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(b) != KeyLen {
		return Key{}, fmt.Errorf("a key must be %d random bytes in base64 (generate one with: cloudminati keys generate)", KeyLen)
	}
	h := sha256.Sum256(append([]byte("cloudminati-kek:"), b...))
	return Key{ID: hex.EncodeToString(h[:16]), key: b}, nil
}

// GenerateKey returns a new random KEK in base64.
func GenerateKey() string {
	b := make([]byte, KeyLen)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

// KeyProvider supplies the active KEK and the retired ones, which only decrypt. File and
// environment keys implement it; KMS or Vault could later, always optionally.
type KeyProvider interface {
	Keys(ctx context.Context) (active *Key, retired []Key, err error)
}

// StaticKeys is a KeyProvider over keys read at startup.
type StaticKeys struct {
	Active  *Key
	Retired []Key
}

// Keys implements KeyProvider.
func (s StaticKeys) Keys(context.Context) (*Key, []Key, error) { return s.Active, s.Retired, nil }

// ParseKeys builds StaticKeys from the configured values. retired holds one key per line or comma.
func ParseKeys(active, retired string) (StaticKeys, error) {
	var ks StaticKeys
	if strings.TrimSpace(active) != "" {
		k, err := ParseKey(active)
		if err != nil {
			return ks, fmt.Errorf("CLOUDMINATI_KEK: %w", err)
		}
		ks.Active = &k
	}
	for f := range strings.FieldsFuncSeq(retired, func(r rune) bool { return r == '\n' || r == ',' }) {
		if strings.TrimSpace(f) == "" {
			continue
		}
		k, err := ParseKey(f)
		if err != nil {
			return ks, fmt.Errorf("CLOUDMINATI_KEK_RETIRED: %w", err)
		}
		ks.Retired = append(ks.Retired, k)
	}
	return ks, nil
}

// Vault encrypts and decrypts credentials.
type Vault struct {
	pool    *pgxpool.Pool
	q       *store.Queries
	active  *Key
	byID    map[string]Key
	retired []Key
}

// Open loads the keys and checks them against the database: it fails if a stored secret uses a key
// that is not loaded, so the instance never starts unable to read its credentials.
func Open(ctx context.Context, pool *pgxpool.Pool, kp KeyProvider) (*Vault, error) {
	active, retired, err := kp.Keys(ctx)
	if err != nil {
		return nil, err
	}
	v := &Vault{pool: pool, q: store.New(pool), active: active, retired: retired, byID: map[string]Key{}}
	for _, k := range retired {
		v.byID[k.ID] = k
	}
	if active != nil {
		v.byID[active.ID] = *active
		if err := v.q.RegisterKEK(ctx, active.ID); err != nil {
			return nil, err
		}
	}
	used, err := v.q.CredentialKEKs(ctx)
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, id := range used {
		if _, ok := v.byID[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		if active == nil {
			return nil, fmt.Errorf("the database holds encrypted credentials but %w", ErrNoKEK)
		}
		return nil, fmt.Errorf("the database holds credentials encrypted with keys that are not loaded (fingerprints %s): "+
			"configure the right CLOUDMINATI_KEK, or add the old key to CLOUDMINATI_KEK_RETIRED", strings.Join(missing, ", "))
	}
	return v, nil
}

// Locked returns a vault without keys for processes that never decrypt, such as the ingest role:
// storing or reading a credential fails.
func Locked(pool *pgxpool.Pool) *Vault {
	return &Vault{pool: pool, q: store.New(pool), byID: map[string]Key{}}
}

// Enabled reports whether secrets can be written.
func (v *Vault) Enabled() bool { return v.active != nil }

func dekAAD(id int64) []byte { return []byte("cloudminati:dek:" + strconv.FormatInt(id, 10)) }

func dataAAD(id int64, kind string) []byte {
	return []byte("cloudminati:credential:" + strconv.FormatInt(id, 10) + ":" + kind)
}

func seal(key, plaintext, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plaintext, aad), nil
}

func open(key, sealed, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(sealed) < gcm.NonceSize() {
		return nil, errors.New("ciphertext too short")
	}
	return gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], aad)
}

func (v *Vault) encrypt(id int64, kind string, plaintext []byte) (ciphertext, wrapped []byte, err error) {
	if v.active == nil {
		return nil, nil, ErrNoKEK
	}
	dek := make([]byte, KeyLen)
	if _, err := rand.Read(dek); err != nil {
		return nil, nil, err
	}
	if ciphertext, err = seal(dek, plaintext, dataAAD(id, kind)); err != nil {
		return nil, nil, err
	}
	wrapped, err = seal(v.active.key, dek, dekAAD(id))
	return ciphertext, wrapped, err
}

// DB is a store bound to a pool or a transaction, so secrets can be written with the row that uses them.
type DB = store.DBTX

// Create encrypts a new secret and returns its credential id.
func (v *Vault) Create(ctx context.Context, db DB, kind string, plaintext []byte, createdBy *int64) (int64, error) {
	q := store.New(db)
	id, err := q.NextCredentialID(ctx)
	if err != nil {
		return 0, err
	}
	ct, wrapped, err := v.encrypt(id, kind, plaintext)
	if err != nil {
		return 0, err
	}
	return id, q.InsertCredential(ctx, store.InsertCredentialParams{
		ID: id, Kind: kind, Ciphertext: ct, WrappedDek: wrapped, KekID: v.active.ID, CreatedBy: createdBy,
	})
}

// Replace encrypts a new value for an existing secret, with a new DEK.
func (v *Vault) Replace(ctx context.Context, db DB, id int64, plaintext []byte) error {
	q := store.New(db)
	c, err := q.GetCredential(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	ct, wrapped, err := v.encrypt(id, c.Kind, plaintext)
	if err != nil {
		return err
	}
	return q.UpdateCredential(ctx, store.UpdateCredentialParams{ID: id, Ciphertext: ct, WrappedDek: wrapped, KekID: v.active.ID})
}

// Decrypt returns the plaintext of a secret. It is for internal use only: no API returns secrets.
func (v *Vault) Decrypt(ctx context.Context, id int64) ([]byte, error) {
	c, err := v.q.GetCredential(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	k, ok := v.byID[c.KekID]
	if !ok {
		return nil, fmt.Errorf("credential %d: key %s is not loaded", id, c.KekID)
	}
	dek, err := open(k.key, c.WrappedDek, dekAAD(c.ID))
	if err != nil {
		return nil, fmt.Errorf("credential %d: unwrap data key: %w", id, err)
	}
	pt, err := open(dek, c.Ciphertext, dataAAD(c.ID, c.Kind))
	if err != nil {
		return nil, fmt.Errorf("credential %d: decrypt: %w", id, err)
	}
	return pt, nil
}

// Delete removes a secret.
func (v *Vault) Delete(ctx context.Context, db DB, id int64) error {
	return store.New(db).DeleteCredential(ctx, id)
}

// Rotate rewraps every DEK not under the active KEK with it, in one transaction. Secrets keep their
// DEK and ciphertext, so the cost does not depend on their size.
func (v *Vault) Rotate(ctx context.Context) (int, error) {
	if v.active == nil {
		return 0, ErrNoKEK
	}
	n := 0
	err := pgx.BeginFunc(ctx, v.pool, func(tx pgx.Tx) error {
		q := v.q.WithTx(tx)
		rows, err := q.CredentialsToRewrap(ctx, v.active.ID)
		if err != nil {
			return err
		}
		for _, c := range rows {
			k, ok := v.byID[c.KekID]
			if !ok {
				return fmt.Errorf("credential %d: key %s is not loaded", c.ID, c.KekID)
			}
			dek, err := open(k.key, c.WrappedDek, dekAAD(c.ID))
			if err != nil {
				return fmt.Errorf("credential %d: unwrap data key: %w", c.ID, err)
			}
			wrapped, err := seal(v.active.key, dek, dekAAD(c.ID))
			if err != nil {
				return err
			}
			if err := q.RewrapCredential(ctx, store.RewrapCredentialParams{ID: c.ID, WrappedDek: wrapped, KekID: v.active.ID}); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

// KeyIDs returns the fingerprints of the loaded keys, active first.
func (v *Vault) KeyIDs() []string {
	var ids []string
	if v.active != nil {
		ids = append(ids, v.active.ID)
	}
	for _, k := range v.retired {
		if !slices.Contains(ids, k.ID) {
			ids = append(ids, k.ID)
		}
	}
	return ids
}
