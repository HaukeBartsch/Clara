package admin

// POST /api/v1/projects/{id}/end-provision (API_Endpoints_Design.md §4.20,
// BR-009): the one-shot operator action closing a project — delete its record
// data or anonymize it in place (Data_Export_Anonymization_Design.md §7).
// is_admin only: destroying or irrevocably anonymizing clinical data exceeds
// project_admin (§7.2, REQ-AUTH-018).
//
// The provision arrives in the request body — the system holds no provision of
// its own (REQ-EXP-040, REQ-EXP-041). Execution is one-shot and audited with the
// provision and its scope (REQ-EXP-042); it is an explicit operator call, never
// a job that starts by itself (REQ-EXP-043). anonymize runs in one transaction;
// delete records the removal as pending, answers 202, and the ProjectDeleter
// removes the data in batches and writes project_ended (REQ-EXP-056).

import (
	"database/sql"
	"net/http"

	"csms/api/internal/audit"
)

func (h *Handler) registerEndProvision(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/projects/{id}/end-provision", h.endProvision)
}

func (h *Handler) endProvision(w http.ResponseWriter, r *http.Request) {
	u, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	projectID, ok := pathID(r, "id")
	if !ok {
		errNotFound(w)
		return
	}
	var body struct {
		Provision string `json:"provision"`
	}
	if err := decodeBody(r, &body); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if body.Provision != "delete" && body.Provision != "anonymize" {
		errBadRequest(w, `provision must be "delete" or "anonymize"`)
		return
	}
	ctx := r.Context()

	p, err := h.Store.GetProject(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if p == nil {
		errNotFound(w)
		return
	}

	tx, err := h.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		errInternal(w)
		return
	}
	defer tx.Rollback()

	// One-shot: the project_ended audit event is the idempotency state (§7.2)
	// — a second execution conflicts. The stable name covers every year
	// partition (audit design §6).
	//
	// No EnsureYear call here, and none may be added: provisioning the audit year
	// belongs before every handler transaction (httpapi.rolloverGuard), because on
	// MariaDB that check is `ALTER TABLE … ADD PARTITION` and DDL commits
	// implicitly — issued from inside this transaction it would end it midway and
	// silently break the all-or-nothing rule of §7.2 (REQ-AUD-003). The year
	// exists because the guard provisioned it on this very request; if a year were
	// somehow missing, the query below fails and names the rollover, which is what
	// the guard's contract promises instead of a half-applied provision.
	var done int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM audit_events WHERE project_id = ? AND event_type = ?`,
		projectID, audit.ProjectEnded).Scan(&done); err != nil {
		errInternal(w)
		return
	}
	// A delete still being carried out has executed too: project_ended follows
	// only when its background removal completes (REQ-EXP-056).
	pending, err := h.Store.ProjectPurgePendingTx(ctx, tx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if done > 0 || pending {
		errConflict(w, "the end-of-project provision has already been executed for this project")
		return
	}

	if body.Provision == "delete" {
		h.startProvisionDelete(w, r, tx, u.ID, u.Email, projectID)
		return
	}

	// anonymize — the de-identified pipeline in place (§7.4), one transaction.
	records, values, err := h.Data.AnonymizeProjectTx(ctx, tx, projectID)
	if err != nil {
		errInternal(w)
		return
	}

	// Same transaction as the data change — no partial state on failure (§7.2).
	if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
		EventType: audit.ProjectEnded, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, ProjectID: projectID,
		Details: map[string]any{
			"provision":        body.Provision,
			"records_affected": records,
			"values_affected":  values,
		},
	}); err != nil {
		errInternal(w)
		return
	}
	if err := tx.Commit(); err != nil {
		errInternal(w)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"provision":        body.Provision,
		"records_affected": records,
		"values_affected":  values,
	})
}

// startProvisionDelete records the delete provision's removal as pending (§7.3,
// REQ-EXP-056) in tx with its project_end_started entry (REQ-AUD-041), commits,
// and answers 202: from here the project's record data answers 409 until the
// ProjectDeleter has removed it and written project_ended.
func (h *Handler) startProvisionDelete(w http.ResponseWriter, r *http.Request, tx *sql.Tx, userID int64, email string, projectID int64) {
	ctx := r.Context()
	records, err := h.Store.StartProjectPurgeTx(ctx, tx, projectID, userID, email)
	if err != nil {
		errInternal(w)
		return
	}
	if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
		EventType: audit.ProjectEndStarted, Source: audit.SourceUI,
		UserID: userID, Email: email, ProjectID: projectID,
		Details: map[string]any{"provision": "delete", "records": records},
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
		"provision": "delete",
		"status":    "deleting",
		"records":   records,
	})
}
