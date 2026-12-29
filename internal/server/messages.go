package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/providers/contracts"
)

// A message has one of three ways to an agent, and the person sees which one before
// sending. While a run works, the collector writes the message to it ("direct", or
// "parent_agent" when it is meant for a sub-agent, because providers only listen on the
// main agent). When no run is active, the message starts a new run in the same
// conversation ("resume"). A message for a run that takes none waits as QUEUED.

const (
	viaDirect = "direct"
	viaParent = "parent_agent"
	viaQueue  = "queued"
	viaResume = "resume"
	viaNone   = "none"
)

type channel struct {
	Mechanism   string            `json:"mechanism"`
	StartsRun   bool              `json:"starts_run"`
	Reason      string            `json:"reason"`
	TaskID      *uuid.UUID        `json:"task_id"`
	SessionID   *uuid.UUID        `json:"session_id"`
	AgentID     *uuid.UUID        `json:"agent_id"`
	AgentName   *string           `json:"agent_name"`
	ExecutionID *uuid.UUID        `json:"execution_id"`
	Attachments map[string]string `json:"attachments"`
}

// sessionFor finds the conversation that a message to a task continues.
func (s *Server) sessionFor(ctx context.Context, taskID uuid.UUID, want *uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT s.id FROM task_sessions ts JOIN sessions s ON s.id = ts.session_id WHERE ts.task_id = $1 AND ($2::uuid IS NULL OR s.id = $2)
ORDER BY (SELECT max(e.requested_at) FROM executions e WHERE e.session_id = s.id AND e.task_id = $1) DESC NULLS LAST, s.last_activity_at DESC LIMIT 1`, taskID, want).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return id, conflict("This task has no conversation yet. Run it first.")
	}
	return id, err
}

func supported(d contracts.Descriptor, c contracts.Capability) bool {
	l := d.Capabilities[c].Level
	return l != "" && l != contracts.Unsupported
}

// channelTo finds out how a message would reach an agent now.
func (s *Server) channelTo(ctx context.Context, task, session, agent *uuid.UUID) (c channel, err error) {
	c.Attachments = map[string]string{}
	none := func(why string) (channel, error) {
		c.Mechanism, c.Reason = viaNone, why
		return c, nil
	}
	if agent != nil {
		var main bool
		var in uuid.UUID
		var name *string
		if err := s.pool.QueryRow(ctx, `SELECT session_id, is_main, coalesce(name, agent_type) FROM agents WHERE id = $1`, agent).Scan(&in, &main, &name); err != nil {
			return c, refError(err, "agent_id", "This agent does not exist")
		}
		if session != nil && *session != in {
			return c, invalidField("agent_id", "This agent belongs to another session")
		}
		session = &in
		if !main {
			c.AgentID, c.AgentName = agent, name
		}
	}
	if task == nil && session != nil {
		if err := s.pool.QueryRow(ctx, `SELECT coalesce(t.merged_into, t.id) FROM task_sessions ts JOIN tasks t ON t.id = ts.task_id WHERE ts.session_id = $1
 ORDER BY (t.origin = 'inferred'), (SELECT max(e.requested_at) FROM executions e WHERE e.task_id = t.id) DESC NULLS LAST, ts.created_at LIMIT 1`, session).Scan(&task); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return none("This session has no task. Link it to a task first.")
			}
			return c, err
		}
	}
	if task == nil {
		return c, badRequest("Give task_id, session_id or agent_id.")
	}
	c.TaskID = task
	var workflow *string
	if err := s.pool.QueryRow(ctx, `SELECT workflow FROM tasks WHERE id = $1 AND merged_into IS NULL`, task).Scan(&workflow); err != nil {
		return c, refError(err, "task_id", "This task does not exist")
	}
	if workflow != nil {
		return none("This task works in stages. Write to one of its stages.")
	}
	id, err := s.sessionFor(ctx, *task, session)
	if e := new(apiError); errors.As(err, &e) {
		return none(e.Message)
	} else if err != nil {
		return c, err
	}
	c.SessionID = &id
	var status, provider, state string
	var can, online bool
	var ex *uuid.UUID
	var d *contracts.Descriptor
	if err := s.pool.QueryRow(ctx, `SELECT v.status, v.can_resume, v.provider, amc_machine_connected(m.last_seen_at), p.descriptor, e.id, coalesce(e.status, '')
FROM v_sessions v JOIN machines m ON m.id = v.machine_id LEFT JOIN machine_providers p ON p.machine_id = v.machine_id AND p.provider = v.provider
LEFT JOIN executions e ON e.status IN ('QUEUED', 'DISPATCHED', 'RUNNING') AND (e.task_id = $2 OR e.session_id = v.id) WHERE v.id = $1 ORDER BY (e.session_id = v.id) DESC NULLS LAST LIMIT 1`, id, task).
		Scan(&status, &can, &provider, &online, &d, &ex, &state); err != nil {
		return c, err
	}
	if d == nil {
		return none("This machine does not offer this provider any more.")
	}
	for kind, cap := range map[string]contracts.Capability{"image": contracts.ImageInput, "pdf": contracts.DocumentInput, "text": contracts.FileInput, "office": contracts.FileInput} {
		how := contracts.FileReference
		switch {
		case kind == "image" && supported(*d, cap):
			how = contracts.NativeImage
		case kind == "pdf" && supported(*d, cap):
			how = contracts.NativeDocument
		case kind == "office":
			how = contracts.ExtractedText
		case !supported(*d, contracts.FileInput):
			how = "unsupported"
		}
		c.Attachments[kind] = how
	}
	c.ExecutionID = ex
	switch {
	case ex != nil && supported(*d, contracts.LiveMessages) && c.AgentID != nil:
		c.Mechanism, c.Reason = viaParent, "The provider takes messages only for the main agent. The main agent gets this at its next step, with the request to pass it on."
	case ex != nil && supported(*d, contracts.LiveMessages):
		c.Mechanism, c.Reason = viaDirect, "The agent works. It gets the message at its next step."
	case ex != nil:
		c.Mechanism, c.StartsRun, c.Reason = viaQueue, true, "This provider takes no message while it works. The message waits for the end of the run and then starts a new one."
	case can && c.AgentID != nil:
		c.Mechanism, c.StartsRun, c.Reason = viaResume, true, "This sub-agent has ended. The message starts a new run of the main agent in the same conversation."
	case can:
		c.Mechanism, c.StartsRun, c.Reason = viaResume, true, "No agent works now. The message starts a new run in the same conversation."
	case status == "ACTIVE" || status == "IDLE" || status == "WAITING_FOR_APPROVAL":
		return none("This session is open in its own client, so Mission Control cannot write to it. Answer there, or create a follow-up task.")
	case !supported(*d, contracts.SessionResume):
		return none("This provider cannot continue a conversation.")
	default:
		return none("This conversation cannot be continued. Execution may be off on its machine, or its folder is not known.")
	}
	if !online {
		c.Reason += " The machine is offline now, so it happens when the machine is back."
	}
	return c, nil
}

func (s *Server) getChannel(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	var l [3]*uuid.UUID
	for i, n := range []string{"task_id", "session_id", "agent_id"} {
		if v := q.Get(n); v != "" {
			id, err := uuid.Parse(v)
			if err != nil {
				return invalidField(n, n+" must be a UUID")
			}
			l[i] = &id
		}
	}
	c, err := s.channelTo(r.Context(), l[0], l[1], l[2])
	if err != nil {
		return err
	}
	writeJSON(w, 200, c)
	return nil
}

// view is what the person looks at while writing to the assistant.
type view struct {
	WorkspaceID *uuid.UUID `json:"workspace_id,omitempty"`
	ProjectID   *uuid.UUID `json:"project_id,omitempty"`
	TaskID      *uuid.UUID `json:"task_id,omitempty"`
	SessionID   *uuid.UUID `json:"session_id,omitempty"`
	AgentID     *uuid.UUID `json:"agent_id,omitempty"`
	Page        string     `json:"page,omitempty"`
}

const messageDoc = `to_jsonb(m) - 'task_id' - 'scope' - 'given_at' - 'permission_via' || jsonb_build_object('agent_name', (SELECT coalesce(g.name, g.agent_type) FROM agents g WHERE g.id = m.agent_id),
 'attachments', coalesce((SELECT jsonb_agg(` + attachmentDoc + ` ORDER BY a.created_at, a.id) FROM attachments a JOIN attachment_links l ON l.attachment_id = a.id AND l.target = 'message' AND l.target_id = m.id), '[]'))`

type messageInput struct {
	ID             *uuid.UUID  `json:"id"`
	Text           string      `json:"text"`
	SessionID      *uuid.UUID  `json:"session_id"`
	AgentID        *uuid.UUID  `json:"agent_id"`
	Model          string      `json:"model"`
	Effort         string      `json:"effort"`
	PermissionMode string      `json:"permission_mode"`
	AttachmentIDs  []uuid.UUID `json:"attachment_ids"`
	Mechanism      string      `json:"mechanism"`
	Scope          *view       `json:"scope"`
	via            string      // how it came, for the record of a mode
}

func (s *Server) sendMessage(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in messageInput
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if err := s.guardMode(r, id, in.PermissionMode); err != nil {
		return err
	}
	in.via = viaOf(r)
	msg, err := s.message(r.Context(), id, in)
	if err != nil {
		return err
	}
	s.auditRequest(r, "task.message", "task", id, map[string]any{"message_id": msg, "agent_id": in.AgentID, "files": len(in.AttachmentIDs)})
	return s.sendOneCode(w, r, 202, `SELECT `+messageDoc+` FROM task_messages m WHERE id = $1`, msg)
}

func (s *Server) message(ctx context.Context, id uuid.UUID, in messageInput) (uuid.UUID, error) {
	if strings.TrimSpace(in.Text) == "" && len(in.AttachmentIDs) > 0 {
		in.Text = "See the attached files."
	}
	if err := errors.Join(short("text", in.Text, 100_000, true), checkModel("model", in.Model, in.Effort)); err != nil {
		return uuid.Nil, err
	}
	msg := uuid.New()
	if in.ID != nil && *in.ID != uuid.Nil {
		msg = *in.ID
		var of uuid.UUID
		err := s.pool.QueryRow(ctx, `SELECT task_id FROM task_messages WHERE id = $1`, msg).Scan(&of)
		if err == nil && of != id {
			return msg, conflict("This message belongs to another task.")
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return msg, err // sent already: the same request again
		}
	}
	c, err := s.channelTo(ctx, &id, in.SessionID, in.AgentID)
	if err != nil {
		return msg, err
	}
	if c.Mechanism == viaNone {
		return msg, conflict("%s", c.Reason)
	}
	if in.Mechanism != "" && in.Mechanism != c.Mechanism {
		return msg, &apiError{Status: 409, Code: "channel_changed", Message: "The agent changed its state meanwhile. " + c.Reason + " Send again if you want this."}
	}
	status, via, ex := "QUEUED", (*string)(nil), (*uuid.UUID)(nil)
	if c.Mechanism == viaDirect || c.Mechanism == viaParent {
		status, via, ex = "SENDING", &c.Mechanism, c.ExecutionID
	}
	p := who(ctx)
	sender := "user"
	if p.Name == "Assistant" {
		sender = "assistant"
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		target := "main_agent"
		var chat, hidden bool
		if err := tx.QueryRow(ctx, `SELECT assistant, hidden FROM tasks WHERE id = $1`, id).Scan(&chat, &hidden); err != nil {
			return err
		}
		if hidden {
			return conflict("Mission Control uses this task itself. It takes no messages.")
		}
		if chat {
			target = "assistant"
		} else if c.AgentID != nil {
			target = "sub_agent"
		}
		if _, err := tx.Exec(ctx, `INSERT INTO conversations (task_id, agent_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, c.AgentID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO task_messages (id, task_id, session_id, text, model, effort, permission_mode, conversation_id, agent_id, target, sender_type, sender, mechanism, status, execution_id, scope, permission_via)
SELECT $1, $2, $3, $4, $5, $6, $7, c.id, $8, $9, $10, $11, $12, $13, $14, $15, nullif($16, '') FROM conversations c WHERE c.task_id = $2 AND c.agent_id IS NOT DISTINCT FROM $8`,
			msg, id, c.SessionID, in.Text, in.Model, in.Effort, in.PermissionMode, c.AgentID, target, sender, p.Name, via, status, ex, in.Scope, in.via); err != nil {
			return err
		}
		if len(in.AttachmentIDs) == 0 {
			return nil
		}
		if err := linkFiles(ctx, tx, in.AttachmentIDs, "task", id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO attachment_links (attachment_id, target, target_id) SELECT unnest($1::uuid[]), 'message', $2 ON CONFLICT DO NOTHING`, in.AttachmentIDs, msg); err != nil {
			return err
		}
		if ex == nil {
			return nil
		}
		files, err := filesOf(ctx, tx, `target = 'message' AND target_id = $1`, msg)
		if err != nil {
			return err
		}
		return expectFiles(ctx, tx, *ex, files)
	})
	if err != nil {
		if e := new(apiError); in.ID != nil && !errors.As(err, &e) && isUnique(err) {
			return msg, nil // the same request twice at the same moment
		}
		return msg, err
	}
	switch c.Mechanism {
	case viaResume:
		if err := s.deliver(ctx, id); err != nil {
			var ending bool
			if qerr := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM executions WHERE session_id = $1 AND (status IN ('QUEUED', 'DISPATCHED', 'RUNNING') OR ended_at > now() - interval '30 seconds'))`, c.SessionID).Scan(&ending); qerr != nil {
				return msg, qerr
			}
			if e := new(apiError); !errors.As(err, &e) || !ending {
				if _, derr := s.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM task_messages WHERE id = $1`, msg); derr != nil {
					return msg, errors.Join(err, derr)
				}
				return msg, err
			}
		}
	case viaDirect, viaParent:
		s.hub.Wake("commands")
	}
	s.changed("tasks")
	return msg, nil
}

// notGiven selects the messages m that no agent has yet.
const (
	notGiven    = `(m.status IN ('QUEUED', 'FAILED') OR m.status = 'SENDING' AND m.given_at IS NULL AND m.mechanism <> 'resume')`
	messageGone = "This message was sent already."
)

// deleteMessage takes back a message that no agent has. The record stays, as cancelled.
func (s *Server) deleteMessage(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	msg, err := pathID(r, "message_id")
	if err != nil {
		return err
	}
	if err := s.write(r.Context(), func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `UPDATE task_messages m SET status = 'CANCELLED' WHERE id = $1 AND task_id = $2 AND `+notGiven, msg, id)
		if err == nil && tag.RowsAffected() == 0 {
			err = conflict(messageGone)
		}
		return err
	}); err != nil {
		return err
	}
	s.auditRequest(r, "task.message_cancel", "task", id, map[string]any{"message_id": msg})
	s.changed("tasks")
	w.WriteHeader(204)
	return nil
}

// Marks around what Mission Control adds to the words of a person. The web app hides it.
const contextOpen, contextClose = "<mission-control-context>", "</mission-control-context>"

// note says what the agent has to know besides the words of the person.
func (s *Server) note(ctx context.Context, q querier, agent *uuid.UUID, v *view) (string, error) {
	var l []string
	if agent != nil {
		var name, about string
		if err := q.QueryRow(ctx, `SELECT coalesce(name, agent_type, 'sub-agent'), left(coalesce(description, ''), 500) FROM agents WHERE id = $1`, agent).Scan(&name, &about); err != nil {
			return "", err
		}
		t := fmt.Sprintf("The person wrote this to your sub-agent %q. Only you can receive messages. If that sub-agent still works and you can reach it, pass the message on. Otherwise take it into account yourself. Tell the person which of the two you did.", name)
		if about != "" {
			t += "\nThe assignment of that sub-agent began: " + about
		}
		l = append(l, t)
	}
	if v != nil {
		var t string
		if err := q.QueryRow(ctx, `SELECT concat_ws(E'\n', (SELECT '- Workspace: ' || name || ' (' || id || ')' FROM workspaces WHERE id = $1), (SELECT '- Project: ' || name || ' (' || id || ')' FROM projects WHERE id = $2),
 (SELECT '- Task: ' || title || ' (' || id || '), status ' || status FROM tasks WHERE id = $3), (SELECT '- Session: ' || coalesce(title, 'without a title') || ' (' || id || '), status ' || status FROM sessions WHERE id = $4),
 (SELECT '- Agent: ' || coalesce(name, agent_type, CASE WHEN is_main THEN 'main agent' ELSE 'sub-agent' END) || ' (' || id || '), status ' || status FROM agents WHERE id = $5))`,
			v.WorkspaceID, v.ProjectID, v.TaskID, v.SessionID, v.AgentID).Scan(&t); err != nil {
			return "", err
		}
		if p := strings.Join(strings.Fields(v.Page), " "); p != "" && len(p) < 300 {
			t = strings.TrimSpace(t + "\n- Page: " + p)
		}
		if t != "" {
			l = append(l, "The person chose this as the subject of the conversation. “This” means it, unless they say otherwise.\n"+t)
		}
	}
	if len(l) == 0 {
		return "", nil
	}
	return "\n\n" + contextOpen + "\n" + strings.Join(l, "\n\n") + "\n" + contextClose, nil
}

// deliver sends the waiting messages of a task as one prompt. It returns nil when there
// is nothing to do now, because a run is active.
func (s *Server) deliver(ctx context.Context, taskID uuid.UUID) error {
	s.delivering.Lock()
	defer s.delivering.Unlock()
	var active bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM executions WHERE task_id = $1 AND status IN ('QUEUED', 'DISPATCHED', 'RUNNING'))`, taskID).Scan(&active); err != nil || active {
		return err
	}
	// The mode that came with a message counts for its run, unless the person changed the mode
	// of the task after writing it.
	rows, err := s.pool.Query(ctx, `SELECT m.id, m.session_id, m.text, m.model, m.effort, CASE WHEN EXISTS (SELECT 1 FROM permission_changes c WHERE (c.task_id = t.id OR t.stage IS NOT NULL AND c.task_id = t.parent_task_id)
  AND c.status <> 'FAILED' AND NOT c.one_run AND c.requested_at > m.created_at) THEN '' ELSE m.permission_mode END, m.agent_id, m.scope, m.sender, coalesce(m.permission_via, '')
FROM task_messages m JOIN tasks t ON t.id = m.task_id WHERE m.task_id = $1 AND m.status = 'QUEUED' ORDER BY m.created_at, m.id`, taskID)
	if err != nil {
		return err
	}
	type waiting struct {
		ID, Session               uuid.UUID
		Text, Model, Effort, Mode string
		Agent                     *uuid.UUID
		Scope                     *view
		By, Via                   string
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[waiting])
	if err != nil || len(list) == 0 {
		return err
	}
	var texts []string
	var res resumeRequest
	for _, m := range list {
		if m.Session != list[0].Session {
			continue // another conversation; it goes out after this one
		}
		more, err := s.note(ctx, s.pool, m.Agent, m.Scope)
		if err != nil {
			return err
		}
		res.messages, texts = append(res.messages, m.ID), append(texts, m.Text+more)
		res.model, res.effort, res.mode = m.Model, m.Effort, m.Mode // the newest choice counts
		res.by, res.via = m.By, m.Via
	}
	res.prompt = strings.Join(texts, "\n\n")
	_, err = s.resume(ctx, list[0].Session, taskID, res)
	s.changed("tasks")
	return err
}

// deliverMessages sends messages whose run has ended. One that cannot be sent for two
// minutes is marked, so that the person sees why.
func (s *Server) deliverMessages(ctx context.Context) error {
	// A collector that crashed cannot give messages back.
	tag, err := s.pool.Exec(ctx, `UPDATE task_messages m SET status = CASE WHEN mechanism = 'resume' THEN 'FAILED' ELSE 'QUEUED' END,
 error = CASE WHEN mechanism = 'resume' THEN coalesce(nullif(e.status_reason, ''), 'The run ended before the agent got the message.') END,
 execution_id = CASE WHEN mechanism = 'resume' THEN execution_id END, mechanism = CASE WHEN mechanism = 'resume' THEN mechanism END, given_at = NULL
FROM executions e WHERE e.id = m.execution_id AND m.status = 'SENDING' AND e.status NOT IN ('QUEUED', 'DISPATCHED', 'RUNNING') AND e.ended_at < now() - interval '3 seconds'`)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		s.changed("tasks")
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT m.task_id FROM task_messages m WHERE m.status = 'QUEUED'
 AND NOT EXISTS (SELECT 1 FROM executions e WHERE e.task_id = m.task_id AND e.status IN ('QUEUED', 'DISPATCHED', 'RUNNING'))`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		err := s.deliver(ctx, id)
		if e := new(apiError); errors.As(err, &e) {
			tag, err := s.pool.Exec(ctx, `UPDATE task_messages m SET status = 'FAILED', error = $2 WHERE task_id = $1 AND status = 'QUEUED'
 AND greatest(created_at, (SELECT max(ended_at) FROM executions e WHERE e.task_id = m.task_id)) < now() - interval '2 minutes'`, id, e.Message)
			if err != nil {
				errs = append(errs, err)
			} else if tag.RowsAffected() > 0 {
				s.changed("tasks")
			}
		} else if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// messageCommands lists the messages that a machine has to write to its running agents.
// They come again until the machine answers, and it writes each one once.
func (s *Server) messageCommands(ctx context.Context, machine uuid.UUID) ([]map[string]any, error) {
	rows, err := s.pool.Query(ctx, `SELECT m.id, m.execution_id, m.text, m.agent_id, m.scope FROM task_messages m JOIN executions e ON e.id = m.execution_id
WHERE m.status = 'SENDING' AND m.mechanism <> 'resume' AND m.given_at IS NULL AND e.machine_id = $1 AND e.status = 'RUNNING' ORDER BY m.created_at, m.id LIMIT 20`, machine)
	if err != nil {
		return nil, err
	}
	type open struct {
		ID, Execution uuid.UUID
		Text          string
		Agent         *uuid.UUID
		Scope         *view
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[open])
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for _, m := range list {
		more, err := s.note(ctx, s.pool, m.Agent, m.Scope)
		if err != nil {
			return nil, err
		}
		files, err := filesOf(ctx, s.pool, `target = 'message' AND target_id = $1`, m.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": m.ID, "type": "message", "execution_id": m.Execution, "message": contracts.Message{ID: m.ID, Text: m.Text + more, Attachments: files}})
	}
	return out, nil
}

// messageAck takes the answer of the machine. A refused message goes back to the queue,
// except when the machine says that the message itself is the problem.
func (s *Server) messageAck(ctx context.Context, machine, id uuid.UUID, accepted bool, reason string) (bool, error) {
	q := `UPDATE task_messages m SET given_at = coalesce(given_at, now()) FROM executions e WHERE m.id = $1 AND e.id = m.execution_id AND e.machine_id = $2 AND $3::text IS NOT NULL`
	if !accepted {
		q = `UPDATE task_messages m SET status = CASE WHEN $3 = 'the run has ended' THEN 'QUEUED' ELSE 'FAILED' END, error = CASE WHEN $3 <> 'the run has ended' THEN $3 END,
 execution_id = CASE WHEN $3 <> 'the run has ended' THEN execution_id END, mechanism = CASE WHEN $3 <> 'the run has ended' THEN mechanism END
FROM executions e WHERE m.id = $1 AND e.id = m.execution_id AND e.machine_id = $2 AND m.status = 'SENDING'`
	}
	tag, err := s.pool.Exec(ctx, q, id, machine, reason)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	if !accepted {
		if _, err := s.pool.Exec(ctx, `UPDATE attachment_deliveries d SET status = 'FAILED', error = $2, updated_at = now() FROM attachment_links l WHERE l.target = 'message' AND l.target_id = $1 AND l.attachment_id = d.attachment_id AND d.status = 'PENDING'`, id, reason); err != nil {
			return true, err
		}
		s.changed("tasks")
	}
	return true, nil
}

// --- requirement history ---

func (s *Server) listRevisions(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return s.sendList(w, r, `SELECT to_jsonb(v) - 'task_id' FROM task_revisions v WHERE task_id = $1 ORDER BY revision DESC`, id)
}

type request struct {
	title, description string
	criteria           []criterion
}

func readRequest(ctx context.Context, tx pgx.Tx, id uuid.UUID) (x request, err error) {
	err = tx.QueryRow(ctx, `SELECT title, description, acceptance_criteria FROM tasks WHERE id = $1`, id).Scan(&x.title, &x.description, &x.criteria)
	return x, err
}

// asked is the request without what only records progress.
func (x request) asked() string {
	t := make([]string, 0, len(x.criteria))
	for _, c := range x.criteria {
		t = append(t, c.Text)
	}
	b, _ := json.Marshal([]any{x.title, x.description, t})
	return string(b)
}

// revise keeps the request that a change replaced.
func revise(ctx context.Context, tx pgx.Tx, id uuid.UUID, old request) (revision int, err error) {
	now, err := readRequest(ctx, tx, id)
	if err != nil || now.asked() == old.asked() {
		return 0, err
	}
	if old.criteria == nil {
		old.criteria = []criterion{}
	}
	err = tx.QueryRow(ctx, `INSERT INTO task_revisions (task_id, revision, title, description, acceptance_criteria, replaced_by, execution_id)
SELECT $1, (SELECT coalesce(max(revision), 0) + 1 FROM task_revisions WHERE task_id = $1), $2, $3, $4, $5, (SELECT id FROM executions WHERE task_id = $1 AND status IN ('QUEUED', 'DISPATCHED', 'RUNNING')) RETURNING revision`,
		id, old.title, old.description, old.criteria, who(ctx).Name).Scan(&revision)
	return revision, err
}

// tellAgent sends the changed request to the agent that works on it.
func (s *Server) tellAgent(ctx context.Context, id uuid.UUID, revision int) error {
	var x request
	if err := s.pool.QueryRow(ctx, `SELECT title, description, acceptance_criteria FROM tasks WHERE id = $1`, id).Scan(&x.title, &x.description, &x.criteria); err != nil {
		return err
	}
	msg, err := s.message(ctx, id, messageInput{Text: "The request of this task changed while you work. The new request replaces the old one. Go on with it, and keep what still fits.\n\n" + prompt(x.title, x.description, x.criteria), Mechanism: viaDirect})
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE task_revisions SET message_id = $3 WHERE task_id = $1 AND revision = $2`, id, revision, msg)
	return err
}
