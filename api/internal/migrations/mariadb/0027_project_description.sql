-- A project's description (REQ-DB-059): optional free text, multi-line, stored as
-- given. NULL means the project has none, which is what every existing project
-- starts with. LONGTEXT like the other unbounded text (Database_Schema_Design.md §1):
-- TEXT stops at 64 KiB, and MariaDB's strict mode would refuse a longer text with an
-- internal error that SQLite, whose TEXT has no such limit, never gives.
ALTER TABLE projects ADD COLUMN IF NOT EXISTS description LONGTEXT;
