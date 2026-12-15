-- Pending project deletions (REQ-DB-060, REQ-EXP-055): DELETE /api/v1/projects/{id}
-- takes the project out of use in one short transaction and records it here; the Go
-- API then removes the record data in batches and finishes by deleting the projects
-- row, whose cascade takes this row. A row left by a stopped process is resumed at
-- startup. The row keeps what the final project_deleted entry needs (REQ-AUD-038):
-- the name and mode at the request — projects.project_name holds a placeholder from
-- then on — the requesting administrator, and the counts removed so far.
--
-- requested_by has no foreign key: like the audit entries, it keeps the id even if
-- the account goes before the deletion completes.
CREATE TABLE IF NOT EXISTS project_deletions (
    project_id      INTEGER NOT NULL,           -- same type as projects.id (FK)
    project_name    VARCHAR(255) NOT NULL,
    mode            VARCHAR(16) NOT NULL,
    requested_by    INTEGER,
    requested_email VARCHAR(255) NOT NULL,
    requested_at    DATETIME NOT NULL,          -- UTC
    records_deleted BIGINT NOT NULL DEFAULT 0,
    values_deleted  BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (project_id),
    CONSTRAINT fk_project_deletions_project FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
) ENGINE=InnoDB;
