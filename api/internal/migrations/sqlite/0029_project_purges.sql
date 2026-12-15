-- Pending end-provision removals (REQ-DB-061, REQ-EXP-056): the delete provision
-- records the removal here and the Go API removes the project's record data in
-- batches, deleting this row in the transaction that writes project_ended. While
-- the row exists the project's record data answers 409. A row left by a stopped
-- process is resumed at startup; a deleted project takes the row with it.
--
-- requested_by has no foreign key: like the audit entries, it keeps the id.
CREATE TABLE IF NOT EXISTS project_purges (
    project_id      INTEGER PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    requested_by    INTEGER,
    requested_email TEXT NOT NULL,
    requested_at    TEXT NOT NULL,              -- UTC "YYYY-MM-DD HH:MM:SS"
    records_deleted INTEGER NOT NULL DEFAULT 0,
    values_deleted  INTEGER NOT NULL DEFAULT 0
);
