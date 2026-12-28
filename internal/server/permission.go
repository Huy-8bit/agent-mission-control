package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"missioncontrol/internal/event"
	"missioncontrol/internal/ingest"
	"missioncontrol/providers/contracts"
)

// A person can give a task another permission mode at any time. A run that waits gets it in
// its spec. A run that works gets a command, and nothing counts as changed before the
// provider confirmed it. Without such a run the mode counts from the next one. The way in is
// a person's request, or a call of the assistant that a person approved: never an agent.

// The ways on which a person asks for a change.
const (
	viaWeb       = "web"
	viaAssistant = "assistant"
	viaTelegram  = "telegram"
	viaAPI       = "api"
)

// permissionChange is one change of the permission mode of a task, as in the API.
type permissionChange struct {
	ID          uuid.UUID  `json:"id"`
	TaskID      uuid.UUID  `json:"task_id"`
	ExecutionID *uuid.UUID `json:"execution_id"`
	FromMode    *string    `json:"from_mode"`
	ToMode      string     `json:"to_mode"`
	RequestedBy string     `json:"requested_by"`
	Via         string     `json:"via"`
	Status      string     `json:"status"`
	Error       *string    `json:"error"`
	Withdrawn   int        `json:"withdrawn"`
	RequestedAt time.Time  `json:"requested_at"`
	ResolvedAt  *time.Time `json:"resolved_at"`
	OneRun      bool       `json:"one_run"` // it came with a message; the task keeps its own mode
}

const permissionCols = `c.id, c.task_id, c.execution_id, c.from_mode, c.to_mode, c.requested_by, c.via, c.status, c.error, c.withdrawn, c.requested_at, c.resolved_at, c.one_run`

// permissionState says which mode a task has and what a change would do now.
type permissionState struct {
	Mode *string `json:"mode"`
	// NextMode is set when the active run has another mode than the next run will have.
	NextMode *string                   `json:"next_mode"`
	Modes    []contracts.ExecutionMode `json:"modes"`
	Effect   string                    `json:"effect"` // now or next_run
	Reason   string                    `json:"reason"`
	Pending  *permissionChange         `json:"pending"`
}

// modeRun is an active run of a task or of one of its stages.
type modeRun struct {
	ID, Task   uuid.UUID
	Status     string
	Mode       string
	Cancelling bool
	Machine    uuid.UUID
	Provider   string
	Can        bool // its agent takes another mode while it works
}

func (r modeRun) queued() bool { return r.Status == event.ExecQueued }

// deaf: the run works and does not take a change any more.
func (r modeRun) deaf() bool { return !r.queued() && (r.Cancelling || !r.Can) }

// modes is what a change of the mode of a task rests on.
type modes struct {
	assistant, workflow bool
	saved               string // the provider that is chosen for the next run
	provider            string
	machine             *uuid.UUID
	d                   *contracts.Descriptor
	standard            string // for a task without a choice of its own
	next                string // what the next run gets; empty: not known
	runs                []modeRun
	pending             *permissionChange
}

const modeScope = `(t.id = $1 OR t.parent_task_id = $1 AND t.stage IS NOT NULL)`

func readModes(ctx context.Context, q querier, id uuid.UUID) (*modes, error) {
	var m modes
	var own, standard string
	if err := q.QueryRow(ctx, `SELECT t.assistant, t.workflow IS NOT NULL, coalesce(t.exec_config ->> 'provider', ''), (nullif(t.exec_config ->> 'machine_id', ''))::uuid, coalesce(t.exec_config ->> 'permission_mode', ''), coalesce(w.settings ->> 'default_permission_mode', '')
FROM tasks t JOIN workspaces w ON w.id = t.workspace_id WHERE t.id = $1 AND t.merged_into IS NULL`, id).Scan(&m.assistant, &m.workflow, &m.provider, &m.machine, &own, &standard); err != nil || m.assistant {
		return &m, err
	}
	rows, err := q.Query(ctx, `SELECT e.id, e.task_id, e.status, coalesce(e.config ->> 'permission_mode', ''), e.cancel_requested_at IS NOT NULL, e.machine_id, e.provider,
 coalesce(p.descriptor #>> ARRAY['capabilities', $2, 'level'], 'unsupported') NOT IN ('', 'unsupported')
FROM executions e JOIN tasks t ON t.id = e.task_id LEFT JOIN machine_providers p ON p.machine_id = e.machine_id AND p.provider = e.provider
WHERE `+modeScope+` AND e.status IN ('QUEUED', 'DISPATCHED', 'RUNNING') ORDER BY e.status = 'QUEUED', (t.stage ->> 'index')::int, e.id`, id, string(contracts.LivePermissionMode))
	if err != nil {
		return nil, err
	}
	m.saved = m.provider
	if m.runs, err = pgx.CollectRows(rows, pgx.RowToStructByPos[modeRun]); err != nil {
		return nil, err
	}
	if !m.workflow && len(m.runs) > 0 && (m.provider != m.runs[0].Provider || m.machine == nil || *m.machine != m.runs[0].Machine) {
		// What was chosen for another provider meanwhile says nothing about this run.
		if m.provider != m.runs[0].Provider {
			own = ""
		}
		m.provider, m.machine = m.runs[0].Provider, &m.runs[0].Machine
	}
	if m.provider == "" || m.machine == nil {
		return &m, nil
	}
	// The names of the modes belong to one provider.
	m.runs = slices.DeleteFunc(m.runs, func(r modeRun) bool { return r.Provider != m.provider })
	if err := q.QueryRow(ctx, `SELECT descriptor FROM machine_providers WHERE machine_id = $1 AND provider = $2`, m.machine, m.provider).Scan(&m.d); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	m.standard = standardMode(m.d, standard)
	m.next = first(own, m.standard)
	ids := make([]uuid.UUID, len(m.runs))
	for i, r := range m.runs {
		ids[i] = r.ID
	}
	if rows, err = q.Query(ctx, `SELECT `+permissionCols+` FROM permission_changes c WHERE c.status = 'PENDING' AND c.execution_id = ANY($1) ORDER BY c.requested_at LIMIT 1`, ids); err != nil {
		return nil, err
	}
	l, err := pgx.CollectRows(rows, pgx.RowToStructByPos[permissionChange])
	if len(l) > 0 {
		m.pending = &l[0]
	}
	return &m, err
}

func (m *modes) none() bool { return m.assistant || m.provider == "" || m.machine == nil }

func (m *modes) offers(mode string) bool { return offersMode(m.d, mode) }

func offersMode(d *contracts.Descriptor, mode string) bool {
	return d != nil && slices.ContainsFunc(d.ExecutionModes, func(x contracts.ExecutionMode) bool { return x.ID == mode })
}

// standardMode is the mode of a task without a choice of its own. The default of the workspace
// is a mode of one provider. Another one starts with its most careful mode.
func standardMode(d *contracts.Descriptor, workspace string) string {
	switch {
	case offersMode(d, workspace):
		return workspace
	case d != nil && len(d.ExecutionModes) > 0:
		return d.ExecutionModes[0].ID
	}
	return ""
}

// savedMode is the mode that the settings of a task give to its next run, or "".
func savedMode(ctx context.Context, q querier, id uuid.UUID) (string, error) {
	var own, workspace string
	var d *contracts.Descriptor
	err := q.QueryRow(ctx, `SELECT coalesce(t.exec_config ->> 'permission_mode', ''), coalesce(w.settings ->> 'default_permission_mode', ''), p.descriptor FROM tasks t JOIN workspaces w ON w.id = t.workspace_id
LEFT JOIN machine_providers p ON p.machine_id::text = t.exec_config ->> 'machine_id' AND p.provider = t.exec_config ->> 'provider' WHERE t.id = $1`, id).Scan(&own, &workspace, &d)
	return first(own, standardMode(d, workspace)), err
}

// later says why a change would only count from the next run, or "".
func (m *modes) later() string {
	if len(m.runs) == 0 {
		return "No agent runs now, so a change counts from the next run."
	}
	for _, r := range m.runs {
		switch {
		case r.deaf() && r.Cancelling:
			return "The run is being stopped, so a change counts from the next run."
		case r.deaf():
			name := m.provider
			if m.d != nil {
				name = first(m.d.Name, name)
			}
			return name + " cannot change the permission mode while it works, so a change counts from the next run."
		}
	}
	return ""
}

func (m *modes) state() *permissionState {
	mode := m.next
	st := &permissionState{Modes: []contracts.ExecutionMode{}, Effect: "now", Reason: m.later(), Pending: m.pending}
	if m.d != nil {
		st.Modes = orEmpty(m.d.ExecutionModes)
	}
	if st.Reason != "" {
		st.Effect = "next_run"
	}
	if len(m.runs) > 0 {
		if mode = m.runs[0].Mode; m.next != "" && m.next != mode {
			st.NextMode = &m.next
		}
	}
	if mode != "" {
		st.Mode = &mode
	}
	return st
}

// permissionOf returns nil when the task has no mode that could change.
func (s *Server) permissionOf(ctx context.Context, taskID uuid.UUID) (*permissionState, error) {
	m, err := readModes(ctx, s.pool, taskID)
	if err != nil || m.none() {
		return nil, err
	}
	return m.state(), nil
}

// errAgain: the task got or lost a run while its rows were being locked.
var errAgain = errors.New("the runs of this task changed")

// changePermission gives a task another permission mode. via is web, assistant, telegram or
// api. approval is the yes of a person that the change rests on, for the assistant.
func (s *Server) changePermission(ctx context.Context, taskID uuid.UUID, mode, by, via string, approval *uuid.UUID) (*permissionChange, error) {
	var out *permissionChange
	if err := s.withModeLocks(ctx, taskID, func(tx pgx.Tx) (err error) {
		out, err = s.changeMode(ctx, tx, taskID, mode, by, via, approval, nil)
		return err
	}); err != nil {
		return nil, err
	}
	s.permissionChanged(ctx, out, approval)
	return out, nil
}

// permissionChanged does what follows the commit of a change.
func (s *Server) permissionChanged(ctx context.Context, c *permissionChange, approval *uuid.UUID) {
	s.audit(ctx, c.RequestedBy+" ("+c.Via+")", "task.permission_mode", "task", c.TaskID.String(), map[string]any{"change_id": c.ID, "from": c.FromMode, "to": c.ToMode,
		"status": c.Status, "one_run": c.OneRun, "execution_id": c.ExecutionID, "approval_id": approval})
	if c.Status == event.PermissionPending {
		s.hub.Wake("commands")
	}
	if err := s.announcePermissions(context.WithoutCancel(ctx)); err != nil {
		s.log.Error("cannot record a change of the permission mode", "task", c.TaskID, "error", err) // the worker tries again
	}
	s.changed("tasks", "executions")
}

// withModeLocks runs f while it holds the runs and the tasks, in the order in which ingest
// takes them. A claim then sees either the new spec or a run that needs a command, and no run
// can begin or end in between. It gives up on a lock before PostgreSQL would stop somebody for
// a deadlock, and starts again. So f can run more than once.
func (s *Server) withModeLocks(ctx context.Context, taskID uuid.UUID, f func(tx pgx.Tx) error) error {
	for try := 0; ; try++ {
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if err := lockModes(ctx, tx, taskID); err != nil {
				return err
			}
			return f(tx)
		})
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			if pg.ConstraintName == "permission_changes_approval_id_key" {
				return notApproved("This approval was used already. Ask the person again.")
			}
			if pg.ConstraintName == "permission_changes_pending" {
				return conflict("Another change of the permission mode is on its way. Wait for its outcome.")
			}
		}
		busy := errors.Is(err, errAgain) || pg != nil && (pg.Code == "55P03" || pg.Code == "40P01")
		if !busy {
			return err
		}
		if try >= 9 {
			return conflict("The runs of this task are changing at this moment. Try again.")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(try+1) * 20 * time.Millisecond):
		}
	}
}

func lockModes(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '500ms'`); err != nil {
		return err
	}
	collect := func(sql string) ([]uuid.UUID, error) {
		rows, err := tx.Query(ctx, sql, id)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	}
	const active = `SELECT e.id FROM executions e JOIN tasks t ON t.id = e.task_id WHERE ` + modeScope + ` AND e.status IN ('QUEUED', 'DISPATCHED', 'RUNNING') ORDER BY e.id`
	held, err := collect(active + ` FOR UPDATE OF e`)
	if err != nil {
		return err
	}
	tasks, err := collect(`SELECT t.id FROM tasks t WHERE ` + modeScope + ` ORDER BY t.id FOR UPDATE`)
	if err != nil {
		return err
	}
	if now, err := collect(active); err != nil {
		return err
	} else if !slices.Equal(now, held) {
		return errAgain
	}
	_, err = ingest.SettlePermissions(ctx, tx, tasks)
	return err
}

// changeMode works below withModeLocks. before is not nil when the settings of the task were
// saved with the new mode just now, and is the mode that they had. Then a run that works keeps
// its mode.
func (s *Server) changeMode(ctx context.Context, tx pgx.Tx, id uuid.UUID, mode, by, via string, approval *uuid.UUID, before *string) (*permissionChange, error) {
	m, err := readModes(ctx, tx, id)
	switch {
	case err != nil:
		return nil, err
	case before != nil && m.pending != nil:
		return nil, conflict("A change to %s is on its way. Wait for its outcome.", m.pending.ToMode)
	case before != nil:
		if m.saved != m.provider || !m.offers(mode) { // it says nothing about these runs
			m.provider, m.runs = m.saved, nil
		}
	case m.assistant:
		return nil, conflict("This is a conversation with the assistant. It always asks before it changes something.")
	case m.none():
		return nil, conflict("Choose a machine and a provider for this task first.")
	case m.d == nil:
		return nil, conflict("This machine does not offer this provider any more.")
	case !m.offers(mode):
		return nil, invalidField("permission_mode", "The provider does not offer this permission mode")
	case m.pending != nil:
		return nil, conflict("A change to %s is on its way. Wait for its outcome.", m.pending.ToMode)
	}

	var open, waiting []modeRun
	deaf := false
	for _, r := range m.runs {
		switch {
		case r.Mode == mode:
		case r.queued():
			waiting = append(waiting, r)
		case r.deaf() || before != nil:
			deaf = true
		default:
			open = append(open, r)
		}
	}
	x := ingest.ModeChange{Task: id, To: mode, By: by, Via: via, Status: event.PermissionNextRun, Approval: approval, Provider: m.provider, Runs: before == nil || m.offers(mode)}
	var differs bool
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp(), EXISTS (SELECT 1 FROM tasks t WHERE `+modeScope+`
 AND t.exec_config ->> 'provider' = $3 AND coalesce(nullif(t.exec_config ->> 'permission_mode', ''), $4) IS DISTINCT FROM $2)`, id, mode, m.provider, m.standard).Scan(&x.At, &differs); err != nil {
		return nil, err
	}
	add := func(run *modeRun) (*permissionChange, error) {
		x.ID, x.Execution, x.From = uuid.New(), nil, m.next
		if before != nil {
			x.From = *before
		}
		if run != nil {
			x.Execution, x.From = &run.ID, run.Mode
		}
		if x.From == mode { // only a part of it had another one
			x.From = ""
		}
		if err := ingest.RecordMode(ctx, tx, x); err != nil {
			return nil, err
		}
		x.Approval = nil // it stands for one request, also when several stages run
		rows, err := tx.Query(ctx, `SELECT `+permissionCols+` FROM permission_changes c WHERE c.id = $1`, x.ID)
		if err != nil {
			return nil, err
		}
		c, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[permissionChange])
		return &c, err
	}
	switch {
	case len(open) > 0: // the outcome decides, also for the waiting runs and the other stages
		x.Status = event.PermissionPending
		var out *permissionChange
		for i := range open {
			c, err := add(&open[i])
			if err != nil {
				return nil, err
			}
			if out == nil {
				out = c
			}
		}
		return out, nil
	case len(waiting) > 0 && !deaf:
		x.Status = event.PermissionApplied
		return add(&waiting[0])
	case len(waiting) > 0 || differs || before != nil:
		return add(nil)
	}
	return nil, conflict("The task has this permission mode already.")
}

// viaOf says how a request came in.
func viaOf(r *http.Request) string {
	p := who(r.Context())
	if p.TokenID != uuid.Nil {
		return viaAPI
	}
	if _, err := r.Cookie(cookieName); err != nil && !p.Local { // made by this server
		if strings.HasPrefix(p.Name, "Telegram") {
			return viaTelegram
		}
		return viaAssistant
	}
	return viaWeb
}

// personGuard refuses a plain local call on a server without a login, such as curl in the shell
// of an agent, because an agent must not raise its own mode or approve its own request. A
// browser always sends this header and a page cannot set it. Any other program can forge it, so
// this stops a call that is made without thought, not one that is made to get around it. Only
// AMC_LOGIN=on does that.
func personGuard(r *http.Request, message string) error {
	if who(r.Context()).Local && r.Header.Get("Sec-Fetch-Site") != "same-origin" {
		return &apiError{Status: 403, Code: "forbidden", Message: message}
	}
	return nil
}

func modeGuard(r *http.Request) error {
	return personGuard(r, "Only a person changes the permission mode of a task. Use the app, the assistant, Telegram or an admin token.")
}

// guardMode is modeGuard for a mode that comes with a message or a resume.
func (s *Server) guardMode(r *http.Request, task uuid.UUID, mode string) error {
	if mode == "" || modeGuard(r) == nil {
		return nil
	}
	if now, err := savedMode(r.Context(), s.pool, task); err != nil || now == mode {
		return err
	}
	return modeGuard(r)
}

// savePermission records a mode that was saved with the other settings of a task, if the task
// has run before, or a workflow of which it is a stage. was is the mode until then. It returns nil when there is nothing to record.
func (s *Server) savePermission(r *http.Request, tx pgx.Tx, id uuid.UUID, was string) (*permissionChange, error) {
	ctx := r.Context()
	now, err := savedMode(ctx, tx, id)
	if err != nil || now == was || now == "" {
		return nil, err
	}
	var ran bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM executions e JOIN tasks t ON t.id = e.task_id WHERE NOT t.assistant AND (`+modeScope+`
 OR t.stage IS NOT NULL AND t.parent_task_id = (SELECT parent_task_id FROM tasks WHERE id = $1 AND stage IS NOT NULL)))`, id).Scan(&ran); err != nil || !ran {
		return nil, err
	}
	if err := modeGuard(r); err != nil {
		return nil, err
	}
	return s.changeMode(ctx, tx, id, now, who(ctx).Name, viaOf(r), nil, &was)
}

// recordRunMode records a mode that a message or a resume brings for one run, if the task has
// another one.
func recordRunMode(ctx context.Context, tx pgx.Tx, task, run uuid.UUID, to, by, via string) (bool, error) {
	from, err := savedMode(ctx, tx, task)
	if err != nil || from == to {
		return false, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO permission_changes (id, task_id, execution_id, from_mode, to_mode, requested_by, via, status, one_run, resolved_at)
VALUES ($1, $2, $3, nullif($4, ''), $5, $6, $7, 'APPLIED', true, clock_timestamp())`, uuid.New(), task, run, from, to, by, first(via, viaAPI)) // a message from before this record does not say how it came
	return err == nil, err
}

func (s *Server) setPermission(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Mode string `json:"permission_mode"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if in.Mode == "" {
		return invalidField("permission_mode", "Choose a permission mode")
	}
	if err := modeGuard(r); err != nil {
		return err
	}
	c, err := s.changePermission(r.Context(), id, in.Mode, who(r.Context()).Name, viaOf(r), nil)
	if err != nil {
		return err
	}
	writeJSON(w, 202, c)
	return nil
}

// permissionChanges lists the changes of a task and of its stages, newest first. A stage also
// shows what the workflow brought to it or to its run; the workflow shows that only once.
func (s *Server) permissionChanges(ctx context.Context, id uuid.UUID) ([]permissionChange, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+permissionCols+` FROM permission_changes c JOIN tasks t ON t.id = c.task_id WHERE c.task_id = $1
 OR c.carried_by IS NULL AND (`+modeScope+` OR c.execution_id IN (SELECT id FROM executions WHERE task_id = $1)) ORDER BY c.requested_at DESC, c.id LIMIT 50`, id)
	if err != nil {
		return nil, err
	}
	l, err := pgx.CollectRows(rows, pgx.RowToStructByPos[permissionChange])
	return orEmpty(l), err
}

// withPermission adds the permission mode and its history to the detail of a task.
func (s *Server) withPermission(ctx context.Context, id uuid.UUID, detail json.RawMessage) (map[string]json.RawMessage, error) {
	st, err := s.permissionOf(ctx, id)
	if err != nil {
		return nil, err
	}
	l, err := s.permissionChanges(ctx, id)
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	if err := json.Unmarshal(detail, &out); err != nil {
		return nil, err
	}
	for k, v := range map[string]any{"permission": st, "permission_changes": l} {
		if out[k], err = json.Marshal(v); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// --- the history ---

// announcePermissions writes the changes that the server settled itself into the events. The
// ID comes from the change, so a repeat adds nothing.
func (s *Server) announcePermissions(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT `+permissionCols+`, e.machine_id, coalesce(e.provider, ''), coalesce(amc_mode_name(p.machine, p.provider, c.from_mode), ''), amc_mode_name(p.machine, p.provider, c.to_mode)
FROM permission_changes c JOIN tasks t ON t.id = c.task_id LEFT JOIN executions e ON e.id = c.execution_id
CROSS JOIN LATERAL (SELECT coalesce(e.machine_id, (nullif(t.exec_config ->> 'machine_id', ''))::uuid) AS machine, coalesce(e.provider, t.exec_config ->> 'provider') AS provider) p
WHERE NOT c.announced AND c.status <> 'PENDING' ORDER BY c.resolved_at LIMIT 100`)
	if err != nil {
		return err
	}
	type silent struct {
		C                  permissionChange
		Machine            *uuid.UUID
		Provider, From, To string
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (x silent, err error) {
		c := &x.C
		err = r.Scan(&c.ID, &c.TaskID, &c.ExecutionID, &c.FromMode, &c.ToMode, &c.RequestedBy, &c.Via, &c.Status, &c.Error, &c.Withdrawn, &c.RequestedAt, &c.ResolvedAt, &c.OneRun, &x.Machine, &x.Provider, &x.From, &x.To)
		return x, err
	})
	if err != nil || len(list) == 0 {
		return err
	}
	var events []*event.Event
	for _, x := range list {
		c := x.C
		ev := s.ownEvent(event.PermissionChanged, event.User)
		ev.EventID, ev.TaskID, ev.CorrelationID = uuid.NewSHA1(c.ID, []byte(c.Status)), &c.TaskID, "permission:"+c.ID.String()
		if c.ResolvedAt != nil {
			ev.Timestamp = c.ResolvedAt.UTC()
		}
		if c.ExecutionID != nil {
			ev.ExecutionID, ev.MachineID, ev.Provider = c.ExecutionID, *x.Machine, x.Provider
			if c.Status != event.PermissionApplied { // the run ended or refused it
				ev.Basis, ev.Source = event.Measured, event.SourceServer
			}
		}
		if c.Status == event.PermissionFailed {
			ev.Severity = event.Warn
		}
		what := c.Status
		if c.OneRun {
			what = ingest.OneRun
		}
		ev.Summary = ingest.PermissionSummary(what, x.From, x.To, c.RequestedBy, deref(c.Error))
		ev.SetPayload(event.Permission{ChangeID: c.ID, From: deref(c.FromMode), To: c.ToMode, By: c.RequestedBy, Via: c.Via, Status: c.Status, Error: deref(c.Error), Withdrawn: c.Withdrawn})
		events = append(events, ev)
	}
	return s.in.SubmitOwn(ctx, events...)
}

// settlePermissions is the pass in the background. The end of a run settles its change
// itself; this finds what a crash in between left behind.
func (s *Server) settlePermissions(ctx context.Context) error {
	var done []uuid.UUID
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		done, err = ingest.SettlePermissions(ctx, tx, nil)
		return err
	}); err != nil {
		return err
	}
	if len(done) > 0 {
		s.permissionSettled(done...)
	}
	return s.announcePermissions(ctx)
}

func (s *Server) permissionSettled(ids ...uuid.UUID) {
	for _, id := range ids {
		s.hub.Wake("permission:" + id.String())
	}
	s.changed("tasks", "executions")
}

// --- collector side ---

// permissionCommands lists the changes that a machine has to give to its running agents.
// They come again until the machine answers.
func (s *Server) permissionCommands(ctx context.Context, machine uuid.UUID) ([]map[string]any, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.execution_id, c.to_mode, coalesce(c.from_mode, ''), c.requested_by, c.via FROM permission_changes c JOIN executions e ON e.id = c.execution_id
WHERE c.status = 'PENDING' AND c.given_at IS NULL AND e.machine_id = $1 AND e.status = 'RUNNING' AND e.cancel_requested_at IS NULL ORDER BY c.requested_at, c.id LIMIT 20`, machine)
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	var c contracts.ModeChange
	var ex uuid.UUID
	_, err = pgx.ForEachRow(rows, []any{&c.ID, &ex, &c.Mode, &c.From, &c.By, &c.Via}, func() error {
		out = append(out, map[string]any{"id": c.ID, "type": "permission_mode", "execution_id": ex, "change": c})
		return nil
	})
	return out, err
}

// permissionAck takes the answer of the machine. Accepted only means that the change is on
// its way to the provider; the outcome comes as an event.
func (s *Server) permissionAck(ctx context.Context, machine, id uuid.UUID, accepted bool, reason string) (bool, error) {
	var ex uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT e.id FROM permission_changes c JOIN executions e ON e.id = c.execution_id WHERE c.id = $1 AND e.machine_id = $2`, id, machine).Scan(&ex)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if accepted {
		_, err := s.pool.Exec(ctx, `UPDATE permission_changes SET given_at = coalesce(given_at, now()) WHERE id = $1`, id)
		return true, err
	}
	var settled bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		status, failure := event.PermissionNextRun, ""
		if reason != "the run has ended" {
			status, failure = event.PermissionFailed, first(cut(reason, 2000), "The collector refused the change.")
		}
		settled, err = ingest.SettleMode(ctx, tx, id, status, failure)
		return err
	})
	if err != nil || !settled {
		return true, err
	}
	s.permissionSettled(id)
	return true, s.announcePermissions(ctx)
}

// --- the assistant ---

func notApproved(why string) error {
	return &apiError{Status: 403, Code: "not_approved", Message: why}
}

// The provider puts the name of the tool server before the name of the tool.
var permissionTool = regexp.MustCompile(`(?:^|__|[./:])set_permission_mode$`)

// approvedCall finds the yes of a person to exactly this call of a tool, which counts for ten
// minutes and once. same compares what they said yes to with the arguments of the call. The
// collector asks for the yes before the call; this check does not rely on that. Whoever uses the
// yes has to mark it: permission_changes and plugin_yes take each one only once.
func (x *assist) approvedCall(q querier, tool *regexp.Regexp, same func(input map[string]any) bool, instead string) (id uuid.UUID, by string, err error) {
	rows, err := q.Query(x.ctx, `SELECT a.id, coalesce(a.resolved_by, ''), a.tool_name, a.input FROM approvals a WHERE a.execution_id = $1 AND a.status = 'APPROVED'
 AND a.resolved_at BETWEEN now() - interval '10 minutes' AND now() + interval '1 minute' AND a.input IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM permission_changes c WHERE c.approval_id = a.id) AND NOT EXISTS (SELECT 1 FROM plugin_yes y WHERE y.approval_id = a.id) ORDER BY a.resolved_at, a.id`, x.execution)
	if err != nil {
		return id, by, err
	}
	type yes struct {
		ID    uuid.UUID
		By    string
		Tool  string
		Input map[string]any
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[yes])
	if err != nil {
		return id, by, err
	}
	for _, a := range list {
		if tool.MatchString(a.Tool) && same(a.Input) {
			return a.ID, first(a.By, "Assistant"), nil
		}
	}
	return id, by, notApproved("No person approved exactly this change in the last 10 minutes. If the collector stores only metadata, it cannot be proven: " + instead)
}

func (x *assist) approvedMode() (uuid.UUID, string, error) {
	return x.approvedCall(x.s.pool, permissionTool, func(input map[string]any) bool {
		task, _ := input["task_id"].(string)
		mode, _ := input["permission_mode"].(string)
		of, err := uuid.Parse(task)
		return err == nil && of == x.a.TaskID && mode == x.a.Mode
	}, "change the mode on the page of the task.")
}

// permissionWait is how long the assistant waits for the provider's answer.
const permissionWait = 5 * time.Second

func (x *assist) setPermission() (any, error) {
	if err := x.check(); err != nil {
		return nil, err
	}
	if x.a.Mode == "" {
		return nil, invalidField("permission_mode", "Say which mode. get_task lists them")
	}
	approval, by, err := x.approvedMode()
	if err != nil {
		return nil, err
	}
	c, err := x.s.changePermission(x.ctx, x.a.TaskID, x.a.Mode, by, viaAssistant, &approval)
	if err != nil {
		return nil, err
	}
	if c.Status == event.PermissionPending {
		if c, err = x.s.awaitPermission(x.ctx, c.ID, permissionWait); err != nil {
			return nil, err
		}
	}
	st, err := x.s.permissionOf(x.ctx, x.a.TaskID)
	if err != nil {
		return nil, err
	}
	what := map[string]string{
		event.PermissionApplied: "Done: the run of the task has the new mode.",
		event.PermissionNextRun: "Not in effect now. The new mode counts from the next run of the task.",
		event.PermissionPending: "Sent to the running agent, but not confirmed yet. Do not say that it is changed; get_task shows the outcome.",
		event.PermissionFailed:  "Not confirmed as changed. change.error says why.",
	}[c.Status]
	if c.Status == event.PermissionApplied && st != nil && st.Pending != nil {
		what = "One stage has the new mode. Another one that works now has not confirmed it yet; get_task shows the outcome."
	}
	if c.Status == event.PermissionNextRun && st != nil && st.Reason != "" {
		what += " " + st.Reason
	}
	return map[string]any{"status": c.Status, "what": what, "change": c, "permission": st}, nil
}

// awaitPermission returns the change when it is settled, or as it is when the time is over.
func (s *Server) awaitPermission(ctx context.Context, id uuid.UUID, most time.Duration) (*permissionChange, error) {
	over := time.NewTimer(most)
	defer over.Stop()
	for {
		wake := s.hub.Wait("permission:" + id.String())
		rows, err := s.pool.Query(ctx, `SELECT `+permissionCols+` FROM permission_changes c WHERE c.id = $1`, id)
		if err != nil {
			return nil, err
		}
		c, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[permissionChange])
		if err != nil || c.Status != event.PermissionPending {
			return &c, err
		}
		select {
		case <-wake:
		case <-over.C:
			return &c, nil
		case <-s.closing.Done():
			return &c, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
