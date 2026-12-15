package dataapi

// While the delete end provision removes a project's record data in the
// background (REQ-EXP-056), record calls answer 409 and structure calls stay
// open; once the removal is done, record calls work again.

import (
	"net/url"
	"strings"
	"testing"
)

func TestRecordCallsClosedWhileDataIsPurged(t *testing.T) {
	f := newRecordFixture(t)
	if _, err := f.s.DB.Exec(`INSERT INTO project_purges (project_id, requested_email, requested_at)
		VALUES (?, 'admin@example.org', '2026-12-15 00:00:00')`, f.pid); err != nil {
		t.Fatalf("seed pending removal: %v", err)
	}
	var before int
	f.s.DB.QueryRow(`SELECT COUNT(*) FROM data WHERE project_id = ?`, f.pid).Scan(&before)

	closed := map[string]url.Values{
		"export": {"token": {"tok-admin"}, "content": {"record"}, "returnFormat": {"json"}},
		"import": importForm("tok-edit", map[string]string{
			"record_id": "8DISC077", "form_name": "demo", "event_name": "baseline_arm_1", "age": "44"}),
		"delete":    {"token": {"tok-admin"}, "content": {"record"}, "action": {"delete"}, "records[0]": {"8DISC001"}, "returnFormat": {"json"}},
		"next name": {"token": {"tok-edit"}, "content": {"generateNextRecordName"}, "returnFormat": {"json"}},
	}
	for name, form := range closed {
		code, body := f.call(t, form)
		if code != 409 || !strings.Contains(body, "Project data is being deleted") {
			t.Errorf("%s while purging = %d %s, want 409", name, code, body)
		}
	}
	var after int
	f.s.DB.QueryRow(`SELECT COUNT(*) FROM data WHERE project_id = ?`, f.pid).Scan(&after)
	if after != before {
		t.Errorf("data rows changed while closed: %d → %d", before, after)
	}

	// The project's structure stays readable.
	code, body := f.call(t, url.Values{"token": {"tok-admin"}, "content": {"metadata"}, "returnFormat": {"json"}})
	mustStatus(t, code, 200, body)

	// Removal done: record calls work again.
	if _, err := f.s.DB.Exec(`DELETE FROM project_purges WHERE project_id = ?`, f.pid); err != nil {
		t.Fatal(err)
	}
	f.exportJSON(t, "tok-admin", nil)
}
