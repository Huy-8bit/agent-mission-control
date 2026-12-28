-- Knowledge stays a list of sources on workspaces and projects. A source may now also have
-- title, group and first; rows without them work as before.

-- The last look of a machine at a source.
CREATE TABLE knowledge_checks (
  machine_id uuid NOT NULL REFERENCES machines ON DELETE CASCADE,
  path text NOT NULL, -- the full path
  status text NOT NULL CHECK (status IN ('ok', 'missing', 'outside', 'empty', 'secret', 'unreadable')),
  kind text CHECK (kind IN ('directory', 'file')),
  documents int NOT NULL DEFAULT 0,
  bytes bigint NOT NULL DEFAULT 0,
  index_path text, -- the table of contents, below the source
  outline jsonb NOT NULL DEFAULT '[]',
  truncated boolean NOT NULL DEFAULT false,
  reason text,
  checked_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX knowledge_checks_source ON knowledge_checks (machine_id, md5(path)); -- a path can be too long for an index

-- Uploads and exports. The zip lies in the data folder and both go after a day.
CREATE TABLE knowledge_files (
  id uuid PRIMARY KEY,
  kind text NOT NULL CHECK (kind IN ('import', 'export')),
  name text NOT NULL,
  size bigint NOT NULL,
  meta jsonb NOT NULL,
  created_by text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL
);

-- Every change of files that Mission Control made on a machine. Its zip lies in the data
-- folder until the machine answered; the machine keeps what it needs for the way back.
CREATE TABLE knowledge_changes (
  id uuid PRIMARY KEY,
  kind text NOT NULL CHECK (kind IN ('import', 'tidy')),
  workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
  target_kind text NOT NULL CHECK (target_kind IN ('workspace', 'project')),
  target_id uuid NOT NULL,
  machine_id uuid NOT NULL REFERENCES machines ON DELETE CASCADE,
  name text NOT NULL,
  folder text NOT NULL,
  sources jsonb NOT NULL DEFAULT '[]', -- what the list of sources gets: before and after of each entry
  status text NOT NULL CHECK (status IN ('APPLYING', 'APPLIED', 'UNDONE', 'FAILED')),
  unsure boolean NOT NULL DEFAULT false, -- FAILED, but some files may have changed
  uses text[] NOT NULL DEFAULT '{}', -- the full paths of the sources that its files lie in
  undo_at timestamptz, -- undo was asked, and the machine did not answer yet
  created int NOT NULL DEFAULT 0,
  replaced int NOT NULL DEFAULT 0,
  deleted int NOT NULL DEFAULT 0,
  error text,
  created_by text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  undone_at timestamptz
);
CREATE INDEX knowledge_changes_workspace ON knowledge_changes (workspace_id, created_at DESC);
CREATE INDEX knowledge_changes_open ON knowledge_changes (created_at) WHERE status = 'APPLYING' OR undo_at IS NOT NULL;

-- Proposals of an AI to tidy a source. texts and change hold documents of the person, so
-- they are emptied as soon as they are not needed.
CREATE TABLE knowledge_tidies (
  id uuid PRIMARY KEY,
  workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
  target_kind text NOT NULL CHECK (target_kind IN ('workspace', 'project')),
  target_id uuid NOT NULL,
  machine_id uuid NOT NULL REFERENCES machines ON DELETE CASCADE,
  path text NOT NULL,   -- as in the list of sources
  folder text NOT NULL, -- the full path
  note text NOT NULL DEFAULT '',
  language text NOT NULL DEFAULT '',
  provider text NOT NULL,
  model text,
  status text NOT NULL CHECK (status IN ('PREPARED', 'RUNNING', 'READY', 'FAILED', 'APPLIED', 'UNDONE', 'DISCARDED')),
  files jsonb NOT NULL DEFAULT '[]',
  bytes bigint NOT NULL DEFAULT 0,
  excluded jsonb NOT NULL DEFAULT '[]',
  texts bytea,
  change bytea,
  proposal jsonb,
  digest text,
  error text,
  task_id uuid REFERENCES tasks ON DELETE SET NULL,
  change_id uuid REFERENCES knowledge_changes ON DELETE SET NULL,
  created_by text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX knowledge_tidies_workspace ON knowledge_tidies (workspace_id, created_at DESC);
CREATE INDEX knowledge_tidies_task ON knowledge_tidies (task_id) WHERE task_id IS NOT NULL;

-- A task that Mission Control needs for itself. It is always one of the assistant too, so it
-- stays out of the work; hidden keeps it out of the conversations as well.
ALTER TABLE tasks ADD COLUMN hidden boolean NOT NULL DEFAULT false CHECK (NOT hidden OR assistant);
