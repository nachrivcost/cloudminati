package api

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestReferenceListsEveryRoute keeps the API reference of the website in step with the routes.
func TestReferenceListsEveryRoute(t *testing.T) {
	level := regexp.MustCompile(`^/(clients|projects|accounts|resources)/(\{id\}/(attributes|notes|links))`)
	row := regexp.MustCompile("(?m)^\\| `([A-Z]+ /[^`]*)` \\| ([^ ]+) \\|")
	want := map[string]access{}
	for _, rt := range newTestAPI(t).api.routes() {
		want[rt.method+" "+level.ReplaceAllString(rt.path, "/{level}/$2")] = rt.access
	}
	for file, words := range map[string][]string{
		"en/api-reference.md":  {"public", "user", "admin"},
		"es/referencia-api.md": {"público", "usuario", "admin"},
	} {
		b, err := os.ReadFile("../../site/src/content/docs/" + file)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, m := range row.FindAllStringSubmatch(strings.ReplaceAll(string(b), "{nivel}", "{level}"), -1) {
			got[m[1]] = true
			acc, ok := want[m[1]]
			if !ok {
				t.Errorf("%s: %s does not exist", file, m[1])
			} else if slices.Index(words, m[2]) != int(acc) {
				t.Errorf("%s: %s says access %q, want %q", file, m[1], m[2], words[acc])
			}
		}
		for rt := range want {
			if !got[rt] {
				t.Errorf("%s: %s is missing", file, rt)
			}
		}
	}
}
