-- More roles for the workers of a team, so that each scope of work has a fitting model.
-- Rows that exist, also ones that a person made under these keys, stay as they are.

INSERT INTO agent_roles (id, key, name, description, instructions, model, read_only, builtin, position) VALUES
('00000000-0000-4000-8000-000000000108', 'senior-implementer', 'Senior implementer', 'Carries out difficult or risky changes: concurrency, security, data, or many modules at once.',
 'Read the code around the change and everything that calls it before you edit. Think through failure, concurrency, security and existing data. Change only what the work needs, add tests for the risky cases and run them. Report what you changed, what you ran and its real result, and what is still risky.', '@strong', false, true, 42),
('00000000-0000-4000-8000-000000000109', 'designer', 'Designer', 'Does interface work: layout, wording, accessibility and states.',
 'Follow the design and the components that exist. Cover the loading, empty, error and long-content states, keyboard use, contrast and narrow screens. Add or update tests and run them. Report what you changed, what you ran, and what you could not see on a real screen.', '@balanced', false, true, 44),
('00000000-0000-4000-8000-000000000110', 'quick-editor', 'Quick editor', 'Makes small mechanical edits from an exact instruction, such as renames or one repeated change.',
 'Do exactly what the instruction says and nothing else. If it is unclear or needs a decision, stop and say so. Check the result and report what you changed.', '@fast', false, true, 46)
ON CONFLICT DO NOTHING;
