package db

// --- project deletion in the background (REQ-EXP-055, REQ-DB-060) ---
//
// DELETE /api/v1/projects/{id} used to remove a project in one transaction. That
// transaction's time grows with the stored values (about 6–9 µs each on SQLite),
// so a large project held the write lock for minutes and outlived the web layer's
// API timeout, whose cancellation rolled it back. The deletion now has three
// steps, each its own short transaction:
//
//  1. StartProjectDeletionTx — records the deletion as pending, gives the name
//     up and drops the memberships, so the project is out of use at once (the
//     caller writes project_deletion_started in the same transaction);
//  2. DeleteProjectBatch, repeated — removes the data plane of a few records
//     and adds what it removed to the pending row's counts;
//  3. FinishProjectDeletionTx — removes whatever is left and the projects row
//     (the caller writes project_deleted in the same transaction).
//
// Every step is idempotent, so a deletion cut short by a stopped process is
// simply run again from step 2 (PendingProjectDeletions).

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
)

// notDeleting is appended to every read that resolves or lists projects: a
// project with a pending deletion is out of use (REQ-DB-060).
const notDeleting = ` AND NOT EXISTS (SELECT 1 FROM project_deletions pd WHERE pd.project_id = projects.id)`

// MaxDeletionBatch caps the records one batch removes. It keeps the IN list well
// inside every driver's placeholder limit.
const MaxDeletionBatch = 500

// ProjectDeletion is one pending deletion: what the final project_deleted entry
// needs once the project itself is out of use (REQ-AUD-038).
type ProjectDeletion struct {
	ProjectID      int64
	ProjectName    string // the name at the request
	Mode           string // the mode at the request
	RequestedBy    int64  // 0 = unset
	RequestedEmail string
	RequestedAt    string // DATETIME UTC "YYYY-MM-DD HH:MM:SS"
	RecordsDeleted int64  // record_entities rows removed so far
	ValuesDeleted  int64  // data rows removed so far
}

// deletionPlaceholder is the name a project carries while its deletion is
// pending: its own name is free at once, the UNIQUE key still holds, and the
// control character is nothing a form produces.
func deletionPlaceholder(id int64) string {
	return "\x1fdeleted:" + strconv.FormatInt(id, 10)
}

// StartProjectDeletionTx takes project p out of use inside the caller's
// transaction (REQ-EXP-055): it records the pending deletion with the project's
// name and mode and the requesting administrator, replaces the name by a
// placeholder and deletes the project's memberships with their tokens. It
// returns the project's record count at this moment. p must have been read in
// tx (GetProjectTx), which also tells the caller the project is not already
// pending.
func (s *Store) StartProjectDeletionTx(ctx context.Context, tx *sql.Tx, p *Project, userID int64, email string) (records int64, err error) {
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM record_entities WHERE project_id = ?`, p.ID).Scan(&records); err != nil {
		return 0, err
	}
	var by any
	if userID != 0 {
		by = userID
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO project_deletions (project_id, project_name, mode, requested_by, requested_email, requested_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		p.ID, p.ProjectName, p.Mode, by, email, nowUTC()); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE projects SET project_name = ? WHERE id = ?`, deletionPlaceholder(p.ID), p.ID); err != nil {
		return 0, err
	}
	// The memberships go now rather than with the projects row: their tokens stop
	// working, and no member's project list can name the project, whatever path
	// reads it. dag_memberships follow through their cascade.
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_projects WHERE project_id = ?`, p.ID); err != nil {
		return 0, err
	}
	return records, nil
}

// PendingProjectDeletions lists the projects whose deletion is pending, oldest
// request first.
func (s *Store) PendingProjectDeletions(ctx context.Context) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT project_id FROM project_deletions ORDER BY requested_at, project_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// GetProjectDeletionTx reads a pending deletion inside tx; nil when the project
// has none (never requested, or already completed).
func (s *Store) GetProjectDeletionTx(ctx context.Context, tx *sql.Tx, projectID int64) (*ProjectDeletion, error) {
	var (
		d    ProjectDeletion
		by   sql.NullInt64
		when any
	)
	err := tx.QueryRowContext(ctx,
		`SELECT project_id, project_name, mode, requested_by, requested_email, requested_at,
		        records_deleted, values_deleted
		   FROM project_deletions WHERE project_id = ?`, projectID).Scan(
		&d.ProjectID, &d.ProjectName, &d.Mode, &by, &d.RequestedEmail, &when,
		&d.RecordsDeleted, &d.ValuesDeleted)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d.RequestedBy = by.Int64
	if v, ok := datetimeString(when); ok {
		d.RequestedAt = v
	}
	return &d, nil
}

// dataPlaneTables are the §7.3 tables keyed by (project_id, record_id), in the
// order PurgeProjectDataTx clears them: the dependants first, the entities last.
var dataPlaneTables = []string{"survey_links", "anon_offsets", "instrument_completion", "data", "record_entities"}

// DeleteProjectBatch removes the data plane of up to limit records of a project
// whose deletion is pending, in a transaction of its own, and adds the removed
// counts to the pending row. The records come from record_entities first and,
// once that is empty, from data (values stored without an entity). more is false
// when no record is left — or when the project has no pending deletion, in which
// case nothing is touched: this never deletes data of a project in use.
func (s *Store) DeleteProjectBatch(ctx context.Context, projectID int64, limit int) (records, values int64, more bool, err error) {
	return s.removeRecordBatch(ctx, "project_deletions", projectID, limit)
}

// removeRecordBatch is one batch of a pending removal: pending names the table
// holding it (project_deletions or project_purges), whose row must exist and
// receives the counts.
func (s *Store) removeRecordBatch(ctx context.Context, pending string, projectID int64, limit int) (records, values int64, more bool, err error) {
	if limit < 1 {
		limit = 1
	}
	if limit > MaxDeletionBatch {
		limit = MaxDeletionBatch
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, false, err
	}
	defer tx.Rollback()

	var rows int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM `+pending+` WHERE project_id = ?`, projectID).Scan(&rows); err != nil {
		return 0, 0, false, err
	}
	if rows == 0 {
		return 0, 0, false, nil
	}

	ids, err := recordIDs(ctx, tx,
		`SELECT record_id FROM record_entities WHERE project_id = ? ORDER BY record_id LIMIT ?`, projectID, limit)
	if err != nil {
		return 0, 0, false, err
	}
	if len(ids) == 0 {
		if ids, err = recordIDs(ctx, tx,
			`SELECT DISTINCT record_id FROM data WHERE project_id = ? ORDER BY record_id LIMIT ?`, projectID, limit); err != nil {
			return 0, 0, false, err
		}
	}
	if len(ids) == 0 {
		return 0, 0, false, nil
	}

	in := "(" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")"
	args := make([]any, 0, len(ids)+1)
	args = append(args, projectID)
	for _, id := range ids {
		args = append(args, id)
	}
	for _, table := range dataPlaneTables {
		res, err := tx.ExecContext(ctx,
			`DELETE FROM `+table+` WHERE project_id = ? AND record_id IN `+in, args...)
		if err != nil {
			return 0, 0, false, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, 0, false, err
		}
		switch table {
		case "data":
			values = n
		case "record_entities":
			records = n
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE `+pending+` SET records_deleted = records_deleted + ?, values_deleted = values_deleted + ?
		  WHERE project_id = ?`, records, values, projectID); err != nil {
		return 0, 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, false, err
	}
	return records, values, true, nil
}

func recordIDs(ctx context.Context, tx *sql.Tx, q string, projectID int64, limit int) ([]string, error) {
	rows, err := tx.QueryContext(ctx, q, projectID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// FinishProjectDeletionTx completes a pending deletion inside the caller's
// transaction: it removes whatever of the data plane the batches did not reach
// (rows keyed by a record that is in no other table), then the projects row,
// whose ON DELETE CASCADE foreign keys take structure, roles, data access
// groups, the staging set and the pending row (Database_Schema_Design.md §4).
// It returns the pending row with the counts of the whole deletion, for the
// project_deleted entry the caller writes in the same transaction — or nil when
// the project has no pending deletion (completed by another run).
//
// The structure generation is the caller's to advance after the commit.
func (s *Store) FinishProjectDeletionTx(ctx context.Context, tx *sql.Tx, projectID int64) (*ProjectDeletion, error) {
	d, err := s.GetProjectDeletionTx(ctx, tx, projectID)
	if err != nil || d == nil {
		return nil, err
	}
	records, values, err := sweepDataPlaneTx(ctx, tx, projectID)
	if err != nil {
		return nil, err
	}
	d.RecordsDeleted += records
	d.ValuesDeleted += values
	res, err := tx.ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, projectID)
	if err != nil {
		return nil, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		return nil, nil // cannot happen while the pending row's foreign key holds
	}
	return d, nil
}

// sweepDataPlaneTx deletes every data-plane row the project still has — what the
// batches did not reach — and reports the record_entities and data rows removed.
func sweepDataPlaneTx(ctx context.Context, tx *sql.Tx, projectID int64) (records, values int64, err error) {
	for _, table := range dataPlaneTables {
		res, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE project_id = ?`, projectID)
		if err != nil {
			return 0, 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, 0, err
		}
		switch table {
		case "data":
			values = n
		case "record_entities":
			records = n
		}
	}
	return records, values, nil
}

// --- end provision delete in the background (REQ-EXP-056, REQ-DB-061) ---
//
// The same three steps for the delete provision, which keeps the project:
// StartProjectPurgeTx records the removal as pending (the caller writes
// project_end_started), PurgeProjectBatch removes a few records at a time, and
// FinishProjectPurgeTx removes the rest and ends the pending state (the caller
// writes project_ended). While pending, the project's record data is closed
// (ProjectDataPurging).

// ProjectPurge is one pending end-provision removal.
type ProjectPurge struct {
	ProjectID      int64
	RequestedBy    int64 // 0 = unset
	RequestedEmail string
	RequestedAt    string
	RecordsDeleted int64
	ValuesDeleted  int64
}

// StartProjectPurgeTx records the delete provision's removal as pending inside
// the caller's transaction and returns the project's record count at this moment.
func (s *Store) StartProjectPurgeTx(ctx context.Context, tx *sql.Tx, projectID, userID int64, email string) (records int64, err error) {
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM record_entities WHERE project_id = ?`, projectID).Scan(&records); err != nil {
		return 0, err
	}
	var by any
	if userID != 0 {
		by = userID
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO project_purges (project_id, requested_by, requested_email, requested_at) VALUES (?, ?, ?, ?)`,
		projectID, by, email, nowUTC()); err != nil {
		return 0, err
	}
	return records, nil
}

// ProjectPurgePendingTx reports, inside tx, whether the project's delete
// provision is still being carried out — part of the one-shot state.
func (s *Store) ProjectPurgePendingTx(ctx context.Context, tx *sql.Tx, projectID int64) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM project_purges WHERE project_id = ?`, projectID).Scan(&n)
	return n > 0, err
}

// ProjectDataPurging reports whether the project's record data is closed because
// the delete provision is removing it (REQ-EXP-056).
func (s *Store) ProjectDataPurging(ctx context.Context, projectID int64) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM project_purges WHERE project_id = ?`, projectID).Scan(&n)
	return n > 0, err
}

// PendingProjectPurges lists the projects whose removal is pending, oldest first.
func (s *Store) PendingProjectPurges(ctx context.Context) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT project_id FROM project_purges ORDER BY requested_at, project_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// PurgeProjectBatch is DeleteProjectBatch for a pending end-provision removal:
// nothing is touched unless the project has a project_purges row.
func (s *Store) PurgeProjectBatch(ctx context.Context, projectID int64, limit int) (records, values int64, more bool, err error) {
	return s.removeRecordBatch(ctx, "project_purges", projectID, limit)
}

// FinishProjectPurgeTx completes a pending removal inside the caller's
// transaction: it deletes what the batches did not reach and the project_purges
// row, and returns the row with the counts of the whole removal — or nil when
// none is pending (completed by another run, or the project was deleted).
func (s *Store) FinishProjectPurgeTx(ctx context.Context, tx *sql.Tx, projectID int64) (*ProjectPurge, error) {
	var (
		p    ProjectPurge
		by   sql.NullInt64
		when any
	)
	err := tx.QueryRowContext(ctx,
		`SELECT project_id, requested_by, requested_email, requested_at, records_deleted, values_deleted
		   FROM project_purges WHERE project_id = ?`, projectID).Scan(
		&p.ProjectID, &by, &p.RequestedEmail, &when, &p.RecordsDeleted, &p.ValuesDeleted)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.RequestedBy = by.Int64
	if v, ok := datetimeString(when); ok {
		p.RequestedAt = v
	}
	records, values, err := sweepDataPlaneTx(ctx, tx, projectID)
	if err != nil {
		return nil, err
	}
	p.RecordsDeleted += records
	p.ValuesDeleted += values
	if _, err := tx.ExecContext(ctx, `DELETE FROM project_purges WHERE project_id = ?`, projectID); err != nil {
		return nil, err
	}
	return &p, nil
}
