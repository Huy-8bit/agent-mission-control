package knowledge

import (
	"os"
	"slices"
	"strings"
	"testing"

	"missioncontrol/internal/extract"
	"missioncontrol/internal/redact"
)

// A verdict that is kept is worth something only while the rules are the same. A new file of
// these packages must be named here as one that has rules or one that has none.
func TestRulesVersion(t *testing.T) {
	t.Parallel()
	none := map[string][]string{
		".":          {"change.go", "diff.go", "links.go", "manifest.go", "pack.go", "rules.go", "tidy.go", "types.go", "whole.go", "zip.go"},
		"../extract": {"rules.go"},
		"../redact":  {"rules.go"},
	}
	kept := map[string]string{"../extract": extract.Rules, "../redact": redact.Rules}
	for _, name := range ruleFiles {
		b, err := ruleSource.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		kept["."] += string(b)
	}
	for dir, without := range none {
		list, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range list {
			if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") || slices.Contains(without, f.Name()) {
				continue
			}
			b, err := os.ReadFile(dir + "/" + f.Name())
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(kept[dir], string(b)) {
				t.Errorf("%s/%s is not part of the version of the rules", dir, f.Name())
			}
		}
	}
	if len(RulesVersion()) != 32 {
		t.Errorf("%q", RulesVersion())
	}
}
