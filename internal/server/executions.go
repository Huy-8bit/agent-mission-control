package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/event"
	"missioncontrol/internal/ingest"
	"missioncontrol/internal/picture"
	"missioncontrol/providers/contracts"
)

type resumeRequest struct {
	external string
	prompt   string
	mode     string
	model    string
	effort   string
	duration int
	messages []uuid.UUID // that the prompt carries
	by, via  string      // who chose the mode, and how
}

type target struct {
	descriptor contracts.Descriptor
	installed  bool
	connected  bool
	health     struct {
		ExecutionEnabled bool     `json:"execution_enabled"`
		AllowedRoots     []string `json:"allowed_roots"`
	}
}

// can says whether the provider declares the capability at any level of support.
func can(d contracts.Descriptor, c contracts.Capability) bool {
	l := d.Capabilities[c].Level
	return l != "" && l != contracts.Unsupported
}

// canAssist says whether the provider can run the assistant: it has no tools of its own, so
// it needs the tool server of Mission Control, and every change waits for a person.
func canAssist(d contracts.Descriptor) bool {
	return can(d, contracts.ToolServers) && can(d, contracts.ApprovalHandling)
}

// reason says why the target cannot run tasks, or "".
func (t *target) reason() string {
	level := t.descriptor.Capabilities[contracts.TaskExecution].Level
	switch {
	case level == "" || level == contracts.Unsupported:
		return "This provider does not support execution."
	case !t.installed:
		return "The provider is not installed on this machine."
	case !t.health.ExecutionEnabled:
		return "Execution is off in the collector's configuration on this machine."
	case len(t.health.AllowedRoots) == 0:
		return "The collector has no allowed directories."
	case !t.connected:
		return "The machine is offline."
	}
	return ""
}

func (s *Server) executionTargets(w http.ResponseWriter, r *http.Request) error {
	rows, err := s.pool.Query(r.Context(), `SELECT p.machine_id, m.display_name, p.descriptor, p.installed, amc_machine_connected(m.last_seen_at), m.health
FROM machine_providers p JOIN machines m ON m.id = p.machine_id ORDER BY m.display_name, p.provider`)
	if err != nil {
		return err
	}
	items := []map[string]any{}
	var id uuid.UUID
	var name string
	var t target
	_, err = pgx.ForEachRow(rows, []any{&id, &name, &t.descriptor, &t.installed, &t.connected, &t.health}, func() error {
		modes, roots := t.descriptor.ExecutionModes, t.health.AllowedRoots
		if modes == nil {
			modes = []contracts.ExecutionMode{}
		}
		if roots == nil {
			roots = []string{}
		}
		items = append(items, map[string]any{"machine_id": id, "machine_name": name, "provider": t.descriptor.ID, "provider_name": t.descriptor.Name,
			"simulated": t.descriptor.Simulated, "available": t.reason() == "", "reason": t.reason(), "allowed_roots": roots, "execution_modes": modes,
			"models": orEmpty(t.descriptor.Models), "efforts": orEmpty(t.descriptor.Efforts),
			"approvals": can(t.descriptor, contracts.ApprovalHandling), "assistant": canAssist(t.descriptor),
			"worktrees": unlessDenied(t.descriptor, contracts.Worktrees), "agent_definitions": unlessDenied(t.descriptor, contracts.AgentDefinitions)})
		t = target{}
		return nil
	})
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"items": items})
	return nil
}

func orEmpty[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}

// inRoots is an early check with a good message. The collector decides again with the
// real file system, including symbolic links.
func inRoots(dir string, roots []string) bool {
	d := path.Clean(strings.ReplaceAll(dir, `\`, "/"))
	for _, r := range roots {
		r = path.Clean(strings.ReplaceAll(r, `\`, "/"))
		if d == r || r == "/" || strings.HasPrefix(d, r+"/") {
			return true
		}
	}
	return false
}

func (s *Server) queueExecution(ctx context.Context, taskID uuid.UUID, res *resumeRequest) (uuid.UUID, error) {
	settings, err := s.loadSettings(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	id := uuid.New()
	attempt, recorded := 0, false
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var title, description string
		var criteria []criterion
		var cfg *execConfig
		var ws struct {
			ExecutionEnabled *bool  `json:"execution_enabled"`
			DefaultMode      string `json:"default_permission_mode"`
		}
		var status string
		var st *stage
		var workflow *string
		var chat, hidden bool
		var at work
		var seen *view
		if err := tx.QueryRow(ctx, `SELECT t.title, t.description, t.acceptance_criteria, t.exec_config, w.settings, t.status, t.stage, t.workflow, t.assistant, t.hidden, w.id, w.name, w.is_inbox, t.project_id, t.scope,
 (SELECT coalesce(max(attempt), 0) + 1 FROM executions WHERE task_id = t.id)
FROM tasks t JOIN workspaces w ON w.id = t.workspace_id WHERE t.id = $1 AND t.merged_into IS NULL FOR UPDATE OF t`, taskID).
			Scan(&title, &description, &criteria, &cfg, &ws, &status, &st, &workflow, &chat, &hidden, &at.workspace, &at.name, &at.inbox, &at.project, &seen, &attempt); err != nil {
			return err
		}
		if workflow != nil {
			return conflict(runItsStages)
		}
		if ws.ExecutionEnabled != nil && !*ws.ExecutionEnabled {
			return conflict("Execution is off in the settings of this workspace.")
		}
		if cfg == nil {
			cfg = &execConfig{}
		}
		if cfg.Provider == "" || cfg.MachineID == nil {
			return invalidField("exec_config", chooseMachine)
		}
		if cfg.Cwd == "" && !chat {
			return invalidField("exec_config.cwd", chooseFolder)
		}
		if res != nil && res.mode != "" {
			cfg.PermissionMode = res.mode
		}
		if res != nil && res.duration > 0 {
			cfg.MaxDurationSec = res.duration
		}
		var t target
		if err := tx.QueryRow(ctx, `SELECT p.descriptor, p.installed, amc_machine_connected(m.last_seen_at), m.health FROM machine_providers p
JOIN machines m ON m.id = p.machine_id WHERE p.machine_id = $1 AND p.provider = $2`, cfg.MachineID, cfg.Provider).Scan(&t.descriptor, &t.installed, &t.connected, &t.health); err != nil {
			return refError(err, "exec_config", "This machine does not offer this provider")
		}
		t.connected = true // an offline machine gets the work when it returns
		if why := t.reason(); why != "" {
			return conflict("%s", why)
		}
		if chat && (len(t.descriptor.ExecutionModes) == 0 || !canAssist(t.descriptor)) {
			return conflict("This provider cannot run the assistant.")
		}
		if chat { // the collector chooses the directory, and it always asks before a change
			cfg.Cwd, cfg.PermissionMode, cfg.AcceptProviderResult = "", t.descriptor.ExecutionModes[0].ID, true
		} else if !inRoots(cfg.Cwd, t.health.AllowedRoots) {
			return invalidField("exec_config.cwd", "This directory is not below an allowed directory of the collector: "+strings.Join(t.health.AllowedRoots, ", "))
		}
		offered := func(mode string) bool {
			return slices.ContainsFunc(t.descriptor.ExecutionModes, func(m contracts.ExecutionMode) bool { return m.ID == mode })
		}
		cfg.PermissionMode = first(cfg.PermissionMode, standardMode(&t.descriptor, ws.DefaultMode))
		if !offered(cfg.PermissionMode) {
			return invalidField("exec_config.permission_mode", "The provider does not offer this permission mode")
		}
		if st != nil {
			cfg.AcceptProviderResult = !st.Gate
		}
		spec := contracts.ExecSpec{ExecutionID: id, TaskID: taskID, Provider: cfg.Provider, Cwd: cfg.Cwd, PermissionMode: cfg.PermissionMode,
			AllowedTools: cfg.AllowedTools, MaxDurationSec: cfg.MaxDurationSec, MaxTurns: cfg.MaxTurns,
			ExternalSessionID: uuid.NewString(), ApprovalTimeoutSec: settings.ApprovalTimeoutSec, Prompt: prompt(title, description, criteria)}
		if cfg.UseWorktree && res == nil {
			if !unlessDenied(t.descriptor, contracts.Worktrees) {
				return invalidField("exec_config.use_worktree", "This provider cannot work in a new Git worktree. Switch that off.")
			}
			spec.Worktree = "amc-" + id.String()[:8]
		}
		if res != nil {
			spec.Resume, spec.ExternalSessionID, spec.Prompt = true, res.external, res.prompt
		}
		var told []contextSource
		if err := setTeam(ctx, tx, cfg, taskID, t.descriptor, st == nil && !chat, res != nil, title, description, len(criteria)); err != nil {
			return err
		}
		var err error
		if chat {
			equipAssistant(&spec, cfg, res, t.descriptor)
			if hidden {
				if err := equipTidy(ctx, tx, &spec, taskID, res != nil); err != nil {
					return err
				}
			} else if res == nil {
				more, err := s.note(ctx, tx, nil, seen)
				if err != nil {
					return err
				}
				spec.Prompt += more
			}
		} else if told, err = s.equip(ctx, tx, &spec, cfg, at, t.health.AllowedRoots, st, res, t.descriptor); err != nil {
			return err
		}
		if res != nil {
			spec.Attachments, err = filesOf(ctx, tx, `target = 'message' AND target_id = ANY($1)`, res.messages)
		} else {
			spec.Attachments, err = filesOf(ctx, tx, `target = 'task' AND (target_id = $1 OR target_id = (SELECT parent_task_id FROM tasks WHERE id = $1 AND stage IS NOT NULL))`, taskID)
		}
		if err != nil {
			return err
		}
		if at.project != nil && !chat && (cfg.KnowledgeProjects == nil || slices.Contains(*cfg.KnowledgeProjects, *at.project)) && res == nil {
			own, err := filesOf(ctx, tx, `target = 'project' AND target_id = $1`, at.project)
			if err != nil {
				return err
			}
			for _, a := range own { // knowledge is named, not poured into the prompt
				if a.Reference = true; !slices.ContainsFunc(spec.Attachments, func(x contracts.Attachment) bool { return x.ID == a.ID }) {
					spec.Attachments = append(spec.Attachments, a)
				}
			}
		}
		session := event.SessionID(cfg.Provider, *cfg.MachineID, spec.ExternalSessionID)
		if _, err := tx.Exec(ctx, `INSERT INTO executions (id, task_id, attempt, machine_id, provider, external_session_id, session_id, status, config, spec, resume, requested_at, context)
VALUES ($1, $2, $3, $4, $5, $6, $7, 'QUEUED', $8, $9, $10, now(), $11)`, id, taskID, attempt, cfg.MachineID, cfg.Provider, spec.ExternalSessionID, session, cfg, spec, spec.Resume, orEmpty(told)); err != nil {
			return err
		}
		// The run before can have ended with a change of the mode that its agent did not take.
		if late, err := ingest.SettlePermissions(ctx, tx, []uuid.UUID{taskID}); err != nil {
			return err
		} else if len(late) > 0 && res != nil && res.mode != "" { // but what this run was asked to use stays
			if _, err := tx.Exec(ctx, `UPDATE executions SET spec = jsonb_set(spec, '{permission_mode}', to_jsonb($2::text)), config = jsonb_set(config, '{permission_mode}', to_jsonb($2::text)) WHERE id = $1`, id, res.mode); err != nil {
				return err
			}
		}
		if res != nil && res.mode != "" && !chat {
			if recorded, err = recordRunMode(ctx, tx, taskID, id, res.mode, res.by, res.via); err != nil {
				return err
			}
		}
		if res != nil && len(res.messages) > 0 {
			if _, err := tx.Exec(ctx, `UPDATE task_messages SET status = 'SENDING', mechanism = 'resume', execution_id = $2, error = NULL WHERE id = ANY($1)`, res.messages, id); err != nil {
				return err
			}
		}
		return expectFiles(ctx, tx, id, spec.Attachments)
	})
	if err != nil {
		if e := new(apiError); !errors.As(err, &e) && isUnique(err) {
			return uuid.Nil, conflict(runsAlready)
		}
		return uuid.Nil, err
	}
	if err := s.in.SyncExecution(ctx, id); err != nil {
		return uuid.Nil, err
	}
	s.taskEvent(ctx, event.TaskUpdated, taskID, event.User, event.Task{Status: "QUEUED"}, "Attempt "+itoa(attempt)+" queued")
	if recorded {
		if err := s.announcePermissions(context.WithoutCancel(ctx)); err != nil {
			s.log.Error("cannot record the permission mode of a run", "task", taskID, "error", err) // the worker tries again
		}
	}
	s.hub.Wake("commands")
	return id, nil
}

func prompt(title, description string, criteria []criterion) string {
	var b strings.Builder
	if strings.TrimSpace(description) == "" {
		b.WriteString(title)
	} else {
		b.WriteString(description)
	}
	if len(criteria) > 0 {
		b.WriteString("\n\nAcceptance criteria:\n")
		for _, c := range criteria {
			b.WriteString("- " + c.Text + "\n")
		}
	}
	return b.String()
}

func (s *Server) sendExecution(w http.ResponseWriter, r *http.Request, code int, id uuid.UUID) error {
	d, err := s.one(r.Context(), `SELECT to_jsonb(v) FROM v_executions v WHERE id = $1`, id)
	if err != nil {
		return err
	}
	writeJSON(w, code, d)
	return nil
}

func (s *Server) getExecution(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return s.sendExecution(w, r, 200, id)
}

func (s *Server) runTask(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var staged bool
	if err := s.pool.QueryRow(r.Context(), `SELECT workflow IS NOT NULL FROM tasks WHERE id = $1`, id).Scan(&staged); err != nil {
		return err
	}
	var ex uuid.UUID
	if staged {
		ex, err = s.runWorkflow(r.Context(), id)
	} else {
		ex, err = s.queueExecution(r.Context(), id, nil)
	}
	if err != nil {
		return err
	}
	s.auditRequest(r, "task.run", "task", id, map[string]any{"execution_id": ex})
	return s.sendExecution(w, r, 202, ex)
}

func (s *Server) resumeSession(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Prompt         string `json:"prompt"`
		PermissionMode string `json:"permission_mode"`
		MaxDurationSec int    `json:"max_duration_sec"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Prompt) == "" || len(in.Prompt) > 100_000 {
		return invalidField("prompt", "Write what the agent should do next")
	}
	if in.MaxDurationSec < 0 || in.MaxDurationSec > 24*3600 {
		return invalidField("max_duration_sec", "The limit is out of range")
	}
	taskID, err := s.taskToResume(r.Context(), id)
	if err != nil {
		return err
	}
	if err := s.guardMode(r, taskID, in.PermissionMode); err != nil {
		return err
	}
	ex, err := s.resume(r.Context(), id, taskID, resumeRequest{prompt: in.Prompt, mode: in.PermissionMode, duration: in.MaxDurationSec, by: who(r.Context()).Name, via: viaOf(r)})
	if err != nil {
		return err
	}
	s.auditRequest(r, "session.resume", "session", id, map[string]any{"execution_id": ex})
	return s.sendExecution(w, r, 202, ex)
}

// taskToResume finds the task whose new attempt continues a session.
func (s *Server) taskToResume(ctx context.Context, session uuid.UUID) (uuid.UUID, error) {
	var id *uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT (SELECT coalesce(t.merged_into, t.id) FROM task_sessions ts JOIN tasks t ON t.id = ts.task_id WHERE ts.session_id = v.id ORDER BY (t.origin = 'inferred'), ts.created_at LIMIT 1)
FROM sessions v WHERE v.id = $1`, session).Scan(&id)
	if err == nil && id == nil {
		err = conflict(sessionAlone)
	}
	return deref(id), err
}

const (
	sessionAlone  = "This session has no task. Link it to a task first."
	cannotResume  = "This session cannot be resumed now. It may be running, or its machine does not allow execution."
	runsAlready   = "This task or session already has a queued or running attempt."
	cannotCancel  = "This execution cannot be cancelled. It is finished, already being cancelled, or the provider does not support it."
	runItsStages  = "This task works in stages. Run its stages."
	chooseMachine = "Choose a machine and a provider first"
	chooseFolder  = "Choose a directory first"
)

// resume continues a session as a new attempt of a task.
func (s *Server) resume(ctx context.Context, session, taskID uuid.UUID, res resumeRequest) (uuid.UUID, error) {
	var can bool
	var provider, cwd string
	var machine uuid.UUID
	if err := s.pool.QueryRow(ctx, `SELECT can_resume, external_id, provider, coalesce(cwd, ''), machine_id FROM v_sessions WHERE id = $1`, session).
		Scan(&can, &res.external, &provider, &cwd, &machine); err != nil {
		return uuid.Nil, err
	}
	if !can {
		return uuid.Nil, conflict(cannotResume)
	}
	// The session gives the place; other limits of the task stay. What was chosen for another
	// provider, such as its mode and models, does not go with it.
	if _, err := s.pool.Exec(ctx, `UPDATE tasks SET exec_config = CASE WHEN exec_config ->> 'provider' <> $2
  THEN exec_config - '{permission_mode,model,effort,subagent_model,role_models,allowed_tools,team,use_worktree,max_turns}'::text[] ELSE coalesce(exec_config, '{}') END
 || jsonb_build_object('provider', $2::text, 'machine_id', $3::uuid, 'cwd', $4::text) WHERE id = $1`,
		taskID, provider, machine, cwd); err != nil {
		return uuid.Nil, err
	}
	return s.queueExecution(ctx, taskID, &res)
}

func (s *Server) cancelExecution(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var can bool
	if err := s.pool.QueryRow(r.Context(), `SELECT can_cancel FROM v_executions WHERE id = $1`, id).Scan(&can); err != nil {
		return err
	}
	if !can {
		return conflict(cannotCancel)
	}
	if _, err := s.pool.Exec(r.Context(), `UPDATE executions SET cancel_requested_at = now(),
 status = CASE WHEN status = 'QUEUED' THEN 'CANCELLED' ELSE status END, ended_at = CASE WHEN status = 'QUEUED' THEN now() END,
 status_reason = CASE WHEN status = 'QUEUED' THEN 'Cancelled before it started' ELSE status_reason END
WHERE id = $1 AND status IN ('QUEUED', 'DISPATCHED', 'RUNNING')`, id); err != nil {
		return err
	}
	if err := s.in.SyncExecution(r.Context(), id); err != nil {
		return err
	}
	s.auditRequest(r, "execution.cancel", "execution", id, nil)
	s.hub.Wake("commands")
	s.changed("executions", "tasks")
	return s.sendExecution(w, r, 202, id)
}

func (s *Server) decideApproval(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := personGuard(r, "Only a person decides about a request. Use the app, Telegram or an admin token."); err != nil {
		return err
	}
	var in struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	want := map[string]string{"approve": event.ApprovalApproved, "reject": event.ApprovalRejected}[in.Decision]
	if want == "" {
		return invalidField("decision", "The decision must be approve or reject")
	}
	if len(in.Reason) > 2000 {
		return invalidField("reason", "The reason is too long")
	}
	var status string
	var decidable, expired, online bool
	var machine, sid uuid.UUID
	var provider, ext, tool string
	var exec *uuid.UUID
	if err := s.pool.QueryRow(r.Context(), `SELECT a.status, a.decidable, coalesce(a.expires_at <= now(), false), amc_machine_connected(m.last_seen_at),
 s.machine_id, s.id, s.provider, s.external_id, a.tool_name, a.execution_id FROM approvals a JOIN sessions s ON s.id = a.session_id JOIN machines m ON m.id = s.machine_id WHERE a.id = $1`, id).
		Scan(&status, &decidable, &expired, &online, &machine, &sid, &provider, &ext, &tool, &exec); err != nil {
		return err
	}
	switch {
	case status != event.ApprovalPending:
		return conflict("This request is already resolved: %s.", status)
	case !decidable:
		return conflict("Answer this request in the provider's client. Mission Control only observes this session.")
	case expired:
		return conflict("This request expired.")
	case !online:
		return conflict("The machine is offline, so the decision cannot reach the agent.")
	}
	p := who(r.Context())
	ev := s.ownEvent(event.ApprovalResolved, event.User)
	ev.MachineID, ev.Provider, ev.SessionID, ev.External.Session, ev.ExecutionID = machine, provider, &sid, ext, exec
	ev.CorrelationID = "approval:" + id.String()
	ev.Summary = tool + ": " + strings.ToLower(want)
	ev.SetPayload(event.ApprovalResolution{ApprovalID: id, Status: want, By: p.Name, Reason: in.Reason})
	if err := s.in.SubmitOwn(r.Context(), ev); err != nil {
		return err
	}
	if err := s.pool.QueryRow(r.Context(), `SELECT status FROM approvals WHERE id = $1`, id).Scan(&status); err != nil {
		return err
	}
	if status != want {
		return conflict("This request was resolved at the same moment: %s.", status)
	}
	s.auditRequest(r, "approval."+in.Decision, "approval", id, map[string]any{"tool": tool, "reason": in.Reason})
	return s.sendOne(w, r, `SELECT to_jsonb(v) - 'workspace_id' FROM v_approvals v WHERE id = $1`, id)
}

// --- collector side ---

func (s *Server) collectorRegister(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		MachineID uuid.UUID `json:"machine_id"`
		Hostname  string    `json:"hostname"`
		OS        string    `json:"os"`
		Arch      string    `json:"arch"`
		Version   string    `json:"version"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if in.MachineID == uuid.Nil || in.MachineID == ServerMachine || in.Hostname == "" || len(in.Hostname) > 255 {
		return badRequest("machine_id and hostname are required.")
	}
	p := who(r.Context())
	if p.Machine != nil && *p.Machine != in.MachineID {
		return conflict("This token belongs to another machine. Create a new collector token.")
	}
	err := pgx.BeginFunc(r.Context(), s.pool, func(tx pgx.Tx) error {
		ctx := r.Context()
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM api_tokens WHERE machine_id = $1 AND id <> $2 AND revoked_at IS NULL)`, in.MachineID, p.TokenID).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return conflict("This machine already uses another token. Revoke that token first.")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO machines (id, hostname, display_name, os, arch, collector_version, last_seen_at) VALUES ($1, $2, $2, $3, $4, $5, now())
ON CONFLICT (id) DO UPDATE SET hostname = excluded.hostname, os = excluded.os, arch = excluded.arch, collector_version = excluded.collector_version, last_seen_at = now(), offline_notified = false`,
			in.MachineID, in.Hostname, in.OS, in.Arch, in.Version); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE api_tokens SET machine_id = $2 WHERE id = $1`, p.TokenID, in.MachineID)
		return err
	})
	if err != nil {
		return err
	}
	if err := s.dropPower(r.Context(), in.MachineID); err != nil {
		return err
	}
	if p.Machine == nil {
		s.audit(r.Context(), p.Name+" (collector)", "machine.register", "machine", in.MachineID.String(), map[string]any{"hostname": in.Hostname})
	}
	s.plugins.refresh(in.MachineID) // it may have changed while nobody listened
	s.hub.Wake("commands")
	s.changed("machines")
	writeJSON(w, 200, map[string]any{"server_time": time.Now().UTC()})
	return nil
}

func machineOf(r *http.Request) (uuid.UUID, error) {
	p := who(r.Context())
	if p.Machine == nil {
		return uuid.Nil, conflict("Register the machine first.")
	}
	return *p.Machine, nil
}

func (s *Server) collectorEvents(w http.ResponseWriter, r *http.Request) error {
	machine, err := machineOf(r)
	if err != nil {
		return err
	}
	var in struct {
		Events []json.RawMessage `json:"events"`
	}
	if err := readJSON(r, 8<<20, &in); err != nil {
		return err
	}
	if len(in.Events) > 1000 {
		return &apiError{Status: 413, Code: "too_large", Message: "At most 1000 events in one batch."}
	}
	res, err := s.submit(r.Context(), machine, in.Events)
	if err != nil {
		return err
	}
	writeJSON(w, 200, res)
	return nil
}

func (s *Server) collectorHeartbeat(w http.ResponseWriter, r *http.Request) error {
	machine, err := machineOf(r)
	if err != nil {
		return err
	}
	var in struct {
		Version   string          `json:"version"`
		Health    json.RawMessage `json:"health"`
		Providers []struct {
			Descriptor contracts.Descriptor `json:"descriptor"`
			Status     contracts.Status     `json:"status"`
		} `json:"providers"`
		LiveSessions []uuid.UUID `json:"live_sessions"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if len(in.Providers) > 50 || len(in.LiveSessions) > 10000 {
		return badRequest("The heartbeat is too large.")
	}
	if len(in.Health) == 0 {
		in.Health = json.RawMessage("{}")
	}
	changed := false
	err = pgx.BeginFunc(r.Context(), s.pool, func(tx pgx.Tx) error {
		ctx := r.Context()
		var was bool
		if err := tx.QueryRow(ctx, `SELECT amc_machine_connected(last_seen_at) FROM machines WHERE id = $1 FOR UPDATE`, machine).Scan(&was); err != nil {
			return err
		}
		changed = !was
		if _, err := tx.Exec(ctx, `UPDATE machines SET last_seen_at = now(), offline_notified = false, collector_version = $2, health = $3 WHERE id = $1`, machine, in.Version, in.Health); err != nil {
			return err
		}
		ids := []string{}
		for _, p := range in.Providers {
			if p.Descriptor.ID == "" || len(p.Descriptor.ID) > 64 {
				return badRequest("A provider needs an ID.")
			}
			ids = append(ids, p.Descriptor.ID)
			tag, err := tx.Exec(ctx, `INSERT INTO machine_providers (machine_id, provider, descriptor, installed, version, logged_in, detail) VALUES ($1, $2, $3, $4, nullif($5, ''), $6, $7)
ON CONFLICT (machine_id, provider) DO UPDATE SET descriptor = excluded.descriptor, installed = excluded.installed, version = excluded.version, logged_in = excluded.logged_in, detail = excluded.detail, updated_at = now()
WHERE (machine_providers.descriptor, machine_providers.installed, machine_providers.version, machine_providers.logged_in, machine_providers.detail)
 IS DISTINCT FROM (excluded.descriptor, excluded.installed, excluded.version, excluded.logged_in, excluded.detail) OR machine_providers.updated_at < now() - interval '5 minutes'`,
				machine, p.Descriptor.ID, p.Descriptor, p.Status.Installed, p.Status.Version, p.Status.LoggedIn, p.Status.Detail)
			if err != nil {
				return err
			}
			changed = changed || tag.RowsAffected() > 0
		}
		if _, err := tx.Exec(ctx, `DELETE FROM machine_providers WHERE machine_id = $1 AND provider <> ALL($2)`, machine, ids); err != nil {
			return err
		}
		if len(in.LiveSessions) > 0 {
			_, err := tx.Exec(ctx, `UPDATE sessions SET live_at = now() WHERE id = ANY($1) AND machine_id = $2`, in.LiveSessions, machine)
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	if changed {
		s.changed("machines", "providers")
	}
	writeJSON(w, 200, map[string]any{"server_time": time.Now().UTC()})
	return nil
}

func waitTime(r *http.Request) time.Duration {
	n := 25
	if v := r.URL.Query().Get("wait"); v != "" {
		n = 0
		for _, c := range v {
			if c < '0' || c > '9' || n > 30 {
				return 25 * time.Second
			}
			n = n*10 + int(c-'0')
		}
	}
	return time.Duration(min(n, 30)) * time.Second
}

// longPoll calls check at once and after each wake-up, until it has an answer or time is up.
func (s *Server) longPoll(r *http.Request, key string, check func(ctx context.Context) (done bool, err error)) error {
	deadline := time.NewTimer(waitTime(r))
	defer deadline.Stop()
	for {
		wake := s.hub.Wait(key)
		done, err := check(r.Context())
		if err != nil || done {
			return err
		}
		select {
		case <-wake:
		case <-deadline.C:
			return nil
		case <-r.Context().Done():
			return r.Context().Err()
		case <-s.closing.Done():
			return nil
		}
	}
}

func cancelCommandID(execution uuid.UUID) uuid.UUID {
	return uuid.NewSHA1(execution, []byte("cancel"))
}

func (s *Server) collectorCommands(w http.ResponseWriter, r *http.Request) error {
	machine, err := machineOf(r)
	if err != nil {
		return err
	}
	commands := []map[string]any{}
	err = s.longPoll(r, "commands", func(ctx context.Context) (bool, error) {
		rows, err := s.pool.Query(ctx, `SELECT id FROM executions WHERE machine_id = $1 AND status IN ('DISPATCHED', 'RUNNING') AND cancel_requested_at IS NOT NULL AND cancel_acked_at IS NULL`, machine)
		if err != nil {
			return false, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return false, err
		}
		for _, id := range ids {
			commands = append(commands, map[string]any{"id": cancelCommandID(id), "type": "cancel", "execution_id": id})
		}
		more, err := s.messageCommands(ctx, machine)
		if err != nil {
			return false, err
		}
		commands = append(commands, more...)
		if more, err = s.permissionCommands(ctx, machine); err != nil {
			return false, err
		}
		commands = append(append(commands, more...), s.scans.take(machine)...)
		commands = append(append(commands, s.captures.take(machine)...), s.asks.take(machine)...)
		commands = append(commands, s.plugins.take(machine)...)
		if x := s.pickers.take(machine); x != nil {
			commands = append(commands, map[string]any{"id": x.id, "type": "choose_directory", "language": x.language})
		}
		if x := s.updating.take(machine); x != nil {
			c := map[string]any{"id": x.id, "type": "update"}
			if x.source != nil {
				c["source"] = x.source
			}
			commands = append(commands, c)
			return true, nil // no new run on the way into an update
		}
		if x, err := s.powerCommand(ctx, machine); err != nil {
			return false, err
		} else if x != nil {
			commands = append(commands, x)
			return true, nil // it goes out once, so nothing may fail after it; and no new run on the way down
		}
		id, spec, err := s.claim(ctx, machine)
		if err != nil {
			return false, err
		}
		if spec != nil {
			commands = append(commands, map[string]any{"id": id, "type": "run", "execution_id": id, "spec": spec})
			s.changed("executions", "tasks")
		}
		return len(commands) > 0, nil
	})
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"commands": commands})
	return nil
}

func (s *Server) claim(ctx context.Context, machine uuid.UUID) (id uuid.UUID, spec json.RawMessage, err error) {
	settings, err := s.loadSettings(ctx)
	if err != nil {
		return id, nil, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// One claim at a time, so that two machines cannot exceed a limit together.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7410004)`); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `WITH live AS (SELECT e.machine_id, t.workspace_id, t.assistant, t.hidden FROM executions e JOIN tasks t ON t.id = e.task_id WHERE e.status IN ('DISPATCHED', 'RUNNING')),
 open AS (SELECT * FROM live WHERE NOT assistant)
UPDATE executions SET status = 'DISPATCHED', lease_until = now() + interval '60 seconds' WHERE id = (
 SELECT e.id FROM executions e JOIN tasks t ON t.id = e.task_id JOIN workspaces w ON w.id = t.workspace_id JOIN machines m ON m.id = e.machine_id
 WHERE e.machine_id = $1 AND e.status = 'QUEUED'
  AND coalesce(m.health -> 'update' ->> 'state', '') <> 'running' -- its collector is replaced soon
  AND NOT `+powerBusy+`
  AND NOT EXISTS (SELECT 1 FROM task_dependencies d JOIN tasks o ON o.id = d.depends_on_id WHERE d.task_id = t.id AND o.status <> 'COMPLETED')
  AND CASE WHEN t.hidden THEN (SELECT count(*) FROM live WHERE machine_id = $1 AND hidden) < 1 -- tidying takes no place of a conversation
  WHEN t.assistant THEN (SELECT count(*) FROM live WHERE machine_id = $1 AND assistant AND NOT hidden) < 2 -- a busy machine still answers questions
  ELSE (SELECT count(*) FROM open) < $2
  AND (SELECT count(*) FROM open WHERE machine_id = $1) < coalesce((m.health ->> 'max_executions')::int, 1)
  AND (SELECT count(*) FROM open WHERE workspace_id = t.workspace_id) < coalesce((w.settings ->> 'max_concurrent_executions')::int, 1000) END
 ORDER BY t.assistant DESC, t.hidden, t.priority DESC, e.requested_at LIMIT 1) RETURNING id, spec`, machine, settings.MaxConcurrentExecutions).Scan(&id, &spec)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err == nil {
			spec, err = startStage(ctx, tx, id, spec)
		}
		if err == nil {
			spec, err = givePlugins(ctx, tx, id, spec, settings.DataThroughPlugins)
		}
		return err
	})
	return id, spec, err
}

func (s *Server) collectorAck(w http.ResponseWriter, r *http.Request) error {
	machine, err := machineOf(r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Accepted  bool            `json:"accepted"`
		Reason    string          `json:"reason"`
		Directory string          `json:"directory"`
		Cancelled bool            `json:"cancelled"`
		Scan      json.RawMessage `json:"scan"`
		Picture   []byte          `json:"picture"`
		Knowledge json.RawMessage `json:"knowledge"`
		Plugin    json.RawMessage `json:"plugin"`
	}
	if err := readJSON(r, picture.MaxSize*3/2, &in); err != nil {
		return err
	}
	if s.pickers.answer(machine, id, picked{in.Directory, in.Reason, in.Cancelled}) || s.scans.answer(machine, id, scanned{in.Directory, in.Reason, in.Scan}) || s.updating.answer(machine, id, in.Accepted, in.Reason) ||
		s.captures.answer(machine, id, pictureOf(in.Accepted, in.Reason, in.Picture)) || s.asks.answer(machine, id, asked{in.Accepted, in.Reason, in.Knowledge}) {
		w.WriteHeader(204)
		return nil
	}
	ctx := r.Context()
	if ok, err := s.pluginAck(ctx, machine, id, in.Accepted, in.Reason, in.Plugin); ok || err != nil {
		if err == nil {
			w.WriteHeader(204)
		}
		return err
	}
	if ok, err := s.messageAck(ctx, machine, id, in.Accepted, in.Reason); ok || err != nil {
		if err == nil {
			w.WriteHeader(204)
		}
		return err
	}
	if ok, err := s.permissionAck(ctx, machine, id, in.Accepted, in.Reason); ok || err != nil {
		if err == nil {
			w.WriteHeader(204)
		}
		return err
	}
	if ok, err := s.powerAck(ctx, machine, id, in.Accepted, in.Reason); ok || err != nil {
		if err == nil {
			w.WriteHeader(204)
		}
		return err
	}
	if in.Accepted {
		tag, err := s.pool.Exec(ctx, `UPDATE executions SET accepted_at = coalesce(accepted_at, now()) WHERE id = $1 AND machine_id = $2 AND status IN ('DISPATCHED', 'RUNNING')`, id, machine)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			w.WriteHeader(204)
			return nil
		}
	} else {
		tag, err := s.pool.Exec(ctx, `UPDATE executions SET status = 'FAILED', ended_at = now(), status_reason = $3, error = $3 WHERE id = $1 AND machine_id = $2 AND status = 'DISPATCHED'`,
			id, machine, "The collector refused the run: "+in.Reason)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			if err := s.in.SyncExecution(ctx, id); err != nil {
				return err
			}
			s.changed("executions", "tasks")
			w.WriteHeader(204)
			return nil
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT id FROM executions WHERE machine_id = $1 AND cancel_requested_at IS NOT NULL AND cancel_acked_at IS NULL`, machine)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, x := range ids {
		if cancelCommandID(x) == id {
			if _, err := s.pool.Exec(ctx, `UPDATE executions SET cancel_acked_at = now() WHERE id = $1`, x); err != nil {
				return err
			}
			w.WriteHeader(204)
			return nil
		}
	}
	return notFound("command")
}

func (s *Server) collectorApproval(w http.ResponseWriter, r *http.Request) error {
	machine, err := machineOf(r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var status string
	var reason *string
	if err := s.longPoll(r, "approval:"+id.String(), func(ctx context.Context) (bool, error) {
		err := s.pool.QueryRow(ctx, `SELECT a.status, a.resolution_reason FROM approvals a JOIN sessions s ON s.id = a.session_id WHERE a.id = $1 AND s.machine_id = $2`, id, machine).Scan(&status, &reason)
		return status != event.ApprovalPending, err
	}); err != nil {
		return err
	}
	out := map[string]any{"status": status}
	if reason != nil {
		out["reason"] = *reason
	}
	writeJSON(w, 200, out)
	return nil
}
