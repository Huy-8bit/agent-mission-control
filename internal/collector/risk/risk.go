// Package risk rates an action that waits for approval. The rating comes from simple
// rules over the tool kind and the command text. It is a reading aid, not a control.
package risk

import (
	"path/filepath"
	"regexp"
	"strings"

	"missioncontrol/internal/event"
)

type rule struct {
	level  string
	reason string
	re     *regexp.Regexp
}

// start matches the beginning of a simple command in a shell line.
const start = `(?:^|[;&|(\n` + "`" + `]|\$\()\s*(?:\w+=\S*\s+)*(?:(?:sudo|env|time|nohup|xargs)\s+)*`

var rules = []rule{
	{"high", "Deletes files recursively or by force", regexp.MustCompile(start + `rm\s+(?:\S+\s+)*-(?:\w*[rRf]\w*|-recursive|-force)\b`)},
	{"high", "Runs with administrator rights", regexp.MustCompile(`(?:^|[\s;&|(])(?:sudo|doas|su)\s`)},
	{"high", "Runs code downloaded from the network", regexp.MustCompile(`(?:curl|wget)\b[^\n]*\|\s*(?:sudo\s+)?(?:\S*/)?(?:ba|z|da|k)?sh\b`)},
	{"high", "Runs code downloaded from the network", regexp.MustCompile(`(?:ba|z|da)?sh\s+(?:-c\s+)?["']?[<$]\(\s*(?:curl|wget)\b`)},
	{"high", "Pushes to a remote repository by force", regexp.MustCompile(`git\s+(?:\S+\s+)*push\b[^\n;&|]*(?:\s-f\b|--force)`)},
	{"high", "Discards local changes", regexp.MustCompile(`git\s+(?:\S+\s+)*(?:reset\s+(?:\S+\s+)*--hard|clean\s+(?:\S+\s+)*-\w*f|checkout\s+(?:\S+\s+)*(?:--\s+)?\.(?:\s|$))`)},
	{"high", "Writes to a disk device", regexp.MustCompile(`(?:\bdd\s[^\n]*\bof=/dev/|\bmkfs|\bdiskutil\s+erase|>\s*/dev/(?:sd|disk|nvme))`)},
	{"high", "Changes a database schema or deletes data", regexp.MustCompile(`(?i)\b(?:drop\s+(?:table|database|schema)|truncate\s+table|delete\s+from)\b`)},
	{"high", "Changes deployed infrastructure", regexp.MustCompile(start + `(?:kubectl\s+(?:\S+\s+)*(?:delete|apply)|terraform\s+(?:apply|destroy)|docker\s+(?:system|volume)\s+(?:prune|rm))\b`)},
	{"medium", "Pushes to a remote repository", regexp.MustCompile(`git\s+(?:\S+\s+)*push\b`)},
	{"medium", "Publishes a package", regexp.MustCompile(`\b(?:npm|pnpm|yarn|cargo|twine|gem)\s+(?:publish|upload|push)\b`)},
	{"medium", "Uses the network", regexp.MustCompile(start + `(?:curl|wget|ssh|scp|sftp|rsync|nc|ftp|telnet)\b`)},
	{"medium", "Installs software", regexp.MustCompile(`\b(?:(?:npm|pnpm|yarn|pip3?|gem|cargo|go|brew|apt|apt-get|dnf|yum)\s+(?:\S+\s+)*(?:install|add|i|get))\b`)},
	{"medium", "Changes permissions or ownership", regexp.MustCompile(start + `(?:chmod|chown)\b`)},
	{"medium", "Stops processes", regexp.MustCompile(start + `(?:kill|killall|pkill)\b`)},
	{"medium", "Deletes files", regexp.MustCompile(start + `(?:rm|unlink|shred)\s`)},
}

// Assess rates one action. kind is a tool kind of event.Tool. root is the directory
// the agent works in; it may be empty.
func Assess(kind, command, path, root string) *event.Risk {
	r := &event.Risk{Level: "low"}
	add := func(level, reason string) {
		for _, x := range r.Reasons {
			if x == reason {
				return
			}
		}
		r.Reasons = append(r.Reasons, reason)
		if level == "high" || r.Level == "low" {
			r.Level = level
		}
	}
	switch kind {
	case "command":
		if len(command) > 64<<10 {
			command = command[:64<<10]
		}
		for _, x := range rules {
			if x.re.MatchString(command) {
				add(x.level, x.reason)
			}
		}
		if len(r.Reasons) == 0 {
			add("medium", "Runs a shell command")
		}
	case "file_write":
		if outside(path, root) {
			add("high", "Writes outside the working directory")
		} else {
			add("low", "Changes a file in the working directory")
		}
		if sensitive(path) {
			add("high", "Changes a file that can hold credentials or start programs")
		}
	case "file_read":
		if sensitive(path) {
			add("high", "Reads a file that can hold credentials")
		} else if outside(path, root) {
			add("medium", "Reads outside the working directory")
		}
	case "web":
		add("medium", "Uses the network")
	case "mcp":
		add("medium", "Calls an external tool server")
	}
	return r
}

func outside(path, root string) bool {
	if path == "" || root == "" {
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	return err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

var sensitivePath = regexp.MustCompile(`(?i)(?:/\.(?:ssh|aws|gnupg|kube|docker)/|/\.git/(?:hooks/|config$)|/\.env(?:\.[\w-]+)?$|/\.(?:bash|zsh)(?:rc|_profile|env)$|/\.(?:netrc|npmrc|pypirc)$|\.pem$|id_(?:rsa|ed25519)|/etc/)`)

func sensitive(path string) bool { return sensitivePath.MatchString(filepath.ToSlash(path)) }
