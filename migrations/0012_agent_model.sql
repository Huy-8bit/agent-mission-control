-- The model that an agent really runs on.

-- When the model was reported, so that events in any order give the same result.
ALTER TABLE agents ADD COLUMN model_at timestamptz NOT NULL DEFAULT '-infinity';

-- Finds the newest message of an agent without reading all of them.
CREATE INDEX usage_agent_model ON usage_records (agent_id, at DESC, key DESC) INCLUDE (model) WHERE scope = 'message' AND model IS NOT NULL;

-- Only model changes. The rule, from the strongest fact to the weakest:
--  1. The model of the newest message of this agent. An agent that changed its model shows the
--     one that answered last; usage_records keeps the others. Records of a whole run are left
--     out, because their model can be the one that was asked for.
--  2. What the provider reported about this agent. "inherit" is a wish and no model.
--  3. For the main agent only, the model of its session. A sub-agent can run on another one,
--     so without 1 and 2 its model is unknown and stays NULL.
CREATE OR REPLACE VIEW v_agents AS
SELECT a.id, a.external_id, a.session_id, a.parent_agent_id, (a.is_main OR a.parent_agent_id IS NOT NULL) AS parent_known,
  a.is_main, a.name, a.agent_type, a.role, a.description,
  coalesce(a.task_id, (SELECT coalesce(t.merged_into, t.id) FROM task_sessions ts JOIN tasks t ON t.id = ts.task_id
     WHERE ts.session_id = a.session_id ORDER BY (t.origin = 'inferred'), ts.created_at LIMIT 1)) AS task_id,
  s.provider, s.simulated,
  coalesce((SELECT u.model FROM usage_records u WHERE u.agent_id = a.id AND u.scope = 'message' AND u.model IS NOT NULL
     ORDER BY u.at DESC, u.key DESC LIMIT 1), nullif(a.model, 'inherit'), CASE WHEN a.is_main THEN s.model END) AS model,
  a.status, a.status_basis, a.activity, a.started_at, a.ended_at, a.last_activity_at,
  (SELECT count(*) FROM tool_calls t WHERE t.agent_id = a.id) AS tool_call_count,
  (SELECT count(*) FROM tool_calls t WHERE t.agent_id = a.id AND t.status = 'FAILED') AS error_count,
  (SELECT count(DISTINCT path) FROM file_changes f WHERE f.agent_id = a.id AND f.change = 'read') AS files_read,
  (SELECT count(DISTINCT path) FROM file_changes f WHERE f.agent_id = a.id AND f.change <> 'read') AS files_modified,
  a.result, a.error,
  (SELECT to_jsonb(u) - 'session_id' - 'agent_id' FROM v_usage u WHERE u.agent_id = a.id AND u.session_id = a.session_id) AS usage
FROM agents a JOIN sessions s ON s.id = a.session_id;
