package admin

// DELETE /api/v1/projects/{id} (API_Endpoints_Design.md §4.20, REQ-API-187,
// REQ-EXP-044/055): removes the whole project — structure, roles, memberships
// and their tokens, data access groups, an open staging set and every stored
// record value — in any mode. is_admin only, like the end provision beside it
// (Data_Export_Anonymization_Design.md §7.5).
//
// The call takes the project out of use in one short transaction with its
// project_deletion_started entry and answers 202; the ProjectDeleter removes the
// record data in batches and writes project_deleted when it removes the projects
// row. The audit trail stays under the deleted id, which no later project
// receives (REQ-DB-055).

import (
	"net/http"

	"csms/api/internal/audit"
)

func (h *Handler) registerProjectDelete(mux *http.ServeMux) {
	mux.HandleFunc("DELETE /api/v1/projects/{id}", h.deleteProject)
}

func (h *Handler) deleteProject(w http.ResponseWriter, r *http.Request) {
	u, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	projectID, ok := pathID(r, "id")
	if !ok {
		errNotFound(w)
		return
	}
	ctx := r.Context()

	// Every read below is on the transaction: taking the project out of use, the
	// facts its audit entry records and the entry itself are one unit
	// (REQ-AUD-003). The audit year is provisioned before the handler runs
	// (httpapi.rolloverGuard) — see endprovision.go for why no EnsureYear call may
	// appear in here.
	tx, err := h.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		errInternal(w)
		return
	}
	defer tx.Rollback()

	// A project whose deletion is already pending reads as absent, so a second
	// call answers 404 like one after the deletion has completed.
	p, err := h.Store.GetProjectTx(ctx, tx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if p == nil {
		errNotFound(w)
		return
	}

	records, err := h.Store.StartProjectDeletionTx(ctx, tx, p, u.ID, u.Email)
	if err != nil {
		errInternal(w)
		return
	}

	// The entry names the project, never a stored value (REQ-AUD-040); the project
	// column keeps the id, under which project_deleted follows (REQ-AUD-038).
	if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
		EventType: audit.ProjectDeletionStarted, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, ProjectID: projectID,
		Details: map[string]any{
			"project_name": p.ProjectName,
			"mode":         p.Mode,
			"records":      records,
		},
	}); err != nil {
		errInternal(w)
		return
	}
	if err := tx.Commit(); err != nil {
		errInternal(w)
		return
	}
	h.Deleter.Wake()

	writeJSON(w, http.StatusAccepted, map[string]any{
		"project_id":   projectID,
		"project_name": p.ProjectName,
		"status":       "deleting",
		"records":      records,
	})
}
