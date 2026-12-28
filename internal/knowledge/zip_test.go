package knowledge

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func pack(t *testing.T, change func(*zip.FileHeader), pairs ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < len(pairs); i += 2 {
		h := &zip.FileHeader{Name: pairs[i], Method: zip.Deflate}
		if change != nil {
			change(h)
		}
		w, err := z.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(pairs[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func sample(files map[string]string) (Manifest, func(int, string) (io.ReadCloser, error)) {
	m := Manifest{Workspace: "Team", ExportedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Sources: []ManifestSource{
		{Key: "w-1", Kind: KindDirectory, Scope: "workspace", Source: Source{Path: "docs", About: "All", First: true}}}}
	for _, p := range []string{"a.md", "sub/tệp.txt", "x.pdf"} {
		if _, ok := files[p]; ok {
			m.Sources[0].Files = append(m.Sources[0].Files, Doc{Path: p})
		}
	}
	return m, func(_ int, p string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(files[p])), nil }
}

func TestZipRoundTrip(t *testing.T) {
	t.Parallel()
	files := map[string]string{"a.md": "# Title A\n", "sub/tệp.txt": "chữ", "x.pdf": "%PDF"}
	m, open := sample(files)
	var b bytes.Buffer
	if err := WriteZip(&b, m, open); err != nil {
		t.Fatal(err)
	}
	p, err := ReadZip(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if p.Manifest == nil || p.Manifest.Workspace != "Team" || !p.Manifest.ExportedAt.Equal(m.ExportedAt) || len(p.Files) != 3 || len(p.Excluded) != 0 {
		t.Fatalf("%+v", p)
	}
	for _, f := range p.Files {
		if string(f.Data) != files[f.Doc.Path] || f.Path != "files/w-1/"+f.Doc.Path || f.SHA256 != Hash(f.Data) || f.Unscanned != strings.HasSuffix(f.Path, ".pdf") {
			t.Errorf("%+v", f)
		}
	}
	if s := p.Manifest.Sources[0]; !s.First || s.About != "All" || s.Files[0].Title != "Title A" {
		t.Errorf("%+v", s)
	}

	files["a.md"] = "Mật khẩu: Hoa@2024"
	if err := WriteZip(io.Discard, m, open); err == nil {
		t.Error("a secret was packed")
	}
	files["a.md"] = "x"
	m.Sources[0].Files[0].SHA256 = Hash([]byte("y"))
	if err := WriteZip(io.Discard, m, open); err == nil {
		t.Error("a file that changed was packed")
	}
}

func TestZipSecretsAndTypes(t *testing.T) {
	t.Parallel()
	p, err := ReadZip(pack(t, nil, "docs/a.md", "# A", "docs/.env", "X=1", "docs/mat-khau.md", "x", "docs/00-thong-tin-dang-nhap.md", "x", "docs/b.md", "token: 9f8e7d6c5b4a39281706", "run.sh", "x", ".claude/settings.json", "{}",
		"__MACOSX/a.md", "x", "docs/", "", "manifest.json", `{"name":"a web app"}`))
	if err != nil {
		t.Fatal(err)
	}
	if p.Manifest != nil || len(p.Files) != 2 || p.Files[0].Path != "docs/a.md" {
		t.Errorf("%+v", p.Files)
	}
	got := map[string]string{}
	for _, x := range p.Excluded {
		got[x.Path] = x.Reason
		if strings.Contains(x.Detail, "9f8e") {
			t.Error("the detail shows the secret")
		}
	}
	for path, why := range map[string]string{"docs/.env": ReasonSecretName, "docs/mat-khau.md": ReasonSecretName, "docs/00-thong-tin-dang-nhap.md": ReasonSecretName, "docs/b.md": ReasonSecretContent,
		"run.sh": ReasonType, ".claude/settings.json": ReasonHidden, "__MACOSX/a.md": ReasonHidden} {
		if got[path] != why {
			t.Errorf("%s: %q, want %q", path, got[path], why)
		}
	}
}

func TestZipRefused(t *testing.T) {
	t.Parallel()
	link := func(h *zip.FileHeader) { h.SetMode(fs.ModeSymlink | 0o777) }
	manifest := func(f func(m map[string]any)) string {
		m := map[string]any{"format": Format, "version": 1, "sources": []any{map[string]any{"key": "k", "kind": "directory", "scope": "workspace", "path": "docs", "about": "",
			"files": []any{map[string]any{"path": "a.md", "bytes": 1, "sha256": Hash([]byte("x"))}}}}}
		f(m)
		b, _ := json.Marshal(m)
		return string(b)
	}
	src := func(m map[string]any) map[string]any { return m["sources"].([]any)[0].(map[string]any) }
	none := func(map[string]any) {}
	zeros := strings.Repeat("\x00", 4<<20)
	lying := pack(t, nil, "a.md", strings.Repeat("abc ", 1000))
	// The directory says 10 bytes, the content has 4000.
	i := bytes.Index(lying, []byte("PK\x01\x02"))
	binary.LittleEndian.PutUint32(lying[i+24:], 10)
	encrypted := pack(t, nil, "a.md", "x")
	encrypted[bytes.Index(encrypted, []byte("PK\x01\x02"))+8] |= 1
	// Two names for one content, as in a zip that unpacks to more than any disk holds.
	overlap := pack(t, nil, "a.md", strings.Repeat("abc ", 1000), "b.md", strings.Repeat("abc ", 1000))
	i = bytes.LastIndex(overlap, []byte("PK\x01\x02"))
	binary.LittleEndian.PutUint32(overlap[i+42:], 0)
	// The end says that there are more entries than anyone can hold.
	large := pack(t, nil, "a.md", "x")
	i = bytes.LastIndex(large, []byte("PK\x05\x06"))
	binary.LittleEndian.PutUint32(large[i+12:], maxDirectory+1)
	for name, b := range map[string][]byte{
		"no zip": []byte("hello"), "empty": nil, "up": pack(t, nil, "../a.md", "x"), "inner up": pack(t, nil, "a/../../b.md", "x"), "absolute": pack(t, nil, "/etc/a.md", "x"), "backslash": pack(t, nil, `..\a.md`, "x"),
		"drive": pack(t, nil, "C:/a.md", "x"), "NUL": pack(t, nil, "a\x00.md", "x"), "dot": pack(t, nil, "./a.md", "x"), "link": pack(t, link, "a.md", "/etc/passwd"),
		"pipe":  pack(t, func(h *zip.FileHeader) { h.SetMode(fs.ModeNamedPipe | 0o600) }, "a.md", ""),
		"twice": pack(t, nil, "a.md", "x", "a.md", "y"), "case": pack(t, nil, "Docs/a.md", "x", "docs/A.md", "y"), "accents": pack(t, nil, "\u00e9.md", "x", "e\u0301.md", "y"),
		"file and folder": pack(t, nil, "a.md", "x", "a.md/b.md", "y"), "ratio": pack(t, nil, "a.txt", zeros), "lying size": lying, "encrypted": encrypted, "overlap": overlap, "large directory": large,
		"format":           pack(t, nil, ManifestName, `{"format":"other","version":1}`),
		"newer":            pack(t, nil, ManifestName, manifest(func(m map[string]any) { m["version"] = 2 }), "files/k/a.md", "x"),
		"version 0":        pack(t, nil, ManifestName, manifest(func(m map[string]any) { m["version"] = 0 }), "files/k/a.md", "x"),
		"hash":             pack(t, nil, ManifestName, manifest(none), "files/k/a.md", "y"),
		"not listed":       pack(t, nil, ManifestName, manifest(none), "files/k/a.md", "x", "files/k/b.md", "x"),
		"missing":          pack(t, nil, ManifestName, manifest(none)),
		"instead":          pack(t, nil, ManifestName, manifest(none), "files/k/b.md", "x"),
		"key":              pack(t, nil, ManifestName, manifest(func(m map[string]any) { src(m)["key"] = "../k" }), "files/k/a.md", "x"),
		"path of a source": pack(t, nil, ManifestName, manifest(func(m map[string]any) { src(m)["path"] = "/Users/x/docs" }), "files/k/a.md", "x"),
	} {
		if p, err := ReadZip(b); err == nil {
			t.Errorf("%s was accepted: %+v", name, p)
		}
	}
	if _, err := ReadZip(pack(t, nil, ManifestName, manifest(none), "files/k/a.md", "x")); err != nil {
		t.Errorf("the valid package was refused: %v", err)
	}
}

func TestCleanPath(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"", "/a", "../a", "a/..", "a//b", "a/./b", "a\\b", "c:a", "a\nb", "con.md", "a/NUL", "a.", "a ", " a", "\xff", strings.Repeat("a", 300), "a\u202eb"} {
		if _, err := CleanPath(p); err == nil {
			t.Errorf("%q was accepted", p)
		}
	}
	for _, p := range []string{"a.md", "Tài liệu/kế hoạch (1).md", "a..b/c.md", "console.md"} {
		if _, err := CleanPath(p); err != nil {
			t.Error(err)
		}
	}
}

func TestChange(t *testing.T) {
	t.Parallel()
	h := Hash([]byte("old"))
	c := Change{ID: uuid.New(), Folder: "/kb", Writes: []Write{{Path: "a.md", Data: []byte("new"), Expect: &h}, {Path: "b/c.md", Data: []byte("x")}}, Deletes: []Delete{{Path: "d.md", Expect: h}}}
	var b bytes.Buffer
	if err := WriteChange(&b, c); err != nil {
		t.Fatal(err)
	}
	got, err := ReadChange(b.Bytes())
	if err != nil || got.ID != c.ID || string(got.Writes[1].Data) != "x" || got.Writes[1].Expect != nil || *got.Writes[0].Expect != h || got.Deletes[0] != c.Deletes[0] {
		t.Fatalf("%v %+v", err, got)
	}
	for name, f := range map[string]func(*Change){
		"up": func(c *Change) { c.Writes[0].Path = "../a.md" }, "hidden": func(c *Change) { c.Writes[0].Path = ".git/a.md" }, "secret name": func(c *Change) { c.Writes[0].Path = ".env" },
		"secret": func(c *Change) { c.Writes[0].Data = []byte("Password: hunter22") }, "type": func(c *Change) { c.Writes[0].Path = "a.sh" }, "program": func(c *Change) { c.Writes[0].Path = "package.json" },
		"case": func(c *Change) { c.Writes[0].Path = "B/C.md" }, "write and delete": func(c *Change) { c.Deletes[0].Path = "A.md" }, "hash": func(c *Change) { c.Deletes[0].Expect = "x" }, "no ID": func(c *Change) { c.ID = uuid.Nil },
	} {
		x := c
		x.Writes, x.Deletes = append([]Write{}, c.Writes...), append([]Delete{}, c.Deletes...)
		f(&x)
		if err := WriteChange(io.Discard, x); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := ReadChange(pack(t, nil, "a.md", "x")); err == nil {
		t.Error("a zip without change.json was accepted")
	}
}

func FuzzReadZip(f *testing.F) {
	f.Add([]byte("PK\x05\x06" + strings.Repeat("\x00", 18)))
	f.Fuzz(func(t *testing.T, b []byte) { _, _ = ReadZip(b); _, _ = ReadChange(b) })
}

func FuzzSecretContent(f *testing.F) {
	f.Add([]byte("| a | Mật khẩu |\n|--|--|\n| x | Hoa@2024 |"))
	f.Fuzz(func(t *testing.T, b []byte) { SecretContent("a.md", b); Title("a.md", b) })
}

// TestDocuments: the documents of this project must not be taken for secrets.
func TestDocuments(t *testing.T) {
	t.Parallel()
	n := 0
	for _, p := range []string{"../../README.md", "../../docs/*.md", "../../docs/*/*.md"} {
		list, _ := filepath.Glob(p)
		for _, f := range list {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			n++
			if d, bad := SecretContent(f, b); bad {
				t.Errorf("%s: %s", f, d)
			}
		}
	}
	if n < 5 {
		t.Errorf("only %d documents were found", n)
	}
}

func TestZipHidesSecretsInDescriptions(t *testing.T) {
	t.Parallel()
	m, open := sample(map[string]string{"a.md": "# A"})
	m.Workspace = "token " + fakeGH
	x := &m.Sources[0]
	x.About, x.Title, x.Group, x.Project = "Login admin, password: Abc@12345", fakeGH, "Password: Abc@12345", "Mật khẩu: Abc@12345"
	m.Excluded = []Excluded{{Path: "b.md", Reason: ReasonType}}
	var b bytes.Buffer
	if err := WriteZip(&b, m, open); err != nil {
		t.Fatal(err)
	}
	if m.Sources[0].Title != fakeGH || len(m.Excluded) != 1 {
		t.Error("the manifest of the caller was changed")
	}
	p, err := ReadZip(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(p.Manifest)
	if bytes.Contains(raw, []byte("Abc@")) || bytes.Contains(raw, []byte(fakeGH)) {
		t.Errorf("a secret is in the manifest: %s", raw)
	}
	for _, f := range []string{"workspace", "about", "title", "group", "project"} {
		if !slices.ContainsFunc(p.Manifest.Excluded, func(e Excluded) bool { return strings.HasPrefix(e.Detail, f+": ") && e.Reason == ReasonSecretContent }) {
			t.Errorf("%s is not named: %+v", f, p.Manifest.Excluded)
		}
	}
	if len(p.Files) != 1 || len(p.Manifest.Excluded) != 6 {
		t.Errorf("%+v", p)
	}

	// The same in a package that another program made.
	doc := Doc{Path: "a.md", Bytes: 3, SHA256: Hash([]byte("# A"))}
	raw, _ = json.Marshal(Manifest{Format: Format, Version: Version, Sources: []ManifestSource{{Key: "k", Kind: KindDirectory, Scope: "workspace", Source: Source{Path: "kb", About: "password: Abc@12345"}, Files: []Doc{doc}}}})
	p, err = ReadZip(pack(t, nil, "files/k/a.md", "# A", ManifestName, string(raw)))
	if err != nil || p.Manifest.Sources[0].About != "" || len(p.Excluded) != 1 {
		t.Errorf("%v %+v", err, p)
	}
}

func TestShortNames(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"CLAUDE~1/settings.json", "GIT~1/x.md", "a/CLAUDE~1.MD", "com¹.md"} {
		if _, err := CleanPath(p); err == nil {
			t.Errorf("%s was accepted", p)
		}
	}
	for _, p := range []string{"a~b.md", "~draft.md", "Kế hoạch~2024 bản cuối.md", "community.md"} {
		if _, err := CleanPath(p); err != nil {
			t.Error(err)
		}
	}
	if PathKey("RU\u200bLES.md") != PathKey("rules.md") {
		t.Error("a character without width makes another file")
	}
}
