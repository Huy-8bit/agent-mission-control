package plugin

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// SkillFile is the text of a skill. In the root of a folder without a plugin.json it makes
// the whole folder one skill; a plugin has its skills in skills/<name>/.
const SkillFile = "SKILL.md"

const maxSkills = 50

// Skill is a text that teaches an agent how to do something, maybe with files beside it.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Dir         string `json:"dir"` // the folder in the plugin; empty: the whole plugin
}

// IsSkill says that there is only text for agents and no tool server.
func (m *Manifest) IsSkill() bool { return m.Server.Command == "" }

// Reads are the tools that only read, as the author says.
func (m *Manifest) Reads() (out []string) {
	for _, t := range m.Tools {
		if t.ReadOnly {
			out = append(out, t.Name)
		}
	}
	return out
}

// Limits of the documents that are handed on.
const (
	MaxDocs     = 40
	MaxDocBytes = 256 << 10
)

// Doc is a text of the plugin for people and for agents.
type Doc struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

// isDoc says which files are documents: README.md, all texts in docs/ and the skills.
func isDoc(name string) bool {
	first, rest, deep := strings.Cut(name, "/")
	switch {
	case !deep:
		return strings.EqualFold(name, "README.md") || name == SkillFile
	case strings.EqualFold(first, "docs"):
		return strings.EqualFold(path.Ext(name), ".md")
	}
	return first == "skills" && path.Base(rest) == SkillFile && strings.Count(rest, "/") == 1
}

// Docs returns the documents of a plugin, the ones in its root first.
func (b *Bundle) Docs() []Doc {
	out := []Doc{}
	for _, deep := range []bool{false, true} {
		for _, f := range b.Files {
			if !isDoc(f.Path) || strings.Contains(f.Path, "/") != deep || len(out) >= MaxDocs {
				continue
			}
			t := f.Data
			if len(t) > MaxDocBytes {
				t = t[:MaxDocBytes]
			}
			out = append(out, Doc{f.Path, strings.ToValidUTF8(strings.TrimPrefix(string(t), "\ufeff"), "")})
		}
	}
	return out
}

var notInName = regexp.MustCompile(`[^a-z0-9]+`)

// skill reads the head of one SKILL.md. Of its fields only the name, the version and the
// description count: the others give rights or start programs, and only a person does that.
func (p *parser) skill(file string) (s Skill, version string) {
	s.Dir = path.Dir(file)
	if s.Dir == "." {
		s.Dir = ""
	}
	text := strings.ReplaceAll(strings.TrimPrefix(string(p.files[file].Data), "\ufeff"), "\r\n", "\n")
	head, ok := strings.CutPrefix(text, "---\n")
	head, _, closed := strings.Cut(head, "\n---")
	var v struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
		Version     string `yaml:"version"`
	}
	if !ok || !closed || yaml.Unmarshal([]byte(head), &v) != nil {
		p.issue(SkillInvalid, file, "The file must begin with a head between two lines of ---, with name and description.")
		return s, ""
	}
	s.Name = strings.Trim(notInName.ReplaceAllString(strings.ToLower(v.Name), "-"), "-")
	if s.Name == "" && s.Dir != "" {
		s.Name = strings.Trim(notInName.ReplaceAllString(strings.ToLower(path.Base(s.Dir)), "-"), "-")
	}
	if !nameRe.MatchString(s.Name) || Reserved(s.Name) {
		p.issue(SkillInvalid, file, "The name of the skill is not valid. Use 1 to 40 letters, digits and hyphens, and do not begin with amc.")
	}
	s.Description = strings.TrimSpace(v.Description)
	if s.Description == "" || len(s.Description) > maxText || !cleanText(s.Description, true) {
		p.issue(SkillInvalid, file, "The description says when an agent uses the skill. It is needed, has at most %d bytes and no invisible characters.", maxText)
		s.Description = ""
	}
	if !versionRe.MatchString(v.Version) {
		v.Version = ""
	}
	return s, v.Version
}

// ReadSkill reads the head of a SKILL.md alone.
func ReadSkill(text []byte) (Skill, []Issue) {
	p := &parser{files: map[string]File{SkillFile: {Path: SkillFile, Data: text}}}
	s, _ := p.skill(SkillFile)
	return s, p.issues
}

// skills reads the skills of a plugin.
func (p *parser) skills() {
	for _, name := range sortedKeys(p.files) {
		if strings.HasPrefix(name, "skills/") && isDoc(name) {
			if len(p.m.Skills) == maxSkills {
				p.issue(SkillInvalid, "skills", "There are too many skills. Use at most %d.", maxSkills)
				return
			}
			s, _ := p.skill(name)
			if slices.ContainsFunc(p.m.Skills, func(x Skill) bool { return x.Name == s.Name && s.Name != "" }) {
				p.issue(SkillInvalid, name, "Two skills have this name. Rename one.")
			}
			p.m.Skills = append(p.m.Skills, s)
		}
	}
}

// oneSkill reads a folder that is a skill and no plugin.
func (p *parser) oneSkill() {
	s, version := p.skill(SkillFile)
	p.m = Manifest{Name: s.Name, Version: version, Description: s.Description, Skills: []Skill{s},
		UserConfig: []ConfigField{}, Tools: []Tool{}, Permissions: Permissions{Files: FilesNone}, Server: Server{Args: []string{}, Env: map[string]string{}}}
}
