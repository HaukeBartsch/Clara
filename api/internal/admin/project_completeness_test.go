package admin

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"csms/api/internal/db"
	"csms/api/internal/validate"
)

// --- §4.13 project completeness (REQ-API-194) ---

func projectCompletenessURL(projectID int64) string {
	return "/api/v1/projects/" + itoa(projectID) + "/completeness"
}

// TestProjectCompleteness: the project's count is the plain sum of the record
// counts of record-completeness (REQ-API-171) — field branching and the
// instruments mapped per event applied there, an event without a counted value
// adding nothing, a record without values adding 0/0 — streamed as running
// totals per chunk with an end line when asked for NDJSON (REQ-API-172), and
// refused as the dashboard's reads are.
func TestProjectCompleteness(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("admin@example.org")
	projectID := e.mustProject("Project Completeness")
	armID := e.mustArm(projectID, 1)
	v1 := e.mustEvent(projectID, armID, "Visit 1", "v1_arm_1")
	v2 := e.mustEvent(projectID, armID, "Visit 2", "v2_arm_1")
	intake := e.mustInstrument(projectID, "intake")
	followup := e.mustInstrument(projectID, "followup")
	field := func(instrument int64, pos int, name, typ string, opts ...func(*db.Field)) {
		f := db.Field{ProjectID: projectID, InstrumentID: instrument, FieldName: name, FieldType: typ, Position: pos}
		for _, o := range opts {
			o(&f)
		}
		e.mustDesignField(f)
	}
	field(intake, 1, "record_id", "text")
	field(intake, 2, "age", "text")
	field(intake, 3, "sex", "radio", func(f *db.Field) { f.Choices = logic("1$Male##2$Female") })
	field(intake, 4, "preg", "yesno", func(f *db.Field) {
		f.Choices = logic(validate.YesNoChoices)
		f.BranchingLogic = logic(`[sex] = "2"`)
	})
	field(followup, 1, "score", "text")
	e.mustMap(projectID, armID,
		db.InstrumentEvent{InstrumentID: intake, EventID: v1},
		db.InstrumentEvent{InstrumentID: followup, EventID: v1},
		db.InstrumentEvent{InstrumentID: followup, EventID: v2},
	)
	for _, r := range []string{"R1", "R2", "R3"} {
		e.mustRecord(projectID, r)
	}
	// R1: male, v1 only — intake 2/2 (preg hidden), followup 0/1; v2 not reached.
	e.mustValue(projectID, "R1", "v1_arm_1", "", "age", "4711")
	e.mustValue(projectID, "R1", "v1_arm_1", "", "sex", "1")
	// R2: female — intake 1/3, followup 0/1 at v1; followup 1/1 at v2.
	e.mustValue(projectID, "R2", "v1_arm_1", "", "sex", "2")
	e.mustValue(projectID, "R2", "v2_arm_1", "", "score", "5")
	// R3 holds nothing: 0/0.
	want := projectCompletenessTotal{Records: 3, Filled: 4, Visible: 8}

	// The sum of what record-completeness reports, record by record.
	var summed projectCompletenessTotal
	for _, row := range e.completenessOf(projectID, admin) {
		summed.Records++
		summed.Filled += row.Filled
		summed.Visible += row.Visible
	}
	if summed != want {
		t.Fatalf("record-completeness sums to %+v, want %+v", summed, want)
	}

	before := len(e.auditTypes())
	rec := e.getAccept(projectCompletenessURL(projectID), "application/json", admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("completeness: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "4711") {
		t.Fatalf("response leaks a value: %s", rec.Body.String())
	}
	var got projectCompletenessTotal
	e.decode(rec, &got)
	if got != want {
		t.Fatalf("completeness %+v, want %+v", got, want)
	}
	if after := len(e.auditTypes()); after != before {
		t.Fatalf("completeness wrote audit entries: %v", e.auditTypes())
	}

	// Streamed: a running total per chunk, then the end line with the total.
	withStatusChunk(t, 2)
	rec = e.getAccept(projectCompletenessURL(projectID), "application/x-ndjson", admin)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != ndjsonType {
		t.Fatalf("stream: %d %q %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	var lines []projectCompletenessLine
	for _, l := range strings.Split(strings.TrimSuffix(rec.Body.String(), "\n"), "\n") {
		var line projectCompletenessLine
		if err := json.Unmarshal([]byte(l), &line); err != nil {
			t.Fatalf("line %q: %v", l, err)
		}
		lines = append(lines, line)
	}
	wantLines := []projectCompletenessLine{
		{projectCompletenessTotal: projectCompletenessTotal{Records: 2, Filled: 4, Visible: 8}},
		{projectCompletenessTotal: projectCompletenessTotal{Records: 3, Filled: 4, Visible: 8}},
		{End: true, projectCompletenessTotal: want},
	}
	if asJSON(lines) != asJSON(wantLines) {
		t.Fatalf("stream\n got %s\nwant %s", asJSON(lines), asJSON(wantLines))
	}

	// An empty project answers 0/0, and its stream the end line alone.
	empty := e.mustProject("Empty Completeness")
	rec = e.getAccept(projectCompletenessURL(empty), "application/x-ndjson", admin)
	if body := rec.Body.String(); body != `{"end":true,"records":0,"filled":0,"visible":0}`+"\n" {
		t.Fatalf("empty stream: %q", body)
	}

	// Refused as the dashboard's reads are.
	if rec := e.do("GET", projectCompletenessURL(999999), nil, admin); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown project: %d, want 404", rec.Code)
	}
	if rec := e.do("GET", projectCompletenessURL(projectID), nil, e.mustUser("out@example.org")); rec.Code != http.StatusForbidden {
		t.Fatalf("non-member: %d, want 403", rec.Code)
	}
}
