package dataapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"csms/api/internal/config"
	"csms/api/internal/db"
	"csms/api/internal/testdb"
)

// nextRecordName is pure logic (REQ-DB-007, REQ-API-023), so it is tested
// without a store: both pattern styles, collision avoidance, width
// preservation, extension past the pattern's digit width, and ignoring an
// existing name that does not share the pattern's shape.
func TestNextRecordName(t *testing.T) {
	cases := []struct {
		name        string
		pattern     string
		existingMax string
		want        string
	}{
		{"digit placeholder, none used", "8DISC[0-9][0-9][0-9]", "", "8DISC001"},
		{"digit placeholder, one step past max", "8DISC[0-9][0-9][0-9]", "8DISC041", "8DISC042"},
		{"digit placeholder, extends past width", "8DISC[0-9][0-9][0-9]", "8DISC999", "8DISC1000"},
		{"digit placeholder, ignores unrelated max", "8DISC[0-9][0-9][0-9]", "FOO123", "8DISC001"},
		{"digit placeholder, ignores non-numeric tail", "8DISC[0-9][0-9][0-9]", "8DISCxx", "8DISC001"},
		{"counter prefix, none used", "0001_01", "", "0001_01"},
		{"counter prefix, one step past max", "0001_01", "0002_01", "0003_01"},
		{"counter prefix, width preserved", "00001_02", "00002_02", "00003_02"},
		{"counter prefix, extends past width", "0001_01", "9999_01", "10000_01"},
		{"counter prefix, ignores unrelated max", "0001_01", "8DISC042", "0001_01"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := nextRecordName(tc.pattern, tc.existingMax); got != tc.want {
				t.Fatalf("nextRecordName(%q, %q) = %q, want %q", tc.pattern, tc.existingMax, got, tc.want)
			}
		})
	}
}

// splitChoices expands the stored code$label##code$label encoding (§3.4).
func TestSplitChoices(t *testing.T) {
	codes, labels, combined := splitChoices("1$Pending##2$Done##3$Cancelled")
	if codes != "1,2,3" {
		t.Errorf("codes = %q, want %q", codes, "1,2,3")
	}
	if labels != "Pending,Done,Cancelled" {
		t.Errorf("labels = %q, want %q", labels, "Pending,Done,Cancelled")
	}
	if combined != "1, Pending | 2, Done | 3, Cancelled" {
		t.Errorf("combined = %q, want %q", combined, "1, Pending | 2, Done | 3, Cancelled")
	}
	// A code with no label falls back to the code as its own label.
	if c, l, j := splitChoices("9"); c != "9" || l != "9" || j != "9, 9" {
		t.Errorf("splitChoices(%q) = %q,%q,%q, want 9,9,\"9, 9\"", "9", c, l, j)
	}
	if c, l, j := splitChoices(""); c != "" || l != "" || j != "" {
		t.Errorf("splitChoices(%q) = %q,%q,%q, want empty", "", c, l, j)
	}
}

// --- end-to-end against a seeded store ---

// testHandler seeds one project (arms/events/instruments/fields/mapping), a
// full-permission data user, a read-only user, and two existing records, then
// returns a ready Handler plus the two tokens.
func testHandler(t *testing.T) (h *Handler, full, readonly string) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		AppEnv:       "development",
		DBConnection: "sqlite",
		DBDatabase:   filepath.Join(dir, "test.sqlite"),
		AnonSalt:     "test-salt",
	}
	testdb.Use(t, cfg)
	s, err := db.Open(cfg, nil)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	pid, err := s.CreateProject(ctx, &db.Project{ProjectName: "proj-" + t.Name(), ParticipantNames: "8DISC[0-9][0-9][0-9]"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	armID, err := s.AddArm(ctx, &db.Arm{ProjectID: pid, ArmNum: 1})
	if err != nil {
		t.Fatalf("AddArm: %v", err)
	}
	evBase, err := s.AddEvent(ctx, &db.Event{ProjectID: pid, ArmID: armID, EventName: "baseline", UniqueEventName: "baseline_arm_1", Period: sql.NullInt64{Int64: 0, Valid: true}})
	if err != nil {
		t.Fatalf("AddEvent: %v", err)
	}
	evFol, err := s.AddEvent(ctx, &db.Event{ProjectID: pid, ArmID: armID, EventName: "followup", UniqueEventName: "followup_arm_1", Period: sql.NullInt64{Int64: 90, Valid: true}})
	if err != nil {
		t.Fatalf("AddEvent: %v", err)
	}
	// No timepoint: exercises the trailing no-timepoint slot in the canonical
	// per-arm event order (GD-15). Its id is not needed by the mappings.
	if _, err := s.AddEvent(ctx, &db.Event{ProjectID: pid, ArmID: armID, EventName: "screening", UniqueEventName: "screening_arm_1"}); err != nil {
		t.Fatalf("AddEvent screening: %v", err)
	}
	intakeID, err := s.AddInstrument(ctx, &db.Instrument{ProjectID: pid, Name: "intake"})
	if err != nil {
		t.Fatalf("AddInstrument: %v", err)
	}
	visitID, err := s.AddInstrument(ctx, &db.Instrument{ProjectID: pid, Name: "visit"})
	if err != nil {
		t.Fatalf("AddInstrument: %v", err)
	}
	if _, err := s.AddField(ctx, &db.Field{ProjectID: pid, InstrumentID: intakeID, FieldName: "record_id", FieldType: "text"}); err != nil {
		t.Fatalf("seed AddField record_id: %v", err)
	}
	if _, err := s.AddField(ctx, &db.Field{ProjectID: pid, InstrumentID: intakeID, FieldName: "age", FieldType: "text"}); err != nil {
		t.Fatalf("seed AddField age: %v", err)
	}
	if _, err := s.AddField(ctx, &db.Field{ProjectID: pid, InstrumentID: visitID, FieldName: "visit_flag", FieldType: "text"}); err != nil {
		t.Fatalf("seed AddField visit_flag: %v", err)
	}

	// Mappings: intake→{baseline,followup}, visit→{followup}.
	must(s.SetInstrumentEventsForArm(ctx, pid, armID, []db.InstrumentEvent{
		{InstrumentID: intakeID, EventID: evBase},
		{InstrumentID: intakeID, EventID: evFol},
		{InstrumentID: visitID, EventID: evFol},
	}))

	// Full-permission data user (admin), and a read-only user via a role.
	fullID, err := s.CreateUser(ctx, &db.User{Email: "full@example.org", DisplayName: "Full", Enabled: true, AuthSource: "local", IsAdmin: true})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	roID, err := s.CreateUser(ctx, &db.User{Email: "ro@example.org", DisplayName: "RO", Enabled: true, AuthSource: "local"})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	roRole, err := s.CreateRole(ctx, &db.Role{ProjectID: pid, RoleName: "reader"}, []db.RoleArm{{ArmNum: 1, DataAccessLevel: "read_only"}}, nil)
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}

	full = "tok-full"
	if _, err := s.AddAssignment(ctx, &db.Assignment{UserID: fullID, ProjectID: pid, Token: full}); err != nil {
		t.Fatalf("seed AddAssignment full: %v", err)
	}
	readonly = "tok-ro"
	if _, err := s.AddAssignment(ctx, &db.Assignment{UserID: roID, ProjectID: pid, Token: readonly, RoleID: sql.NullInt64{Int64: roRole, Valid: true}}); err != nil {
		t.Fatalf("seed AddAssignment ro: %v", err)
	}

	// Two existing records so generateNextRecordName must return 8DISC003.
	must(s.AddDataValue(ctx, &db.DataValue{ProjectID: pid, RecordID: "8DISC001", UniqueEventName: "baseline_arm_1", FieldName: "record_id", Value: "8DISC001"}))
	must(s.AddDataValue(ctx, &db.DataValue{ProjectID: pid, RecordID: "8DISC002", UniqueEventName: "baseline_arm_1", FieldName: "record_id", Value: "8DISC002"}))

	return &Handler{Store: s, Cfg: cfg}, full, readonly
}

// do posts a form-encoded data-API call and returns the status and body.
func do(t *testing.T, h *Handler, form url.Values) (int, string) {
	t.Helper()
	rec := doRec(t, h, form)
	return rec.Code, rec.Body.String()
}

// doRec is do with the recorder kept, for assertions on response headers.
func doRec(t *testing.T, h *Handler, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://test/api/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func mustStatus(t *testing.T, got, want int, body string) {
	t.Helper()
	if got != want {
		t.Fatalf("status = %d, want %d (body: %s)", got, want, body)
	}
}

// decodeJSON decodes a JSON content response into a slice of row maps.
func decodeJSON(t *testing.T, body string) []map[string]any {
	t.Helper()
	var out []map[string]any
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("bad json: %v / %s", err, body)
	}
	return out
}

func TestContentProject(t *testing.T) {
	h, full, _ := testHandler(t)
	code, body := do(t, h, url.Values{
		"token": {full}, "content": {"project"}, "format": {"json"},
	})
	mustStatus(t, code, http.StatusOK, body)
	out := decodeJSON(t, body)
	if len(out) != 1 {
		t.Fatalf("want 1 row, got %d", len(out))
	}
	row := out[0]
	// Neutral values are present rather than omitted (REQ-API-018): keys the
	// system does not store must still appear in the response.
	for _, key := range []string{
		"project_id", "project_name", "surveys_enabled", "randomization_enabled",
		"creation_time", "project_language", "project_pi_lastname",
		"is_longitudinal", "display_today_now_button",
	} {
		if _, ok := row[key]; !ok {
			t.Fatalf("project response is missing key %q", key)
		}
	}
	// Concrete values the seed establishes.
	wantName := "proj-" + t.Name()
	if row["project_name"] != wantName || row["project_title"] != wantName {
		t.Errorf("project_name/title = %v / %v, want %q", row["project_name"], row["project_title"], wantName)
	}
	if row["project_language"] != "English" {
		t.Errorf("project_language = %v, want English", row["project_language"])
	}
	if pid, _ := row["project_id"].(string); pid == "" {
		t.Errorf("project_id = %v, want a non-empty string", row["project_id"])
	}
	// Events exist, so the project is longitudinal (REQ-API-018).
	if row["is_longitudinal"] != "1" {
		t.Errorf("is_longitudinal = %v, want 1 (events exist)", row["is_longitudinal"])
	}
	// No surveys are seeded, so surveys_enabled is the neutral empty value.
	if row["surveys_enabled"] != "" {
		t.Errorf("surveys_enabled = %v, want empty (no surveys)", row["surveys_enabled"])
	}
}

// TestContentProjectDescription: the project description (REQ-DB-059) is
// returned as stored, line breaks included, under project_description and the
// classic project_notes key — and "" for both when the project has none
// (API_Endpoints_Design.md §3.3). The CSV form quotes the multi-line value.
func TestContentProjectDescription(t *testing.T) {
	h, full, _ := testHandler(t)
	ctx := context.Background()
	call := url.Values{"token": {full}, "content": {"project"}, "format": {"json"}}

	code, body := do(t, h, call)
	mustStatus(t, code, http.StatusOK, body)
	row := decodeJSON(t, body)[0]
	if row["project_description"] != "" || row["project_notes"] != "" {
		t.Errorf("no description: project_description = %q, project_notes = %q, want both empty",
			row["project_description"], row["project_notes"])
	}

	projects, err := h.Store.ListProjects(ctx)
	if err != nil || len(projects) != 1 {
		t.Fatalf("ListProjects = %v (%v), want the one seeded project", projects, err)
	}
	p := projects[0]
	text := "Population cohort.\nFollow-up every second year."
	p.Description = sql.NullString{String: text, Valid: true}
	if err := h.Store.UpdateProject(ctx, &p); err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}

	code, body = do(t, h, call)
	mustStatus(t, code, http.StatusOK, body)
	row = decodeJSON(t, body)[0]
	if row["project_description"] != text || row["project_notes"] != text {
		t.Errorf("project_description = %q, project_notes = %q, want %q for both",
			row["project_description"], row["project_notes"], text)
	}

	call.Set("format", "csv")
	code, body = do(t, h, call)
	mustStatus(t, code, http.StatusOK, body)
	if !strings.Contains(body, `"`+text+`"`) {
		t.Errorf("CSV does not carry the description as one quoted value:\n%s", body)
	}
}

func TestContentEvent(t *testing.T) {
	h, full, _ := testHandler(t)
	code, body := do(t, h, url.Values{"token": {full}, "content": {"event"}, "format": {"json"}})
	mustStatus(t, code, http.StatusOK, body)
	out := decodeJSON(t, body)
	// Canonical per-arm order (GD-15): timepoint events by period, then the
	// no-timepoint event.
	want := []string{"baseline_arm_1", "followup_arm_1", "screening_arm_1"}
	if len(out) != len(want) {
		t.Fatalf("want %d events, got %d", len(want), len(out))
	}
	for i, w := range want {
		if out[i]["unique_event_name"] != w {
			t.Errorf("event[%d].unique_event_name = %v, want %q", i, out[i]["unique_event_name"], w)
		}
		if out[i]["arm_num"] != float64(1) {
			t.Errorf("event[%d].arm_num = %v, want 1", i, out[i]["arm_num"])
		}
		if id, _ := out[i]["event_id"].(float64); id <= 0 {
			t.Errorf("event[%d].event_id = %v, want > 0", i, out[i]["event_id"])
		}
	}
}

func TestContentMetadata(t *testing.T) {
	h, full, _ := testHandler(t)

	// A dropdown and a calculated field, so the REDCap combined key shows
	// both of its renderings on the wire (REQ-API-019).
	ctx := context.Background()
	proj, err := h.Store.GetProjectByName(ctx, "proj-"+t.Name())
	if err != nil {
		t.Fatalf("GetProjectByName: %v", err)
	}
	ins, err := h.Store.ListInstruments(ctx, proj.ID)
	if err != nil || len(ins) != 2 {
		t.Fatalf("ListInstruments = %v (%v), want two instruments", ins, err)
	}
	add := func(f db.Field) {
		// Second instrument, so the seeded intake order asserted below holds.
		f.ProjectID, f.InstrumentID = proj.ID, ins[1].ID
		if _, err := h.Store.AddField(ctx, &f); err != nil {
			t.Fatalf("AddField %s: %v", f.FieldName, err)
		}
	}
	add(db.Field{FieldName: "status", FieldType: "dropdown",
		Choices: sql.NullString{String: "1$Pending##2$Done##3$Cancelled", Valid: true}})
	add(db.Field{FieldName: "bmi", FieldType: "calculated",
		Calculation: sql.NullString{String: "[weight] / ([height] / 100) ^ 2", Valid: true}})

	code, body := do(t, h, url.Values{"token": {full}, "content": {"metadata"}, "format": {"json"}})
	mustStatus(t, code, http.StatusOK, body)
	out := decodeJSON(t, body)
	if len(out) != 5 {
		t.Fatalf("want 5 field rows, got %d", len(out))
	}
	// Instrument order, then position: intake{record_id, age}, visit{visit_flag}.
	if out[0]["field_name"] != "record_id" || out[1]["field_name"] != "age" || out[2]["field_name"] != "visit_flag" {
		t.Fatalf("field order = %v %v %v, want record_id, age, visit_flag",
			out[0]["field_name"], out[1]["field_name"], out[2]["field_name"])
	}
	if out[0]["form_name"] != "intake" || out[2]["form_name"] != "visit" {
		t.Errorf("form_name = %v / %v, want intake / visit", out[0]["form_name"], out[2]["form_name"])
	}
	// GD-8: exactly the first field is the record identifier.
	if out[0]["record_identifier"] != "Y" {
		t.Errorf("first field record_identifier = %v, want Y", out[0]["record_identifier"])
	}
	if out[1]["record_identifier"] != "" || out[2]["record_identifier"] != "" {
		t.Errorf("non-first record_identifier = %v / %v, want empty",
			out[1]["record_identifier"], out[2]["record_identifier"])
	}
	rows := map[string]map[string]any{}
	for _, r := range out {
		name, _ := r["field_name"].(string)
		rows[name] = r
		if r["required_field"] != "" {
			t.Errorf("field %v required_field = %v, want empty (none required)", r["field_name"], r["required_field"])
		}
	}
	for _, name := range []string{"record_id", "age", "visit_flag"} {
		if rows[name]["field_type"] != "text" {
			t.Errorf("field %v type = %v, want text", name, rows[name]["field_type"])
		}
		// The combined key is present on every row, empty where there are
		// neither choices nor a calculation.
		if rows[name]["select_choices_or_calculations"] != "" {
			t.Errorf("field %v select_choices_or_calculations = %v, want empty",
				name, rows[name]["select_choices_or_calculations"])
		}
	}
	// Choices render in REDCap's combined form beside the split pair.
	if got := rows["status"]["select_choices_or_calculations"]; got != "1, Pending | 2, Done | 3, Cancelled" {
		t.Errorf("status select_choices_or_calculations = %v", got)
	}
	if rows["status"]["choice_codes"] != "1,2,3" || rows["status"]["choice_labels"] != "Pending,Done,Cancelled" {
		t.Errorf("status split pair = %v / %v", rows["status"]["choice_codes"], rows["status"]["choice_labels"])
	}
	// A calculated field carries its expression in the same key.
	if got := rows["bmi"]["select_choices_or_calculations"]; got != "[weight] / ([height] / 100) ^ 2" {
		t.Errorf("bmi select_choices_or_calculations = %v", got)
	}
}

func TestContentFormEventMapping(t *testing.T) {
	h, full, _ := testHandler(t)
	code, body := do(t, h, url.Values{"token": {full}, "content": {"formEventMapping"}, "format": {"json"}})
	mustStatus(t, code, http.StatusOK, body)
	out := decodeJSON(t, body)
	// Only the checked (form, event) pairs appear, in instrument order then
	// canonical event order; every row carries the mapping flag.
	want := []struct{ form, event string }{
		{"intake", "baseline_arm_1"},
		{"intake", "followup_arm_1"},
		{"visit", "followup_arm_1"},
	}
	if len(out) != len(want) {
		t.Fatalf("want %d mappings, got %d / %s", len(want), len(out), body)
	}
	for i, w := range want {
		if out[i]["form_name"] != w.form || out[i]["unique_event_name"] != w.event {
			t.Errorf("mapping[%d] = %v/%v, want %v/%v",
				i, out[i]["form_name"], out[i]["unique_event_name"], w.form, w.event)
		}
		if out[i]["form_event_mapping"] != "1" {
			t.Errorf("mapping[%d].form_event_mapping = %v, want 1", i, out[i]["form_event_mapping"])
		}
	}
}

func TestContentExportFieldNames(t *testing.T) {
	h, full, _ := testHandler(t)

	// No forms[] filter returns every field (REQ-API-022).
	code, body := do(t, h, url.Values{"token": {full}, "content": {"exportFieldNames"}, "format": {"json"}})
	mustStatus(t, code, http.StatusOK, body)
	if all := decodeJSON(t, body); len(all) != 3 {
		t.Fatalf("want 3 fields, got %d / %s", len(all), body)
	}

	// A forms[] filter restricts to that form (REQ-API-022).
	code, body = do(t, h, url.Values{
		"token": {full}, "content": {"exportFieldNames"}, "format": {"json"},
		"forms": {"intake"},
	})
	mustStatus(t, code, http.StatusOK, body)
	intake := decodeJSON(t, body)
	if len(intake) != 2 {
		t.Fatalf("want 2 intake fields, got %d / %s", len(intake), body)
	}
	for _, r := range intake {
		if r["form_name"] != "intake" {
			t.Errorf("filtered form_name = %v, want intake", r["form_name"])
		}
	}
}

// TestGenerateNextRecordName: the answer is the bare name as plain text, as
// REDCap answers it — the same body for every format (REQ-API-023, DEV-API-38).
func TestGenerateNextRecordName(t *testing.T) {
	h, full, _ := testHandler(t)
	for _, format := range []string{"json", "csv", "xml", ""} {
		params := url.Values{"token": {full}, "content": {"generateNextRecordName"}}
		if format != "" {
			params.Set("format", format)
			params.Set("returnFormat", format)
		}
		code, body := do(t, h, params)
		mustStatus(t, code, http.StatusOK, body)
		// 8DISC001 and 8DISC002 exist, so the next free name is 8DISC003 (REQ-API-023).
		if body != "8DISC003" {
			t.Errorf("format %q: body = %q, want the bare 8DISC003", format, body)
		}
	}
}

// In auto naming mode the same content answers the next plain integer above
// every numeric record id of the project (REQ-DB-045, REQ-API-151); non-digit
// ids neither advance the counter nor collide with it.
func TestGenerateNextRecordNameAutoMode(t *testing.T) {
	h, full, _ := testHandler(t)
	ctx := context.Background()
	p, err := h.Store.GetProjectByName(ctx, "proj-"+t.Name())
	if err != nil || p == nil {
		t.Fatalf("GetProjectByName: %v", err)
	}
	if _, err := h.Store.DB.ExecContext(ctx,
		`UPDATE projects SET record_naming = 'auto' WHERE id = ?`, p.ID); err != nil {
		t.Fatalf("flip record_naming: %v", err)
	}

	next := func() string {
		code, body := do(t, h, url.Values{"token": {full}, "content": {"generateNextRecordName"}, "format": {"json"}})
		mustStatus(t, code, http.StatusOK, body)
		return body // the bare name (DEV-API-38)
	}

	// The seeded records 8DISC001/8DISC002 are not numeric, so the counter
	// starts at 1 (REQ-API-151).
	if got := next(); got != "1" {
		t.Errorf("next_record_name = %q, want 1", got)
	}

	// Numeric ids advance the counter to max+1; "09" is a digit string but
	// not one the counter emits, so it neither advances nor collides.
	for _, id := range []string{"7", "42", "09"} {
		dv := &db.DataValue{ProjectID: p.ID, RecordID: id, UniqueEventName: "baseline_arm_1", FieldName: "record_id", Value: id}
		if err := h.Store.AddDataValue(ctx, dv); err != nil {
			t.Fatalf("AddDataValue %s: %v", id, err)
		}
	}
	if got := next(); got != "43" {
		t.Errorf("next_record_name = %q, want 43", got)
	}
}

// --- response format contracts (REQ-API-013, REQ-API-029) ---

func TestCSVOutput(t *testing.T) {
	h, full, _ := testHandler(t)

	// No format → the REDCap default csv (REQ-API-013).
	code, body := do(t, h, url.Values{"token": {full}, "content": {"event"}})
	mustStatus(t, code, http.StatusOK, body)
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("want header + 3 rows, got %d lines: %s", len(lines), body)
	}
	if lines[0] != "event_name,arm_num,unique_event_name,custom_event_label,event_id" {
		t.Errorf("csv header = %q", lines[0])
	}
	// custom_event_label is null in JSON and an empty cell here (REQ-API-020).
	wantPrefix := []string{"baseline,1,baseline_arm_1,,", "followup,1,followup_arm_1,,", "screening,1,screening_arm_1,,"}
	for i, p := range wantPrefix {
		if !strings.HasPrefix(lines[i+1], p) {
			t.Errorf("csv row %d = %q, want prefix %q", i+1, lines[i+1], p)
		}
	}

	// A csvDelimiter of REDCap's set is honored (REQ-API-029, REQ-EXP-013) —
	// tab also by REDCap's name for it.
	code, body = do(t, h, url.Values{"token": {full}, "content": {"event"}, "csvDelimiter": {"|"}})
	mustStatus(t, code, http.StatusOK, body)
	if first := strings.SplitN(body, "\n", 2)[0]; first != "event_name|arm_num|unique_event_name|custom_event_label|event_id" {
		t.Errorf("delimiter header = %q, want pipes", first)
	}
	code, body = do(t, h, url.Values{"token": {full}, "content": {"event"}, "csvDelimiter": {"tab"}})
	mustStatus(t, code, http.StatusOK, body)
	if first := strings.SplitN(body, "\n", 2)[0]; first != "event_name\tarm_num\tunique_event_name\tcustom_event_label\tevent_id" {
		t.Errorf("delimiter header = %q, want tabs", first)
	}

	// Anything outside the sets is a 400 in the requested format, never a file
	// delimited by its first character (REQ-EXP-013/015).
	for _, bad := range []url.Values{
		{"csvDelimiter": {"ab"}}, {"csvDelimiter": {`"`}}, {"decimalCharacter": {"x"}},
	} {
		form := url.Values{"token": {full}, "content": {"event"}, "format": {"json"}}
		for k, v := range bad {
			form[k] = v
		}
		code, body = do(t, h, form)
		mustStatus(t, code, http.StatusBadRequest, body)
		if !strings.Contains(body, `"error":"Invalid `) {
			t.Errorf("%v: body = %q, want a JSON Invalid … error", bad, body)
		}
	}
}

// A zero-row CSV result still carries the header line, matching REDCap —
// callers read the column names even when there is no data (REQ-API-013).
func TestCSVEmptyRowsEmitHeader(t *testing.T) {
	rec := httptest.NewRecorder()
	writeCSV(rec, ',', []eventRow{})
	body := rec.Body.String()
	if !strings.HasPrefix(body, "event_name,arm_num,unique_event_name,event_id") {
		t.Fatalf("empty CSV should carry the header, got %q", body)
	}
	// Header line only — no trailing data row.
	if lines := strings.Split(strings.TrimRight(body, "\n"), "\n"); len(lines) != 1 {
		t.Fatalf("expected a single header line, got %d / %q", len(lines), body)
	}
}

func TestReturnFormatWins(t *testing.T) {
	h, full, _ := testHandler(t)
	// format asks for csv, but a present returnFormat=json wins (REQ-API-013).
	code, body := do(t, h, url.Values{
		"token": {full}, "content": {"event"}, "format": {"csv"}, "returnFormat": {"json"},
	})
	mustStatus(t, code, http.StatusOK, body)
	var out []map[string]any
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("returnFormat=json should yield json: %v\n%s", err, body)
	}
}

// --- error, permission, and rate-limit contracts ---

func TestInvalidToken(t *testing.T) {
	h, _, _ := testHandler(t)
	// A missing token and an unknown token both render the uniform 401
	// (REQ-API-011), so callers cannot probe for valid ones.
	code, body := do(t, h, url.Values{"content": {"project"}, "format": {"json"}})
	mustStatus(t, code, http.StatusUnauthorized, body)
	if !strings.Contains(body, "Invalid token") {
		t.Errorf("missing-token body %q, want \"Invalid token\"", body)
	}
	code, body = do(t, h, url.Values{"token": {"nope"}, "content": {"project"}, "format": {"json"}})
	mustStatus(t, code, http.StatusUnauthorized, body)
	if !strings.Contains(body, "Invalid token") {
		t.Errorf("unknown-token body %q, want \"Invalid token\"", body)
	}
}

func TestReadOnlyPermission(t *testing.T) {
	h, _, readonly := testHandler(t)
	// read_only reaches the read-only contents…
	code, body := do(t, h, url.Values{"token": {readonly}, "content": {"event"}, "format": {"json"}})
	mustStatus(t, code, http.StatusOK, body)
	// …but generateNextRecordName needs view_edit → uniform 403 (REQ-API-007).
	code, body = do(t, h, url.Values{"token": {readonly}, "content": {"generateNextRecordName"}, "format": {"json"}})
	mustStatus(t, code, http.StatusForbidden, body)
	if !strings.Contains(body, "Permission denied") {
		t.Errorf("denied body %q, want \"Permission denied\"", body)
	}
}

func TestInvalidContent(t *testing.T) {
	h, full, _ := testHandler(t)
	// An unknown action on content=record is a uniform 400 (§3.2).
	code, body := do(t, h, url.Values{"token": {full}, "content": {"record"}, "action": {"bogus"}, "format": {"json"}})
	mustStatus(t, code, http.StatusBadRequest, body)
	if !strings.Contains(body, "Invalid request") {
		t.Errorf("bad-action body %q, want \"Invalid request\"", body)
	}
	// Unknown and missing content are 400 as well.
	code, body = do(t, h, url.Values{"token": {full}, "content": {"bogus"}, "format": {"json"}})
	mustStatus(t, code, http.StatusBadRequest, body)
	if !strings.Contains(body, "Invalid content") {
		t.Errorf("bogus body %q, want \"Invalid content\"", body)
	}
	code, body = do(t, h, url.Values{"token": {full}, "format": {"json"}})
	mustStatus(t, code, http.StatusBadRequest, body)
	if !strings.Contains(body, "Invalid content") {
		t.Errorf("missing-content body %q, want \"Invalid content\"", body)
	}
}

func TestMethodNotAllowed(t *testing.T) {
	h, _, _ := testHandler(t)
	req := httptest.NewRequest(http.MethodDelete, "http://test/api/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusMethodNotAllowed, rec.Body.String())
	}
}

func TestRateLimit(t *testing.T) {
	h, full, _ := testHandler(t)
	// The budget and the blockout come from the system settings (REQ-API-112):
	// enable with a 1-call-per-minute threshold and a 5-minute block.
	ctx := context.Background()
	setting := func(key, value string) {
		if err := h.Store.SetSystemSetting(ctx, key, value); err != nil {
			t.Fatalf("SetSystemSetting(%s): %v", key, err)
		}
	}
	setting("rate_limit_enabled", "true")
	setting("rate_limit_rpm", "1")
	setting("rate_limit_block_minutes", "5")

	limited := &Handler{Store: h.Store, Cfg: h.Cfg, Limiter: NewRateLimiter()}
	call := url.Values{"token": {full}, "content": {"project"}, "format": {"json"}}

	rec := doRec(t, limited, call)
	mustStatus(t, rec.Code, http.StatusOK, rec.Body.String())

	// The same source IP is now over its 1-call-per-minute budget (REQ-API-038).
	rec = doRec(t, limited, call)
	mustStatus(t, rec.Code, http.StatusTooManyRequests, rec.Body.String())
	if body := rec.Body.String(); !strings.Contains(body, "Rate limit exceeded") {
		t.Errorf("body %q, want \"Rate limit exceeded\"", body)
	}

	// The over-budget IP is blocked (REQ-API-113): the refusal names the
	// remaining blockout in Retry-After — close to 300 s of a 5-minute period,
	// not the seconds until the sliding window would free budget again.
	first := retrySeconds(t, rec)
	if first < 295 || first > 300 {
		t.Errorf("Retry-After = %d, want the remaining seconds of the 5-minute block", first)
	}

	// A further call is refused the same way, still counting down the same
	// block rather than restarting it (REQ-API-113).
	rec = doRec(t, limited, call)
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("call during the block: status = %d, want 429 (body %s)", rec.Code, rec.Body.String())
	}
	if again := retrySeconds(t, rec); again > first || again < first-2 {
		t.Errorf("Retry-After during the block = %d, want the same block counting down from %d", again, first)
	}
}

// retrySeconds reads the Retry-After header of a response, failing the test
// when it is missing or not a number of seconds (REQ-API-113).
func retrySeconds(t *testing.T, rec *httptest.ResponseRecorder) int {
	t.Helper()
	v := rec.Header().Get("Retry-After")
	secs, err := strconv.Atoi(v)
	if err != nil {
		t.Fatalf("Retry-After = %q, want whole seconds", v)
	}
	return secs
}
