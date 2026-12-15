package admin

// End-of-project provision (§4.20, BR-009, Data_Export_Anonymization_Design
// §7): the two branches and their counts, one-shot enforcement through the
// project_ended audit event and a pending delete, is_admin gating,
// same-transaction atomicity for anonymize, and the background removal of
// delete with the project's record data closed meanwhile (REQ-EXP-056).

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"csms/api/internal/audit"
)

func TestEndProvisionDelete(t *testing.T) {
	f := newExportFixture(t)
	admin := f.e.mustAdmin("admin@example.org")
	// A completion mark is record data too (§7.3): left behind, it would show on
	// a later record given the same id.
	tx, err := f.e.Store.DB.Begin()
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := f.e.Store.SetInstrumentCompletionTx(context.Background(), tx, f.pid, "REC-001",
		f.evBaseline, f.demoID, 1, "finished", admin.ID); err != nil {
		t.Fatalf("seed completion: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	path := "/api/v1/projects/" + itoa(f.pid)
	rec := f.e.do(http.MethodPost, path+"/end-provision", map[string]string{"provision": "delete"}, admin)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("delete = %d %s, want 202", rec.Code, rec.Body.String())
	}
	var out map[string]any
	f.e.decode(rec, &out)
	if out["provision"] != "delete" || out["status"] != "deleting" || out["records"] != float64(2) {
		t.Fatalf("body = %s, want provision delete, status deleting, 2 records", rec.Body.String())
	}

	// Pending: the request is logged, the data is still stored but closed, the
	// project stays administrable, and a second execution conflicts.
	_, started := f.lastAudit(t, audit.ProjectEndStarted)
	if started["provision"] != "delete" || started["records"] != float64(2) {
		t.Errorf("project_end_started details = %v, want the provision and the record count", started)
	}
	if n := countWhere(t, f.e.Store, `SELECT COUNT(*) FROM data WHERE project_id = ?`, f.pid); n != 14 {
		t.Errorf("data rows right after the request = %d, want the 14 still stored", n)
	}
	for _, route := range []string{"/export", "/export/odm", "/record-status", "/completeness", "/records/REC-001/history"} {
		if rec := f.e.do(http.MethodGet, path+route, nil, admin); rec.Code != http.StatusConflict ||
			!strings.Contains(rec.Body.String(), "being deleted") {
			t.Errorf("GET %s while pending = %d %s, want 409", route, rec.Code, rec.Body.String())
		}
	}
	for _, route := range []string{"", "/arms", "/instruments", "/users"} {
		if rec := f.e.do(http.MethodGet, path+route, nil, admin); rec.Code != http.StatusOK {
			t.Errorf("GET %s while pending = %d, want 200 — the project stays administrable", route, rec.Code)
		}
	}
	if rec := f.e.do(http.MethodGet, path+"/export/odm?odm_content=project_only", nil, admin); rec.Code != http.StatusOK {
		t.Errorf("ODM design-only export while pending = %d, want 200", rec.Code)
	}
	if rec := f.e.do(http.MethodPost, path+"/end-provision", map[string]string{"provision": "delete"}, admin); rec.Code != http.StatusConflict {
		t.Errorf("second execution while pending = %d, want 409", rec.Code)
	}
	if n := countWhere(t, f.e.Store, `SELECT COUNT(*) FROM audit_events WHERE event_type = ?`, audit.ProjectEnded); n != 0 {
		t.Errorf("project_ended written before the removal completed")
	}

	ctx := context.Background()
	if err := f.e.Handler.Deleter.RunPending(ctx); err != nil {
		t.Fatalf("RunPending: %v", err)
	}
	for _, q := range []string{
		`SELECT COUNT(*) FROM data`, `SELECT COUNT(*) FROM record_entities`,
		`SELECT COUNT(*) FROM survey_links`, `SELECT COUNT(*) FROM anon_offsets`,
		`SELECT COUNT(*) FROM instrument_completion`,
	} {
		var n int
		if err := f.e.Store.DB.QueryRow(q).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s = %d (err %v), want 0 — the data plane is emptied", q, n, err)
		}
	}
	// Metadata and structure survive: the project stays administrable (§7.3).
	if p, err := f.e.Store.GetProject(ctx, f.pid); err != nil || p == nil {
		t.Errorf("project kept = %v (%v), want it intact", p, err)
	}
	if arms, err := f.e.Store.ListArms(ctx, f.pid); err != nil || len(arms) != 2 {
		t.Errorf("arms = %v (%v), want both kept", arms, err)
	}

	_, d := f.lastAudit(t, audit.ProjectEnded)
	if d["provision"] != "delete" || d["records_affected"] != float64(2) || d["values_affected"] != float64(14) {
		t.Errorf("audit details = %v, want the provision and the counts", d)
	}
	var actor int64
	if err := f.e.Store.DB.QueryRow(`SELECT user_id FROM audit_events WHERE event_type = ?`,
		audit.ProjectEnded).Scan(&actor); err != nil || actor != admin.ID {
		t.Errorf("project_ended user_id = %d (%v), want the requesting administrator", actor, err)
	}
	if n := countWhere(t, f.e.Store, `SELECT COUNT(*) FROM project_purges`); n != 0 {
		t.Errorf("project_purges rows after completion = %d, want 0", n)
	}
	// The data routes are open again, on an empty data set.
	if rec := f.e.do(http.MethodGet, path+"/record-status", nil, admin); rec.Code != http.StatusOK {
		t.Errorf("GET /record-status after completion = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// One-shot: the audit event is the idempotency state (§7.2).
	rec = f.e.do(http.MethodPost, "/api/v1/projects/"+itoa(f.pid)+"/end-provision",
		map[string]string{"provision": "anonymize"}, admin)
	if rec.Code != http.StatusConflict || decodeError(t, rec) != "conflict" {
		t.Errorf("second execution = %d %s, want 409 conflict", rec.Code, rec.Body.String())
	}
	var n int
	f.e.Store.DB.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE event_type = ?`, audit.ProjectEnded).Scan(&n)
	if n != 1 {
		t.Errorf("project_ended rows = %d, want exactly 1", n)
	}
}

func TestEndProvisionAnonymize(t *testing.T) {
	f := newExportFixture(t)
	admin := f.e.mustAdmin("admin@example.org")

	rec := f.e.do(http.MethodPost, "/api/v1/projects/"+itoa(f.pid)+"/end-provision",
		map[string]string{"provision": "anonymize"}, admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("anonymize = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var out map[string]any
	f.e.decode(rec, &out)
	// Six values change per record: identifier and email cleared, secret
	// hashed, the unapproved free-text fields (age, notes) cleared,
	// visit_date shifted.
	if out["provision"] != "anonymize" || out["records_affected"] != float64(2) || out["values_affected"] != float64(12) {
		t.Fatalf("body = %s, want 2 records and 10 values affected", rec.Body.String())
	}

	want := map[string]string{} // field -> value for REC-001 after the rewrite
	rows, err := f.e.Store.DB.Query(
		`SELECT field_name, value FROM data WHERE record_id = 'REC-001'`)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatalf("scan: %v", err)
		}
		want[k] = v
	}
	if want["record_id"] != "" || want["contact_email"] != "" {
		t.Errorf("direct identifiers = %q/%q, want both cleared (§7.4)", want["record_id"], want["contact_email"])
	}
	if want["notes"] != "" || want["age"] != "" {
		t.Errorf("free text = %q/%q, want unapproved free text cleared", want["notes"], want["age"])
	}
	if !isHash(want["secret"]) {
		t.Errorf("secret = %q, want the §5.1 hash", want["secret"])
	}
	if v := want["visit_date"]; v == "" || v == "2026-05-04" || len(v) != 10 {
		t.Errorf("visit_date = %q, want the shifted date", v)
	}

	// Every later read returns the anonymized form (§7.4): an export_full
	// by the admin shows the rewritten values, not the originals.
	rec = f.e.do(http.MethodGet, f.path(""), nil, admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("export after anonymize = %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "very private") || strings.Contains(body, "participant@example.org") {
		t.Errorf("export still carries pre-anonymization values: %s", body)
	}

	_, d := f.lastAudit(t, audit.ProjectEnded)
	if d["provision"] != "anonymize" || d["values_affected"] != float64(12) {
		t.Errorf("audit details = %v, want the anonymize provision and counts", d)
	}

	// One-shot in both directions.
	rec = f.e.do(http.MethodPost, "/api/v1/projects/"+itoa(f.pid)+"/end-provision",
		map[string]string{"provision": "delete"}, admin)
	if rec.Code != http.StatusConflict {
		t.Errorf("second execution = %d, want 409", rec.Code)
	}
}

func TestEndProvisionGating(t *testing.T) {
	f := newExportFixture(t)
	member := f.member(t, "member@example.org", 0) // role-less member, not is_admin
	admin := f.e.mustAdmin("admin@example.org")
	path := "/api/v1/projects/" + itoa(f.pid) + "/end-provision"

	rec := f.e.do(http.MethodPost, path, map[string]string{"provision": "delete"}, member)
	if rec.Code != http.StatusForbidden || decodeError(t, rec) != "forbidden" {
		t.Errorf("non-admin = %d %s, want 403 forbidden", rec.Code, rec.Body.String())
	}
	rec = f.e.do(http.MethodPost, path, map[string]string{"provision": "purge"}, admin)
	if rec.Code != http.StatusBadRequest || decodeError(t, rec) != "invalid_request" {
		t.Errorf("bad provision = %d %s, want 400 invalid_request", rec.Code, rec.Body.String())
	}
	rec = f.e.do(http.MethodPost, "/api/v1/projects/9999/end-provision",
		map[string]string{"provision": "delete"}, admin)
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown project = %d, want 404", rec.Code)
	}
	// Nothing executed: no audit event, data intact.
	var n int
	f.e.Store.DB.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE event_type = ?`, audit.ProjectEnded).Scan(&n)
	if n != 0 {
		t.Errorf("project_ended rows = %d, want 0", n)
	}
	if err := f.e.Store.DB.QueryRow(`SELECT COUNT(*) FROM data`).Scan(&n); err != nil || n == 0 {
		t.Errorf("data rows = %d (err %v), want the project untouched", n, err)
	}
}

// TestEndProvisionDeleteStaysInsideItsTransaction runs the delete branch with
// the pool capped at one connection: every read it makes must be on its own
// transaction. It pins the property, not the history — the removed
// Audit.EnsureYear call (finding D3) usually short-circuits on the writer's year
// latch and so would not be caught this way, but any future pool read issued
// from inside this transaction is.
func TestEndProvisionDeleteStaysInsideItsTransaction(t *testing.T) {
	f := newExportFixture(t)
	admin := f.e.mustAdmin("admin@example.org")
	singleConnPool(t, f.e.Store)

	rec := mustComplete(t, "end-provision delete", func() *httptest.ResponseRecorder {
		return f.e.do(http.MethodPost, "/api/v1/projects/"+itoa(f.pid)+"/end-provision",
			map[string]string{"provision": "delete"}, admin)
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("delete with a one-connection pool = %d %s — the provision reads outside its transaction",
			rec.Code, rec.Body.String())
	}
	var err error
	mustComplete(t, "background removal", func() *httptest.ResponseRecorder {
		err = f.e.Handler.Deleter.RunPending(context.Background())
		return nil
	})
	if err != nil {
		t.Fatalf("RunPending with a one-connection pool: %v — a batch reads outside its transaction", err)
	}
}

// TestEndProvisionDeleteThenProjectDelete deletes a project whose delete
// provision is still pending: the deletion takes it over, the trail closes with
// project_deleted, and no project_ended follows (REQ-EXP-056).
func TestEndProvisionDeleteThenProjectDelete(t *testing.T) {
	f := newExportFixture(t)
	admin := f.e.mustAdmin("admin@example.org")
	path := "/api/v1/projects/" + itoa(f.pid)
	if rec := f.e.do(http.MethodPost, path+"/end-provision", map[string]string{"provision": "delete"}, admin); rec.Code != http.StatusAccepted {
		t.Fatalf("end provision = %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.e.do(http.MethodDelete, path, nil, admin); rec.Code != http.StatusAccepted {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	if err := f.e.Handler.Deleter.RunPending(context.Background()); err != nil {
		t.Fatalf("RunPending: %v", err)
	}
	for _, q := range []string{`SELECT COUNT(*) FROM projects WHERE id = ?`, `SELECT COUNT(*) FROM data WHERE project_id = ?`,
		`SELECT COUNT(*) FROM project_purges WHERE project_id = ?`, `SELECT COUNT(*) FROM project_deletions WHERE project_id = ?`} {
		if n := countWhere(t, f.e.Store, q, f.pid); n != 0 {
			t.Errorf("%s = %d, want 0", q, n)
		}
	}
	if n := countWhere(t, f.e.Store, `SELECT COUNT(*) FROM audit_events WHERE event_type = ?`, audit.ProjectDeleted); n != 1 {
		t.Errorf("project_deleted rows = %d, want 1", n)
	}
	// The removal ran first and so completed with its own entry; either way the
	// counts of the two entries add up to what the project held.
	var sum float64
	for _, ev := range []string{audit.ProjectEnded, audit.ProjectDeleted} {
		rows, err := f.e.Store.DB.Query(`SELECT details FROM audit_events WHERE event_type = ?`, ev)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var raw string
			rows.Scan(&raw)
			var d map[string]any
			json.Unmarshal([]byte(raw), &d)
			sum += num(d["values_affected"]) + num(d["values_deleted"])
		}
		rows.Close()
	}
	if sum != 14 {
		t.Errorf("values removed over both entries = %v, want the 14 stored", sum)
	}
}

func num(v any) float64 {
	f, _ := v.(float64)
	return f
}

// TestEndProvisionAnonymizeStaysInsideItsTransaction runs the anonymize branch
// under the same one-connection cap, with the dictionary cache invalidated
// first. That branch loads the project dictionary to classify every stored value,
// and a cache miss there read the structure through the pool inside this very
// transaction (finding D4). Forcing the miss is what makes the guard bite: on a
// warm cache no query leaves the handler at all, so any implementation passes.
func TestEndProvisionAnonymizeStaysInsideItsTransaction(t *testing.T) {
	f := newExportFixture(t)
	admin := f.e.mustAdmin("admin@example.org")
	singleConnPool(t, f.e.Store)
	f.e.Store.BumpStructureCache()

	rec := mustComplete(t, "end-provision anonymize", func() *httptest.ResponseRecorder {
		return f.e.do(http.MethodPost, "/api/v1/projects/"+itoa(f.pid)+"/end-provision",
			map[string]string{"provision": "anonymize"}, admin)
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("anonymize with a one-connection pool = %d %s — the provision reads outside its transaction",
			rec.Code, rec.Body.String())
	}
}
