-- Every change of the permission mode of a task: who asked for it, how, and what became of it.
-- The status WITHDRAWN of an approval needs no change here, because approvals.status has no check.

CREATE TABLE permission_changes (
  id uuid PRIMARY KEY,
  task_id uuid NOT NULL REFERENCES tasks ON DELETE CASCADE, -- the task that was asked for; it can be a workflow
  execution_id uuid REFERENCES executions ON DELETE SET NULL, -- the run that takes it
  from_mode text,
  to_mode text NOT NULL,
  requested_by text NOT NULL DEFAULT '',
  via text NOT NULL CHECK (via IN ('web', 'assistant', 'telegram', 'api')),
  status text NOT NULL CHECK (status IN ('PENDING', 'APPLIED', 'NEXT_RUN', 'FAILED')),
  error text,
  withdrawn int NOT NULL DEFAULT 0, -- requests for permission that were taken back
  approval_id uuid UNIQUE,          -- the yes of a person that the assistant used. Approvals are derived, so no reference
  one_run boolean NOT NULL DEFAULT false, -- it came with a message or a resume, and the task keeps its own mode
  carried_by uuid REFERENCES permission_changes ON DELETE CASCADE, -- the change of the workflow that brought it to this stage
  given_at timestamptz,             -- handed to the machine
  announced boolean NOT NULL DEFAULT false, -- its outcome is in the events
  requested_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  resolved_at timestamptz
);
CREATE UNIQUE INDEX permission_changes_pending ON permission_changes (execution_id) WHERE status = 'PENDING';
CREATE INDEX permission_changes_task ON permission_changes (task_id, requested_at DESC);
CREATE INDEX permission_changes_execution ON permission_changes (execution_id) WHERE execution_id IS NOT NULL;
CREATE INDEX permission_changes_carried ON permission_changes (carried_by) WHERE carried_by IS NOT NULL;
CREATE INDEX permission_changes_silent ON permission_changes (resolved_at) WHERE NOT announced;

-- How the person sent a message that brings a mode of its own.
ALTER TABLE task_messages ADD COLUMN permission_via text;

-- The name that the provider gives a mode, or the mode itself if it is not known.
CREATE FUNCTION amc_mode_name(uuid, text, text) RETURNS text LANGUAGE sql STABLE AS $$
  SELECT coalesce((SELECT nullif(m ->> 'name', '') FROM machine_providers p, jsonb_array_elements(CASE jsonb_typeof(p.descriptor -> 'execution_modes') WHEN 'array' THEN p.descriptor -> 'execution_modes' ELSE '[]' END) m
    WHERE p.machine_id = $1 AND p.provider = $2 AND m ->> 'id' = $3 LIMIT 1), $3)
$$;
