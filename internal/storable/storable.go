// Package storable adapts what a cloud API answers to what PostgreSQL accepts: whoever names a cloud
// resource chooses its strings, and one the database refuses would stop a whole sync.
package storable

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

// JSON makes a valid JSON document one that jsonb accepts: it refuses \u0000 and lone
// surrogates, which the caller of a cloud API can put in a name or a user agent.
func JSON(raw []byte) []byte {
	if !bytes.Contains(raw, []byte(`\u0000`)) && !bytes.Contains(bytes.ToLower(raw), []byte(`\ud`)) {
		return raw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil
	}
	b, err := json.Marshal(v) // lone surrogates become U+FFFD
	if err != nil {
		return nil
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] == '\\' {
			if bytes.HasPrefix(b[i:], []byte(`\u0000`)) {
				i += 5
				continue
			}
			out = append(out, b[i])
			i++
		}
		out = append(out, b[i])
	}
	return out
}

// Text removes the bytes that a text column refuses.
func Text(s string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), string(utf8.RuneError))
}

// Refused reports that PostgreSQL refused a value or its size (classes 22 and 54): trying again gives
// the same, so only what carries it should fail.
func Refused(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && (strings.HasPrefix(pg.Code, "22") || strings.HasPrefix(pg.Code, "54"))
}

// Clip is Text cut to n bytes.
func Clip(s string, n int) string {
	if len(s) > n {
		s = strings.ToValidUTF8(s[:n], "")
	}
	return Text(s)
}
