package claudecode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"missioncontrol/providers/contracts"
)

// planVersion is the first version that attaches a usage_report. An older one could take
// "/usage" for a prompt, and that would use up the plan.
var planVersion = []int{2, 1, 273}

// planArgs run the documented command /usage. It answers without a model. The settings,
// hooks and tool servers of the person stay out, and no session is stored.
var planArgs = []string{"-p", "/usage", "--output-format", "stream-json", "--verbose", "--no-session-persistence",
	"--setting-sources", "", "--strict-mcp-config", "--tools", ""}

// PlanUsage asks Claude Code itself. The login stays inside that program: this code never
// reads a token, and takes only the limits from the answer.
func (a *Adapter) PlanUsage(ctx context.Context) ([]contracts.PlanLimit, string) {
	path, err := a.find()
	if err != nil {
		return nil, contracts.PlanNotInstalled
	}
	v := a.versionOf(ctx, path)
	if v == "" {
		return nil, contracts.PlanFailed
	}
	if !atLeast(v, planVersion) {
		return nil, contracts.PlanOldVersion
	}
	dir, err := os.MkdirTemp("", "amc-usage-") // no project, so no project instructions
	if err != nil {
		return nil, contracts.PlanFailed
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, planArgs...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = dir, a.environ(), time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil, contracts.PlanFailed
	}
	return parsePlan(out)
}

func atLeast(version string, want []int) bool {
	var v []int
	for _, p := range strings.Split(versionPart.FindString(version), ".") {
		n, _ := strconv.Atoi(p)
		v = append(v, n)
	}
	return slices.Compare(v, want) >= 0
}

func parsePlan(out []byte) ([]contracts.PlanLimit, string) {
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(nil, 4<<20)
	for sc.Scan() {
		var l struct {
			Report *struct {
				RateLimits *struct {
					Limits []struct {
						Kind     string   `json:"kind"`
						Percent  *float64 `json:"percent"`
						ResetsAt *string  `json:"resets_at"`
						Scope    *struct {
							Model *struct {
								Name string `json:"display_name"`
							} `json:"model"`
						} `json:"scope"`
					} `json:"limits"`
				} `json:"rate_limits"`
			} `json:"usage_report"`
		}
		if json.Unmarshal(sc.Bytes(), &l) != nil || l.Report == nil {
			continue
		}
		if l.Report.RateLimits == nil {
			return nil, contracts.PlanNoLimits
		}
		var limits []contracts.PlanLimit
		for _, x := range l.Report.RateLimits.Limits {
			p := contracts.PlanLimit{Kind: "other", Scope: x.Kind, UsedPercent: x.Percent}
			switch {
			case x.Kind == "session":
				p.Kind, p.Scope = "session", ""
			case x.Kind == "weekly_all":
				p.Kind, p.Scope = "weekly", ""
			case x.Kind == "weekly_scoped" && x.Scope != nil && x.Scope.Model != nil && x.Scope.Model.Name != "":
				p.Kind, p.Scope = "weekly_model", x.Scope.Model.Name
			}
			if x.ResetsAt != nil {
				if t, err := time.Parse(time.RFC3339, *x.ResetsAt); err == nil {
					t = t.UTC()
					p.ResetsAt = &t
				}
			}
			limits = append(limits, p)
		}
		if len(limits) == 0 {
			return nil, contracts.PlanNoLimits
		}
		return limits, ""
	}
	return nil, contracts.PlanFailed
}
