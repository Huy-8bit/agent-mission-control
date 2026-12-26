-- A project belongs to one workspace. It has a folder, knowledge and rules of its own.
-- Projects of the same workspace share their knowledge, other workspaces do not see it.
ALTER TABLE projects
  ADD COLUMN machine_id uuid REFERENCES machines ON DELETE SET NULL,
  ADD COLUMN root text,                              -- several projects may work in one folder
  ADD COLUMN rules text NOT NULL DEFAULT '',
  ADD COLUMN knowledge jsonb NOT NULL DEFAULT '[]',  -- [{path, about}]
  ADD COLUMN role_agents jsonb NOT NULL DEFAULT '{}',
  ADD COLUMN workflow_id uuid REFERENCES workflows ON DELETE SET NULL,
  ADD COLUMN model text NOT NULL DEFAULT '',
  ADD COLUMN subagent_model text NOT NULL DEFAULT '',
  ADD COLUMN scan jsonb,
  ADD COLUMN scanned_at timestamptz,
  ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();

-- The settings of a folder become a project, in the workspace that last ran a task there,
-- or that has the folder as a repository.
WITH f AS (
  SELECT f.*, coalesce(
    (SELECT t.workspace_id FROM tasks t JOIN workspaces w ON w.id = t.workspace_id AND w.archived_at IS NULL
      WHERE t.origin = 'created' AND NOT t.assistant AND t.exec_config ->> 'machine_id' = f.machine_id::text AND t.exec_config ->> 'cwd' = f.root ORDER BY t.created_at DESC LIMIT 1),
    (SELECT r.workspace_id FROM repository_locations l JOIN repositories r ON r.id = l.repository_id WHERE l.machine_id = f.machine_id AND l.root = f.root LIMIT 1),
    '00000000-0000-4000-8000-000000000002') AS ws
  FROM project_folders f),
n AS (SELECT f.*, row_number() OVER (PARTITION BY ws, name ORDER BY updated_at, id) > 1 OR EXISTS (SELECT 1 FROM projects p WHERE p.workspace_id = ws AND p.name = f.name) AS taken FROM f)
INSERT INTO projects (id, workspace_id, name, machine_id, root, rules, knowledge, role_agents, workflow_id, model, subagent_model, scan, scanned_at, updated_at)
SELECT id, ws, CASE WHEN taken THEN name || ' ' || left(id::text, 8) ELSE name END, machine_id, root, rules, knowledge, role_agents, workflow_id, model, subagent_model, scan, scanned_at, updated_at FROM n;
DROP TABLE project_folders;

CREATE INDEX projects_root ON projects (machine_id, root) WHERE root IS NOT NULL;

-- The place of a directory: the workspace whose project has the deepest folder around it,
-- and that project, if it is the only one there. No row: none, or more than one workspace.
CREATE FUNCTION amc_place(machine uuid, dir text) RETURNS TABLE (workspace_id uuid, project_id uuid) LANGUAGE sql STABLE AS $$
  WITH p AS (
    SELECT p.workspace_id AS ws, p.id, length(p.root) AS n FROM projects p JOIN workspaces w ON w.id = p.workspace_id AND w.archived_at IS NULL
    WHERE p.machine_id = machine AND p.root IS NOT NULL AND starts_with(translate(dir, '\', '/') || '/', translate(p.root, '\', '/') || '/')),
  d AS (SELECT * FROM p WHERE n = (SELECT max(n) FROM p))
  SELECT (array_agg(ws))[1], CASE WHEN count(*) = 1 THEN (array_agg(id))[1] END FROM d HAVING count(DISTINCT ws) = 1
$$;
