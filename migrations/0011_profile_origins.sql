-- What an import of a setup profile made here, so that the next import of the same setup
-- finds it again: also under another name, and also when it was added as a copy.
CREATE TABLE profile_origins (
  kind text NOT NULL CHECK (kind IN ('role', 'workflow', 'workspace', 'project')),
  origin_id uuid NOT NULL,             -- its ID where it comes from
  local_id uuid NOT NULL,              -- of the table of its kind; the item may be gone
  name text NOT NULL,                  -- in the file; another name here is the person's choice
  paths jsonb NOT NULL DEFAULT '[]',   -- [{from, to, machine_id}], offered again next time
  imported_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (kind, origin_id)
);
CREATE INDEX profile_origins_local ON profile_origins (kind, local_id);
