package admin

// The background half of a project deletion (REQ-EXP-055,
// Data_Export_Anonymization_Design.md §7.5). DELETE /api/v1/projects/{id} has
// taken the project out of use and recorded it in project_deletions; the
// ProjectDeleter removes the record data in short batches and finishes with the
// transaction that removes the projects row and writes project_deleted
// (REQ-AUD-038).
//
// It runs inside the Go API — no scheduler, queue or broker component
// (Project_Charter_Design.md §2.1): its state is the project_deletions table, it
// starts work only for a deletion an administrator requested, and Run resumes
// every pending deletion at startup, so one cut short by a stopped process is
// completed, never undone.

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

// RunPending completes every pending deletion and returns when none is left,
// with the first error met; a project that fails does not hold up the others.
func (d *ProjectDeleter) RunPending(ctx context.Context) error {
	ids, err := d.Store.PendingProjectDeletions(ctx)
	if err != nil {
		return err
	}
	var first error
	for _, id := range ids {
		if err := d.complete(ctx, id); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			slog.Error("project deletion failed", "project_id", id, "err", err)
			if first == nil {
				first = err
			}
		}
	}
	return first
}

// complete removes one project's record data batch by batch, then the project.
func (d *ProjectDeleter) complete(ctx context.Context, projectID int64) error {
	started := time.Now()
	size := 10
	batches := 0
	for {
		t0 := time.Now()
		_, _, more, err := d.Store.DeleteProjectBatch(ctx, projectID, size)
		if err != nil {
			return err
		}
		if !more {
			break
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
			return ctx.Err()
		case <-time.After(pause):
		}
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
