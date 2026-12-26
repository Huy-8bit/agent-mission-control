-- Files that people attach, messages with a delivery state, and what a person has put aside.

CREATE TABLE attachments (
  id uuid PRIMARY KEY,
  workspace_id uuid NOT NULL REFERENCES workspaces,
  name text NOT NULL,
  mime text NOT NULL,
  kind text NOT NULL CHECK (kind IN ('image', 'pdf', 'text', 'office')),
  size bigint NOT NULL,
  sha256 text NOT NULL, -- also the place in the file store
  text_sha256 text,     -- the extracted text, for a format that agents cannot read
  status text NOT NULL CHECK (status IN ('PROCESSING', 'AVAILABLE', 'FAILED')),
  error text,
  meta jsonb NOT NULL DEFAULT '{}',
  created_by text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX attachments_sha ON attachments (sha256);
CREATE INDEX attachments_text ON attachments (text_sha256) WHERE text_sha256 IS NOT NULL;
CREATE INDEX attachments_time ON attachments (created_at DESC);

CREATE TABLE attachment_links (
  attachment_id uuid NOT NULL REFERENCES attachments ON DELETE CASCADE,
  target text NOT NULL CHECK (target IN ('task', 'message', 'project')),
  target_id uuid NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (target, target_id, attachment_id)
);
CREATE INDEX attachment_links_file ON attachment_links (attachment_id);

-- An upload is not a delivery. Each run has its own state for each file.
CREATE TABLE attachment_deliveries (
  attachment_id uuid NOT NULL REFERENCES attachments ON DELETE CASCADE,
  execution_id uuid NOT NULL REFERENCES executions ON DELETE CASCADE,
  status text NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'DELIVERED', 'FAILED', 'UNSUPPORTED')),
  mechanism text,
  error text,
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (execution_id, attachment_id)
);
CREATE INDEX attachment_deliveries_file ON attachment_deliveries (attachment_id);

ALTER TABLE tasks
  ADD COLUMN archived_at timestamptz,
  ADD COLUMN confirmed_at timestamptz,                                     -- a person said that this is a real task
  ADD COLUMN conversation_id uuid REFERENCES tasks ON DELETE SET NULL,     -- the talk with the assistant that it came from
  ADD COLUMN scope jsonb;                                                  -- what the person looked at when a talk with the assistant began
CREATE INDEX tasks_archived ON tasks (last_activity_at DESC) WHERE archived_at IS NOT NULL;
ALTER TABLE executions ADD COLUMN context jsonb;                           -- the sources that the run was told about

CREATE TABLE conversations (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  task_id uuid NOT NULL REFERENCES tasks ON DELETE CASCADE,
  agent_id uuid REFERENCES agents ON DELETE CASCADE, -- null: with the task itself
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE NULLS NOT DISTINCT (task_id, agent_id)
);

ALTER TABLE task_messages DROP CONSTRAINT task_messages_status_check;
UPDATE task_messages SET status = 'DELIVERED' WHERE status = 'SENT';
ALTER TABLE task_messages
  ADD CONSTRAINT task_messages_status_check CHECK (status IN ('QUEUED', 'SENDING', 'DELIVERED', 'ACKNOWLEDGED', 'FAILED', 'CANCELLED')),
  ADD COLUMN conversation_id uuid REFERENCES conversations ON DELETE CASCADE,
  ADD COLUMN agent_id uuid REFERENCES agents ON DELETE SET NULL,
  ADD COLUMN target text NOT NULL DEFAULT 'main_agent' CHECK (target IN ('assistant', 'main_agent', 'sub_agent')),
  ADD COLUMN sender_type text NOT NULL DEFAULT 'user' CHECK (sender_type IN ('user', 'assistant')),
  ADD COLUMN sender text NOT NULL DEFAULT '',
  ADD COLUMN mechanism text CHECK (mechanism IN ('direct', 'parent_agent', 'resume')),
  ADD COLUMN scope jsonb,          -- what the person looked at
  ADD COLUMN given_at timestamptz, -- handed to the machine
  ADD COLUMN delivered_at timestamptz,
  ADD COLUMN acknowledged_at timestamptz;
UPDATE task_messages SET mechanism = 'resume', delivered_at = created_at WHERE status = 'DELIVERED';
INSERT INTO conversations (task_id) SELECT DISTINCT task_id FROM task_messages;
UPDATE task_messages m SET conversation_id = c.id FROM conversations c WHERE c.task_id = m.task_id AND c.agent_id IS NULL;
DROP INDEX task_messages_task;
CREATE INDEX task_messages_task ON task_messages (task_id, created_at);
CREATE INDEX task_messages_open ON task_messages (status) WHERE status IN ('QUEUED', 'SENDING');
CREATE INDEX task_messages_execution ON task_messages (execution_id) WHERE execution_id IS NOT NULL;

-- What a task asked for before each change. The newest state is in the task.
CREATE TABLE task_revisions (
  task_id uuid NOT NULL REFERENCES tasks ON DELETE CASCADE,
  revision int NOT NULL,
  title text NOT NULL,
  description text NOT NULL,
  acceptance_criteria jsonb NOT NULL,
  replaced_at timestamptz NOT NULL DEFAULT now(),
  replaced_by text NOT NULL DEFAULT '',
  execution_id uuid REFERENCES executions ON DELETE SET NULL, -- the run that was active
  message_id uuid REFERENCES task_messages ON DELETE SET NULL, -- how the agent was told
  PRIMARY KEY (task_id, revision)
);

CREATE TABLE inbox_dismissed (
  key text PRIMARY KEY,
  by text NOT NULL DEFAULT '',
  at timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE agent_roles ADD COLUMN tools jsonb NOT NULL DEFAULT '[]', ADD COLUMN skills jsonb NOT NULL DEFAULT '[]';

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
  t.workflow, t.stage - 'instructions' AS stage,
  t.archived_at IS NOT NULL AS archived,
  t.confirmed_at IS NOT NULL AS confirmed,
  t.conversation_id,
  (SELECT count(*) FROM attachment_links l WHERE l.target = 'task' AND l.target_id = t.id) AS attachment_count,
  -- The state of the last run is not the state of the task: a finished run can wait for a review.
  (SELECT e.status FROM executions e WHERE e.task_id = t.id ORDER BY e.attempt DESC LIMIT 1) AS execution_status,
  (SELECT count(*) FROM task_sessions ts JOIN agents a ON a.session_id = ts.session_id WHERE ts.task_id = t.id AND a.status = 'RUNNING') AS active_agent_count
FROM tasks t WHERE t.merged_into IS NULL;

CREATE OR REPLACE VIEW v_executions AS
SELECT e.id, e.task_id, e.attempt, e.machine_id, e.provider,
  (SELECT s.id FROM sessions s WHERE s.id = e.session_id) AS session_id,
  e.status, e.status_reason, e.config, e.resume, e.requested_at, e.started_at, e.ended_at, e.exit_code, e.provider_outcome,
  e.result, e.error, e.estimated_cost_usd, e.cancel_requested_at,
  (e.cancel_requested_at IS NULL AND (e.status = 'QUEUED' OR (e.status IN ('DISPATCHED', 'RUNNING') AND
    coalesce((SELECT p.descriptor #>> '{capabilities,session_cancel,level}' FROM machine_providers p
      WHERE p.machine_id = e.machine_id AND p.provider = e.provider), 'unsupported') <> 'unsupported'))) AS can_cancel,
  coalesce(e.context, '[]') AS context,
  coalesce((SELECT jsonb_agg(jsonb_build_object('attachment_id', d.attachment_id, 'name', a.name, 'kind', a.kind, 'status', d.status, 'mechanism', d.mechanism, 'error', d.error, 'updated_at', d.updated_at) ORDER BY a.created_at, a.id)
    FROM attachment_deliveries d JOIN attachments a ON a.id = d.attachment_id WHERE d.execution_id = e.id), '[]') AS deliveries
FROM executions e;
