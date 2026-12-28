-- Uploads and exports of any size. The work can take longer than a request, so the record is
-- there from the beginning and says how far it is.
ALTER TABLE knowledge_files
  ADD COLUMN state text NOT NULL DEFAULT 'READY' CHECK (state IN ('WORKING', 'READY', 'FAILED')),
  ADD COLUMN done_files bigint NOT NULL DEFAULT 0,
  ADD COLUMN done_bytes bigint NOT NULL DEFAULT 0,
  ADD COLUMN total_bytes bigint, -- not known at first, and never for an export
  ADD COLUMN error text,
  ADD COLUMN plan text;          -- the digest of the preview that the rows of part plan are from

-- unsearched: documents that were not searched for secrets to their end, or not at all.
-- searching: some of them only wait for their turn on the machine.
ALTER TABLE knowledge_checks
  ADD COLUMN unsearched int NOT NULL DEFAULT 0,
  ADD COLUMN searching boolean NOT NULL DEFAULT false;

-- How many files a change has, and how many of them the machine has looked at.
ALTER TABLE knowledge_changes
  ADD COLUMN files int, -- not known for older ones
  ADD COLUMN done_files int NOT NULL DEFAULT 0;

-- What is in them, one row for each file. meta names only the first ones.
CREATE TABLE knowledge_file_rows (
  file_id uuid NOT NULL REFERENCES knowledge_files ON DELETE CASCADE,
  part text NOT NULL CHECK (part IN ('files', 'excluded', 'plan')),
  n int NOT NULL, -- from 1
  path text NOT NULL,
  to_path text,
  action text,
  reason text,
  detail text,
  bytes bigint,
  unscanned boolean,
  PRIMARY KEY (file_id, part, n)
);

INSERT INTO knowledge_file_rows (file_id, part, n, path, bytes, unscanned)
SELECT f.id, 'files', x.n, x.v ->> 'path', (x.v ->> 'bytes')::bigint, (x.v ->> 'unscanned')::boolean
FROM knowledge_files f, jsonb_array_elements(f.meta -> 'files') WITH ORDINALITY AS x (v, n) WHERE jsonb_typeof(f.meta -> 'files') = 'array';
INSERT INTO knowledge_file_rows (file_id, part, n, path, reason, detail)
SELECT f.id, 'excluded', x.n, x.v ->> 'path', x.v ->> 'reason', x.v ->> 'detail'
FROM knowledge_files f, jsonb_array_elements(f.meta -> 'excluded') WITH ORDINALITY AS x (v, n) WHERE jsonb_typeof(f.meta -> 'excluded') = 'array';
