CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE organizations (
  id uuid PRIMARY KEY, name text NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE workspaces (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL REFERENCES organizations,
  name text NOT NULL,
  description text NOT NULL DEFAULT '',
  is_inbox boolean NOT NULL DEFAULT false,
  settings jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now(),
  archived_at timestamptz
);
CREATE UNIQUE INDEX workspaces_name ON workspaces (org_id, lower(name)) WHERE archived_at IS NULL;
CREATE UNIQUE INDEX workspaces_inbox ON workspaces (org_id) WHERE is_inbox;

INSERT INTO organizations (id, name) VALUES ('00000000-0000-4000-8000-000000000001', 'Default');
INSERT INTO workspaces (id, org_id, name, description, is_inbox)
VALUES ('00000000-0000-4000-8000-000000000002', '00000000-0000-4000-8000-000000000001', 'Inbox',
        'Repositories and sessions that are not assigned to a workspace yet', true);

CREATE TABLE projects (
  id uuid PRIMARY KEY,
  workspace_id uuid NOT NULL REFERENCES workspaces,
  name text NOT NULL,
  description text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (workspace_id, name)
);
CREATE TABLE machines (
  id uuid PRIMARY KEY,
  hostname text NOT NULL,
  display_name text NOT NULL,
  os text NOT NULL DEFAULT '', arch text NOT NULL DEFAULT '',
  collector_version text NOT NULL DEFAULT '',
  virtual boolean NOT NULL DEFAULT false, -- stands for MCP clients, has no collector
  last_seen_at timestamptz,
  offline_notified boolean NOT NULL DEFAULT false,
  health jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO machines (id, hostname, display_name, virtual) VALUES ('00000000-0000-4000-8000-000000000004', 'mcp', 'MCP clients', true);
CREATE TABLE machine_providers (
  machine_id uuid NOT NULL REFERENCES machines ON DELETE CASCADE,
  provider text NOT NULL,
  descriptor jsonb NOT NULL,
  installed boolean NOT NULL,
  version text, logged_in boolean, detail text NOT NULL DEFAULT '',
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (machine_id, provider)
);
CREATE TABLE repositories (
  id uuid PRIMARY KEY,
  workspace_id uuid NOT NULL REFERENCES workspaces,
  project_id uuid REFERENCES projects ON DELETE SET NULL,
  name text NOT NULL,
  name_by_user boolean NOT NULL DEFAULT false,
  kind text NOT NULL CHECK (kind IN ('git', 'directory')),
  remote text,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX repositories_workspace ON repositories (workspace_id);
CREATE TABLE repository_locations (
  repository_id uuid NOT NULL REFERENCES repositories ON DELETE CASCADE,
  machine_id uuid NOT NULL REFERENCES machines ON DELETE CASCADE,
  root text NOT NULL,
  branch text, commit text,
  is_worktree boolean NOT NULL DEFAULT false,
  last_seen_at timestamptz NOT NULL,
  PRIMARY KEY (repository_id, machine_id, root)
);

CREATE TABLE sessions (
  id uuid PRIMARY KEY,
  external_id text NOT NULL,
  provider text NOT NULL,
  machine_id uuid NOT NULL REFERENCES machines,
  workspace_id uuid NOT NULL REFERENCES workspaces,
  repository_id uuid REFERENCES repositories,
  simulated boolean NOT NULL DEFAULT false,
  title text, title_at timestamptz,
  first_prompt text, first_prompt_at timestamptz,
  cwd text, branch text, commit text, is_worktree boolean NOT NULL DEFAULT false,
  meta_at timestamptz NOT NULL DEFAULT '-infinity',
  model text, permission_mode text, entrypoint text, client_version text, pid int,
  status text NOT NULL DEFAULT 'UNKNOWN',
  status_basis text NOT NULL DEFAULT 'inferred',
  status_at timestamptz NOT NULL DEFAULT '-infinity',
  waiting_for text, end_reason text,
  started_at timestamptz, ended_at timestamptz,
  last_activity_at timestamptz NOT NULL,
  live_at timestamptz
);
CREATE INDEX sessions_activity ON sessions (last_activity_at DESC, id DESC);
CREATE INDEX sessions_workspace ON sessions (workspace_id, last_activity_at DESC);
CREATE INDEX sessions_repository ON sessions (repository_id);
CREATE INDEX sessions_open ON sessions (status) WHERE status IN ('ACTIVE', 'IDLE', 'WAITING_FOR_APPROVAL');

CREATE TABLE tasks (
  id uuid PRIMARY KEY,
  workspace_id uuid NOT NULL REFERENCES workspaces,
  project_id uuid REFERENCES projects ON DELETE SET NULL,
  repository_id uuid REFERENCES repositories,
  parent_task_id uuid REFERENCES tasks ON DELETE SET NULL,
  title text NOT NULL,
  title_by_user boolean NOT NULL DEFAULT false,
  title_at timestamptz,
  description text NOT NULL DEFAULT '',
  status text NOT NULL,
  status_basis text NOT NULL,
  status_reason text,
  status_at timestamptz NOT NULL,
  origin text NOT NULL CHECK (origin IN ('created', 'discovered', 'mcp', 'inferred')),
  provider text,
  simulated boolean NOT NULL DEFAULT false,
  external_id text,
  source_session_id uuid REFERENCES sessions,
  priority int NOT NULL DEFAULT 1 CHECK (priority BETWEEN 0 AND 3),
  tags text[] NOT NULL DEFAULT '{}',
  acceptance_criteria jsonb NOT NULL DEFAULT '[]',
  plan text,
  progress numeric CHECK (progress BETWEEN 0 AND 1),
  progress_note text,
  exec_config jsonb,
  result text, error text,
  merged_into uuid REFERENCES tasks,
  created_at timestamptz NOT NULL,
  started_at timestamptz, completed_at timestamptz,
  last_activity_at timestamptz NOT NULL
);
CREATE INDEX tasks_activity ON tasks (last_activity_at DESC, id DESC) WHERE merged_into IS NULL;
CREATE INDEX tasks_workspace ON tasks (workspace_id, last_activity_at DESC) WHERE merged_into IS NULL;
CREATE INDEX tasks_status ON tasks (status) WHERE merged_into IS NULL;
CREATE INDEX tasks_parent ON tasks (parent_task_id) WHERE parent_task_id IS NOT NULL;
CREATE INDEX tasks_source ON tasks (source_session_id);

-- Pairs a person may choose. Filled at start from internal/task, the only source.
CREATE TABLE task_transitions (
  from_status text NOT NULL, to_status text NOT NULL, ord int NOT NULL, PRIMARY KEY (from_status, to_status)
);
CREATE TABLE task_dependencies (
  task_id uuid NOT NULL REFERENCES tasks ON DELETE CASCADE,
  depends_on_id uuid NOT NULL REFERENCES tasks ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (task_id, depends_on_id),
  CHECK (task_id <> depends_on_id)
);
CREATE INDEX task_dependencies_rev ON task_dependencies (depends_on_id);
CREATE TABLE task_sessions (
  task_id uuid NOT NULL REFERENCES tasks ON DELETE CASCADE,
  session_id uuid NOT NULL REFERENCES sessions ON DELETE CASCADE,
  basis text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (task_id, session_id)
);
CREATE INDEX task_sessions_session ON task_sessions (session_id);

CREATE TABLE executions (
  id uuid PRIMARY KEY,
  task_id uuid NOT NULL REFERENCES tasks ON DELETE CASCADE,
  attempt int NOT NULL,
  machine_id uuid NOT NULL REFERENCES machines,
  provider text NOT NULL,
  external_session_id text NOT NULL,
  session_id uuid NOT NULL,
  status text NOT NULL,
  status_reason text,
  status_basis text NOT NULL DEFAULT 'measured',
  config jsonb NOT NULL,
  spec jsonb NOT NULL,
  resume boolean NOT NULL DEFAULT false,
  requested_at timestamptz NOT NULL,
  lease_until timestamptz, accepted_at timestamptz,
  started_at timestamptz, ended_at timestamptz,
  exit_code int, provider_outcome text, result text, error text,
  estimated_cost_usd double precision,
  cancel_requested_at timestamptz, cancel_acked_at timestamptz,
  UNIQUE (task_id, attempt)
);
CREATE UNIQUE INDEX executions_one_active ON executions (task_id) WHERE status IN ('QUEUED', 'DISPATCHED', 'RUNNING');
CREATE UNIQUE INDEX executions_session_active ON executions (session_id) WHERE status IN ('QUEUED', 'DISPATCHED', 'RUNNING');
CREATE INDEX executions_session ON executions (session_id);
CREATE INDEX executions_open ON executions (machine_id, requested_at) WHERE status IN ('QUEUED', 'DISPATCHED', 'RUNNING');

CREATE TABLE agents (
  id uuid PRIMARY KEY,
  session_id uuid NOT NULL REFERENCES sessions ON DELETE CASCADE,
  external_id text,
  parent_agent_id uuid,
  is_main boolean NOT NULL,
  name text, agent_type text, role text, description text, model text,
  task_id uuid REFERENCES tasks ON DELETE SET NULL,
  status text NOT NULL DEFAULT 'UNKNOWN',
  status_basis text NOT NULL DEFAULT 'inferred',
  status_at timestamptz NOT NULL DEFAULT '-infinity',
  activity text, activity_at timestamptz NOT NULL DEFAULT '-infinity',
  started_at timestamptz, ended_at timestamptz,
  last_activity_at timestamptz NOT NULL,
  result text, error text
);
CREATE INDEX agents_session ON agents (session_id);
CREATE INDEX agents_active ON agents (last_activity_at DESC) WHERE status = 'RUNNING';
CREATE INDEX agents_activity ON agents (last_activity_at DESC);
CREATE INDEX agents_started ON agents (started_at);

CREATE TABLE tool_calls (
  id uuid PRIMARY KEY,
  session_id uuid NOT NULL REFERENCES sessions ON DELETE CASCADE,
  agent_id uuid NOT NULL REFERENCES agents ON DELETE CASCADE,
  external_id text,
  name text NOT NULL, kind text NOT NULL,
  status text NOT NULL,
  input_summary text, input jsonb, output_excerpt text, truncated boolean NOT NULL DEFAULT false,
  error text, command text, exit_code int,
  started_at timestamptz, ended_at timestamptz, duration_ms bigint,
  at timestamptz NOT NULL -- earliest known time, for sorting
);
CREATE INDEX tool_calls_session ON tool_calls (session_id, at DESC, id DESC);
CREATE INDEX tool_calls_agent ON tool_calls (agent_id, at DESC, id DESC);
CREATE INDEX tool_calls_at ON tool_calls (at);
CREATE INDEX tool_calls_open ON tool_calls (session_id) WHERE status = 'RUNNING';

CREATE TABLE file_changes (
  id uuid PRIMARY KEY, -- the event ID
  session_id uuid NOT NULL REFERENCES sessions ON DELETE CASCADE,
  agent_id uuid, tool_call_id uuid,
  path text NOT NULL, change text NOT NULL,
  added int, removed int, patch text,
  at timestamptz NOT NULL
);
CREATE INDEX file_changes_session ON file_changes (session_id, at DESC, id DESC);
CREATE INDEX file_changes_agent ON file_changes (agent_id, change);
CREATE INDEX file_changes_writes ON file_changes (at DESC, id DESC) WHERE change <> 'read';

CREATE TABLE artifacts (
  id uuid PRIMARY KEY,
  workspace_id uuid REFERENCES workspaces,
  task_id uuid REFERENCES tasks ON DELETE SET NULL,
  session_id uuid REFERENCES sessions ON DELETE SET NULL,
  agent_id uuid, execution_id uuid,
  kind text NOT NULL, title text NOT NULL, mime text NOT NULL DEFAULT 'text/plain',
  content text, uri text, truncated boolean NOT NULL DEFAULT false,
  created_at timestamptz NOT NULL
);
CREATE INDEX artifacts_created ON artifacts (created_at DESC, id DESC);
CREATE INDEX artifacts_task ON artifacts (task_id);
CREATE INDEX artifacts_session ON artifacts (session_id);

CREATE TABLE approvals (
  id uuid PRIMARY KEY,
  session_id uuid NOT NULL REFERENCES sessions ON DELETE CASCADE,
  agent_id uuid, execution_id uuid,
  tool_name text NOT NULL DEFAULT '', action text NOT NULL DEFAULT '',
  input jsonb, reason text, risk jsonb,
  decidable boolean NOT NULL DEFAULT false,
  status text NOT NULL DEFAULT 'PENDING',
  requested_at timestamptz NOT NULL, expires_at timestamptz,
  resolved_at timestamptz, resolved_by text, resolution_reason text
);
CREATE INDEX approvals_requested ON approvals (requested_at DESC, id DESC);
CREATE INDEX approvals_pending ON approvals (session_id) WHERE status = 'PENDING';

CREATE TABLE usage_records (
  session_id uuid NOT NULL REFERENCES sessions ON DELETE CASCADE,
  key text NOT NULL,
  agent_id uuid, scope text NOT NULL, model text,
  input_tokens bigint NOT NULL, output_tokens bigint NOT NULL,
  cache_read_tokens bigint NOT NULL, cache_creation_tokens bigint NOT NULL,
  estimated_cost_usd double precision,
  at timestamptz NOT NULL,
  PRIMARY KEY (session_id, key)
);
CREATE INDEX usage_at ON usage_records (at);
CREATE INDEX usage_agent ON usage_records (agent_id);

CREATE TABLE events (
  seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  event_id uuid NOT NULL UNIQUE,
  schema_version int NOT NULL,
  event_type text NOT NULL,
  occurred_at timestamptz NOT NULL,
  received_at timestamptz NOT NULL DEFAULT now(),
  provider text NOT NULL,
  machine_id uuid NOT NULL, workspace_id uuid,
  session_id uuid, task_id uuid, agent_id uuid, parent_agent_id uuid, execution_id uuid,
  correlation_id text, causation_id uuid,
  external jsonb, source text NOT NULL, basis text NOT NULL, severity text NOT NULL,
  simulated boolean NOT NULL,
  summary text, payload jsonb, raw jsonb
);
CREATE INDEX events_session ON events (session_id, seq);
CREATE INDEX events_task ON events (task_id, seq) WHERE task_id IS NOT NULL;
CREATE INDEX events_agent ON events (agent_id, seq);
CREATE INDEX events_workspace ON events (workspace_id, seq);
CREATE INDEX events_execution ON events (execution_id, seq) WHERE execution_id IS NOT NULL;
CREATE INDEX events_correlation ON events (correlation_id, seq) WHERE correlation_id IS NOT NULL;
CREATE INDEX events_type ON events (event_type, seq);
CREATE INDEX events_severity ON events (severity, seq) WHERE severity <> 'info';
CREATE INDEX events_occurred ON events (occurred_at);
CREATE INDEX events_summary ON events USING gin (summary gin_trgm_ops);

CREATE TABLE dead_letters (
  id uuid PRIMARY KEY, received_at timestamptz NOT NULL DEFAULT now(),
  machine_id uuid, reason text NOT NULL, body jsonb, body_text text, retried_at timestamptz
);
CREATE INDEX dead_letters_received ON dead_letters (received_at DESC, id DESC);

CREATE TABLE notifications (
  id uuid PRIMARY KEY, kind text NOT NULL, severity text NOT NULL,
  title text NOT NULL, body text NOT NULL DEFAULT '', link text,
  created_at timestamptz NOT NULL DEFAULT now(), read_at timestamptz
);
CREATE INDEX notifications_created ON notifications (created_at DESC);
CREATE TABLE audit_log (
  id uuid PRIMARY KEY, at timestamptz NOT NULL DEFAULT now(),
  actor text NOT NULL, action text NOT NULL, target_type text NOT NULL, target_id text, detail jsonb
);
CREATE INDEX audit_at ON audit_log (at DESC, id DESC);
CREATE TABLE api_tokens (
  id uuid PRIMARY KEY, name text NOT NULL, hash bytea NOT NULL UNIQUE,
  role text NOT NULL CHECK (role IN ('admin', 'viewer', 'collector', 'mcp')),
  machine_id uuid REFERENCES machines, workspace_id uuid REFERENCES workspaces,
  created_at timestamptz NOT NULL DEFAULT now(), last_used_at timestamptz, revoked_at timestamptz,
  CHECK (role <> 'mcp' OR workspace_id IS NOT NULL)
);
CREATE TABLE login_codes (
  hash bytea PRIMARY KEY, expires_at timestamptz NOT NULL
);
CREATE TABLE web_sessions (
  hash bytea PRIMARY KEY, role text NOT NULL, name text NOT NULL,
  token_id uuid REFERENCES api_tokens ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz NOT NULL
);
CREATE TABLE settings (key text PRIMARY KEY, value jsonb NOT NULL);

---------------------------------------------------------------------------
-- Read models. Column names are the JSON names of api/openapi.yaml.

CREATE VIEW v_usage AS
SELECT session_id, agent_id,
       sum(input_tokens)::bigint AS input_tokens, sum(output_tokens)::bigint AS output_tokens,
       sum(cache_read_tokens)::bigint AS cache_read_tokens, sum(cache_creation_tokens)::bigint AS cache_creation_tokens,
       sum(estimated_cost_usd) AS estimated_cost_usd
FROM usage_records GROUP BY session_id, agent_id;

CREATE FUNCTION amc_machine_connected(seen timestamptz) RETURNS boolean
LANGUAGE sql STABLE AS $$ SELECT coalesce(seen > now() - interval '35 seconds', false) $$;

CREATE VIEW v_sessions AS
SELECT s.id, s.external_id, s.provider, s.simulated,
  EXISTS (SELECT 1 FROM executions e WHERE e.session_id = s.id AND NOT e.resume) AS managed,
  (SELECT jsonb_build_object('id', m.id, 'name', m.display_name) FROM machines m WHERE m.id = s.machine_id) AS machine,
  (SELECT jsonb_build_object('id', w.id, 'name', w.name) FROM workspaces w WHERE w.id = s.workspace_id) AS workspace,
  (SELECT jsonb_build_object('id', r.id, 'name', r.name) FROM repositories r WHERE r.id = s.repository_id) AS repository,
  coalesce(s.title, left(s.first_prompt, 200)) AS title,
  s.cwd, s.branch, s.commit, s.is_worktree, s.model, s.permission_mode, s.entrypoint,
  s.status, s.status_basis, s.waiting_for, s.end_reason, s.started_at, s.ended_at, s.last_activity_at,
  (SELECT count(*) FROM agents a WHERE a.session_id = s.id) AS agent_count,
  (SELECT count(*) FROM agents a WHERE a.session_id = s.id AND a.status = 'RUNNING') AS active_agent_count,
  (SELECT count(*) FROM tool_calls t WHERE t.session_id = s.id) AS tool_call_count,
  (SELECT count(*) FROM tool_calls t WHERE t.session_id = s.id AND t.status = 'FAILED') AS error_count,
  (SELECT to_jsonb(u) FROM (
     SELECT sum(input_tokens)::bigint AS input_tokens, sum(output_tokens)::bigint AS output_tokens,
            sum(cache_read_tokens)::bigint AS cache_read_tokens, sum(cache_creation_tokens)::bigint AS cache_creation_tokens,
            sum(estimated_cost_usd) AS estimated_cost_usd
     FROM usage_records x WHERE x.session_id = s.id HAVING count(*) > 0) u) AS usage,
  coalesce((SELECT jsonb_agg(DISTINCT coalesce(t.merged_into, t.id)) FROM task_sessions ts JOIN tasks t ON t.id = ts.task_id
     WHERE ts.session_id = s.id), '[]') AS task_ids,
  (s.status IN ('ENDED', 'STALE', 'UNKNOWN') AND s.cwd IS NOT NULL
    AND EXISTS (SELECT 1 FROM machine_providers p JOIN machines m ON m.id = p.machine_id
       WHERE p.machine_id = s.machine_id AND p.provider = s.provider AND p.installed
         AND coalesce(p.descriptor #>> '{capabilities,session_resume,level}', 'unsupported') <> 'unsupported'
         AND coalesce((m.health ->> 'execution_enabled')::boolean, false))
    AND NOT EXISTS (SELECT 1 FROM executions e WHERE e.session_id = s.id AND e.status IN ('QUEUED', 'DISPATCHED', 'RUNNING'))
  ) AS can_resume,
  -- not part of the API
  s.workspace_id, s.repository_id, s.machine_id
FROM sessions s;

CREATE VIEW v_agents AS
SELECT a.id, a.external_id, a.session_id, a.parent_agent_id, (a.is_main OR a.parent_agent_id IS NOT NULL) AS parent_known,
  a.is_main, a.name, a.agent_type, a.role, a.description,
  coalesce(a.task_id, (SELECT coalesce(t.merged_into, t.id) FROM task_sessions ts JOIN tasks t ON t.id = ts.task_id
     WHERE ts.session_id = a.session_id ORDER BY (t.origin = 'inferred'), ts.created_at LIMIT 1)) AS task_id,
  s.provider, s.simulated, coalesce(a.model, CASE WHEN a.is_main THEN s.model END) AS model,
  a.status, a.status_basis, a.activity, a.started_at, a.ended_at, a.last_activity_at,
  (SELECT count(*) FROM tool_calls t WHERE t.agent_id = a.id) AS tool_call_count,
  (SELECT count(*) FROM tool_calls t WHERE t.agent_id = a.id AND t.status = 'FAILED') AS error_count,
  (SELECT count(DISTINCT path) FROM file_changes f WHERE f.agent_id = a.id AND f.change = 'read') AS files_read,
  (SELECT count(DISTINCT path) FROM file_changes f WHERE f.agent_id = a.id AND f.change <> 'read') AS files_modified,
  a.result, a.error,
  (SELECT to_jsonb(u) - 'session_id' - 'agent_id' FROM v_usage u WHERE u.agent_id = a.id AND u.session_id = a.session_id) AS usage
FROM agents a JOIN sessions s ON s.id = a.session_id;

CREATE VIEW v_tasks AS
SELECT t.id, t.workspace_id, t.project_id, t.repository_id, t.parent_task_id, t.title, t.status, t.status_basis, t.status_reason,
  t.origin, t.provider, t.simulated, t.priority, t.tags,
  CASE
    WHEN t.progress IS NOT NULL THEN jsonb_strip_nulls(jsonb_build_object('value', t.progress, 'source', 'reported', 'confidence', 'medium',
      'note', coalesce(t.progress_note, 'Reported by the agent')))
    WHEN jsonb_array_length(t.acceptance_criteria) > 0 THEN (
      SELECT jsonb_build_object('value', round(count(*) FILTER (WHERE (c ->> 'done')::boolean)::numeric / count(*), 4),
        'source', 'acceptance_criteria', 'confidence', 'high',
        'note', count(*) FILTER (WHERE (c ->> 'done')::boolean) || ' of ' || count(*) || ' criteria checked')
      FROM jsonb_array_elements(t.acceptance_criteria) c)
    ELSE (SELECT jsonb_build_object('value', round(count(*) FILTER (WHERE c.status = 'COMPLETED')::numeric / count(*), 4),
        'source', 'child_tasks', 'confidence', 'medium',
        'note', count(*) FILTER (WHERE c.status = 'COMPLETED') || ' of ' || count(*) || ' child tasks completed')
      FROM tasks c WHERE c.parent_task_id = t.id AND c.merged_into IS NULL AND c.status <> 'CANCELLED' HAVING count(*) > 0)
  END AS progress,
  t.created_at, t.started_at, t.completed_at, t.last_activity_at, t.source_session_id,
  (SELECT count(*) FROM tasks c WHERE c.parent_task_id = t.id AND c.merged_into IS NULL) AS child_count,
  (SELECT count(*) FROM tasks c WHERE c.parent_task_id = t.id AND c.merged_into IS NULL AND c.status = 'COMPLETED') AS child_done_count,
  (SELECT count(*) FROM task_dependencies d JOIN tasks o ON o.id = d.depends_on_id WHERE d.task_id = t.id AND o.status <> 'COMPLETED') AS blocked_by_count,
  (SELECT count(*) FROM executions e WHERE e.task_id = t.id) AS attempt_count,
  (SELECT e.id FROM executions e WHERE e.task_id = t.id AND e.status IN ('QUEUED', 'DISPATCHED', 'RUNNING')) AS active_execution_id,
  (SELECT count(*) FROM task_sessions ts JOIN agents a ON a.session_id = ts.session_id WHERE ts.task_id = t.id) AS agent_count,
  coalesce((SELECT jsonb_agg(x.to_status ORDER BY x.ord) FROM task_transitions x WHERE x.from_status = t.status), '[]') AS allowed_transitions
FROM tasks t WHERE t.merged_into IS NULL;

CREATE VIEW v_executions AS
SELECT e.id, e.task_id, e.attempt, e.machine_id, e.provider,
  (SELECT s.id FROM sessions s WHERE s.id = e.session_id) AS session_id,
  e.status, e.status_reason, e.config, e.resume, e.requested_at, e.started_at, e.ended_at, e.exit_code, e.provider_outcome,
  e.result, e.error, e.estimated_cost_usd, e.cancel_requested_at,
  (e.cancel_requested_at IS NULL AND (e.status = 'QUEUED' OR (e.status IN ('DISPATCHED', 'RUNNING') AND
    coalesce((SELECT p.descriptor #>> '{capabilities,session_cancel,level}' FROM machine_providers p
      WHERE p.machine_id = e.machine_id AND p.provider = e.provider), 'unsupported') <> 'unsupported'))) AS can_cancel
FROM executions e;

CREATE VIEW v_approvals AS
SELECT p.id, p.session_id, p.agent_id, (SELECT coalesce(a.name, a.agent_type, CASE WHEN a.is_main THEN 'Main agent' END) FROM agents a WHERE a.id = p.agent_id) AS agent_name,
  k.id AS task_id, k.title AS task_title, p.execution_id, s.provider, p.tool_name, p.action, p.input, p.reason, p.risk,
  p.decidable, p.status, p.requested_at, p.expires_at, p.resolved_at, p.resolved_by, p.resolution_reason, s.simulated, s.workspace_id
FROM approvals p JOIN sessions s ON s.id = p.session_id
LEFT JOIN LATERAL (SELECT r.id, r.title FROM task_sessions ts JOIN tasks t ON t.id = ts.task_id JOIN tasks r ON r.id = coalesce(t.merged_into, t.id)
  WHERE ts.session_id = p.session_id ORDER BY (r.origin = 'inferred'), ts.created_at LIMIT 1) k ON true;

CREATE VIEW v_provider_status AS
SELECT p.machine_id, m.display_name AS machine_name, amc_machine_connected(m.last_seen_at) AS machine_connected,
  p.descriptor, p.installed, p.version, p.logged_in, p.detail, p.updated_at,
  (SELECT max(s.last_activity_at) FROM sessions s WHERE s.machine_id = p.machine_id AND s.provider = p.provider) AS last_event_at
FROM machine_providers p JOIN machines m ON m.id = p.machine_id;
