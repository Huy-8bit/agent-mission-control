package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/assistant"
	"missioncontrol/internal/event"
	"missioncontrol/internal/redact"
)

// The changes that the assistant proposes. One function per tool computes from its arguments
// what a call would do. The card for the person shows that, and the call carries out the same,
// through the handler of the web. A new tool needs its parameters in internal/assistant, a line
// in changeTools and that function; docs/architecture.md has the steps.

type (
	// proposal is what a call would do, as in the API (ApprovalChange).
	proposal struct {
		Kind    string       `json:"kind"`
		Target  changeTarget `json:"target"`
		Rows    []changeRow  `json:"rows"`
		UsedBy  []changeUser `json:"used_by"`
		Notes   []string     `json:"notes"`
		Problem *string      `json:"problem"`

		// refused is why the call must not go on. Problem has its text.
		refused error
		// lock holds what the call rests on, and refuses if it is not the same any more. It runs in
		// the transaction that uses the yes up. It may be nil, such as for something new.
		lock func(tx pgx.Tx) error
		// do changes it through the handler of the web, with act and this context.
		do func(ctx context.Context) (any, error)
	}
	changeTarget struct {
		Type string     `json:"type"`
		ID   *uuid.UUID `json:"id"`
		Name string     `json:"name"`
	}
	changeRow struct {
		Field  string  `json:"field"`
		Group  *string `json:"group"`
		Before any     `json:"before"`
		After  any     `json:"after"`
	}
	changeUser struct {
		Type string     `json:"type"`
		ID   *uuid.UUID `json:"id"`
		Name string     `json:"name"`
	}
	changeTool struct {
		kind, target string
		// plan fills the proposal. An apiError that it returns becomes the problem, together with
		// what is filled in by then. It only reads.
		plan func(x *assist, p *proposal) error
		// joined says that the handler writes with Server.write or calls joinWrite in its own
		// transaction. Then the lock, the yes and the change are one. Otherwise the yes is used up
		// just before the handler starts, also if the handler then refuses.
		joined bool
		// old tools also work where the collector stores only metadata, as they always did. There
		// the yes can only be proven for the tool, not for its arguments; see unseenYes.
		old bool
	}
)

const (
	changeCreate = "create"
	changeUpdate = "update"
	changeDelete = "delete"
	changeAction = "action"
)

// The changes of workspaces, projects and knowledge have no preview yet and go their own way in
// assistantCall. assistant_work.go also has the plans for dependencies, stages that are sent back,
// merging, bulk changes, sessions and messages. They get a line here together with their
// parameters in internal/assistant.
var changeTools = map[string]*changeTool{
	"create_workflow": {changeCreate, "workflow", (*assist).planCreateWorkflow, true, false},
	"copy_workflow":   {changeCreate, "workflow", (*assist).planCopyWorkflow, true, false},
	"update_workflow": {changeUpdate, "workflow", (*assist).planUpdateWorkflow, true, false},
	"delete_workflow": {changeDelete, "workflow", (*assist).planDeleteWorkflow, true, false},
	"create_role":     {changeCreate, "role", (*assist).planCreateRole, true, false},
	"update_role":     {changeUpdate, "role", (*assist).planUpdateRole, true, false},
	"delete_role":     {changeDelete, "role", (*assist).planDeleteRole, true, false},
	"update_settings": {changeUpdate, "settings", (*assist).planUpdateSettings, true, false},

	"create_task":     {changeCreate, "task", (*assist).planCreateTask, false, true},
	"update_task":     {changeUpdate, "task", (*assist).planUpdateTask, true, true},
	"run_task":        {changeAction, "task", (*assist).planRunTask, false, true},
	"stop_task":       {changeAction, "task", (*assist).planStopTask, false, true},
	"send_message":    {changeAction, "task", (*assist).planSendMessage, false, true},
	"set_task_status": {changeUpdate, "task", (*assist).planSetStatus, false, true},
}

// changePatterns find a tool by the name in an approval.
var changePatterns = func() map[string]*regexp.Regexp {
	out := map[string]*regexp.Regexp{}
	for _, t := range assistant.Tools {
		if !t.ReadOnly {
			out[t.Name] = toolPattern(t.Name)
		}
	}
	return out
}()

// toolPattern matches the name of a tool as a provider writes it: behind that of its server.
func toolPattern(name string) *regexp.Regexp {
	return regexp.MustCompile(`(?:^|__|[./:])` + regexp.QuoteMeta(name) + `$`)
}

// changeToolOf returns the name of the tool with a preview that an approval is about, or "".
func changeToolOf(stored string) string {
	for name := range changeTools {
		if p := changePatterns[name]; p != nil && p.MatchString(stored) {
			return name
		}
	}
	return ""
}

// The fixed texts of refusals and notes. The web app and Telegram translate them.
const (
	staleChange   = "It changed after the assistant read it. Read it again and ask anew if the change is still wanted."
	nothingToDo   = "This would change nothing."
	unknownInput  = "Mission Control does not know what is asked for, because the collector of this machine stores only metadata. Make the change in the web app."
	secretInput   = "A text in this request looks like a password or a token, or a part of it was masked. The assistant must not handle secrets. Leave it out, or make the change in the web app."
	shortened     = "A text in this request is too long to be shown whole. Make the change in smaller parts or in the web app."
	noProof       = "make the change in the web app."
	usedYes       = "This approval was used already. Ask the person again."
	unseenInput   = "The collector of this machine stores only metadata, so what exactly is asked for cannot be shown here."
	askedTooLarge = 180 << 10 // the arguments of one call; an event has room for a little more
)

// versionOf identifies the state of a document that the assistant has read.
func versionOf(doc any) string {
	b, _ := json.Marshal(doc)
	h := sha256.Sum256(b)
	return "v" + hex.EncodeToString(h[:8])
}

// sameVersion refuses a change of something that is not as the assistant read it.
func sameVersion(given string, doc any) error {
	if given != versionOf(doc) {
		return conflict(staleChange)
	}
	return nil
}

// row adds a line, unless both sides are the same. nil: there is nothing on that side.
func (p *proposal) row(group *string, field string, before, after any) {
	if !reflect.DeepEqual(before, after) {
		p.Rows = append(p.Rows, changeRow{Field: field, Group: group, Before: before, After: after})
	}
}

func (p *proposal) note(text string) { p.Notes = append(p.Notes, text) }

// aim names the thing that would change.
func (p *proposal) aim(id uuid.UUID, name string) { p.Target.ID, p.Target.Name = &id, name }

// users lists what uses the thing. The query returns type, ID and name.
func (x *assist) users(p *proposal, sql string, args ...any) error {
	rows, err := x.s.pool.Query(x.ctx, sql, args...)
	if err != nil {
		return err
	}
	l, err := pgx.CollectRows(rows, pgx.RowToStructByPos[changeUser])
	p.UsedBy = orEmpty(l)
	return err
}

// propose computes what a call would do. It changes nothing. A call that must not go on has
// refused set; the error is for a failure of the server only.
func (x *assist) propose(tool string) (*proposal, error) {
	t := changeTools[tool]
	p := &proposal{Kind: t.kind, Target: changeTarget{Type: t.target}, Rows: []changeRow{}, UsedBy: []changeUser{}, Notes: []string{}}
	err := x.readArgs(tool)
	if err == nil {
		err = t.plan(x, p)
	}
	if e := new(apiError); errors.As(err, &e) {
		p.refused, p.Problem = e, &e.Message
		for field := range e.Fields {
			if !strings.Contains(e.Message, field) {
				p.note("It is about: " + field)
			}
		}
		return p, nil
	}
	return p, err
}

// readArgs checks the arguments and decodes them once. What the person saw and what is carried
// out both come from x.args, so an argument that is there twice means the same to both.
func (x *assist) readArgs(tool string) error {
	x.args = nil
	if len(x.raw) > 0 {
		if err := json.Unmarshal(x.raw, &x.args); err != nil {
			return badRequest("The arguments are not valid.")
		}
	}
	if x.args == nil { // none, or null
		x.args = map[string]any{}
	}
	if err := assistant.Find(tool).Check(x.args); err != nil {
		return badRequest("%s", err)
	}
	switch b, err := json.Marshal(x.args); {
	case err != nil:
		return err
	case len(b) > askedTooLarge || anyText(x.args, isShortened):
		return badRequest(shortened)
	}
	if anyText(x.args, looksSecret) {
		return badRequest(secretInput)
	}
	// Everything after this reads the same values, whatever stood twice in the request.
	x.a = assistantArgs{}
	if x.raw, _ = json.Marshal(x.args); json.Unmarshal(x.raw, &x.a) != nil {
		return badRequest("The arguments are not valid.")
	}
	return nil
}

// given says whether an argument is there, also when it is null.
func (x *assist) given(name string) bool {
	_, ok := x.args[name]
	return ok
}

// input decodes the checked arguments.
func (x *assist) input(to any) error {
	b, err := json.Marshal(x.args)
	if err == nil {
		err = json.Unmarshal(b, to)
	}
	if err != nil {
		return badRequest("The arguments are not valid.")
	}
	return nil
}

func anyText(v any, f func(string) bool) bool {
	switch v := v.(type) {
	case string:
		return f(v)
	case []any:
		for _, y := range v {
			if anyText(y, f) {
				return true
			}
		}
	case map[string]any:
		for _, y := range v {
			if anyText(y, f) {
				return true
			}
		}
	}
	return false
}

// looksSecret finds what a collector masks before it stores a request, and the mask itself. Such
// a call can never be proven, so it is refused before anybody is asked for nothing.
func looksSecret(s string) bool {
	return strings.Contains(s, "[REDACTED:") || len(redact.Find(s)) > 0
}

// isShortened finds the mark of redact.Cut. It cuts at powers of two, from 4 KB on.
func isShortened(s string) bool {
	n := len(s)
	if n > redact.MaxAsked {
		return true
	}
	if !strings.HasSuffix(s, "…") {
		return false
	}
	for most := redact.MaxField; most <= redact.MaxAsked; most *= 2 {
		if n <= most && n > most-4 {
			return true
		}
	}
	return false
}

// joinKey has what must hold in the transaction of a write that the assistant proposed.
type joinKey struct{}

// joinWrite runs that at the start of a transaction. Without it, such as for a person in the web
// app, it does nothing.
func joinWrite(ctx context.Context, tx pgx.Tx) error {
	if f, ok := ctx.Value(joinKey{}).(func(pgx.Tx) error); ok {
		return f(tx)
	}
	return nil
}

// write runs f in a transaction, after what a proposal of the assistant needs to hold.
func (s *Server) write(ctx context.Context, f func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := joinWrite(ctx, tx); err != nil {
			return err
		}
		return f(tx)
	})
}

// perform carries a call out: with the yes of a person to exactly these arguments, which it uses
// up, and only if everything is still as the proposal says.
func (x *assist) perform(tool string) (any, error) {
	p, err := x.propose(tool)
	if err != nil {
		return nil, err
	}
	if p.refused != nil {
		return nil, p.refused
	}
	proven := false
	prove := func(tx pgx.Tx) error {
		proven = false // a transaction that is tried again
		if p.lock != nil {
			if err := p.lock(tx); err != nil {
				return err
			}
		}
		id, _, err := x.approvedCall(tx, changePatterns[tool], func(input map[string]any) bool { return reflect.DeepEqual(input, x.args) }, noProof)
		if e := new(apiError); errors.As(err, &e) && changeTools[tool].old {
			used, uerr := x.unseenYes(tx, tool)
			if proven = used; used || uerr != nil {
				return uerr
			}
		}
		if err != nil {
			return err
		}
		t, err := tx.Exec(x.ctx, `INSERT INTO plugin_yes (approval_id) VALUES ($1) ON CONFLICT DO NOTHING`, id)
		if err == nil && t.RowsAffected() == 0 {
			err = notApproved(usedYes)
		}
		proven = err == nil
		return err
	}
	ctx := x.ctx
	if changeTools[tool].joined {
		ctx = context.WithValue(ctx, joinKey{}, prove)
	} else if err := pgx.BeginFunc(ctx, x.s.pool, prove); err != nil {
		return nil, err
	}
	out, err := p.do(ctx)
	if err == nil && !proven { // a mistake in changeTools, which the tests find
		x.s.log.Error("a change of the assistant was not joined to its approval", "tool", tool)
		return nil, errors.New("the change was not joined to its approval")
	}
	return out, err
}

// unseenYes uses up a yes to this tool whose arguments no one stored, because the collector of the
// machine keeps only metadata and says so itself. It is all that can be proven there.
func (x *assist) unseenYes(tx pgx.Tx, tool string) (bool, error) {
	for range 20 { // each time a call at the same moment took the one that was found
		var id uuid.UUID
		err := tx.QueryRow(x.ctx, `SELECT a.id FROM approvals a JOIN executions e ON e.id = a.execution_id JOIN machines m ON m.id = e.machine_id
 WHERE a.execution_id = $1 AND a.tool_name ~ $2 AND a.input IS NULL AND m.health ->> 'capture' = 'metadata' AND a.status = 'APPROVED'
 AND a.resolved_at BETWEEN now() - interval '10 minutes' AND now() + interval '1 minute' AND NOT EXISTS (SELECT 1 FROM plugin_yes y WHERE y.approval_id = a.id)
 ORDER BY a.resolved_at, a.id LIMIT 1`, x.execution, changePatterns[tool].String()).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		// This waits for a call at the same moment that uses the same one.
		t, err := tx.Exec(x.ctx, `INSERT INTO plugin_yes (approval_id) VALUES ($1) ON CONFLICT DO NOTHING`, id)
		if err != nil || t.RowsAffected() > 0 {
			return err == nil, err
		}
	}
	return false, notApproved(usedYes)
}

// preview computes what a waiting request would do. run is the execution that asks.
func (s *Server) preview(ctx context.Context, tool string, run uuid.UUID, input map[string]any) (*proposal, error) {
	x := &assist{s: s, ctx: ctx, execution: run}
	if err := s.pool.QueryRow(ctx, `SELECT task_id FROM executions WHERE id = $1`, run).Scan(&x.chat); err != nil {
		return nil, err
	}
	if input == nil {
		t, why := changeTools[tool], unknownInput
		p := &proposal{Kind: t.kind, Target: changeTarget{Type: t.target}, Rows: []changeRow{}, UsedBy: []changeUser{}, Notes: []string{}, Problem: &why, refused: conflict(unknownInput)}
		if !t.old {
			return p, nil
		}
		var metadata bool
		err := s.pool.QueryRow(ctx, `SELECT coalesce(m.health ->> 'capture' = 'metadata', false) FROM executions e JOIN machines m ON m.id = e.machine_id WHERE e.id = $1`, run).Scan(&metadata)
		if metadata {
			p.Problem, p.refused, p.Notes = nil, nil, []string{unseenInput}
		}
		return p, err
	}
	var err error
	if x.raw, err = json.Marshal(input); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(x.raw, &x.a); err != nil { // as in assistantCall
		x.a = assistantArgs{}
	}
	return x.propose(tool)
}

// approvalChange shows before and after of a request of the assistant that waits.
func (s *Server) approvalChange(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var stored string
	var input map[string]any
	var run uuid.UUID
	if err := s.pool.QueryRow(r.Context(), `SELECT a.tool_name, a.input, e.id FROM approvals a JOIN executions e ON e.id = a.execution_id JOIN tasks t ON t.id = e.task_id
 WHERE a.id = $1 AND a.status = $2 AND t.assistant AND NOT t.hidden`, id, event.ApprovalPending).Scan(&stored, &input, &run); errors.Is(err, pgx.ErrNoRows) {
		return notFound("preview")
	} else if err != nil {
		return err
	}
	tool := changeToolOf(stored)
	if tool == "" {
		return notFound("preview")
	}
	p, err := s.preview(r.Context(), tool, run, input)
	if err != nil {
		return err
	}
	writeJSON(w, 200, p)
	return nil
}
