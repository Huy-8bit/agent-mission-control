package plugin

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func folderOf(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestSkillFolder(t *testing.T) {
	b, err := ReadFolder(folderOf(t, map[string]string{
		"SKILL.md":       "---\nname: Tidy SQL\ndescription: >\n  Use when a query\n  is hard to read.\nversion: 1.2.0\nallowed-tools: Bash(*)\nhooks: {Stop: x}\n---\n# How\n",
		"scripts/fmt.py": "print(1)\n", "bin/x": "x", "notes.md": "n"}))
	if err != nil || !b.OK() {
		t.Fatal(err, b.Issues)
	}
	m := b.Manifest
	if !m.IsSkill() || m.Name != "tidy-sql" || m.Version != "1.2.0" || m.Description != "Use when a query is hard to read." || len(m.Skills) != 1 || m.Skills[0].Dir != "" || len(m.Tools) != 0 {
		t.Errorf("%+v", m)
	}
	if d := b.Docs(); len(d) != 1 || d[0].Path != SkillFile || !strings.Contains(d[0].Text, "# How") || !slices.Equal(m.Docs, []string{SkillFile}) {
		t.Errorf("documents: %+v %v", d, m.Docs)
	}
	if b, _ := ReadFolder(folderOf(t, map[string]string{"SKILL.md": "---\nname: x\n---\n"})); b.OK() || !has(b.Issues, SkillInvalid, SkillFile) {
		t.Errorf("a skill that says nothing: %+v", b.Issues)
	}
}

// Many plugins for other programs hold only skills. The parts that would start something are
// left out and named.
func TestPluginWithOnlySkills(t *testing.T) {
	b, err := ReadFolder(folderOf(t, map[string]string{
		ManifestFile:         `{"name": "writing", "description": "Two skills", "hooks": "./hooks.json"}`,
		"skills/a/SKILL.md":  "---\ndescription: First\n---\n",
		"skills/b/SKILL.md":  "---\nname: bee\ndescription: Second\n---\n",
		"skills/b/more/x.md": "x", "commands/c.md": "c", "README.md": "Read me", "docs/use.md": "Use"}))
	if err != nil || !b.OK() {
		t.Fatal(err, b.Issues)
	}
	m := b.Manifest
	if !m.IsSkill() || len(m.Skills) != 2 || m.Skills[0] != (Skill{"a", "First", "skills/a"}) || m.Skills[1].Name != "bee" {
		t.Errorf("%+v", m)
	}
	if !slices.Contains(b.Ignored, "commands") || !slices.Contains(b.Ignored, inManifest+"hooks") {
		t.Errorf("left out: %q", b.Ignored)
	}
	var paths []string
	for _, d := range b.Docs() {
		paths = append(paths, d.Path)
	}
	if !slices.Equal(paths, []string{"README.md", "docs/use.md", "skills/a/SKILL.md", "skills/b/SKILL.md"}) {
		t.Errorf("documents: %q", paths)
	}
}
