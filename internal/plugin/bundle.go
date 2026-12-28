package plugin

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"missioncontrol/internal/knowledge"
)

// Bundle is a plugin that was read. Manifest and Digest are set only without issues.
type Bundle struct {
	Manifest *Manifest
	Digest   string
	Files    []File // sorted by path
	Issues   []Issue
	Ignored  []string // files and fields that were left out
}

// OK says whether the plugin keeps to every rule.
func (b *Bundle) OK() bool { return b.Manifest != nil && len(b.Issues) == 0 }

// collector gathers what a zip and a folder have in common.
type collector struct {
	files   []File
	issues  []Issue
	ignored []string
	kinds   map[string]bool // by PathKey: true is a file, false a folder
	total   int64
	tooMany bool
}

func newCollector() *collector { return &collector{kinds: map[string]bool{}} }

func (c *collector) issue(code, at, format string, a ...any) {
	if len(c.issues) < maxIssues {
		c.issues = append(c.issues, Issue{Code: code, Path: at, Message: fmt.Sprintf(format, a...)})
	}
}

// skip leaves out what systems and version control add. It is always told.
func (c *collector) skip(rel string) bool {
	parts := strings.Split(rel, "/")
	for i, s := range parts {
		switch knowledge.PathKey(s) {
		case ".git", ".ds_store", "__macosx", "__pycache__":
			if top := strings.Join(parts[:i+1], "/"); !slices.Contains(c.ignored, top) && len(c.ignored) < maxIssues {
				c.ignored = append(c.ignored, top)
			}
			return true
		}
	}
	return false
}

func (c *collector) clean(name string) bool {
	if _, err := knowledge.CleanPath(name); err != nil {
		c.issue(UnsafePath, short(name), "This path is not safe: %v. Rename it, and use only paths inside the plugin.", err)
		return false
	}
	return true
}

// add registers a name. It refuses two names that are one on some systems.
func (c *collector) add(name string, file bool) bool {
	k := knowledge.PathKey(name)
	if was, there := c.kinds[k]; there && (was || file) {
		c.issue(DuplicateName, name, "This name is there twice, or differs only in upper and lower case or in the form of its characters. Keep one.")
		return false
	}
	c.kinds[k] = file
	for d := path.Dir(k); d != "."; d = path.Dir(d) {
		if c.kinds[d] {
			c.issue(DuplicateName, name, "This needs a folder where there is a file with the same name. Rename one.")
			return false
		}
		c.kinds[d] = false
	}
	return true
}

// size counts a file before it is read.
func (c *collector) size(n int64) {
	if c.total <= MaxTotal { // told once
		if c.total += n; c.total > MaxTotal {
			c.total = MaxTotal + 1
			c.issue(TooLarge, "", "The plugin is larger than %d MB when it is unpacked. Leave out what it does not need.", MaxTotal>>20)
		}
	}
}

func (c *collector) many() {
	if !c.tooMany {
		c.tooMany = true
		c.issue(TooManyFiles, "", "The plugin has more than %d files. Leave out what it does not need, and check that this is the folder of one plugin.", MaxFiles)
	}
}

var secretFile = regexp.MustCompile(`^\.env|\.env$|^(?:\.netrc|_netrc|\.npmrc|\.pypirc|\.pgpass|pgpass\.conf|\.my\.cnf|\.htpasswd|\.git-credentials|\.ssh|\.aws|\.gnupg|\.kube|kubeconfig)$` +
	`|^id_(?:rsa|dsa|ecdsa|ed25519)(?:_sk)?$|\.(?:key|p12|pfx|jks|keystore|kdbx?|ppk|p8)$` +
	`|^(?:[a-z0-9]+[ _.-])*(?:credentials?|secrets?|passwords?|mat[ _-]?khau|(?:git|github|api|access|auth|bot)?[ _-]?tokens?|api[ _-]?keys?)(?:\.(?:json|ya?ml|txt|ini|toml|csv|conf|cfg|properties))?$`)

var privateKey = regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----[ \t]*\r?\n[A-Za-z0-9+/=]`)

func (c *collector) secret(f File) {
	for _, s := range strings.Split(f.Path, "/") {
		if secretFile.MatchString(strings.ToLower(s)) {
			c.issue(SecretFile, f.Path, "The name says that this holds a secret. Remove it, and ask for the secret with a sensitive setting in userConfig. If it holds none, rename it.")
			return
		}
	}
	if privateKey.Match(f.Data) {
		c.issue(SecretFile, f.Path, "This file holds a private key. Remove it, and ask for it with a sensitive setting in userConfig.")
	}
}

// unwrap takes away one folder around the plugin, as many programs pack it.
func unwrap(files []File) []File {
	top := ""
	for i, f := range files {
		first, _, ok := strings.Cut(f.Path, "/")
		if !ok || i > 0 && first != top || first == path.Dir(ManifestFile) {
			return files
		}
		top = first
	}
	out := slices.Clone(files)
	for i := range out {
		out[i].Path = strings.TrimPrefix(out[i].Path, top+"/")
	}
	return out
}

// finish checks the content of the files.
func (c *collector) finish(wrapped bool) *Bundle {
	b := &Bundle{Files: c.files}
	if wrapped {
		b.Files = unwrap(c.files)
	}
	slices.SortFunc(b.Files, func(x, y File) int { return strings.Compare(x.Path, y.Path) })
	p := &parser{files: map[string]File{}, secrets: map[string]bool{}, fields: map[string]bool{}}
	for _, f := range b.Files {
		p.files[f.Path] = f
		c.secret(f)
	}
	// Without its content a file cannot be judged, so then only the names are.
	if c.total <= MaxTotal && !c.tooMany && !slices.ContainsFunc(c.issues, func(i Issue) bool { return i.Code == ZipBomb || i.Code == NotAZip || i.Code == Encrypted }) {
		p.parse()
	}
	b.Issues, b.Ignored = append(c.issues, p.issues...), append(c.ignored, p.ignored...)
	if len(b.Issues) > maxIssues {
		b.Issues = b.Issues[:maxIssues]
	}
	if len(b.Issues) == 0 {
		b.Manifest, b.Digest = &p.m, Digest(b.Files)
	}
	return b
}
