package storable

import (
	"testing"
	"unicode/utf8"
)

func TestJSON(t *testing.T) {
	for in, want := range map[string]string{
		`{"a":"x\u0000y","n":12345678901234567890}`: `{"a":"xy","n":12345678901234567890}`,
		`{"a":"x\\u0000y"}`:                         `{"a":"x\\u0000y"}`,
		`{"a":"\\\u0000z"}`:                         `{"a":"\\z"}`,
		`{"a":"\ud800"}`:                            "{\"a\":\"\xef\xbf\xbd\"}",
		`{"a": 1}`:                                  `{"a": 1}`,
	} {
		if got := string(JSON([]byte(in))); got != want {
			t.Errorf("%s → %s, want %s", in, got, want)
		}
	}
}

func TestText(t *testing.T) {
	if got := Text("a\x00b\xff"); got != "ab"+string(utf8.RuneError) {
		t.Errorf("%q", got)
	}
	if got := Clip("añb", 2); got != "a" {
		t.Errorf("%q", got)
	}
}
