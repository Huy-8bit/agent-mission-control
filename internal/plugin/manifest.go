package plugin

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"missioncontrol/internal/knowledge"
)

const (
	maxTools   = 100
	maxFields  = 50
	maxArgs    = 50
	maxText    = 2000
	maxLine    = 200
	maxIssues  = 100
	inManifest = "plugin.json:"
	inServers  = ".mcp.json:"
	own        = "metadata.missionControl"
)

var (
	nameRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	versionRe = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]{0,63}$`)
	toolRe    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	fieldRe   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	hostRe    = regexp.MustCompile(`^(?:\*|(?:\*\.)?[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?(?::[0-9]{1,5})?)$`)
	camel     = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	secretRe  = regexp.MustCompile(`(?:^|_)(?:password|passwd|pwd|passphrase|mat_?khau|secret|token|api_?key|access_?key|private_?key|secret_?key|credentials?)$`)
)

// looksSecret reports a name such as API_TOKEN or dbPassword.
func looksSecret(name string) bool {
	return secretRe.MatchString(strings.ToLower(camel.ReplaceAllString(name, "${1}_$2")))
}

// CheckKey says why a key cannot name a tool server.
func CheckKey(key string) error {
	if !nameRe.MatchString(key) {
		return fmt.Errorf("the key %.80q is not valid: use 1 to 40 lower-case letters, digits and hyphens, and begin with a letter or digit", key)
	}
	if Reserved(key) {
		return fmt.Errorf("the key %q belongs to the tool servers of Mission Control itself. Use another one that does not begin with amc", key)
	}
	return nil
}

// serverPrefix stands before the key of a plugin. A key cannot begin with amc.
const serverPrefix = "amc-plugin-"

// maxToolName is what the strictest provider takes for the full name of a tool.
const maxToolName = 64

// ServerName is the name of the tool server of a plugin in a run, with every provider. By its
// key alone the plugin could take over the permission rules or the settings that the person
// has for a server of their own with that name.
func ServerName(key string) string { return serverPrefix + key }

// KeyOf is the key in a ServerName. Another name stays as it is.
func KeyOf(server string) string { return strings.TrimPrefix(server, serverPrefix) }

// CheckNames says whether an agent can call every tool of the plugin under this key.
func (m *Manifest) CheckNames(key string) *Issue {
	for _, t := range m.Tools {
		if name := "mcp__" + ServerName(key) + "__" + t.Name; len(name) > maxToolName {
			return &Issue{ToolInvalid, inManifest + own + ".tools", fmt.Sprintf("An agent sees the tool as %s. That has %d characters, and at most %d work with every AI tool. Give the tool or the plugin a shorter name.", name, len(name), maxToolName)}
		}
	}
	return nil
}

// Reserved reports a name that a tool server of Mission Control has or can get. With it a
// plugin could pass for one of them.
func Reserved(name string) bool {
	return name == "mission-control" || name == "knowledge" || strings.HasPrefix(name, "amc")
}

// cleanText refuses characters that could make a text look like another one in the window
// where the person decides.
func cleanText(s string, lines bool) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		if lines && (r == '\n' || r == '\t') {
			return false
		}
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
	})
}

// components of a Claude Code plugin that are refused, as fields and as files.
var components = map[string]string{
	"commands": "commands", "agents": "agents", "hooks": "hooks", "monitors": "monitors", "workflows": "workflows",
	"outputStyles": "output styles", "themes": "themes", "lspServers": "language servers", "channels": "channels", "dependencies": "dependencies",
	"mcpServers": "tool servers in plugin.json", "types": "mods", "experimental": "experimental parts",
}

var componentFiles = map[string]string{
	"commands": "commands", "agents": "agents", "hooks": "hooks", "monitors": "monitors", "workflows": "workflows",
	"output-styles": "output styles", "themes": "themes", ".lsp.json": "language servers", "bin": "programs in bin/",
}

// informative are fields that are read by others and change nothing here.
var informative = map[string]bool{
	"$schema": true, "repository": true, "keywords": true, "icon": true, "documentationUrl": true, "supportUrl": true, "privacyPolicyUrl": true,
	"termsOfServiceUrl": true, "engines": true,
}

// parser collects every issue instead of stopping at the first.
type parser struct {
	files      map[string]File
	m          Manifest
	issues     []Issue
	ignored    []string
	secrets    map[string]bool // sensitive fields
	fields     map[string]bool // all declared names, also those with an issue
	onlySkills bool            // only skills, no tool server
}

func (p *parser) issue(code, path, format string, a ...any) {
	p.issues = append(p.issues, Issue{Code: code, Path: path, Message: fmt.Sprintf(format, a...)})
}

// text reads a string field. Absent or wrong gives "".
func (p *parser) text(code, at string, n *node, need bool, most int, lines bool) string {
	switch {
	case n == nil:
		if need {
			p.issue(code, at, "This field is missing. Add it as text.")
		}
	case n.kind != 's':
		p.issue(code, at, "This field must be text.")
	case need && strings.TrimSpace(n.str) == "":
		p.issue(code, at, "This field must not be empty.")
	case len(n.str) > most:
		p.issue(code, at, "This text is too long. Use at most %d bytes.", most)
	case !cleanText(n.str, lines):
		p.issue(code, at, "This text has control characters or invisible characters. Remove them.")
	default:
		return n.str
	}
	return ""
}

func (p *parser) flag(code, at string, n *node) bool {
	if n != nil && n.kind != 'b' {
		p.issue(code, at, "This field must be true or false, without quotes.")
	}
	return n != nil && n.yes
}

// only refuses names that the format does not have, because a typing error in one of them
// would otherwise change the meaning without a word.
func (p *parser) only(code, at string, n *node, names ...string) {
	for _, k := range n.keys {
		if !slices.Contains(names, k) {
			p.issue(code, at+"."+short(k), "This field is not known here. Known are: %s.", strings.Join(names, ", "))
		}
	}
}

func short(s string) string {
	s = strings.ToValidUTF8(s, "?")
	if len(s) > 80 {
		s = strings.ToValidUTF8(s[:80], "") + "..."
	}
	if !cleanText(s, false) {
		s = strings.Trim(fmt.Sprintf("%+q", s), `"`)
	}
	return s
}

func (p *parser) parse() {
	f, ok := p.files[ManifestFile]
	defer func() {
		for _, name := range sortedKeys(p.files) {
			if isDoc(name) && len(p.m.Docs) < MaxDocs {
				p.m.Docs = append(p.m.Docs, name)
			}
		}
	}()
	if _, server := p.files[ServerFile]; !ok && !server && p.files[SkillFile].Path != "" {
		p.oneSkill()
		return
	} else if !server {
		p.onlySkills = slices.ContainsFunc(sortedKeys(p.files), func(n string) bool { return strings.HasPrefix(n, "skills/") && isDoc(n) })
	}
	p.skills()
	if !ok {
		p.issue(ManifestMissing, ManifestFile, "The plugin has no %s. Add it, or choose the folder that holds it.", ManifestFile)
	} else if n, err := parseJSON(f.Data); err != nil {
		p.issue(ManifestInvalid, ManifestFile, "This is no valid JSON: %v.", err)
	} else if n.kind != '{' {
		p.issue(ManifestInvalid, ManifestFile, "The file must hold a JSON object.")
	} else {
		p.manifest(n)
		if !p.onlySkills {
			p.server() // needs the fields of userConfig
		}
	}
	for _, name := range sortedKeys(p.files) {
		first, _, _ := strings.Cut(name, "/")
		if what := componentFiles[knowledge.PathKey(first)]; what != "" {
			p.unsupported(first, what)
		} else if knowledge.PathKey(first) == "skills" && first != "skills" {
			p.unsupported(first, "skills in a folder with another name than skills")
		}
	}
}

func (p *parser) unsupported(at, what string) {
	if p.onlySkills { // nothing of the plugin is started, so this does no harm
		p.ignored = append(p.ignored, at)
		return
	}
	x := Issue{UnsupportedComponent, at, fmt.Sprintf("This version of Mission Control takes no %s from a plugin, only one tool server in .mcp.json and skills. Remove this, or rename it if it is only a part of your program.", what)}
	if !slices.Contains(p.issues, x) {
		p.issues = append(p.issues, x)
	}
}

func (p *parser) manifest(n *node) {
	m := &p.m
	for _, k := range n.keys {
		switch k {
		case "name", "displayName", "version", "description", "author", "homepage", "license", "metadata", "network", "userConfig":
		case "skills": // their usual place is read; another one is not
			if v := n.obj[k]; v.kind != 's' || strings.Trim(v.str, "./") != "skills" {
				p.ignored = append(p.ignored, inManifest+k)
			}
		default:
			if what := components[k]; what != "" {
				p.unsupported(inManifest+k, what)
			} else if !informative[k] {
				p.ignored = append(p.ignored, inManifest+short(k))
			}
		}
	}
	if m.Name = p.text(ManifestInvalid, inManifest+"name", n.obj["name"], true, maxLine, false); m.Name != "" && !nameRe.MatchString(m.Name) {
		p.issue(ManifestInvalid, inManifest+"name", "The name is not valid. Use 1 to 40 lower-case letters, digits and hyphens, and begin with a letter or digit.")
	} else if Reserved(m.Name) {
		p.issue(ManifestInvalid, inManifest+"name", "This name belongs to the tool servers of Mission Control itself. Use another one that does not begin with amc.")
	}
	if m.Version = p.text(ManifestInvalid, inManifest+"version", n.obj["version"], !p.onlySkills, maxLine, false); m.Version != "" && !versionRe.MatchString(m.Version) {
		p.issue(ManifestInvalid, inManifest+"version", "The version is not valid. Use a form such as 1.0.0.")
	}
	m.Description = p.text(ManifestInvalid, inManifest+"description", n.obj["description"], !p.onlySkills, maxText, true)
	m.DisplayName = p.text(ManifestInvalid, inManifest+"displayName", n.obj["displayName"], false, maxLine, false)
	m.License = p.text(ManifestInvalid, inManifest+"license", n.obj["license"], false, maxLine, false)
	if m.Homepage = p.text(ManifestInvalid, inManifest+"homepage", n.obj["homepage"], false, maxText, false); m.Homepage != "" {
		if u, err := url.Parse(m.Homepage); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
			p.issue(ManifestInvalid, inManifest+"homepage", "The homepage must be a full address that begins with https://.")
		}
	}
	if a := n.obj["author"]; a != nil {
		if a.kind != '{' {
			p.issue(ManifestInvalid, inManifest+"author", `The author must be an object such as {"name": "Your name"}.`)
		} else {
			m.Author = p.text(ManifestInvalid, inManifest+"author.name", a.obj["name"], true, maxLine, false)
		}
	}
	p.network(n.obj["network"])
	p.userConfig(n.obj["userConfig"])
	p.own(n.obj["metadata"])
}

func (p *parser) network(n *node) {
	const at = inManifest + "network"
	if n == nil {
		return
	}
	if n.kind != '{' || n.obj["hosts"] == nil || n.obj["hosts"].kind != '[' {
		p.issue(ManifestInvalid, at, `The network must have a list of hosts, such as {"hosts": ["api.example.com"]}. Use an empty list if the plugin reaches none.`)
		return
	}
	p.m.Hosts = []string{}
	for i, h := range n.obj["hosts"].arr {
		if h.kind != 's' || !hostRe.MatchString(h.str) || strings.Contains(h.str, "..") || i >= maxTools {
			p.issue(ManifestInvalid, fmt.Sprintf("%s.hosts[%d]", at, i), "This is no host name. Use a name without https:// and without a path, such as api.example.com or *.example.com. Use * if the person chooses the host in the configuration.")
			if i >= maxTools {
				return
			}
			continue
		}
		p.m.Hosts = append(p.m.Hosts, strings.ToLower(h.str))
	}
}

func (p *parser) userConfig(n *node) {
	const at = inManifest + "userConfig"
	p.m.UserConfig = []ConfigField{}
	if n == nil {
		return
	}
	if n.kind != '{' {
		p.issue(FieldInvalid, at, "userConfig must be an object with one entry for each setting.")
		return
	}
	if len(n.keys) > maxFields {
		p.issue(FieldInvalid, at, "There are too many settings. Use at most %d.", maxFields)
		return
	}
	for _, name := range n.keys {
		at, x := at+"."+short(name), n.obj[name]
		p.fields[name] = true
		if !fieldRe.MatchString(name) {
			p.issue(FieldInvalid, at, "The name of a setting may have only letters, digits and _, must not begin with a digit and has at most 64 characters.")
			continue
		}
		if x.kind != '{' {
			p.issue(FieldInvalid, at, "A setting must be an object with type, title and description.")
			continue
		}
		p.only(FieldInvalid, at, x, "type", "title", "description", "required", "default", "options", "multiple", "sensitive", "min", "max")
		f := ConfigField{Name: name,
			Type:        p.text(FieldInvalid, at+".type", x.obj["type"], true, maxLine, false),
			Title:       p.text(FieldInvalid, at+".title", x.obj["title"], true, maxLine, false),
			Description: p.text(FieldInvalid, at+".description", x.obj["description"], true, maxText, true),
			Required:    p.flag(FieldInvalid, at+".required", x.obj["required"]),
			Sensitive:   p.flag(FieldInvalid, at+".sensitive", x.obj["sensitive"])}
		p.secrets[name] = f.Sensitive
		if f.Type != "" && !slices.Contains([]string{TypeString, TypeNumber, TypeBoolean, TypeDirectory, TypeFile}, f.Type) {
			p.issue(FieldInvalid, at+".type", "The type must be string, number, boolean, directory or file.")
			f.Type = ""
		}
		if p.flag(FieldInvalid, at+".multiple", x.obj["multiple"]) {
			p.issue(FieldInvalid, at+".multiple", "Lists are not supported. Ask for one text, for example separated by commas, and split it in your program.")
		}
		if f.Sensitive && f.Type != "" && f.Type != TypeString {
			p.issue(FieldInvalid, at+".type", "A sensitive setting must have the type string.")
		}
		if !f.Sensitive && f.Type == TypeString && x.obj["options"] == nil && looksSecret(name) {
			p.issue(SecretNotSensitive, at+".sensitive", "The name says that this is a secret. Add \"sensitive\": true, or choose another name if it is none.")
		}
		p.bounds(at, x, &f)
		if d := x.obj["default"]; d != nil {
			switch {
			case f.Sensitive:
				p.issue(FieldInvalid, at+".default", "A sensitive setting must have no default. A secret does not belong into a plugin.")
			case f.Type != "":
				v, why := f.check(d.value())
				if f.Default = v; why != "" {
					p.issue(FieldInvalid, at+".default", "The default does not fit: %s", why)
				}
			}
		}
		p.m.UserConfig = append(p.m.UserConfig, f)
	}
}

// value is the Go value of a scalar, or the node itself for anything else.
func (n *node) value() any {
	switch n.kind {
	case 's':
		return n.str
	case 'n':
		return n.num
	case 'b':
		return n.yes
	}
	return n
}

func (p *parser) bounds(at string, x *node, f *ConfigField) {
	if o := x.obj["options"]; o != nil {
		if o.kind != '[' || len(o.arr) == 0 || len(o.arr) > maxTools || f.Type != TypeString || f.Sensitive {
			p.issue(FieldInvalid, at+".options", "Options must be a list of 1 to %d texts, for a setting of the type string that is not sensitive.", maxTools)
		} else {
			for i, v := range o.arr {
				if s := p.text(FieldInvalid, fmt.Sprintf("%s.options[%d]", at, i), v, true, 64, false); s != "" {
					f.Options = append(f.Options, s)
				}
			}
		}
	}
	for name, to := range map[string]**float64{"min": &f.Min, "max": &f.Max} {
		if v := x.obj[name]; v != nil {
			if v.kind != 'n' || f.Type != TypeNumber {
				p.issue(FieldInvalid, at+"."+name, "This must be a number, for a setting of the type number.")
			} else {
				*to = &v.num
			}
		}
	}
	if f.Min != nil && f.Max != nil && *f.Min > *f.Max {
		p.issue(FieldInvalid, at+".min", "min must not be larger than max.")
	}
}

// own reads metadata.missionControl: the tools and the permissions.
func (p *parser) own(meta *node) {
	const at = inManifest + own
	p.m.Tools = []Tool{}
	if p.onlySkills {
		p.m.Permissions.Files = FilesNone
		p.m.Server = Server{Args: []string{}, Env: map[string]string{}}
		return
	}
	if meta == nil || meta.kind != '{' || meta.obj["missionControl"] == nil || meta.obj["missionControl"].kind != '{' {
		p.issue(ManifestInvalid, at, "This object is missing. It needs schema, tools and permissions.")
		return
	}
	n := meta.obj["missionControl"]
	p.only(ManifestInvalid, at, n, "schema", "tools", "permissions")
	if s := n.obj["schema"]; s == nil || s.kind != 'n' || s.num != Schema {
		p.issue(ManifestInvalid, at+".schema", "The schema must be the number %d. If the plugin needs a newer one, update Mission Control.", Schema)
	}
	switch t := n.obj["tools"]; {
	case t == nil || t.kind != '[' || len(t.arr) == 0:
		p.issue(ToolInvalid, at+".tools", "Declare at least one tool, with name, description and read_only.")
	case len(t.arr) > maxTools:
		p.issue(ToolInvalid, at+".tools", "There are too many tools. Use at most %d.", maxTools)
	default:
		seen := map[string]bool{}
		for i, x := range t.arr {
			at := fmt.Sprintf("%s.tools[%d]", at, i)
			if x.kind != '{' {
				p.issue(ToolInvalid, at, "A tool must be an object with name, description and read_only.")
				continue
			}
			p.only(ToolInvalid, at, x, "name", "description", "read_only")
			tool := Tool{Name: p.text(ToolInvalid, at+".name", x.obj["name"], true, maxLine, false),
				Description: p.text(ToolInvalid, at+".description", x.obj["description"], true, maxText, true),
				ReadOnly:    p.flag(ToolInvalid, at+".read_only", x.obj["read_only"])}
			if tool.Name != "" && !toolRe.MatchString(tool.Name) {
				p.issue(ToolInvalid, at+".name", "The name may have only letters, digits, _ and -, and at most 64 characters.")
			} else if seen[tool.Name] && tool.Name != "" {
				p.issue(ToolInvalid, at+".name", "This tool is declared twice. Remove one.")
			}
			seen[tool.Name] = true
			p.m.Tools = append(p.m.Tools, tool)
		}
	}
	x := n.obj["permissions"]
	if x == nil || x.kind != '{' {
		p.issue(ManifestInvalid, at+".permissions", `This object is missing. Add files ("none", "read" or "write"), commands (true or false) and reason.`)
		return
	}
	p.only(ManifestInvalid, at+".permissions", x, "files", "commands", "reason")
	perm := &p.m.Permissions
	perm.Files = p.text(ManifestInvalid, at+".permissions.files", x.obj["files"], true, maxLine, false)
	if perm.Files != "" && perm.Files != FilesNone && perm.Files != FilesRead && perm.Files != FilesWrite {
		p.issue(ManifestInvalid, at+".permissions.files", `This must be "none", "read" or "write".`)
	}
	if x.obj["commands"] == nil {
		p.issue(ManifestInvalid, at+".permissions.commands", "This field is missing. Say true if the plugin starts other programs, else false.")
	}
	perm.Commands = p.flag(ManifestInvalid, at+".permissions.commands", x.obj["commands"])
	perm.Reason = p.text(ManifestInvalid, at+".permissions.reason", x.obj["reason"], perm.Commands || perm.Files == FilesRead || perm.Files == FilesWrite, maxText, true)
}
