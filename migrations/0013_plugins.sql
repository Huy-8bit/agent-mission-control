-- Plugins of the machines. The collector is the authority: it keeps the files, the approval
-- and the secrets. These rows are a copy of what it last reported. No value of a secret is
-- ever stored here, only the names of those that are set.
CREATE TABLE plugins (
  id uuid PRIMARY KEY,
  machine_id uuid NOT NULL REFERENCES machines ON DELETE CASCADE,
  key text NOT NULL, -- the name of its tool server; two copies of one plugin have two keys
  name text NOT NULL,
  version text NOT NULL,
  digest text NOT NULL,
  manifest jsonb NOT NULL,
  approved_manifest jsonb, -- what the person last agreed to, to show what an update changes
  status text NOT NULL CHECK (status IN ('NEEDS_CONFIG', 'PENDING', 'APPROVED', 'CHANGED')),
  reason text,
  config jsonb NOT NULL DEFAULT '{}',
  secrets_set text[] NOT NULL DEFAULT '{}',
  allow text[] NOT NULL DEFAULT '{}', -- tools that run without a question
  created_by text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  approved_at timestamptz,
  UNIQUE (machine_id, key)
);

-- Where a plugin is on. Both IDs empty: everywhere. A project goes before its workspace and
-- a workspace before everywhere; without any row the plugin is off.
CREATE TABLE plugin_scopes (
  plugin_id uuid NOT NULL REFERENCES plugins ON DELETE CASCADE,
  workspace_id uuid REFERENCES workspaces ON DELETE CASCADE,
  project_id uuid REFERENCES projects ON DELETE CASCADE,
  enabled boolean NOT NULL,
  by text NOT NULL DEFAULT '',
  via text NOT NULL DEFAULT '',
  updated_at timestamptz NOT NULL DEFAULT now(),
  CHECK (NOT (workspace_id IS NOT NULL AND project_id IS NOT NULL)),
  UNIQUE NULLS NOT DISTINCT (plugin_id, workspace_id, project_id)
);

-- A yes of the person to a change that the assistant proposed counts once.
CREATE TABLE plugin_yes (
  approval_id uuid PRIMARY KEY,
  used_at timestamptz NOT NULL DEFAULT now()
);
