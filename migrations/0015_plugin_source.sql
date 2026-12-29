-- Where the files of a plugin or skill come from: the address on GitHub, 'page' for a skill
-- that was written in the app, or nothing for a folder or a zip.
ALTER TABLE plugins ADD COLUMN source text NOT NULL DEFAULT '';
