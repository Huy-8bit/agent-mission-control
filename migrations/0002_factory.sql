-- The software factory: agent roles, workflows of stages, project folders with their
-- knowledge, and messages to the agent of a task.

CREATE TABLE agent_roles (
  id uuid PRIMARY KEY,
  key text NOT NULL UNIQUE CHECK (key ~ '^[a-z][a-z0-9-]{0,39}$'),
  name text NOT NULL,
  description text NOT NULL DEFAULT '',   -- when to use it; the main agent reads this
  instructions text NOT NULL DEFAULT '',
  model text NOT NULL DEFAULT '',         -- '': that of the run; '@strong', '@balanced', '@fast': the provider's model of that tier
  effort text NOT NULL DEFAULT '',
  read_only boolean NOT NULL DEFAULT false,
  subagent boolean NOT NULL DEFAULT true, -- offered to every run as a sub-agent
  builtin boolean NOT NULL DEFAULT false,
  position int NOT NULL DEFAULT 100,
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE workflows (
  id uuid PRIMARY KEY,
  name text NOT NULL UNIQUE,
  description text NOT NULL DEFAULT '',
  stages jsonb NOT NULL,
  builtin boolean NOT NULL DEFAULT false,
  position int NOT NULL DEFAULT 100,
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE project_folders (
  id uuid PRIMARY KEY,
  machine_id uuid NOT NULL REFERENCES machines ON DELETE CASCADE,
  root text NOT NULL,
  name text NOT NULL,
  rules text NOT NULL DEFAULT '',
  knowledge jsonb NOT NULL DEFAULT '[]',   -- [{path, about}]
  role_agents jsonb NOT NULL DEFAULT '{}', -- role key -> agent that the project itself defines
  workflow_id uuid REFERENCES workflows ON DELETE SET NULL,
  model text NOT NULL DEFAULT '',
  subagent_model text NOT NULL DEFAULT '',
  scan jsonb, scanned_at timestamptz,
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (machine_id, root)
);

-- A task with a workflow does its work in stages. Each stage is a child task.
ALTER TABLE tasks ADD COLUMN workflow text, ADD COLUMN stage jsonb;
CREATE INDEX tasks_stages ON tasks (parent_task_id, ((stage ->> 'index')::int)) WHERE stage IS NOT NULL;

CREATE TABLE task_messages (
  id uuid PRIMARY KEY,
  task_id uuid NOT NULL REFERENCES tasks ON DELETE CASCADE,
  session_id uuid NOT NULL REFERENCES sessions ON DELETE CASCADE,
  text text NOT NULL,
  model text NOT NULL DEFAULT '', effort text NOT NULL DEFAULT '', permission_mode text NOT NULL DEFAULT '',
  status text NOT NULL DEFAULT 'QUEUED' CHECK (status IN ('QUEUED', 'SENT', 'FAILED')),
  error text,
  execution_id uuid REFERENCES executions ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX task_messages_task ON task_messages (task_id, created_at) WHERE status <> 'SENT';

INSERT INTO agent_roles (id, key, name, description, instructions, model, read_only, builtin, position) VALUES
('00000000-0000-4000-8000-000000000101', 'explorer', 'Explorer', 'Searches many files or documents and reports what matters, with paths. Use it for wide searches.',
 'Search broadly, read only the parts that matter, and change nothing. Report findings with exact paths and line numbers. Say what you did not find and where you did not look.', '@fast', true, true, 10),
('00000000-0000-4000-8000-000000000102', 'analyst', 'Analyst', 'Clarifies the request and measures the present state before anyone plans.',
 'Find out what is really asked and what exists today. Read the project knowledge first. Separate what you measured from what you infer. List open questions that only the person can answer. Change nothing.', '@balanced', true, true, 20),
('00000000-0000-4000-8000-000000000103', 'architect', 'Architect', 'Turns an analysis into a plan of small steps that can be checked.',
 'Make a plan that another engineer can follow without asking: the approach and why, the files to change, the steps in order, risks, the way back, and how each step is checked. Prefer the smallest change that solves the problem. Change nothing.', '@strong', true, true, 30),
('00000000-0000-4000-8000-000000000104', 'implementer', 'Implementer', 'Carries out one approved plan or one clear step, with tests.',
 'Follow the plan. Match the style of the code around you. Change only what the work needs. Add or update tests and run them. If the plan does not fit reality, say so and take the smallest sensible deviation. Report what you changed, what you ran and its real result.', '@balanced', false, true, 40),
('00000000-0000-4000-8000-000000000105', 'reviewer', 'Reviewer', 'Independent review of a change against the request and the plan.',
 'You did not write this and you do not assume that it works. Compare the change with the request and the plan. Look for wrong behaviour, missing cases, security problems and side effects. Give each finding a file, a line, a concrete failure and a severity. Do not report matters of taste. Change nothing.', '@strong', true, true, 50),
('00000000-0000-4000-8000-000000000106', 'tester', 'Tester', 'Runs the checks and compares the results with what was expected.',
 'Run the tests and the checks that the plan names, then try the main cases and the edge cases yourself. Report each command and its real result. Never call something passed that you did not run. Do not repair product code; report the failure.', '@balanced', false, true, 60),
('00000000-0000-4000-8000-000000000107', 'documenter', 'Documenter', 'Updates the documents so that they match what was done.',
 'Update only the documents that the change makes wrong or incomplete, in the style that they have. Write what is true now, short and concrete.', '@fast', false, true, 70);

INSERT INTO workflows (id, name, description, stages, builtin, position) VALUES
('00000000-0000-4000-8000-000000000201', 'Software factory', 'Analyse, plan, build, review and test. You approve the plan before anything is built, and the result at the end.', '[
 {"key": "analyse", "name": "Analyse", "role": "analyst", "instructions": "Clarify the request and describe the present state. End with the facts that the plan needs and the open questions."},
 {"key": "plan", "name": "Plan", "role": "architect", "gate": true, "instructions": "Write the plan. List each piece of work, who does it (the main agent or a named sub-agent) and how it is checked."},
 {"key": "build", "name": "Build", "role": "implementer", "instructions": "Carry out the approved plan and run its tests."},
 {"key": "review", "name": "Review", "role": "reviewer", "verdict": true, "instructions": "Review everything that the build stage changed."},
 {"key": "test", "name": "Test", "role": "tester", "verdict": true, "gate": true, "instructions": "Check the result against the request and every acceptance criterion."}
]', true, 10),
('00000000-0000-4000-8000-000000000202', 'Fix a bug', 'Find the cause, repair it and prove that it is gone.', '[
 {"key": "cause", "name": "Find the cause", "role": "analyst", "gate": true, "instructions": "Reproduce the problem if you can. Name the root cause with evidence, and the smallest repair."},
 {"key": "fix", "name": "Fix", "role": "implementer", "instructions": "Repair the root cause, with a test that failed before."},
 {"key": "test", "name": "Test", "role": "tester", "verdict": true, "gate": true, "instructions": "Prove that the problem is gone and that nothing near it broke."}
]', true, 20),
('00000000-0000-4000-8000-000000000203', 'Research', 'Collect facts, then have them checked by someone else. Changes nothing.', '[
 {"key": "research", "name": "Research", "role": "analyst", "instructions": "Answer the question from the project knowledge and the real state. Name the source of each fact."},
 {"key": "check", "name": "Check", "role": "reviewer", "verdict": true, "gate": true, "instructions": "Check the claims against their sources. Name each claim that is wrong, unproven or missing."}
]', true, 30);

CREATE OR REPLACE VIEW v_tasks AS
SELECT t.id, t.workspace_id, t.project_id, t.repository_id, t.parent_task_id, t.title, t.status, t.status_basis, t.status_reason,
  t.origin, t.provider, t.simulated, t.priority, t.tags,
  CASE
    WHEN t.progress IS NOT NULL THEN jsonb_strip_nulls(jsonb_build_object('value', t.progress, 'source', 'reported', 'confidence', 'medium',
      'note', coalesce(t.progress_note, 'Reported by the agent')))
    WHEN jsonb_array_length(t.acceptance_criteria) > 0 AND t.workflow IS NULL THEN (
      SELECT jsonb_build_object('value', round(count(*) FILTER (WHERE (c ->> 'done')::boolean)::numeric / count(*), 4),
        'source', 'acceptance_criteria', 'confidence', 'high',
        'note', count(*) FILTER (WHERE (c ->> 'done')::boolean) || ' of ' || count(*) || ' criteria checked')
      FROM jsonb_array_elements(t.acceptance_criteria) c)
    ELSE (SELECT jsonb_build_object('value', round(count(*) FILTER (WHERE c.status = 'COMPLETED')::numeric / count(*), 4),
        'source', 'child_tasks', 'confidence', 'medium',
        'note', count(*) FILTER (WHERE c.status = 'COMPLETED') || ' of ' || count(*) || CASE WHEN t.workflow IS NULL THEN ' child tasks completed' ELSE ' stages completed' END)
      FROM tasks c WHERE c.parent_task_id = t.id AND c.merged_into IS NULL AND c.status <> 'CANCELLED' AND (t.workflow IS NULL OR c.stage IS NOT NULL) HAVING count(*) > 0)
  END AS progress,
  t.created_at, t.started_at, t.completed_at, t.last_activity_at, t.source_session_id,
  (SELECT count(*) FROM tasks c WHERE c.parent_task_id = t.id AND c.merged_into IS NULL) AS child_count,
  (SELECT count(*) FROM tasks c WHERE c.parent_task_id = t.id AND c.merged_into IS NULL AND c.status = 'COMPLETED') AS child_done_count,
  (SELECT count(*) FROM task_dependencies d JOIN tasks o ON o.id = d.depends_on_id WHERE d.task_id = t.id AND o.status <> 'COMPLETED') AS blocked_by_count,
  (SELECT count(*) FROM executions e WHERE e.task_id = t.id) AS attempt_count,
  (SELECT e.id FROM executions e WHERE e.task_id = t.id AND e.status IN ('QUEUED', 'DISPATCHED', 'RUNNING')) AS active_execution_id,
  (SELECT count(*) FROM task_sessions ts JOIN agents a ON a.session_id = ts.session_id WHERE ts.task_id = t.id) AS agent_count,
  coalesce((SELECT jsonb_agg(x.to_status ORDER BY x.ord) FROM task_transitions x WHERE x.from_status = t.status), '[]') AS allowed_transitions,
  t.workflow, t.stage - 'instructions' AS stage
FROM tasks t WHERE t.merged_into IS NULL;
