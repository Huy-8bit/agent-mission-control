-- What every project of a workspace has in common, and what belongs to one project.

ALTER TABLE workspaces ADD COLUMN knowledge jsonb NOT NULL DEFAULT '[]', ADD COLUMN rules text NOT NULL DEFAULT '';

-- A session belongs to the project of its repository and to those of its tasks. Several
-- projects can use one folder, and then only the task knows which one is meant.
CREATE FUNCTION amc_project_sessions(uuid) RETURNS SETOF uuid LANGUAGE sql STABLE AS $$
  SELECT s.id FROM sessions s JOIN repositories r ON r.id = s.repository_id WHERE r.project_id = $1
  UNION SELECT ts.session_id FROM task_sessions ts JOIN tasks t ON t.id = ts.task_id WHERE t.project_id = $1
$$;
