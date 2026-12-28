package plugin

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// The examples of the guide for authors must pass the check that they describe.
func TestDocsExample(t *testing.T) {
	doc, err := os.ReadFile("../../docs/plugins.md")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	examples := regexp.MustCompile("(?s)<!-- example: ([^ ]+) -->\n```json\n(.*?)\n```").FindAllSubmatch(doc, -1)
	found := map[string]bool{}
	for _, m := range examples {
		name := string(m[1])
		found[name] = true
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, m[2], 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !found[ManifestFile] || !found[ServerFile] || len(examples) != 2 {
		t.Fatalf("the guide needs one example of %s and one of %s, found %v", ManifestFile, ServerFile, found)
	}
	if err := os.WriteFile(filepath.Join(dir, "server.py"), []byte("print(1)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := ReadFolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !b.OK() {
		t.Fatalf("the examples are refused: %v", b.Issues)
	}
}
