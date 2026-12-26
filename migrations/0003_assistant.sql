-- A conversation with the assistant is a task of its own kind. It stays out of the
-- lists and counts of the work.
ALTER TABLE tasks ADD COLUMN assistant boolean NOT NULL DEFAULT false;
CREATE INDEX tasks_assistant ON tasks (last_activity_at DESC) WHERE assistant;
