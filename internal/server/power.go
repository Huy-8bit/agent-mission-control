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
)

// A person can put a machine to sleep, shut it down or restart it. Nobody can undo that from
// here, so everything fails safe: the machine gets the command at most once, waits for the end
// of a countdown and then asks whether it still may. Without a clear yes nothing happens. The
// clock of the database decides about every time. The way in is a person's request, or a call
// of the assistant that a person approved: never an agent of a task.

// The states of a request. The first three are open.
const (
	powerRequested = "REQUESTED"
	powerCountdown = "COUNTDOWN"
	powerRunning   = "RUNNING"
	powerDone      = "DONE" // the system took the command; it does not say that the machine is off
	powerFailed    = "FAILED"
	powerUnknown   = "UNKNOWN"
	powerCancelled = "CANCELLED"
	powerExpired   = "EXPIRED"
)

const powerDelay = 30 * time.Second // to cancel in

var powerActions = []string{"sleep", "shutdown", "restart"}

// powerTask is an active run on a machine, also one of the assistant.
type powerTask struct {
	ExecutionID uuid.UUID `json:"execution_id"`
	TaskID      uuid.UUID `json:"task_id"`
	Title       string    `json:"title"`
	Status      string    `json:"status"`
}

// powerRequest is one request, as in the API.
type powerRequest struct {
	ID          uuid.UUID   `json:"id"`
	MachineID   uuid.UUID   `json:"machine_id"`
	MachineName string      `json:"machine_name"`
	Action      string      `json:"action"`
	Status      string      `json:"status"`
	RequestedBy string      `json:"requested_by"`
	Via         string      `json:"via"`
	RequestedAt time.Time   `json:"requested_at"`
	ExecuteAt   time.Time   `json:"execute_at"`
	ResolvedAt  *time.Time  `json:"resolved_at"`
	Error       *string     `json:"error"`
	Tasks       []powerTask `json:"tasks"` // what ran at the time of the request
}

func (r *powerRequest) open() bool {
	return r.Status == powerRequested || r.Status == powerCountdown || r.Status == powerRunning
}

type powerSession struct {
	ID    uuid.UUID `json:"id"`
	Title *string   `json:"title"`
}

// machinePower says what a person can do with a machine now, and what that would interrupt.
type machinePower struct {
	MachineID   uuid.UUID      `json:"machine_id"`
	MachineName string         `json:"machine_name"`
	Connected   bool           `json:"connected"`
	Actions     []string       `json:"actions"` // what works now
	Reason      *string        `json:"reason"`  // why nothing works: offline, unsupported, disabled or collector_outdated
	DelaySec    int            `json:"delay_sec"`
	Tasks       []powerTask    `json:"tasks"`
	Sessions    []powerSession `json:"sessions"` // that work there without Mission Control
	Active      *powerRequest  `json:"active"`
	Recent      []powerRequest `json:"recent"`
}

// powerDoc needs the request as r and its machine as m.
const (
	powerDoc = `jsonb_build_object('id', r.id, 'machine_id', r.machine_id, 'machine_name', m.display_name, 'action', r.action, 'status', r.status, 'requested_by', r.requested_by, 'via', r.via,
 'requested_at', r.requested_at, 'execute_at', r.execute_at, 'resolved_at', r.resolved_at, 'error', r.error, 'tasks', r.tasks)`
	powerOpen = `r.status IN ('REQUESTED', 'COUNTDOWN', 'RUNNING')`
	// powerBusy: the machine $1 gets no new run, because it goes down or just did.
	powerBusy = `EXISTS (SELECT 1 FROM power_requests r WHERE r.machine_id = $1 AND (` + powerOpen + `
 OR r.status = 'DONE' AND r.action IN ('shutdown', 'restart') AND r.resolved_at > now() - interval '60 seconds'))`
)

func (s *Server) readPower(ctx context.Context, id uuid.UUID) (*powerRequest, error) {
	return onePower(ctx, s.pool, `SELECT `+powerDoc+` FROM power_requests r JOIN machines m ON m.id = r.machine_id WHERE r.id = $1`, id)
}

func onePower(ctx context.Context, q querier, sql string, args ...any) (*powerRequest, error) {
	var out powerRequest
	if err := q.QueryRow(ctx, sql, args...).Scan(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

func listPower(ctx context.Context, q querier, sql string, args ...any) ([]powerRequest, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	l, err := pgx.CollectRows(rows, pgx.RowTo[powerRequest])
	return orEmpty(l), err
}

func powerTasks(ctx context.Context, q querier, machine uuid.UUID) ([]powerTask, error) {
	rows, err := q.Query(ctx, `SELECT e.id, t.id, t.title, e.status FROM executions e JOIN tasks t ON t.id = e.task_id
 WHERE e.machine_id = $1 AND e.status IN ('DISPATCHED', 'RUNNING') ORDER BY e.requested_at, e.id`, machine)
	if err != nil {
		return nil, err
	}
	l, err := pgx.CollectRows(rows, pgx.RowToStructByPos[powerTask])
	return orEmpty(l), err
}

// powerTarget is a machine with a collector and what that collector says about itself.
type powerTarget struct {
	name      string
	connected bool
	updating  bool
	actions   []string
	reason    string
}

func readTarget(ctx context.Context, q querier, machine uuid.UUID) (t powerTarget, err error) {
	var raw json.RawMessage
	if err := q.QueryRow(ctx, `SELECT display_name, amc_machine_connected(last_seen_at), coalesce(health -> 'update' ->> 'state', '') = 'running', health -> 'power' FROM machines WHERE id = $1 AND NOT virtual`, machine).
		Scan(&t.name, &t.connected, &t.updating, &raw); err != nil {
		return t, err
	}
	var says *struct {
		Actions []string `json:"actions"`
		Reason  string   `json:"reason"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &says) != nil {
		says = nil // not a form that this server knows
	}
	if says != nil && says.Reason == "" {
		for _, a := range powerActions {
			if slices.Contains(says.Actions, a) {
				t.actions = append(t.actions, a)
			}
		}
	}
	switch {
	case !t.connected:
		t.reason = "offline"
	case says == nil:
		t.reason = "collector_outdated"
	case says.Reason == "disabled":
		t.reason = "disabled"
	case len(t.actions) == 0:
		t.reason = "unsupported"
	}
	return t, nil
}

var errPowerOpen = conflict("Another power action is on its way for this machine.")

// lockPower takes the lock of claim. Below it no run is handed out, and neither a power action
// nor an update of the app begins.
func lockPower(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7410004)`)
	return err
}

func powerIsOpen(ctx context.Context, q querier, machine uuid.UUID) (open bool, err error) {
	err = q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM power_requests r WHERE r.machine_id = $1 AND `+powerOpen+`)`, machine).Scan(&open)
	return open, err
}

func (s *Server) powerOf(ctx context.Context, machine uuid.UUID) (*machinePower, error) {
	t, err := readTarget(ctx, s.pool, machine)
	if err != nil {
		return nil, err
	}
	out := &machinePower{MachineID: machine, MachineName: t.name, Connected: t.connected, Actions: []string{}, DelaySec: int(powerDelay.Seconds())}
	if t.reason == "" {
		out.Actions = t.actions
	} else {
		out.Reason = &t.reason
	}
	if out.Tasks, err = powerTasks(ctx, s.pool, machine); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT v.id, v.title FROM v_sessions v WHERE v.machine_id = $1 AND v.status IN ('ACTIVE', 'WAITING_FOR_APPROVAL')
 AND NOT EXISTS (SELECT 1 FROM executions e WHERE e.session_id = v.id AND e.status IN ('DISPATCHED', 'RUNNING')) ORDER BY v.last_activity_at DESC, v.id LIMIT 50`, machine)
	if err != nil {
		return nil, err
	}
	if out.Sessions, err = pgx.CollectRows(rows, pgx.RowToStructByPos[powerSession]); err != nil {
		return nil, err
	}
	out.Sessions = orEmpty(out.Sessions)
	const from = `SELECT ` + powerDoc + ` FROM power_requests r JOIN machines m ON m.id = r.machine_id WHERE r.machine_id = $1`
	open, err := listPower(ctx, s.pool, from+` AND `+powerOpen, machine)
	if err != nil {
		return nil, err
	}
	if len(open) > 0 {
		out.Active = &open[0]
	}
	out.Recent, err = listPower(ctx, s.pool, from+` ORDER BY r.requested_at DESC, r.id LIMIT 10`, machine)
	return out, err
}

// requestPower starts the countdown on a machine. seen are the active runs that the person
// saw in the confirmation. via is web, assistant, telegram or api. approval is the yes of a
// person that the request rests on, for the assistant.
func (s *Server) requestPower(ctx context.Context, machine uuid.UUID, action string, seen []uuid.UUID, by, via string, approval *uuid.UUID) (*powerRequest, error) {
	if !slices.Contains(powerActions, action) {
		return nil, invalidField("action", "The action must be sleep, shutdown or restart")
	}
	if err := s.settlePower(ctx); err != nil { // one that is over must not stand in the way
		return nil, err
	}
	var out *powerRequest
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockPower(ctx, tx); err != nil {
			return err
		}
		t, err := readTarget(ctx, tx, machine)
		if err != nil {
			return err
		}
		switch {
		case t.reason == "offline":
			return conflict("The machine is offline.")
		case t.reason == "collector_outdated":
			return conflict("Its collector is too old for this. Update it first.")
		case t.reason == "disabled":
			return conflict("The owner of this machine switched power actions off.")
		case !slices.Contains(t.actions, action):
			return conflict("This machine cannot do that.")
		case t.updating || s.updating.has(machine): // half an update could leave it without a collector
			return conflict("An update is running already.")
		}
		if open, err := powerIsOpen(ctx, tx, machine); err != nil {
			return err
		} else if open {
			return errPowerOpen
		}
		tasks, err := powerTasks(ctx, tx, machine)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(tasks, func(t powerTask) bool { return !slices.Contains(seen, t.ExecutionID) }) {
			return &apiError{Status: 409, Code: "power_runs_changed", Message: "Other tasks run on this machine now. Look again and confirm once more."}
		}
		out, err = onePower(ctx, tx, `WITH r AS (INSERT INTO power_requests (id, machine_id, action, status, requested_by, via, approval_id, tasks, server_process, requested_at, execute_at)
SELECT $1::uuid, $2::uuid, $3::text, 'REQUESTED', $4::text, $5::text, $6::uuid, $7::jsonb, $8::uuid, c.now, c.now + make_interval(secs => $9::float8) FROM (SELECT clock_timestamp() AS now) c RETURNING *)
SELECT `+powerDoc+` FROM r JOIN machines m ON m.id = r.machine_id`, uuid.New(), machine, action, by, via, approval, tasks, s.process, powerDelay.Seconds())
		return err
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		if pg.ConstraintName == "power_requests_approval_id_key" {
			return nil, notApproved("This approval was used already. Ask the person again.")
		}
		return nil, errPowerOpen
	}
	if err != nil {
		return nil, err
	}
	s.auditPower(ctx, by+" ("+via+")", "machine.power", out, map[string]any{"approval_id": approval})
	s.hub.Wake("commands")
	s.powerChanged(*out)
	return out, nil
}

// cancelPower stops a request before the machine begins. The update decides alone against a
// begin at the same moment.
func (s *Server) cancelPower(ctx context.Context, machine, id uuid.UUID, by, via string) (*powerRequest, error) {
	out, err := onePower(ctx, s.pool, `UPDATE power_requests r SET status = 'CANCELLED', resolved_at = clock_timestamp() FROM machines m
WHERE m.id = r.machine_id AND r.id = $1 AND r.machine_id = $2 AND r.status IN ('REQUESTED', 'COUNTDOWN') RETURNING `+powerDoc, id, machine)
	if errors.Is(err, pgx.ErrNoRows) {
		now, err := s.powerOn(ctx, machine, id)
		if err != nil {
			return nil, err
		}
		if now.Status == powerRunning {
			return nil, conflict("It is too late to cancel.")
		}
		return nil, conflict("This power action is over.")
	}
	if err != nil {
		return nil, err
	}
	s.auditPower(ctx, by+" ("+via+")", "machine.power_cancel", out, map[string]any{"cancelled_via": via})
	s.powerChanged(*out)
	return out, nil
}

// powerOn reads a request of one machine; one of another machine does not exist for it.
func (s *Server) powerOn(ctx context.Context, machine, id uuid.UUID) (*powerRequest, error) {
	r, err := s.readPower(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && r.MachineID != machine {
		return nil, notFound("power action")
	}
	return r, err
}

func (s *Server) powerChanged(list ...powerRequest) {
	for _, r := range list {
		s.hub.Wake("power:" + r.ID.String())
		if !r.open() {
			s.hub.Wake("commands") // runs that waited for it
		}
	}
	s.changed("machines")
}

func (s *Server) auditPower(ctx context.Context, actor, action string, r *powerRequest, more map[string]any) {
	tasks := make([]uuid.UUID, len(r.Tasks))
	for i, t := range r.Tasks {
		tasks[i] = t.TaskID
	}
	d := map[string]any{"request_id": r.ID, "action": r.Action, "via": r.Via, "requested_by": r.RequestedBy, "status": r.Status, "error": r.Error, "task_ids": tasks}
	for k, v := range more {
		d[k] = v
	}
	s.audit(ctx, actor, action, "machine", r.MachineID.String(), d)
}

// settlePower is the pass in the background: it closes what did not begin in time and what
// gave no result. It only keeps the record right, because begin looks at the time itself.
func (s *Server) settlePower(ctx context.Context) error {
	return s.closePower(ctx, `r.status IN ('REQUESTED', 'COUNTDOWN') AND (clock_timestamp() > r.execute_at + interval '15 seconds' OR r.server_process <> $1)
 OR r.status = 'RUNNING' AND r.begun_at < clock_timestamp() - interval '2 minutes'`, s.process)
}

// dropPower ends what waits for a machine whose collector starts now: the old one took its
// countdown with it, and a request from before must not reach the new one.
func (s *Server) dropPower(ctx context.Context, machine uuid.UUID) error {
	return s.closePower(ctx, `r.status IN ('REQUESTED', 'COUNTDOWN') AND r.machine_id = $1`, machine)
}

func (s *Server) closePower(ctx context.Context, which string, arg any) error {
	l, err := listPower(ctx, s.pool, `UPDATE power_requests r SET status = CASE r.status WHEN 'RUNNING' THEN 'UNKNOWN' ELSE 'EXPIRED' END, resolved_at = clock_timestamp() FROM machines m
WHERE m.id = r.machine_id AND (`+which+`) RETURNING `+powerDoc, arg)
	if err != nil || len(l) == 0 {
		return err
	}
	for i := range l {
		s.auditPower(ctx, "Mission Control", "machine.power_result", &l[i], nil)
	}
	s.powerChanged(l...)
	return nil
}

// --- the web app ---

func powerGuard(r *http.Request) error {
	return personGuard(r, "Only a person switches a machine off or puts it to sleep. Use the app, the assistant, Telegram or an admin token.")
}

func (s *Server) getPower(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	p, err := s.powerOf(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, p)
	return nil
}

func (s *Server) postPower(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := powerGuard(r); err != nil {
		return err
	}
	var in struct {
		Action string       `json:"action"`
		Seen   *[]uuid.UUID `json:"execution_ids"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if in.Seen == nil {
		return invalidField("execution_ids", "Say which active runs the person saw")
	}
	p, err := s.requestPower(r.Context(), id, in.Action, *in.Seen, who(r.Context()).Name, viaOf(r), nil)
	if err != nil {
		return err
	}
	writeJSON(w, 202, p)
	return nil
}

func (s *Server) postPowerCancel(w http.ResponseWriter, r *http.Request) error {
	machine, err := pathID(r, "id")
	if err != nil {
		return err
	}
	id, err := pathID(r, "request_id")
	if err != nil {
		return err
	}
	if err := powerGuard(r); err != nil {
		return err
	}
	p, err := s.cancelPower(r.Context(), machine, id, who(r.Context()).Name, viaOf(r))
	if err != nil {
		return err
	}
	writeJSON(w, 200, p)
	return nil
}

// --- collector side ---

// powerCommand hands the open request to its machine, once. If the answer is lost, the
// request expires.
func (s *Server) powerCommand(ctx context.Context, machine uuid.UUID) (map[string]any, error) {
	var id uuid.UUID
	var action string
	var left int64
	err := s.pool.QueryRow(ctx, `UPDATE power_requests SET given_at = clock_timestamp()
WHERE machine_id = $1 AND server_process = $2 AND status = 'REQUESTED' AND given_at IS NULL AND clock_timestamp() < execute_at
RETURNING id, action, greatest(1, ceil(extract(epoch FROM execute_at - given_at) * 1000))::bigint`, machine, s.process).Scan(&id, &action, &left)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": id, "type": "power", "action": action, "delay_ms": left}, nil
}

// powerAck takes the answer of the machine to the command. One that comes after a
// cancellation changes nothing; begin tells the machine.
func (s *Server) powerAck(ctx context.Context, machine, id uuid.UUID, accepted bool, reason string) (bool, error) {
	r, err := s.readPower(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && r.MachineID != machine {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !accepted {
		return true, s.failPower(ctx, r, reason)
	}
	r, err = onePower(ctx, s.pool, `UPDATE power_requests r SET status = 'COUNTDOWN' FROM machines m WHERE m.id = r.machine_id AND r.id = $1 AND r.status = 'REQUESTED' AND r.given_at IS NOT NULL RETURNING `+powerDoc, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err == nil {
		s.powerChanged(*r)
	}
	return true, err
}

// failPower records that the machine did not do it. Whatever is over keeps its state, but a
// request without a known outcome gets this one.
func (s *Server) failPower(ctx context.Context, r *powerRequest, why string) error {
	return s.endPower(ctx, r, powerFailed, first(cut(strings.ReplaceAll(why, "\x00", ""), 2000), "The collector did not say why."),
		`(r.status IN ('RUNNING', 'UNKNOWN') OR r.status IN ('REQUESTED', 'COUNTDOWN') AND r.given_at IS NOT NULL)`)
}

func (s *Server) endPower(ctx context.Context, r *powerRequest, status, failure, from string) error {
	out, err := onePower(ctx, s.pool, `UPDATE power_requests r SET status = $2, error = nullif($3, ''), resolved_at = clock_timestamp() FROM machines m WHERE m.id = r.machine_id AND r.id = $1 AND `+from+` RETURNING `+powerDoc, r.ID, status, failure)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	s.auditPower(ctx, out.MachineName+" (collector)", "machine.power_result", out, nil)
	s.powerChanged(*out)
	return nil
}

// powerOfCaller finds the request in the path for the machine that calls.
func (s *Server) powerOfCaller(r *http.Request) (*powerRequest, error) {
	machine, err := machineOf(r)
	if err != nil {
		return nil, err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	return s.powerOn(r.Context(), machine, id)
}

// collectorPowerBegin is the last word before the machine goes down. It says yes once, and
// only around the time that the person was told, and never into an update of the app.
func (s *Server) collectorPowerBegin(w http.ResponseWriter, r *http.Request) error {
	p, err := s.powerOfCaller(r)
	if err != nil {
		return err
	}
	if s.updating.has(p.MachineID) {
		return conflict("An update is running already.")
	}
	out, err := onePower(r.Context(), s.pool, `UPDATE power_requests r SET status = 'RUNNING', begun_at = clock_timestamp() FROM machines m
WHERE m.id = r.machine_id AND r.id = $1 AND r.server_process = $2 AND r.status = 'COUNTDOWN' AND coalesce(m.health -> 'update' ->> 'state', '') <> 'running'
 AND clock_timestamp() BETWEEN r.execute_at - interval '2 seconds' AND r.execute_at + interval '15 seconds' RETURNING `+powerDoc, p.ID, s.process)
	if errors.Is(err, pgx.ErrNoRows) {
		if p.Status == powerCountdown && time.Until(p.ExecuteAt) > 0 {
			return conflict("It is not time for this power action yet.")
		}
		return conflict("This power action is over.")
	}
	if err != nil {
		return err
	}
	s.powerChanged(*out)
	writeJSON(w, 200, map[string]any{"go": true})
	return nil
}

func (s *Server) collectorPowerResult(w http.ResponseWriter, r *http.Request) error {
	p, err := s.powerOfCaller(r)
	if err != nil {
		return err
	}
	var in struct {
		OK    *bool  `json:"ok"`
		Error string `json:"error"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if in.OK == nil {
		return invalidField("ok", "Say whether it worked")
	}
	if *in.OK {
		err = s.endPower(r.Context(), p, powerDone, "", `r.status IN ('RUNNING', 'UNKNOWN')`)
	} else {
		err = s.failPower(r.Context(), p, in.Error)
	}
	if err != nil {
		return err
	}
	if p, err = s.readPower(r.Context(), p.ID); err != nil {
		return err
	}
	if *in.OK != (p.Status == powerDone) { // a repeat is fine, a contradiction is not
		return conflict("This power action is over.")
	}
	w.WriteHeader(204)
	return nil
}

// --- the assistant ---

func (x *assist) getPower() (any, error) {
	if x.a.MachineID == uuid.Nil {
		return nil, invalidField("machine_id", "Say which machine. get_setup and get_overview list them")
	}
	p, err := x.s.powerOf(x.ctx, x.a.MachineID)
	if err != nil {
		return nil, refError(err, "machine_id", "This machine does not exist")
	}
	return struct {
		*machinePower
		Here bool `json:"this_conversation_runs_there"`
	}{p, slices.ContainsFunc(p.Tasks, func(t powerTask) bool { return t.ExecutionID == x.execution })}, nil
}

var powerTool = regexp.MustCompile(`(?:^|__|[./:])power_machine$`)

// sameRuns compares what a person approved with the runs of the call, in any order.
func sameRuns(approved any, runs []uuid.UUID) bool {
	l, ok := approved.([]any)
	if !ok {
		return false
	}
	have := map[uuid.UUID]bool{}
	for _, v := range l {
		s, _ := v.(string)
		id, err := uuid.Parse(s)
		if err != nil || !slices.Contains(runs, id) {
			return false
		}
		have[id] = true
	}
	return !slices.ContainsFunc(runs, func(id uuid.UUID) bool { return !have[id] })
}

// approvedPower finds the yes of a person to exactly this call, as approvedMode does. It
// counts for one minute only: what runs on the machine changes.
func (x *assist) approvedPower(runs []uuid.UUID) (id uuid.UUID, by string, err error) {
	rows, err := x.s.pool.Query(x.ctx, `SELECT a.id, coalesce(a.resolved_by, ''), a.tool_name, a.input FROM approvals a WHERE a.execution_id = $1 AND a.status = $2
 AND a.resolved_at BETWEEN now() - interval '60 seconds' AND now() + interval '5 seconds' AND a.input IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM power_requests r WHERE r.approval_id = a.id) ORDER BY a.resolved_at, a.id`, x.execution, event.ApprovalApproved)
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
		machine, _ := a.Input["machine_id"].(string)
		action, _ := a.Input["action"].(string)
		if of, err := uuid.Parse(machine); err == nil && of == x.a.MachineID && action == x.a.Action && sameRuns(a.Input["execution_ids"], runs) && powerTool.MatchString(a.Tool) {
			return a.ID, first(a.By, "Assistant"), nil
		}
	}
	return id, by, notApproved("No person approved exactly this action in the last 60 seconds. If the collector stores only metadata, it cannot be proven: use the page of the machines.")
}

func (x *assist) powerMachine() (any, error) {
	if x.a.MachineID == uuid.Nil {
		return nil, invalidField("machine_id", "Say which machine. get_setup and get_overview list them")
	}
	if x.a.ExecutionIDs == nil {
		return nil, invalidField("execution_ids", "Give the execution_id of every task from get_power")
	}
	approval, by, err := x.approvedPower(*x.a.ExecutionIDs)
	if err != nil {
		return nil, err
	}
	// The person talks in this run, so they know that it is active.
	r, err := x.s.requestPower(x.ctx, x.a.MachineID, x.a.Action, append(slices.Clone(*x.a.ExecutionIDs), x.execution), by, viaAssistant, &approval)
	if err != nil {
		return nil, refError(err, "machine_id", "This machine does not exist")
	}
	what := "Not done yet: the machine does it in " + itoa(int(powerDelay.Seconds())) + " seconds, unless the person cancels in the banner of the app or in Telegram. Nobody can wake or start it from here afterwards."
	if slices.ContainsFunc(r.Tasks, func(t powerTask) bool { return t.ExecutionID == x.execution }) {
		what += " This conversation runs on it and stops with it, so answer now and in short."
	}
	return map[string]any{"status": r.Status, "what": what, "request": r}, nil
}
