package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Mission Control can be changed by its own agents. The work is a normal task in the
// folder of its source. Installing the result is a separate step that only a person can
// start: the collector of that machine builds the new version, tries it on a copy of the
// data and only then replaces the running one. See cmd/cli/selfupdate.go.

// changesApp tells whether a task worked on the source of this app. A run in a worktree
// of its own left the source as it was.
const changesApp = `EXISTS (SELECT 1 FROM executions x JOIN machines m ON m.id = x.machine_id WHERE x.task_id = t.id
 AND m.health ->> 'app_dir' <> '' AND x.spec ->> 'cwd' = m.health ->> 'app_dir' AND coalesce(x.spec ->> 'worktree', '') = '')`

const updateWait = 30 * time.Second

// appUpdate is the last update of one machine, as its collector reports it.
type appUpdate struct {
	ID        uuid.UUID  `json:"id"`
	State     string     `json:"state"` // running, done or failed
	Step      string     `json:"step"`
	Error     string     `json:"error"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at"`
	Runs      string     `json:"runs,omitempty"` // old or new; empty when the updater does not know
}

// appSource is what an installation would bring now, as the collector sees it.
type appSource struct {
	ID          uuid.UUID  `json:"id"`
	Commit      string     `json:"commit"`
	Subject     string     `json:"subject"`
	Uncommitted int        `json:"uncommitted"`
	BuiltAt     time.Time  `json:"built_at"`
	ChangedAt   *time.Time `json:"changed_at"`
	Changed     int        `json:"changed"`
	Files       []string   `json:"files"`
}

type appHome struct {
	Machine   uuid.UUID
	Name      string
	Directory string
	Connected bool
	Update    *appUpdate
	Source    *appSource // nil when it is not known
}

// updateRequests holds requests that a collector has not taken yet. They live in memory:
// the person waits for the answer.
type updateRequests struct {
	mu sync.Mutex
	m  map[uuid.UUID]*updateRequest // by machine
}

type updateRequest struct {
	id     uuid.UUID
	source *uuid.UUID // what the person saw; the collector refuses anything else
	sent   bool
	done   chan string // empty when the collector accepted
}

func (p *updateRequests) open(machine uuid.UUID, source *uuid.UUID) *updateRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m[machine] != nil {
		return nil
	}
	if p.m == nil {
		p.m = map[uuid.UUID]*updateRequest{}
	}
	x := &updateRequest{id: uuid.New(), source: source, done: make(chan string, 1)}
	p.m[machine] = x
	return x
}

func (p *updateRequests) close(machine uuid.UUID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.m, machine)
}

// has says whether a request for this machine waits for its answer.
func (p *updateRequests) has(machine uuid.UUID) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.m[machine] != nil
}

func (p *updateRequests) take(machine uuid.UUID) *updateRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.m[machine]
	if x == nil || x.sent {
		return nil
	}
	x.sent = true
	return x
}

func (p *updateRequests) answer(machine, id uuid.UUID, accepted bool, reason string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.m[machine]
	if x == nil || x.id != id {
		return false
	}
	if accepted {
		reason = ""
	} else if reason == "" {
		reason = "no reason was given"
	}
	select {
	case x.done <- reason:
	default:
	}
	return true
}

// appHomes lists the machines that have the source of this app, connected ones first.
func (s *Server) appHomes(ctx context.Context) ([]appHome, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, display_name, health ->> 'app_dir', amc_machine_connected(last_seen_at), health -> 'update', health -> 'source' FROM machines
 WHERE NOT virtual AND health ->> 'app_dir' <> '' ORDER BY amc_machine_connected(last_seen_at) DESC, last_seen_at DESC NULLS LAST`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (h appHome, err error) {
		return h, r.Scan(&h.Machine, &h.Name, &h.Directory, &h.Connected, &h.Update, &h.Source)
	})
}

func (s *Server) appHome(ctx context.Context) (h appHome, err error) {
	l, err := s.appHomes(ctx)
	if err != nil {
		return h, err
	}
	if len(l) == 0 || !l[0].Connected {
		return h, conflict("No connected machine has the source of Mission Control. Its collector may be an old version.")
	}
	return l[0], nil
}

func (s *Server) updates(ctx context.Context) (out []appUpdate, err error) {
	l, err := s.appHomes(ctx)
	for _, h := range l {
		if h.Update != nil {
			out = append(out, *h.Update)
		}
	}
	return out, err
}

type activeRun struct {
	TaskID    uuid.UUID
	Title     string
	Assistant bool
}

func (s *Server) activeRuns(ctx context.Context, machine uuid.UUID) ([]activeRun, error) {
	rows, err := s.pool.Query(ctx, `SELECT t.id, t.title, t.assistant FROM executions e JOIN tasks t ON t.id = e.task_id
 WHERE e.machine_id = $1 AND e.status IN ('DISPATCHED', 'RUNNING') ORDER BY e.requested_at`, machine)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[activeRun])
}

const sourceChanged = "the source changed after it was shown"

// startUpdate asks the machine to install its source. With a task, it must be one that
// changed the source and does not run any more. With a source, exactly that one is
// installed; the nil UUID stands for one that could not be shown.
func (s *Server) startUpdate(ctx context.Context, taskID uuid.UUID, source *uuid.UUID) error {
	h, err := s.appHome(ctx)
	if err != nil {
		return err
	}
	if taskID != uuid.Nil {
		var ok bool
		if err := s.pool.QueryRow(ctx, `SELECT `+changesApp+` FROM tasks t WHERE t.id = $1 AND t.merged_into IS NULL`, taskID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return conflict("This task did not work on the source of Mission Control.")
		}
	}
	if h.Update != nil && h.Update.State == "running" {
		return conflict("An update is running already.")
	}
	busy, err := s.activeRuns(ctx, h.Machine)
	if err != nil {
		return err
	}
	if len(busy) > 0 {
		return conflict("The app can be updated only when nothing runs. %d runs are active.", len(busy))
	}
	if source != nil {
		now := uuid.Nil
		if h.Source != nil {
			now = h.Source.ID
		}
		if *source != now {
			return conflict("The update did not start: %s", sourceChanged)
		}
		if now == uuid.Nil {
			source = nil // the collector cannot compare it either
		}
	}
	x, err := s.openUpdate(ctx, h.Machine, source)
	if err != nil {
		return err
	}
	defer s.updating.close(h.Machine)
	s.hub.Wake("commands")
	wait := time.NewTimer(updateWait)
	defer wait.Stop()
	select {
	case reason := <-x.done:
		if reason != "" {
			return conflict("The machine refused the update: %s", reason)
		}
	case <-wait.C:
		return conflict("The machine did not answer. Is its collector up to date?")
	case <-ctx.Done():
		return ctx.Err()
	case <-s.closing.Done():
		return conflict("The server is stopping.")
	}
	name := "system"
	if p, ok := ctx.Value(principalKey{}).(Principal); ok {
		name = p.Name
	}
	s.log.Info("an update of the app was started", "by", name, "machine", h.Name)
	s.changed("machines")
	return nil
}

// openUpdate notes the request unless the machine is about to go down. requestPower looks for
// the note under the same lock, so one of the two always comes second and is refused.
func (s *Server) openUpdate(ctx context.Context, machine uuid.UUID, source *uuid.UUID) (x *updateRequest, err error) {
	if err := s.settlePower(ctx); err != nil { // one that is over must not stand in the way
		return nil, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockPower(ctx, tx); err != nil {
			return err
		}
		if open, err := powerIsOpen(ctx, tx, machine); err != nil {
			return err
		} else if open {
			return errPowerOpen
		}
		if x = s.updating.open(machine, source); x == nil {
			return conflict("An update is running already.")
		}
		return nil
	})
	if err != nil && x != nil { // the end of the transaction failed
		s.updating.close(machine)
	}
	return x, err
}

const improveRules = `

---
This is a change of Mission Control itself, the app that runs you.

- Read CLAUDE.md first. The working tree may hold changes that are not committed yet. Keep them, and build on them.
- Change the source only. Do not start, stop, rebuild or deploy the running app, and do not touch its database: the person installs the result with a button.
- A change of the database schema is a new file in migrations/ that only adds. Never edit a migration that exists.
- Text of the interface needs English and Vietnamese.
- Add or adapt tests, then run "make check" and repair what fails.
- Do not commit and do not push.
- End with a short summary for a person who does not read code: what is new, where to find it, and what was not checked.`

// improveApp makes and starts a task that changes this app.
func (s *Server) improveApp(ctx context.Context, by, text string) (uuid.UUID, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return uuid.Nil, invalidField("text", "Write what should change")
	}
	h, err := s.appHome(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	var project, workspace *uuid.UUID
	if err := s.pool.QueryRow(ctx, `SELECT id, workspace_id FROM projects WHERE root = $1 AND (machine_id IS NULL OR machine_id = $2) ORDER BY machine_id NULLS LAST LIMIT 1`, h.Directory, h.Machine).
		Scan(&project, &workspace); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, err
	}
	// The same choices as the last task here; the server never picks a freer mode itself.
	var provider, mode, model string
	err = s.pool.QueryRow(ctx, `SELECT e.provider, coalesce(CASE WHEN t.exec_config ->> 'provider' = e.provider AND EXISTS (SELECT 1 FROM permission_changes c WHERE c.status IN ('APPLIED', 'NEXT_RUN') AND NOT c.one_run AND c.requested_at > e.requested_at
  AND (c.task_id = t.id OR t.stage IS NOT NULL AND c.task_id = t.parent_task_id)) THEN t.exec_config ->> 'permission_mode' ELSE e.config ->> 'permission_mode' END, ''), coalesce(t.exec_config ->> 'model', '') FROM executions e JOIN tasks t ON t.id = e.task_id
 WHERE e.machine_id = $1 AND e.spec ->> 'cwd' = $2 AND NOT t.assistant ORDER BY e.requested_at DESC LIMIT 1`, h.Machine, h.Directory).Scan(&provider, &mode, &model)
	if errors.Is(err, pgx.ErrNoRows) {
		t, terr := s.pickTarget(ctx, h.Directory, &h.Machine, "")
		if terr != nil {
			return uuid.Nil, terr
		}
		provider, err = t.Provider, nil
	}
	if err != nil {
		return uuid.Nil, err
	}
	title := cut(strings.TrimSpace(strings.SplitN(text, "\n", 2)[0]), 120)
	in := map[string]any{"title": title, "description": text + improveRules, "run": true,
		"exec_config": map[string]any{"provider": provider, "machine_id": h.Machine, "cwd": h.Directory, "permission_mode": mode, "model": model}}
	if project != nil {
		in["project_id"], in["workspace_id"] = project, workspace
	}
	var out struct {
		ID uuid.UUID `json:"id"`
	}
	if err := s.actAs(ctx, by, s.createTask, "POST", uuid.Nil, in, &out); err != nil {
		return uuid.Nil, err
	}
	return out.ID, nil
}

// --- the web app ---

func (s *Server) appInfo(w http.ResponseWriter, r *http.Request) error {
	l, err := s.appHomes(r.Context())
	if err != nil {
		return err
	}
	out := map[string]any{"machine_id": nil, "machine_name": nil, "directory": nil, "connected": false, "update": nil, "telegram": s.cfg.Telegram.Token != ""}
	if len(l) > 0 {
		h := l[0]
		out["machine_id"], out["machine_name"], out["directory"], out["connected"] = h.Machine, h.Name, h.Directory, h.Connected
		if h.Update != nil {
			out["update"] = h.Update
		}
	}
	writeJSON(w, 200, out)
	return nil
}

func (s *Server) updateApp(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		TaskID *uuid.UUID `json:"task_id"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	id := uuid.Nil
	if in.TaskID != nil {
		id = *in.TaskID
	}
	if err := s.startUpdate(r.Context(), id, nil); err != nil {
		return err
	}
	s.auditRequest(r, "app.update", "task", id, nil)
	w.WriteHeader(http.StatusAccepted)
	return nil
}

func (s *Server) improve(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	id, err := s.improveApp(r.Context(), "Mission Control", in.Text)
	if err != nil {
		return err
	}
	return s.sendTask(w, r, 201, id)
}
