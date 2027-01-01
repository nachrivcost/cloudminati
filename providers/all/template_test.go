package all_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestTemplate copies providers/_template to providers/example with a build overlay, adds it to
// the distribution list with one line and checks that it builds and passes its conformance test.
func TestTemplate(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go tool")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	tmpl := filepath.Join(root, "providers", "_template")
	files, err := os.ReadDir(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	replace := map[string]string{}
	for _, f := range files {
		if strings.HasSuffix(f.Name(), ".go") {
			replace[filepath.Join(root, "providers", "example", f.Name())] = filepath.Join(tmpl, f.Name())
		}
	}

	src, err := os.ReadFile(filepath.Join(root, "providers", "all", "all.go"))
	if err != nil {
		t.Fatal(err)
	}
	const list = "\t\tgcp.New(gcp.Config{}),\n"
	const imp = "\t\"github.com/nachrivcost/cloudminati/providers/gcp\"\n"
	if !strings.Contains(string(src), list) || !strings.Contains(string(src), imp) {
		t.Fatal("providers/all/all.go changed; update this test")
	}
	all := strings.Replace(string(src), list, list+"\t\texample.New(example.Config{}),\n", 1)
	all = strings.Replace(all, imp, imp+"\texample \"github.com/nachrivcost/cloudminati/providers/example\"\n", 1)
	dir := t.TempDir()
	allPath := filepath.Join(dir, "all.go")
	if err := os.WriteFile(allPath, []byte(all), 0o600); err != nil {
		t.Fatal(err)
	}
	replace[filepath.Join(root, "providers", "all", "all.go")] = allPath
	overlay, _ := json.Marshal(map[string]any{"Replace": replace})
	overlayPath := filepath.Join(dir, "overlay.json")
	if err := os.WriteFile(overlayPath, overlay, 0o600); err != nil {
		t.Fatal(err)
	}

	bin := filepath.Join(dir, "example.test")
	for _, cmd := range []*exec.Cmd{
		exec.Command("go", "build", "-overlay", overlayPath, "./providers/all", "./providers/example"),
		// go vet and go test chdir into the package, which exists only in the overlay.
		exec.Command("go", "test", "-c", "-vet=off", "-overlay", overlayPath, "-o", bin, "./providers/example"),
		exec.Command(bin),
	} {
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", strings.Join(cmd.Args, " "), err, out)
		}
	}
}
