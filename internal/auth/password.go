package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// argon2id parameters: the second recommended option of RFC 9106 §4 (t=3, p=4, 64 MiB).
const (
	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 4
	argonKeyLen  = 32
	saltLen      = 16
)

// Password length limits; the upper one bounds hashing cost.
const (
	MinPasswordLen = 12
	MaxPasswordLen = 1024
)

// argonSlots bounds concurrent hashing: each one takes argonMemory KiB.
var argonSlots = make(chan struct{}, 4)

func idKey(p, salt []byte, t, mem uint32, threads uint8, n uint32) []byte {
	argonSlots <- struct{}{}
	defer func() { <-argonSlots }()
	return argon2.IDKey(p, salt, t, mem, threads, n)
}

// ErrWeakPassword means the password breaks the length policy.
var ErrWeakPassword = fmt.Errorf("password must have between %d and %d characters", MinPasswordLen, MaxPasswordLen)

// CheckPassword applies the password policy.
func CheckPassword(p string) error {
	if n := utf8.RuneCountInString(p); n < MinPasswordLen || len(p) > MaxPasswordLen {
		return ErrWeakPassword
	}
	return nil
}

// HashPassword returns the argon2id hash in PHC string format.
func HashPassword(p string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := idKey([]byte(p), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// VerifyPassword reports whether p matches a hash made by HashPassword, with the parameters stored in it.
func VerifyPassword(hash, p string) (bool, error) {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("unsupported password hash")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errors.New("unsupported argon2 version")
	}
	var mem uint32
	var t uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &t, &threads); err != nil {
		return false, fmt.Errorf("parse argon2 parameters: %w", err)
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	want, err := enc.DecodeString(parts[5])
	if err != nil {
		return false, err
	}
	got := idKey([]byte(p), salt, t, mem, threads, uint32(len(want))) //nolint:gosec // key length comes from our own hash
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
