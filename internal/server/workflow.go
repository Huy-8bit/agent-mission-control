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

// A task with a workflow does its work in stages. A stage is a child task that depends
// on the stages that it comes after, so the queue and the dependencies drive the workflow.
// Stages that do not wait for each other can run at the same time. The results of the
// stages before go into the prompt when a stage starts.

const stageResultLimit = 40_000

// addStages makes the child tasks of a workflow.
func (s *Server) addStages(ctx context.Context, parent uuid.UUID, in taskInput) error {
	var name string
	var stages []stage
	if err := s.pool.QueryRow(ctx, `SELECT name, stages FROM workflows WHERE id = $1`, in.WorkflowID).Scan(&name, &stages); err != nil {
		return refError(err, "workflow_id", "This workflow does not exist")
	}
	for k, m := range in.StageModels {
		if !modelKey.MatchString(m) {
			return invalidField("stage_models", "This model name is not valid")
		}
		for i := range stages {
			if stages[i].Key == k && m != "" {
				stages[i].Model = m
			}
		}
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE tasks SET workflow = $2 WHERE id = $1`, parent, name); err != nil {
			return err
		}
		made := map[string]uuid.UUID{}
		for i, st := range stages {
			st.Index, st.Total = i+1, len(stages)
			if st.After == nil && i > 0 {
				st.After = []string{stages[i-1].Key}
			}
			var cfg *execConfig
			if in.ExecConfig != nil {
				c := *in.ExecConfig
				c.UseWorktree, c.AcceptProviderResult = false, !st.Gate
				c.Team = "" // the workflow says who does what
				cfg = &c
			}
			id := uuid.New()
			if _, err := tx.Exec(ctx, `INSERT INTO tasks (id, workspace_id, project_id, repository_id, parent_task_id, title, title_by_user, description, status, status_basis,
 status_at, origin, provider, priority, tags, exec_config, stage, created_at, last_activity_at)
SELECT $2, workspace_id, project_id, repository_id, id, left(title, 200) || ' · ' || $3, true, '', status, status_basis, status_at, origin, provider, priority, '{}', $4, $5,
 created_at + make_interval(secs => $6::int / 1000.0), last_activity_at FROM tasks WHERE id = $1`, parent, id, st.Name, cfg, st, i+1); err != nil {
				return err
			}
			for _, k := range st.After {
				if _, err := tx.Exec(ctx, `INSERT INTO task_dependencies (task_id, depends_on_id) VALUES ($1, $2)`, id, made[k]); err != nil {
					return err
				}
			}
			if len(st.After) == 0 { // what the whole task waits for, its first stages wait for
				if _, err := tx.Exec(ctx, `INSERT INTO task_dependencies (task_id, depends_on_id) SELECT $1, depends_on_id FROM task_dependencies WHERE task_id = $2`, id, parent); err != nil {
					return err
				}
			}
			made[st.Key] = id
		}
		return nil
	})
}

// runWorkflow queues every stage that is not completed. The dependencies keep the order.
func (s *Server) runWorkflow(ctx context.Context, parent uuid.UUID) (first uuid.UUID, err error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM tasks t WHERE parent_task_id = $1 AND stage IS NOT NULL AND status <> 'COMPLETED'
 AND NOT EXISTS (SELECT 1 FROM executions e WHERE e.task_id = t.id AND e.status IN ('QUEUED', 'DISPATCHED', 'RUNNING')) ORDER BY (stage ->> 'index')::int`, parent)
	if err != nil {
		return first, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return first, err
	}
	if len(ids) == 0 {
		return first, conflict("Every stage is completed or running already.")
	}
	for i, id := range ids {
		ex, err := s.queueExecution(ctx, id, nil)
		if err != nil {
			return first, err
		}
		if i == 0 {
			first = ex
		}
	}
	return first, nil
}

// before and after select the stages on which stage $2 rests, and those that rest on it.
const (
	before = `WITH RECURSIVE up AS (SELECT depends_on_id AS id FROM task_dependencies WHERE task_id = $2 UNION SELECT d.depends_on_id FROM task_dependencies d JOIN up ON up.id = d.task_id) SELECT id FROM up`
	after  = `WITH RECURSIVE down AS (SELECT task_id AS id FROM task_dependencies WHERE depends_on_id = $2 UNION SELECT d.task_id FROM task_dependencies d JOIN down ON down.id = d.depends_on_id) SELECT id FROM down`
)

// stagePrompt is made when the stage starts, because it holds the earlier results.
func stagePrompt(ctx context.Context, tx pgx.Tx, id uuid.UUID) (string, error) {
	var title, description string
	var criteria []criterion
	var st *stage
	var parent *uuid.UUID
	err := tx.QueryRow(ctx, `SELECT p.id, p.title, p.description, p.acceptance_criteria, t.stage FROM tasks t JOIN tasks p ON p.id = t.parent_task_id WHERE t.id = $1 AND t.stage IS NOT NULL`, id).
		Scan(&parent, &title, &description, &criteria, &st)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# The request\n\n" + prompt(title, description, criteria))
	fmt.Fprintf(&b, "\n\n# Your stage: %s (%d of %d)\n\n%s\n\nDo only this stage. Your last message is handed to the next stage and shown to the person, so make it complete. Write it in the language of the request.", st.Name, st.Index, st.Total, st.Instructions)
	if st.Verdict {
		b.WriteString("\n\nEnd your last message with a line of its own: `VERDICT: PASS` if the work can go on, or `VERDICT: CHANGES` if something must be repaired first.")
	}
	rows, err := tx.Query(ctx, `SELECT stage ->> 'name', coalesce(result, ''), length(result) > $3 FROM tasks WHERE parent_task_id = $1 AND stage IS NOT NULL AND id IN (`+before+`) ORDER BY (stage ->> 'index')::int`, parent, id, stageResultLimit)
	if err != nil {
		return "", err
	}
	var name, result string
	var long *bool
	head := false
	_, err = pgx.ForEachRow(rows, []any{&name, &result, &long}, func() error {
		if !head {
			head = true
			b.WriteString("\n\n# Results of the earlier stages\n\nOther agents wrote these. Check what you rely on.")
		}
		if long != nil && *long {
			result = strings.ToValidUTF8(result[:min(len(result), stageResultLimit)], "") + "\n[shortened]"
		}
		if result == "" {
			result = "(This stage left no result text.)"
		}
		b.WriteString("\n\n## " + name + "\n\n" + result)
		return nil
	})
	return b.String(), err
}

const (
	notAStage     = "This is not a stage of the same workflow"
	notEarlier    = "Choose an earlier stage"
	stageRuns     = "A stage is running. Stop it or wait for its end first."
	stageIsClosed = "The conversation of that stage cannot be continued now."
)

type wayBack struct {
	name, result    string // of the stage that sends back
	parent, session uuid.UUID
}

// wayBack checks that the result of a stage can go to an earlier one now.
func (s *Server) wayBack(ctx context.Context, id, to uuid.UUID) (b wayBack, err error) {
	var busy, earlier, can bool
	err = s.pool.QueryRow(ctx, `SELECT a.stage ->> 'name', left(coalesce(a.result, ''), $3), a.parent_task_id, a.id IN (`+after+`),
 EXISTS (SELECT 1 FROM tasks t JOIN executions e ON e.task_id = t.id WHERE t.parent_task_id = a.parent_task_id AND t.stage IS NOT NULL AND e.status IN ('DISPATCHED', 'RUNNING'))
FROM tasks a JOIN tasks b ON b.parent_task_id = a.parent_task_id AND b.stage IS NOT NULL WHERE a.id = $1 AND b.id = $2 AND a.stage IS NOT NULL`, id, to, stageResultLimit).
		Scan(&b.name, &b.result, &b.parent, &earlier, &busy)
	switch {
	case err != nil:
		return b, refError(err, "to_task_id", notAStage)
	case !earlier:
		return b, invalidField("to_task_id", notEarlier)
	case busy:
		return b, conflict(stageRuns)
	}
	if b.session, err = s.sessionFor(ctx, to, nil); err != nil {
		return b, err
	}
	if err = s.pool.QueryRow(ctx, `SELECT can_resume FROM v_sessions WHERE id = $1`, b.session).Scan(&can); err == nil && !can {
		err = conflict(stageIsClosed)
	}
	return b, err
}

// sendBack gives the result of a stage to an earlier stage, and queues every stage after
// that one again.
func (s *Server) sendBack(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		To   uuid.UUID `json:"to_task_id"`
		Text string    `json:"text"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if len(in.Text) > 100_000 {
		return invalidField("text", "The message is too long")
	}
	ctx := r.Context()
	b, err := s.wayBack(ctx, id, in.To)
	if err != nil {
		return err
	}
	parent, session := b.parent, b.session
	text := "The stage “" + b.name + "” asks for changes. Its result:\n\n" + b.result
	if strings.TrimSpace(in.Text) != "" {
		text += "\n\n# From the person\n\n" + in.Text
	}
	// Queued later stages would start with old results.
	rows, err := s.pool.Query(ctx, `UPDATE executions e SET status = 'CANCELLED', ended_at = now(), status_reason = 'An earlier stage runs again' FROM tasks t
WHERE t.id = e.task_id AND t.parent_task_id = $1 AND t.id IN (`+after+`) AND e.status = 'QUEUED' RETURNING e.id`, parent, in.To)
	if err != nil {
		return err
	}
	old, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, x := range old {
		if err := s.in.SyncExecution(ctx, x); err != nil {
			return err
		}
	}
	ex, err := s.resume(ctx, session, in.To, resumeRequest{prompt: text})
	if err != nil {
		return err
	}
	rows, err = s.pool.Query(ctx, `SELECT id FROM tasks WHERE parent_task_id = $1 AND id IN (`+after+`) ORDER BY (stage ->> 'index')::int`, parent, in.To)
	if err != nil {
		return err
	}
	later, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, x := range later {
		if _, err := s.queueExecution(ctx, x, nil); err != nil {
			return err
		}
	}
	s.auditRequest(r, "task.send_back", "task", id, map[string]any{"to": in.To})
	return s.sendExecution(w, r, 202, ex)
}

// startStage puts the final prompt into the run that a machine takes.
func startStage(ctx context.Context, tx pgx.Tx, id uuid.UUID, raw json.RawMessage) (json.RawMessage, error) {
	var spec contracts.ExecSpec
	if err := json.Unmarshal(raw, &spec); err != nil || spec.Resume {
		return raw, err
	}
	p, err := stagePrompt(ctx, tx, spec.TaskID)
	if err != nil || p == "" {
		return raw, err
	}
	spec.Prompt = p
	if raw, err = json.Marshal(spec); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE executions SET spec = $2 WHERE id = $1`, id, raw)
	return raw, err
}
