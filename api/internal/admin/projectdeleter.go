package admin

// The background half of a project deletion (REQ-EXP-055,
// Data_Export_Anonymization_Design.md §7.5). DELETE /api/v1/projects/{id} has
// taken the project out of use and recorded it in project_deletions; the
// ProjectDeleter removes the record data in short batches and finishes with the
// transaction that removes the projects row and writes project_deleted
// (REQ-AUD-038). The delete end provision (REQ-EXP-056, §7.3) runs the same way:
// POST …/end-provision has recorded the removal in project_purges, and the
// deleter removes the record data in batches and writes project_ended.
//
// It runs inside the Go API — no scheduler, queue or broker component
// (Project_Charter_Design.md §2.1): its state is the project_deletions and
// project_purges tables, it starts work only for what an administrator
// requested, and Run resumes everything pending at startup, so work cut short by
// a stopped process is completed, never undone.

import (
	"context"
	"log/slog"
	"time"

	"csms/api/internal/audit"
	"csms/api/internal/db"
)

// ProjectDeleter completes pending project deletions.
type ProjectDeleter struct {
	Store *db.Store
	Audit *audit.Writer

	// Target is the time one batch should take; the batch size adapts to it.
	Target time.Duration
	// MinPause is the least time the deleter waits between two batches. It also
	// waits at least as long as the last batch took, so other writers — SQLite
	// has one at a time — wait for one batch at most and get half the time.
	MinPause time.Duration
	// Poll is how often Run looks for pending deletions without being woken: a
	// deletion whose run failed, or one requested on another API process.
	Poll time.Duration

	wake chan struct{}
}

// NewProjectDeleter returns a deleter with the production timing.
func NewProjectDeleter(store *db.Store, aw *audit.Writer) *ProjectDeleter {
	return &ProjectDeleter{
		Store: store, Audit: aw,
		Target:   250 * time.Millisecond,
		MinPause: 50 * time.Millisecond,
		Poll:     time.Minute,
		wake:     make(chan struct{}, 1),
	}
}

// Wake tells a running Run that a deletion is pending. It never blocks; without
// a running Run it does nothing, and the deletion waits for RunPending.
func (d *ProjectDeleter) Wake() {
	if d == nil {
		return
	}
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Run completes pending deletions until ctx ends: at once — the ones a stopped
// process left — and again on every Wake and every Poll interval.
func (d *ProjectDeleter) Run(ctx context.Context) {
	tick := time.NewTicker(d.Poll)
	defer tick.Stop()
	for {
		if err := d.RunPending(ctx); err != nil && ctx.Err() == nil {
			slog.Error("project deletion failed; retrying later", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-d.wake:
		case <-tick.C:
		}
	}
}

// RunPending completes every pending end-provision removal, then every pending
// project deletion, and returns when none is left, with the first error met; a
// project that fails does not hold up the others. The removals go first: a
// project with both is then removed by its deletion without a second pass.
func (d *ProjectDeleter) RunPending(ctx context.Context) error {
	var first error
	note := func(kind string, id int64, err error) {
		slog.Error(kind+" failed", "project_id", id, "err", err)
		if first == nil {
			first = err
		}
	}
	purges, err := d.Store.PendingProjectPurges(ctx)
	if err != nil {
		return err
	}
	for _, id := range purges {
		if err := d.completePurge(ctx, id); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			note("end provision removal", id, err)
		}
	}
	ids, err := d.Store.PendingProjectDeletions(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := d.complete(ctx, id); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			note("project deletion", id, err)
		}
	}
	return first
}

// batchFunc is one batch of a pending removal (db.Store.DeleteProjectBatch or
// PurgeProjectBatch).
type batchFunc func(ctx context.Context, projectID int64, limit int) (records, values int64, more bool, err error)

// runBatches calls batch until no record is left, adapting the size to Target
// and pausing between batches (see MinPause). It returns the batches run.
func (d *ProjectDeleter) runBatches(ctx context.Context, projectID int64, batch batchFunc) (int, error) {
	size := 10
	batches := 0
	for {
		t0 := time.Now()
		_, _, more, err := batch(ctx, projectID, size)
		if err != nil {
			return batches, err
		}
		if !more {
			return batches, nil
		}
		batches++
		took := time.Since(t0)
		switch {
		case took > 2*d.Target && size > 1:
			size /= 2
		case took < d.Target/2 && size < db.MaxDeletionBatch:
			size *= 2
		}
		pause := max(d.MinPause, took)
		select {
		case <-ctx.Done():
			return batches, ctx.Err()
		case <-time.After(pause):
		}
	}
}

// completePurge removes one project's record data for the delete end provision
// (REQ-EXP-056) and writes project_ended with the counts of every batch.
func (d *ProjectDeleter) completePurge(ctx context.Context, projectID int64) error {
	started := time.Now()
	batches, err := d.runBatches(ctx, projectID, d.Store.PurgeProjectBatch)
	if err != nil {
		return err
	}
	// The audit year is provisioned here, outside the transaction: on MariaDB it
	// is DDL, which would commit the transaction midway (endprovision.go).
	if err := d.Audit.EnsureYear(ctx); err != nil {
		return err
	}
	tx, err := d.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	pp, err := d.Store.FinishProjectPurgeTx(ctx, tx, projectID)
	if err != nil {
		return err
	}
	if pp == nil {
		return nil // completed by another run, or the project was deleted
	}
	if err := d.Audit.InsertTx(ctx, tx, audit.Entry{
		EventType: audit.ProjectEnded, Source: audit.SourceUI,
		UserID: pp.RequestedBy, Email: pp.RequestedEmail, ProjectID: projectID,
		Details: map[string]any{
			"provision":        "delete",
			"records_affected": pp.RecordsDeleted,
			"values_affected":  pp.ValuesDeleted,
		},
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	slog.Info("end provision delete completed", "project_id", projectID, "records", pp.RecordsDeleted,
		"values", pp.ValuesDeleted, "batches", batches, "took", time.Since(started).Round(time.Millisecond))
	return nil
}

// complete removes one project's record data batch by batch, then the project.
func (d *ProjectDeleter) complete(ctx context.Context, projectID int64) error {
	started := time.Now()
	batches, err := d.runBatches(ctx, projectID, d.Store.DeleteProjectBatch)
	if err != nil {
		return err
	}

	// The audit yearis provisioned here, outside the transaction: on MariaDB it
	// is DDL, which would commit the transaction midway (endprovision.go).
	if err := d.Audit.EnsureYear(ctx); err != nil {
		return err
	}
	tx, err := d.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	del, err := d.Store.FinishProjectDeletionTx(ctx, tx, projectID)
	if err != nil {
		return err
	}
	if del == nil {
		return nil // completed by another run
	}
	if err := d.Audit.InsertTx(ctx, tx, audit.Entry{
		EventType: audit.ProjectDeleted, Source: audit.SourceUI,
		UserID: del.RequestedBy, Email: del.RequestedEmail, ProjectID: projectID,
		Details: map[string]any{
			"project_name":    del.ProjectName,
			"mode":            del.Mode,
			"records_deleted": del.RecordsDeleted,
			"values_deleted":  del.ValuesDeleted,
		},
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// After the commit, so no reader caches the old structure under the new
	// generation (DeleteProjectTx).
	d.Store.BumpStructureCache()
	slog.Info("project deleted", "project_id", projectID, "records", del.RecordsDeleted,
		"values", del.ValuesDeleted, "batches", batches, "took", time.Since(started).Round(time.Millisecond))
	return nil
}
