package collector

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/google/uuid"

	"missioncontrol/providers/contracts"
)

const maxPrompt = 1 << 20

var (
	worktreeName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`)
	agentKey     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	effortName   = regexp.MustCompile(`^[a-z]{1,16}$`)
	modelName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@\[\]-]{0,127}$`)
	toolRule     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_*.-]{0,127}(?:\([^\x00-\x1f\x7f]{1,256}\))?$`)
	bypassMode   = regexp.MustCompile(`(?i)bypass|dangerous|skip.?perm`)
)

// check applies the local policy to a run that the server asks for. It returns the
// resolved working directory. The server checked too, but this machine decides.
func (x *Execution) check(spec contracts.ExecSpec, d contracts.Descriptor) (string, error) {
	switch {
	case !x.Enabled:
		return "", errors.New("execution is disabled in this collector's configuration")
	case len(x.AllowedRoots) == 0:
		return "", errors.New("no allowed_roots are configured on this machine")
	case spec.ExecutionID == uuid.Nil || spec.TaskID == uuid.Nil:
		return "", errors.New("execution_id and task_id are required")
	case spec.Prompt == "" || len(spec.Prompt) > maxPrompt:
		return "", errors.New("the prompt is empty or too long")
	case spec.MaxDurationSec < 0 || spec.MaxTurns < 0 || spec.ApprovalTimeoutSec < 0:
		return "", errors.New("limits must not be negative")
	case spec.Worktree != "" && !worktreeName.MatchString(spec.Worktree):
		return "", errors.New("the worktree name may contain letters, digits, - and _ only (at most 64)")
	case spec.Worktree != "" && spec.Resume:
		return "", errors.New("a resumed session cannot move to a new worktree")
	case spec.Model != "" && !modelName.MatchString(spec.Model), spec.SubagentModel != "" && !modelName.MatchString(spec.SubagentModel):
		return "", errors.New("the model name is not valid")
	case spec.Effort != "" && !effortName.MatchString(spec.Effort):
		return "", errors.New("the effort is not valid")
	case spec.Agent != "" && !agentKey.MatchString(spec.Agent):
		return "", errors.New("the agent name is not valid")
	case len(spec.Instructions) > maxPrompt || len(spec.Agents) > 50 || len(spec.AddDirs) > 50:
		return "", errors.New("the instructions, agents or directories are too many")
	}
	for _, a := range spec.Agents {
		if !agentKey.MatchString(a.Key) || a.Model != "" && !modelName.MatchString(a.Model) || a.Effort != "" && !effortName.MatchString(a.Effort) || len(a.Prompt) > maxPrompt {
			return "", fmt.Errorf("the sub-agent %q is not valid", a.Key)
		}
	}
	if err := checkFiles(spec.Attachments); err != nil {
		return "", err
	}
	for _, d := range spec.AddDirs {
		if _, err := x.resolve(d); err != nil {
			return "", fmt.Errorf("the knowledge folder %s cannot be used: %w", d, err)
		}
	}
	if id, err := uuid.Parse(spec.ExternalSessionID); err != nil || id.String() != spec.ExternalSessionID {
		return "", errors.New("external_session_id must be a UUID")
	}
	if len(spec.AllowedTools) > 100 {
		return "", errors.New("too many allowed_tools")
	}
	for _, t := range spec.AllowedTools {
		if !toolRule.MatchString(t) {
			return "", fmt.Errorf("allowed tool %q is not valid", t)
		}
	}
	if bypassMode.MatchString(spec.PermissionMode) || !slices.ContainsFunc(d.ExecutionModes, func(m contracts.ExecutionMode) bool {
		return m.ID == spec.PermissionMode
	}) {
		return "", fmt.Errorf("permission mode %q is not allowed", spec.PermissionMode)
	}
	return x.resolve(spec.Cwd)
}

// resolve follows symbolic links before it compares, so a link cannot lead out.
func (x *Execution) resolve(cwd string) (string, error) {
	if !filepath.IsAbs(cwd) {
		return "", errors.New("the working directory must be an absolute path")
	}
	dir, err := filepath.EvalSymlinks(filepath.Clean(cwd))
	if err != nil {
		return "", errors.New("the working directory does not exist on this machine")
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", errors.New("the working directory is not a directory")
	}
	for _, root := range x.AllowedRoots {
		if r, err := filepath.EvalSymlinks(root); err == nil && within(dir, r) {
			return dir, nil
		}
	}
	return "", errors.New("the working directory is outside allowed_roots of this machine")
}
