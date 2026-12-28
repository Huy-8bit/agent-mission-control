package claudecode

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"missioncontrol/providers/contracts"
)

const (
	maxProjectAgents = 100
	maxAgentHeader   = 16 << 10
)

var agentKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// InstructionFiles are the names that Claude Code reads by itself in any folder.
func InstructionFiles() []string { return []string{"CLAUDE.md", "CLAUDE.local.md", "AGENTS.md"} }

func (a *Adapter) InstructionFiles() []string { return InstructionFiles() }

// InspectProject lists the agents of a project and the files that Claude Code reads by
// itself. Of an agent file only the header is used.
func (a *Adapter) InspectProject(dir string) contracts.ProjectInfo {
	info := contracts.ProjectInfo{Agents: []contracts.ProjectAgent{}, Instructions: []string{}}
	for _, f := range []string{"CLAUDE.md", filepath.Join(".claude", "CLAUDE.md"), "AGENTS.md"} {
		if st, err := os.Lstat(filepath.Join(dir, f)); err == nil && st.Mode().IsRegular() {
			info.Instructions = append(info.Instructions, filepath.ToSlash(f))
		}
	}
	files, _ := filepath.Glob(filepath.Join(dir, ".claude", "agents", "*.md"))
	slices.Sort(files)
	for _, f := range files {
		if len(info.Agents) == maxProjectAgents {
			break
		}
		if st, err := os.Lstat(f); err != nil || !st.Mode().IsRegular() {
			continue
		}
		if x, ok := agentHeader(f); ok {
			info.Agents = append(info.Agents, x)
		}
	}
	return info
}

func agentHeader(path string) (x contracts.ProjectAgent, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return x, false
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, maxAgentHeader))
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	if strings.TrimSpace(lines[0]) != "---" {
		return x, false
	}
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) == "---" {
			return x, agentKey.MatchString(x.Name)
		}
		k, v, found := strings.Cut(l, ":")
		if !found {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch k {
		case "name":
			x.Name = v
		case "description":
			x.Description = clip(v, 500)
		case "model":
			x.Model = clip(v, 100)
		}
	}
	return x, false
}
