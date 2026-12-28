-- Every request to put a machine to sleep, to shut it down or to restart it: who asked, how, what
-- ran there at that moment, and what became of it.

CREATE TABLE power_requests (
  id uuid PRIMARY KEY,
  machine_id uuid NOT NULL REFERENCES machines ON DELETE CASCADE,
  action text NOT NULL CHECK (action IN ('sleep', 'shutdown', 'restart')),
  status text NOT NULL CHECK (status IN ('REQUESTED', 'COUNTDOWN', 'RUNNING', 'DONE', 'FAILED', 'UNKNOWN', 'CANCELLED', 'EXPIRED')),
  requested_by text NOT NULL DEFAULT '',
  via text NOT NULL CHECK (via IN ('web', 'assistant', 'telegram', 'api')),
  approval_id uuid UNIQUE,          -- the yes of a person that the assistant used. Approvals are derived, so no reference
  tasks jsonb NOT NULL DEFAULT '[]', -- the active runs at the time of the request
  server_process uuid NOT NULL,     -- the process of the server that took it; another one never carries it out
  error text,
  requested_at timestamptz NOT NULL,
  execute_at timestamptz NOT NULL,
  given_at timestamptz,             -- handed to the machine, at most once
  begun_at timestamptz,             -- the machine was told to go ahead
  resolved_at timestamptz
);
CREATE UNIQUE INDEX power_requests_open ON power_requests (machine_id) WHERE status IN ('REQUESTED', 'COUNTDOWN', 'RUNNING');
CREATE INDEX power_requests_machine ON power_requests (machine_id, requested_at DESC);
