-- A project's description (REQ-DB-059): optional free text, multi-line, stored as
-- given. NULL means the project has none, which is what every existing project
-- starts with.
ALTER TABLE projects ADD COLUMN description TEXT;
