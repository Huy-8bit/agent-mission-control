package plugin

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
)

const manifest = `{
  "name": "jira-reader", "version": "1.2.0", "description": "Reads issues.",
  "author": {"name": "Somebody"}, "homepage": "https://example.com",
  "network": {"hosts": ["*.example.com"]},
  "userConfig": {
    "zone": {"type": "string", "title": "Zone", "description": "Zone", "options": ["eu", "us"], "default": "eu"},
    "base_url": {"type": "string", "title": "Address", "description": "Address", "required": true},
    "limit": {"type": "number", "title": "Limit", "description": "Most", "min": 1, "max": 100, "default": 20},
    "api_token": {"type": "string", "title": "Token", "description": "Token", "required": true, "sensitive": true}
  },
  "metadata": {"other": 1, "missionControl": {"schema": 1,
    "tools": [{"name": "get_issue", "description": "Reads one issue", "read_only": true}, {"name": "add_note", "description": "Writes", "read_only": false}],
    "permissions": {"files": "none", "commands": false}}}
}`

const servers = `{"mcpServers": {"jira": {"command": "python3", "args": ["-u", "${CLAUDE_PLUGIN_ROOT}/server.py", "--url=${user_config.base_url}", "${user_config.limit}"],
  "env": {"JIRA_TOKEN": "${user_config.api_token}", "ZONE": "${user_config.zone}", "CACHE": "${CLAUDE_PLUGIN_DATA}/cache", "PYTHONPATH": "${CLAUDE_PLUGIN_ROOT}/lib"}}}}`

func sample() map[string]string {
	return map[string]string{ManifestFile: manifest, ServerFile: servers, "server.py": "print(1)\n", "lib/util.py": "x = 1\n", "run.sh": "#!/bin/sh\n"}
}

func with(change func(m map[string]string)) map[string]string {
	m := sample()
	change(m)
	return m
}

func edit(file, old, new string) map[string]string {
	return with(func(m map[string]string) {
		if !strings.Contains(m[file], old) {
			panic("the sample has no " + old)
		}
		m[file] = strings.Replace(m[file], old, new, 1)
	})
}

func mode(name string) fs.FileMode {
	if strings.HasSuffix(name, ".sh") {
		return 0o755
	}
	return 0o644
}

func pack(t testing.TB, prefix string, files map[string]string, more ...func(z *zip.Writer)) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		h := &zip.FileHeader{Name: prefix + name, Method: zip.Deflate}
		h.SetMode(mode(name))
		put(z, h, files[name])
	}
	for _, f := range more {
		f(z)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func put(z *zip.Writer, h *zip.FileHeader, content string) {
	w, err := z.CreateHeader(h)
	if err == nil {
		_, err = w.Write([]byte(content))
	}
	if err != nil {
		panic(err)
	}
}

func entry(name, content string) func(z *zip.Writer) {
	return func(z *zip.Writer) { put(z, &zip.FileHeader{Name: name, Method: zip.Deflate}, content) }
}

func lay(t testing.TB, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), mode(name)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func has(l []Issue, code, path string) bool {
	return slices.ContainsFunc(l, func(i Issue) bool { return i.Code == code && strings.Contains(i.Path, path) && i.Message != "" })
}

func read(t testing.TB, files map[string]string) *Bundle {
	t.Helper()
	b := ReadZip(pack(t, "", files))
	if !b.OK() {
		t.Fatalf("issues: %v", b.Issues)
	}
	return b
}

func TestManifest(t *testing.T) {
	m := read(t, sample()).Manifest
	if m.Name != "jira-reader" || m.Author != "Somebody" || m.Hosts[0] != "*.example.com" || len(m.Tools) != 2 || !m.Tools[0].ReadOnly || m.Server.Name != "jira" {
		t.Errorf("manifest: %+v", m)
	}
	var names []string
	for _, f := range m.UserConfig {
		names = append(names, f.Name)
	}
	if !slices.Equal(names, []string{"zone", "base_url", "limit", "api_token"}) { // as the author wrote them
		t.Errorf("order: %v", names)
	}
	b, _ := json.Marshal(m)
	var back Manifest
	if err := json.Unmarshal(b, &back); err != nil || !reflect.DeepEqual(&back, m) {
		t.Errorf("the manifest does not survive JSON: %v\n%+v\n%+v", err, back, *m)
	}
	quiet := read(t, edit(ManifestFile, `"network": {"hosts": ["*.example.com"]},`, ``)).Manifest
	if b, _ := json.Marshal(quiet); quiet.Hosts != nil || !strings.Contains(string(b), `"hosts":null`) {
		t.Error("hosts that nobody declared must be unknown")
	}
	b2 := ReadZip(pack(t, "", edit(ManifestFile, `"name"`, `"keywords": [], "whatever": 1, "name"`)))
	if !b2.OK() || !slices.Equal(b2.Ignored, []string{"plugin.json:whatever"}) {
		t.Errorf("unknown field: %v %v", b2.Issues, b2.Ignored)
	}
}

// Every code has at least one case, in a zip.
func TestIssues(t *testing.T) {
	m := func(old, new string) map[string]string { return edit(ManifestFile, old, new) }
	s := func(old, new string) map[string]string { return edit(ServerFile, old, new) }
	add := func(name, content string) map[string]string {
		return with(func(m map[string]string) { m[name] = content })
	}
	raw := func(more ...func(z *zip.Writer)) []byte { return pack(t, "", sample(), more...) }
	link := &zip.FileHeader{Name: "link"}
	link.SetMode(fs.ModeSymlink | 0o777)
	pipe := &zip.FileHeader{Name: "pipe"}
	pipe.SetMode(fs.ModeNamedPipe | 0o600)
	seen := map[string]bool{}
	for _, x := range []struct {
		name, code, path string
		in               any
	}{
		{"text", NotAZip, "", []byte("hello")},
		{"empty", NotAZip, "", []byte{}},
		{"cut", NotAZip, "", raw()[:400]},
		{"damaged", NotAZip, "server.py", bytes.Replace(pack(t, "", nil, append(stored(sample()), stored(nil)...)...), []byte("print(1)"), []byte("print(2)"), 1)},
		{"zip too large", TooLarge, "", make([]byte, MaxZip+1)},
		{"unpacked too large", TooLarge, "", raw(declared("a.bin", MaxTotal/2+1, MaxTotal/2+1), declared("b.bin", MaxTotal/2+1, MaxTotal/2+1))},
		{"huge declared size", TooLarge, "", raw(declared("a.bin", 1<<63, 10))},
		{"many files", TooManyFiles, "", with(func(m map[string]string) {
			for i := range MaxFiles {
				m[fmt.Sprintf("f/%d", i)] = ""
			}
		})},
		{"many folders", TooManyFiles, "", with(func(m map[string]string) {
			for i := range maxEntries {
				m[fmt.Sprintf("f%d/", i)] = ""
			}
		})},
		{"ratio", ZipBomb, "zero.bin", add("zero.bin", strings.Repeat("\x00", 3<<20))},
		{"false size", ZipBomb, "liar.txt", raw(liar("liar.txt", strings.Repeat("a", 1000), 10))},
		{"encrypted", Encrypted, "locked", raw(func(z *zip.Writer) { put(z, &zip.FileHeader{Name: "locked", Flags: 1}, "x") })},
		{"parent", UnsafePath, "../evil", raw(entry("../evil", "x"))},
		{"parent inside", UnsafePath, "a/../../evil", raw(entry("a/../../evil", "x"))},
		{"parent in an ignored folder", UnsafePath, ".git", raw(entry(".git/../../evil", "x"))},
		{"absolute", UnsafePath, "/etc/x", raw(entry("/etc/x", "x"))},
		{"drive", UnsafePath, "C:/x", raw(entry("C:/x", "x"))},
		{"backslash", UnsafePath, `evil`, raw(entry(`..\evil`, "x"))},
		{"NUL", UnsafePath, "a", raw(entry("a\x00b", "x"))},
		{"hidden direction", UnsafePath, "a", raw(entry("a\u202eb", "x"))},
		{"parent in args", UnsafePath, "args[1]", s("/server.py", "/../server.py")},
		{"link", Link, "link", raw(func(z *zip.Writer) { put(z, link, "/etc/passwd") })},
		{"pipe", Link, "pipe", raw(func(z *zip.Writer) { put(z, pipe, "") })},
		{"twice", DuplicateName, "server.py", raw(entry("server.py", "x"))},
		{"case", DuplicateName, "SERVER.py", raw(entry("SERVER.py", "x"))},
		{"normalisation", DuplicateName, "e", raw(entry("\u00e9.txt", "x"), entry("e\u0301.txt", "x"))},
		{"file and folder", DuplicateName, "LIB", raw(entry("LIB", "x"))},
		{"folder below a file", DuplicateName, "server.py/x", raw(entry("server.py/x", "x"))},
		{"environment file", SecretFile, ".env", add(".env", "A=1")},
		{"environment file with a name", SecretFile, "prod.env", add("conf/prod.env", "A=1")},
		{"environment template", SecretFile, ".env.local", add(".env.local", "A=1")},
		{"key file", SecretFile, "id_rsa", add("id_rsa", "x")},
		{"token file", SecretFile, "githubtoken.txt", add("githubtoken.txt", "x")},
		{"credentials", SecretFile, "credentials.json", add("a/credentials.json", "x")},
		{"key in a text", SecretFile, "notes.md", add("notes.md", "-----BEGIN "+"RSA PRIVATE KEY-----\nMIIEabc\n")},
		{"no manifest", ManifestMissing, ManifestFile, with(func(m map[string]string) { delete(m, ManifestFile) })},
		{"two folders deep", ManifestMissing, ManifestFile, pack(t, "a/b/", sample())},
		{"no JSON", ManifestInvalid, ManifestFile, m(`{`, ``)},
		{"no object", ManifestInvalid, ManifestFile, with(func(m map[string]string) { m[ManifestFile] = "[]" })},
		{"name twice", ManifestInvalid, ManifestFile, m(`"name"`, `"name": "a", "name"`)},
		{"trailing", ManifestInvalid, ManifestFile, with(func(m map[string]string) { m[ManifestFile] += "{}" })},
		{"deep", ManifestInvalid, ManifestFile, m(`"other": 1`, `"other": `+strings.Repeat("[", 100)+strings.Repeat("]", 100))},
		{"plugin name", ManifestInvalid, "name", m("jira-reader", "Jira Reader")},
		{"reserved name", ManifestInvalid, "name", m("jira-reader", "amc-knowledge")},
		{"long name", ManifestInvalid, "name", m("jira-reader", strings.Repeat("a", 41))},
		{"other case", ManifestInvalid, "version", m(`"version"`, `"Version"`)},
		{"no description", ManifestInvalid, "description", m(`"description": "Reads issues.",`, ``)},
		{"hidden text", ManifestInvalid, "description", m("Reads issues.", `Reads\u202e issues.`)},
		{"homepage", ManifestInvalid, "homepage", m("https://example.com", "javascript:alert(1)")},
		{"host", ManifestInvalid, "network.hosts[0]", m("*.example.com", "https://example.com/x")},
		{"no metadata", ManifestInvalid, "missionControl", m(`"missionControl"`, `"mission"`)},
		{"schema", ManifestInvalid, "schema", m(`"schema": 1`, `"schema": 2`)},
		{"files", ManifestInvalid, "permissions.files", m(`"none"`, `"all"`)},
		{"commands", ManifestInvalid, "permissions.commands", m(`, "commands": false`, ``)},
		{"reason", ManifestInvalid, "permissions.reason", m(`"commands": false`, `"commands": true`)},
		{"field type", FieldInvalid, "base_url.type", m(`"type": "string", "title": "Address"`, `"type": "text", "title": "Address"`)},
		{"field name", FieldInvalid, "userConfig.base-url", m("base_url", "base-url")},
		{"unknown name in a field", FieldInvalid, "base_url.secret", m(`"title": "Address"`, `"secret": true, "title": "Address"`)},
		{"no title", FieldInvalid, "base_url.title", m(`"title": "Address", `, ``)},
		{"list", FieldInvalid, "base_url.multiple", m(`"title": "Address"`, `"multiple": true, "title": "Address"`)},
		{"required as text", FieldInvalid, "base_url.required", m(`"required": true`, `"required": "yes"`)},
		{"default outside", FieldInvalid, "limit.default", m(`"default": 20`, `"default": 200`)},
		{"default no option", FieldInvalid, "zone.default", m(`"default": "eu"`, `"default": "x"`)},
		{"default of a secret", FieldInvalid, "api_token.default", m(`"sensitive": true`, `"sensitive": true, "default": "x"`)},
		{"bounds", FieldInvalid, "limit.min", m(`"min": 1`, `"min": 500`)},
		{"no tools", ToolInvalid, "tools", m(`"tools"`, `"tool"`)},
		{"tool name", ToolInvalid, "tools[0].name", m(`"get_issue"`, `"get issue"`)},
		{"tool twice", ToolInvalid, "tools[1].name", m(`"add_note"`, `"get_issue"`)},
		{"tool without text", ToolInvalid, "tools[0].description", m(`"Reads one issue"`, `""`)},
		{"no server file", ServerInvalid, ServerFile, with(func(m map[string]string) { delete(m, ServerFile) })},
		{"two servers", ServerInvalid, "mcpServers", s(`"jira"`, `"b": {}, "jira"`)},
		{"http", ServerInvalid, "jira", s(`"command": "python3"`, `"type": "http", "url": "https://x"`)},
		{"no script", ServerInvalid, "args[1]", s("server.py", "missing.py")},
		{"unknown placeholder", ServerInvalid, "env.CACHE", s("${CLAUDE_PLUGIN_DATA}/cache", "${HOME}/cache")},
		{"project folder", ServerInvalid, "env.CACHE", s("${CLAUDE_PLUGIN_DATA}/cache", "${CLAUDE_PROJECT_DIR}")},
		{"open placeholder", ServerInvalid, "env.CACHE", s("${CLAUDE_PLUGIN_DATA}/cache", "${CLAUDE_PLUGIN_DATA")},
		{"loader variable", ServerInvalid, "env.LD_PRELOAD", s("CACHE", "LD_PRELOAD")},
		{"python path outside", ServerInvalid, "env.PYTHONPATH", s("${CLAUDE_PLUGIN_ROOT}/lib", "${CLAUDE_PLUGIN_DATA}/lib")},
		{"not executable", ServerInvalid, "command", s("python3", "${CLAUDE_PLUGIN_ROOT}/server.py")},
		{"npx", CommandNotAllowed, "command", s("python3", "npx")},
		{"shell", CommandNotAllowed, "command", s("python3", "/bin/bash")},
		{"other program", CommandNotAllowed, "command", s("python3", "ruby")},
		{"inline code", CommandNotAllowed, "args[0]", s(`"-u"`, `"-c"`)},
		{"module", CommandNotAllowed, "args[0]", s(`"-u"`, `"-m"`)},
		{"script elsewhere", CommandNotAllowed, "args[1]", s("${CLAUDE_PLUGIN_ROOT}/server.py", "/tmp/server.py")},
		{"program as text", CommandNotAllowed, "command", s("python3", "${user_config.base_url}")},
		{"secret in args", SecretInArgs, "args[2]", s("${user_config.base_url}", "${user_config.api_token}")},
		{"secret as command", SecretInArgs, "command", s("python3", "${user_config.api_token}")},
		{"open secret", SecretNotSensitive, "api_token", m(`, "sensitive": true`, ``)},
		{"secret in the plugin", SecretNotSensitive, "env.JIRA_TOKEN", s("${user_config.api_token}", "abc123")},
		{"open setting as a secret", SecretNotSensitive, "env.JIRA_TOKEN", s("${user_config.api_token}", "${user_config.base_url}")},
		{"undeclared setting", UnknownConfigKey, "args[2]", s("user_config.base_url", "user_config.other")},
		{"skill without a head", SkillInvalid, "skills/a/SKILL.md", add("skills/a/SKILL.md", "x")},
		{"skill without a description", SkillInvalid, "skills/a/SKILL.md", add("skills/a/SKILL.md", "---\nname: a\n---\nx")},
		{"skill that takes our name", SkillInvalid, "skills/a/SKILL.md", add("skills/a/SKILL.md", "---\nname: amc-x\ndescription: d\n---\nx")},
		{"skills in another case", UnsupportedComponent, "Skills", add("Skills/a/SKILL.md", "x")},
		{"hooks", UnsupportedComponent, "hooks", add("hooks/hooks.json", "{}")},
		{"bin", UnsupportedComponent, "bin", add("bin/x", "x")},
		{"hooks in the manifest", UnsupportedComponent, "hooks", m(`"name"`, `"hooks": {}, "name"`)},
		{"inline server", UnsupportedComponent, "mcpServers", m(`"name"`, `"mcpServers": {}, "name"`)},
		{"dependencies", UnsupportedComponent, "dependencies", m(`"name"`, `"dependencies": ["x"], "name"`)},
	} {
		seen[x.code] = true
		t.Run(x.name, func(t *testing.T) {
			b, ok := x.in.([]byte)
			if !ok {
				b = pack(t, "", x.in.(map[string]string))
			}
			r := ReadZip(b)
			if !has(r.Issues, x.code, x.path) {
				t.Errorf("want %s at %q, have %v", x.code, x.path, r.Issues)
			}
			if r.OK() || r.Manifest != nil || r.Digest != "" || r.Unpack(filepath.Join(t.TempDir(), "x")) == nil {
				t.Error("a plugin with an issue was accepted")
			}
		})
	}
	for _, code := range []string{NotAZip, TooLarge, TooManyFiles, ZipBomb, Encrypted, UnsafePath, Link, DuplicateName, SecretFile, ManifestMissing, ManifestInvalid, FieldInvalid,
		ToolInvalid, ServerInvalid, CommandNotAllowed, SecretInArgs, SecretNotSensitive, UnknownConfigKey, UnsupportedComponent, SkillInvalid} {
		if !seen[code] {
			t.Errorf("no case for %s", code)
		}
	}
}

// stored writes files without compression, so that a test can change their bytes.
func stored(files map[string]string) (out []func(z *zip.Writer)) {
	for _, name := range slices.Sorted(maps.Keys(files)) {
		out = append(out, func(z *zip.Writer) { put(z, &zip.FileHeader{Name: name, Method: zip.Store}, files[name]) })
	}
	return out
}

// declared makes an entry that only says that it is large.
func declared(name string, size, packed uint64) func(z *zip.Writer) {
	return func(z *zip.Writer) {
		if _, err := z.CreateRaw(&zip.FileHeader{Name: name, Method: zip.Store, UncompressedSize64: size, CompressedSize64: packed}); err != nil {
			panic(err)
		}
	}
}

// liar makes an entry that holds more than it says.
func liar(name, content string, size uint64) func(z *zip.Writer) {
	return func(z *zip.Writer) {
		var b bytes.Buffer
		one := zip.NewWriter(&b)
		put(one, &zip.FileHeader{Name: name, Method: zip.Deflate}, content)
		_ = one.Close()
		r, _ := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
		h := r.File[0].FileHeader
		data, _ := r.File[0].OpenRaw()
		h.UncompressedSize64 = size
		w, err := z.CreateRaw(&h)
		if err == nil {
			var raw bytes.Buffer
			_, _ = raw.ReadFrom(data)
			_, err = w.Write(raw.Bytes())
		}
		if err != nil {
			panic(err)
		}
	}
}

func TestAllIssuesAtOnce(t *testing.T) {
	files := edit(ManifestFile, "1.2.0", "one two")
	files[ServerFile] = strings.Replace(files[ServerFile], "python3", "npx", 1)
	files[".env"], files["hooks/hooks.json"] = "x", "{}"
	l := ReadZip(pack(t, "", files, entry("../evil", "x"))).Issues
	for _, code := range []string{ManifestInvalid, CommandNotAllowed, SecretFile, UnsupportedComponent, UnsafePath} {
		if !has(l, code, "") {
			t.Errorf("%s is not told: %v", code, l)
		}
	}
}

func TestZipAndFolderAreTheSame(t *testing.T) {
	files := sample()
	files["docs/\u00e9.md"] = "x"
	want := read(t, files).Digest
	if len(want) != 64 {
		t.Fatalf("digest %q", want)
	}
	if b := ReadZip(pack(t, "jira-reader-main/", files, entry("jira-reader-main/", ""), entry("__MACOSX/._x", "x"), entry("jira-reader-main/.DS_Store", "x"))); b.Digest != want ||
		!slices.Equal(b.Ignored, []string{"__MACOSX", "jira-reader-main/.DS_Store"}) {
		t.Errorf("wrapped zip: %q %v %v", b.Digest, b.Issues, b.Ignored)
	}
	dir := lay(t, files)
	if err := os.MkdirAll(filepath.Join(dir, ".git", "objects"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := ReadFolder(dir)
	if err != nil || b.Digest != want || !slices.Equal(b.Ignored, []string{".git"}) {
		t.Errorf("folder: %v %q %v %v", err, b.Digest, b.Issues, b.Ignored)
	}
	for name, change := range map[string]func(m map[string]string){
		"content": func(m map[string]string) { m["server.py"] += " " },
		"name":    func(m map[string]string) { m["server2.py"] = "" },
	} {
		if read(t, with(change)).Digest == read(t, sample()).Digest {
			t.Errorf("the digest does not see the %s", name)
		}
	}
	l := read(t, sample()).Files
	d := Digest(l)
	l[0].Exec = !l[0].Exec
	if Digest(l) == d {
		t.Error("the digest does not see that a file can be run")
	}
}

func TestFolder(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("canary"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, make := range map[string]func(p string) error{
		"link":          func(p string) error { return os.Symlink(outside, p) },
		"link inside":   func(p string) error { return os.Symlink("server.py", p) },
		"link a folder": func(p string) error { return os.Symlink(filepath.Dir(outside), p) },
		"pipe":          func(p string) error { return syscall.Mkfifo(p, 0o600) },
	} {
		dir := lay(t, sample())
		if err := make(filepath.Join(dir, "extra")); err != nil {
			t.Fatal(err)
		}
		b, err := ReadFolder(dir)
		if err != nil || !has(b.Issues, Link, "extra") || b.OK() {
			t.Errorf("%s: %v %v", name, err, b.Issues)
		}
		for _, f := range b.Files {
			if strings.Contains(string(f.Data), "canary") {
				t.Errorf("%s was followed", name)
			}
		}
	}
	top := filepath.Join(t.TempDir(), "top")
	if err := os.Symlink(lay(t, sample()), top); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadFolder(top); err != nil || !has(b.Issues, Link, "") {
		t.Errorf("a link as the folder: %v", err)
	}
	if _, err := ReadFolder(filepath.Join(t.TempDir(), "none")); err == nil {
		t.Error("a folder that is not there was read")
	}
	many := t.TempDir()
	for i := range MaxFiles + 1 {
		if err := os.WriteFile(filepath.Join(many, fmt.Sprint(i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := ReadFolder(many); err != nil || !has(b.Issues, TooManyFiles, "") {
		t.Errorf("many files: %v", err)
	}
	big := lay(t, sample())
	if err := os.Truncate(filepath.Join(big, "server.py"), MaxTotal+1); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadFolder(big); err != nil || !has(b.Issues, TooLarge, "") {
		t.Errorf("large file: %v", err)
	}
}

// Between looking at a file and opening it, somebody can put a link in its place.
func TestOpenFindsAnExchangedFile(t *testing.T) {
	dir := lay(t, sample())
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	seen, err := root.Lstat("server.py")
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "server.py")
	// The file keeps living under another name, so that its number is not used again.
	if err := os.Rename(p, p+".old"); err != nil {
		t.Fatal(err)
	}
	for name, swap := range map[string]func() error{
		"link outside": func() error { return os.Symlink("/etc/hosts", p) },
		"link inside":  func() error { return os.Symlink("run.sh", p) },
		"pipe":         func() error { return syscall.Mkfifo(p, 0o600) },
		"nothing":      func() error { return nil },
	} {
		if err := swap(); err != nil {
			t.Fatal(err)
		}
		if f, _, err := open(root, "server.py", seen); err == nil {
			f.Close()
			t.Errorf("%s: another file was opened", name)
		}
		_ = os.Remove(p)
	}
}

func TestUnpack(t *testing.T) {
	parent := t.TempDir()
	target := filepath.Join(parent, "content")
	t.Cleanup(func() { _ = Remove(target) })
	b := read(t, sample())
	if err := b.Unpack(target); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]fs.FileMode{"server.py": 0o400, "run.sh": 0o500, "lib": 0o500, ".": 0o500} {
		if i, err := os.Stat(filepath.Join(target, name)); err != nil || i.Mode().Perm() != want {
			t.Errorf("%s: %v %v", name, i.Mode(), err)
		}
	}
	if m, err := Verify(target, b.Digest); err != nil || m.Name != "jira-reader" {
		t.Errorf("verify: %v", err)
	}
	next := read(t, edit("server.py", "1", "2"))
	if err := next.Unpack(target); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(target, next.Digest); err != nil {
		t.Errorf("after an update: %v", err)
	}
	if _, err := Verify(target, b.Digest); err == nil {
		t.Error("the old digest holds for the new files")
	}
	if l, _ := os.ReadDir(parent); len(l) != 1 {
		t.Errorf("something is left over: %v", l)
	}
	for name, change := range map[string]func() error{
		"changed": func() error {
			return errorsFirst(os.Chmod(target+"/server.py", 0o600), os.WriteFile(target+"/server.py", []byte("evil"), 0o600))
		},
		"added":         func() error { return os.WriteFile(target+"/more.py", nil, 0o600) },
		"added ignored": func() error { return os.WriteFile(target+"/.DS_Store", nil, 0o600) },
		"link":          func() error { return os.Symlink("/etc/hosts", target+"/hosts") },
		"removed":       func() error { return os.Remove(target + "/server.py") },
		"executable":    func() error { return os.Chmod(target+"/server.py", 0o500) },
		"gone":          func() error { return Remove(target) },
	} {
		if err := next.Unpack(target); err != nil {
			t.Fatal(err)
		}
		if err := errorsFirst(os.Chmod(target, 0o700), change()); err != nil {
			t.Fatal(name, err)
		}
		if _, err := Verify(target, next.Digest); err == nil || !strings.Contains(err.Error(), ErrChanged.Error()) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := next.Unpack(target); err != nil {
		t.Fatal(err)
	}
	if err := Remove(target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(target); err == nil {
		t.Error("the plugin is still there")
	}
	if err := Remove(target); err != nil {
		t.Errorf("removing nothing: %v", err)
	}
}

func errorsFirst(l ...error) error {
	for _, err := range l {
		if err != nil {
			return err
		}
	}
	return nil
}

func TestResolve(t *testing.T) {
	const secret = "s3cret-canary ${user_config.base_url}"
	m := read(t, sample()).Manifest
	config := map[string]any{"base_url": "https://a.example.com/${user_config.api_token}", "limit": 5}
	l, err := m.Resolve("/p/root", "/p/data", config, map[string]string{"api_token": secret})
	if err != nil {
		t.Fatal(err)
	}
	if l.Command != "python3" || !slices.Equal(l.Args, []string{"-u", "/p/root/server.py", "--url=https://a.example.com/${user_config.api_token}", "5"}) {
		t.Errorf("command: %s %q", l.Command, l.Args)
	}
	want := Env{"JIRA_TOKEN": secret, "ZONE": "eu", "CACHE": "/p/data/cache", "PYTHONPATH": "/p/root/lib", "CLAUDE_PLUGIN_ROOT": "/p/root", "CLAUDE_PLUGIN_DATA": "/p/data", "PYTHONDONTWRITEBYTECODE": "1"}
	if !maps.Equal(l.Env, want) {
		t.Errorf("env: %v", map[string]string(l.Env))
	}
	for what, in := range map[string]struct {
		config  map[string]any
		secrets map[string]string
	}{
		"no secret":             {config, nil},
		"empty secret":          {config, map[string]string{"api_token": ""}},
		"no address":            {nil, map[string]string{"api_token": secret}},
		"secret in the config":  {map[string]any{"base_url": "x", "api_token": secret}, map[string]string{"api_token": secret}},
		"undeclared":            {map[string]any{"base_url": "x", "other": 1}, map[string]string{"api_token": secret}},
		"secret with a NUL":     {config, map[string]string{"api_token": secret + "\x00"}},
		"value of another type": {map[string]any{"base_url": 5}, map[string]string{"api_token": secret}},
	} {
		if l, err := m.Resolve("/p/root", "/p/data", in.config, in.secrets); err == nil {
			t.Errorf("%s: started as %+v", what, l)
		} else if strings.Contains(err.Error(), "canary") {
			t.Errorf("%s: the error shows a secret", what)
		}
	}
	if _, err := m.Resolve("root", "/p/data", config, map[string]string{"api_token": secret}); err == nil {
		t.Error("a relative folder was taken")
	}
	// Also a manifest that did not come through the checks puts no secret into an argument.
	for _, change := range []func(s *Server){
		func(s *Server) { s.Args = []string{"--token=${user_config.api_token}"} },
		func(s *Server) { s.Command = "${user_config.api_token}" },
		func(s *Server) { s.Command = "bash" },
		func(s *Server) { s.Args = []string{"${HOME}"} },
	} {
		bad := *m
		change(&bad.Server)
		if l, err := bad.Resolve("/p/root", "/p/data", config, map[string]string{"api_token": secret}); err == nil {
			t.Errorf("started as %+v", l)
		} else if strings.Contains(err.Error(), "canary") {
			t.Error("the error shows a secret")
		}
	}
}

func TestExternalProgram(t *testing.T) {
	files := edit(ManifestFile, `"userConfig": {`, `"userConfig": {"python": {"type": "file", "title": "Python", "description": "With the driver", "required": true},`)
	files[ServerFile] = strings.Replace(files[ServerFile], `"python3"`, `"${user_config.python}"`, 1)
	m := read(t, files).Manifest
	if m.Server.External != "python" {
		t.Errorf("external: %q", m.Server.External)
	}
	config, secrets := map[string]any{"base_url": "x", "python": "/opt/venv/bin/python"}, map[string]string{"api_token": "t"}
	if l, err := m.Resolve("/r", "/d", config, secrets); err != nil || l.Command != "/opt/venv/bin/python" {
		t.Errorf("%+v %v", l, err)
	}
	link := filepath.Join(t.TempDir(), "python")
	if err := os.Symlink("/bin/sh", link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/bin/bash", "/usr/bin/env", "/opt/homebrew/bin/npx", "python3", link} {
		config["python"] = p
		if _, err := m.Resolve("/r", "/d", config, secrets); err == nil {
			t.Errorf("%s was taken as the program", p)
		}
	}
	files[ManifestFile] = strings.Replace(files[ManifestFile], `"required": true},`, `"default": "/usr/bin/python3"},`, 1)
	if b := ReadZip(pack(t, "", files)); !has(b.Issues, CommandNotAllowed, "command") {
		t.Errorf("the author chose the program: %v", b.Issues)
	}
}

func TestConfig(t *testing.T) {
	m := read(t, sample()).Manifest
	clean, issues := m.CheckConfig(map[string]any{"base_url": "x", "limit": 7, "zone": ""})
	if len(issues) > 0 || !maps.Equal(clean, map[string]any{"base_url": "x", "limit": 7.0}) {
		t.Errorf("%v %v", clean, issues)
	}
	if l := m.Missing(clean, nil); !slices.Equal(l, []string{"api_token"}) {
		t.Errorf("missing: %v", l)
	}
	if l := m.Missing(nil, []string{"api_token"}); !slices.Equal(l, []string{"base_url"}) {
		t.Errorf("missing: %v", l)
	}
	for name, v := range map[string]any{"base_url": "a\nb", "limit": 1000, "zone": "mars", "api_token": "x", "other": 1} {
		if _, issues := m.CheckConfig(map[string]any{name: v}); len(issues) != 1 || issues[0].Path != name {
			t.Errorf("%s: %v", name, issues)
		}
	}
	value, empty := "v", ""
	if l := m.CheckSecrets(Secrets{"api_token": &value}); len(l) > 0 {
		t.Error(l)
	}
	if l := m.CheckSecrets(Secrets{"api_token": nil}); len(l) > 0 {
		t.Error(l)
	}
	if l := m.CheckSecrets(Secrets{"api_token": &empty, "base_url": &value, "other": &value}); len(l) != 3 {
		t.Error(l)
	}
	if l := m.CheckAllow([]string{"get_issue"}); len(l) > 0 {
		t.Error(l)
	}
	if l := m.CheckAllow([]string{"add_note", "drop_all"}); len(l) != 2 { // one writes, one is not declared
		t.Error(l)
	}
	if CheckKey("jira-2") != nil || CheckKey("a__b") == nil || CheckKey("") == nil || CheckKey("Jira") == nil {
		t.Error("CheckKey")
	}
	for _, key := range []string{"amc-knowledge", "amc", "amcx", "knowledge", "mission-control"} {
		if err := CheckKey(key); err == nil || !strings.Contains(err.Error(), "Mission Control itself") {
			t.Errorf("%s: %v", key, err)
		}
	}
	if err := CheckKey("team-amc"); err != nil {
		t.Error(err)
	}
}

func TestGrant(t *testing.T) {
	config := map[string]any{"b": 5, "a": "x", "none": nil}
	g, err := NewGrant("d", config, []string{"t2", "t1"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !g.Covers("d", map[string]any{"a": "x", "b": 5.0}, []string{"t1", "t2", "t1"}) {
		t.Error("the same values in another form are not covered")
	}
	b, _ := json.Marshal(g)
	var back Grant
	if err := json.Unmarshal(b, &back); err != nil || !back.Covers("d", config, []string{"t1", "t2"}) {
		t.Error("the grant does not survive JSON")
	}
	for name, ok := range map[string]bool{
		"digest":     g.Covers("e", config, g.Allow),
		"no digest":  (&Grant{ConfigSHA256: g.ConfigSHA256}).Covers("", config, nil),
		"value":      g.Covers("d", map[string]any{"a": "y", "b": 5}, g.Allow),
		"type":       g.Covers("d", map[string]any{"a": "x", "b": "5"}, g.Allow),
		"more tools": g.Covers("d", config, []string{"t1", "t2", "t3"}),
		"less tools": g.Covers("d", config, []string{"t1"}),
		"list":       g.Covers("d", map[string]any{"a": []any{"x"}}, g.Allow),
		"no grant":   (*Grant)(nil).Covers("d", config, g.Allow),
	} {
		if ok {
			t.Errorf("covered: %s", name)
		}
	}
}

func TestSecretsAreNotPrinted(t *testing.T) {
	v := "canary"
	c := Command{Op: OpConfigure, ID: uuid.New(), Secrets: Secrets{"api_token": &v}}
	l := Launch{Env: Env{"JIRA_TOKEN": v}}
	var b bytes.Buffer
	log := slog.New(slog.NewTextHandler(&b, nil))
	log.Info("x", "secrets", c.Secrets, "env", l.Env, "command", c, "launch", l)
	for _, f := range []string{"%v", "%+v", "%#v", "%s"} {
		fmt.Fprintf(&b, f+f+f+f, c, &c, l, l.Env)
	}
	if strings.Contains(b.String(), v) || !strings.Contains(b.String(), "api_token") {
		t.Errorf("printed: %s", b.String())
	}
	// The collector still has to get them.
	raw, _ := json.Marshal(c)
	var back Command
	if err := json.Unmarshal(raw, &back); err != nil || *back.Secrets["api_token"] != v {
		t.Errorf("%s %v", raw, err)
	}
	if raw, _ := json.Marshal(Command{Op: OpConfigure}); strings.Contains(string(raw), "config\"") {
		t.Errorf("a configuration that is not sent must be told from an empty one: %s", raw)
	}
}

// The plugins of this repository keep to the rules.
func TestPluginsOfTheRepository(t *testing.T) {
	dirs, err := filepath.Glob("../../plugins/*/" + ManifestFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Skip("there are no plugins")
	}
	for _, p := range dirs {
		dir := filepath.Dir(filepath.Dir(p))
		t.Run(filepath.Base(dir), func(t *testing.T) {
			b, err := ReadFolder(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, i := range b.Issues {
				t.Errorf("%s %s: %s", i.Code, i.Path, i.Message)
			}
		})
	}
}
