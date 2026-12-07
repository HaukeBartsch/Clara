package admin

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"csms/api/internal/audit"
	"csms/api/internal/db"
)

// mustMember adds a role-less member (full permissions, REQ-AUTH-022).
func mustMember(t *testing.T, e *env, userID, projectID int64) {
	t.Helper()
	_, err := e.Store.AddAssignment(context.Background(),
		&db.Assignment{UserID: userID, ProjectID: projectID})
	if err != nil {
		t.Fatalf("AddAssignment: %v", err)
	}
}

// nullInt64 wraps a role id for Assignment.RoleID.
func nullInt64(n int64) sql.NullInt64 { return sql.NullInt64{Int64: n, Valid: true} }

// contains is strings.Contains under a name that reads well in assertions.
func contains(haystack, needle string) bool {
	return strings.Contains(haystack, needle)
}

// TestProjectsCreateSingleArmAndAudit: creation is 201 with the project
// object, creates arm 1 only (REQ-DB-011) together with its first event
// "baseline" and one instrument "instrument" (REQ-API-050), and audits
// project_created.
func TestProjectsCreateSingleArmAndAudit(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("admin@example.org")

	rec := e.do("POST", "/api/v1/projects", map[string]any{
		"project_name": "8DISC", "organization": "NAT EU",
		"pi_name": "Ole Bull", "pi_email": "ole@example.org",
		"rek_start_date":    "2026-01-01",
		"participant_names": "8DISC[0-9][0-9][0-9]",
	}, admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var p projectObject
	e.decode(rec, &p)
	if p.ProjectName != "8DISC" || p.Organization != "NAT EU" ||
		p.PIEmail != "ole@example.org" || p.CreationTime == "" {
		t.Errorf("project = %+v", p)
	}
	if p.DMName != nil {
		t.Errorf("dm_name = %q, want null when unset", *p.DMName)
	}

	arm, err := e.Store.GetArmByNum(context.Background(), p.ID, 1)
	if err != nil || arm == nil {
		t.Fatalf("arm 1 missing after creation (REQ-DB-011): %v", err)
	}
	// The first event "baseline" (timepoint day 0) is created with the arm —
	// every project holds at least one event from creation on.
	events, err := e.Store.ListEventsByArm(context.Background(), p.ID, arm.ID)
	if err != nil {
		t.Fatalf("ListEventsByArm: %v", err)
	}
	if len(events) != 1 || events[0].EventName != "baseline" ||
		events[0].UniqueEventName != "baseline_arm_1" ||
		!events[0].Period.Valid || events[0].Period.Int64 != 0 {
		t.Errorf("events after creation = %+v, want the single baseline event (period 0)", events)
	}
	// The project also opens with one instrument "instrument" — every project
	// holds at least one instrument from creation on.
	instruments, err := e.Store.ListInstruments(context.Background(), p.ID)
	if err != nil || len(instruments) != 1 || instruments[0].Name != "instrument" {
		t.Errorf("instruments after creation = %+v (%v), want the single \"instrument\"", instruments, err)
	}
	if !hasType(e.auditTypes(), "project_created") {
		t.Errorf("audit types = %v, want project_created", e.auditTypes())
	}
}

// TestProjectsCreateKeepsAnyOrganization: an organization outside the REQ-DB-006
// list is stored as given, whatever its length (DEV-DB-20). MariaDB's strict mode
// refused a value longer than the old VARCHAR(16) with a 500 where SQLite stored it,
// so this test only says something when run with CLARA_TEST_DB=mariadb.
func TestProjectsCreateKeepsAnyOrganization(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("admin@example.org")

	organization := "Specification Ward — " + strings.Repeat("Ø", 300)
	rec := e.do("POST", "/api/v1/projects", map[string]any{
		"project_name": "Long organization", "organization": organization,
		"pi_name": "Ole Bull", "pi_email": "ole@example.org",
		"participant_names": "L[0-9][0-9][0-9]",
	}, admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var p projectObject
	e.decode(rec, &p)
	stored, err := e.Store.GetProjectByName(context.Background(), "Long organization")
	if err != nil || stored == nil {
		t.Fatalf("GetProjectByName: %v", err)
	}
	if p.Organization != organization || stored.Organization != organization {
		t.Errorf("organization = %q (response) / %q (stored), want it as given", p.Organization, stored.Organization)
	}
}

// TestProjectsCreateValidation: duplicate name is 409; the GD-17 removals
// are rejected as unknown attributes (REQ-API-052); malformed dates and a
// missing name are 400; non-admins get 403.
func TestProjectsCreateValidation(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("admin@example.org")
	plain := e.mustUser("plain@example.org")

	body := map[string]any{"project_name": "8DISC", "participant_names": "REC[0-9]+"}
	if rec := e.do("POST", "/api/v1/projects", body, admin); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("POST", "/api/v1/projects", body, admin); rec.Code != http.StatusConflict {
		t.Errorf("duplicate status = %d, want 409", rec.Code)
	}

	for _, removed := range []string{"end_provision", "event_names",
		"agreed_to_end_user_contract", "option_auto_assign"} {
		b := map[string]any{"project_name": "P" + removed, removed: true}
		if rec := e.do("POST", "/api/v1/projects", b, admin); rec.Code != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400 (REQ-API-052)", removed, rec.Code)
		}
	}

	bad := map[string]any{"project_name": "Dates", "start_date": "01/2026/01"}
	if rec := e.do("POST", "/api/v1/projects", bad, admin); rec.Code != http.StatusBadRequest {
		t.Errorf("bad date status = %d, want 400", rec.Code)
	}
	if rec := e.do("POST", "/api/v1/projects", map[string]any{}, admin); rec.Code != http.StatusBadRequest {
		t.Errorf("missing name status = %d, want 400", rec.Code)
	}
	if rec := e.do("POST", "/api/v1/projects", body, plain); rec.Code != http.StatusForbidden {
		t.Errorf("non-admin status = %d, want 403", rec.Code)
	}
}

// TestProjectsListVisibility: is_admin sees every project with dashboard
// counts; a member sees only their own; everyone else sees nothing
// (REQ-AUTH-026, REQ-API-049/007).
// Concurrent creates with one name: the check before the transaction can pass for
// all of them, and the unique index refuses all but one insert. The losers are told
// the name is taken (409), never an internal error.
func TestProjectsCreateConcurrentSameName(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("admin@example.org")
	body := map[string]any{"project_name": "RACE", "participant_names": "R[0-9]+"}
	codes := make(chan int, 8)
	var wg sync.WaitGroup
	for i := 0; i < cap(codes); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- e.do("POST", "/api/v1/projects", body, admin).Code
		}()
	}
	wg.Wait()
	close(codes)
	created := 0
	for code := range codes {
		switch code {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
		default:
			t.Errorf("concurrent create answered %d, want 201 or 409", code)
		}
	}
	if created != 1 {
		t.Errorf("created = %d, want 1", created)
	}
}

func TestProjectsListVisibility(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("admin@example.org")
	member := e.mustUser("member@example.org")
	outsider := e.mustUser("outsider@example.org")

	ctx := context.Background()
	p1 := e.mustProject("Alpha")
	p2 := e.mustProject("Beta")
	mustMember(t, e, member.ID, p1)
	if err := e.Store.CreateRecordEntity(ctx, &db.RecordEntity{ProjectID: p1, RecordID: "REC001"}); err != nil {
		t.Fatalf("CreateRecordEntity: %v", err)
	}
	iid, err := e.Store.AddInstrument(ctx, &db.Instrument{ProjectID: p1, Name: "intake"})
	if err != nil {
		t.Fatalf("AddInstrument: %v", err)
	}
	if _, err := e.Store.AddField(ctx, &db.Field{
		ProjectID: p1, InstrumentID: iid, FieldName: "age", FieldType: "text",
	}); err != nil {
		t.Fatalf("AddField: %v", err)
	}

	rec := e.do("GET", "/api/v1/projects", nil, admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin list status = %d", rec.Code)
	}
	var all []projectSummary
	e.decode(rec, &all)
	if len(all) != 2 || all[0].ProjectName != "Alpha" {
		t.Fatalf("admin listing = %+v, want both projects by name", all)
	}
	if all[0].RecordCount != 1 || all[0].InstrumentCount != 1 || all[0].FieldCount != 1 {
		t.Errorf("Alpha counts = %+v, want 1/1/1", all[0])
	}
	if all[1].ID != p2 || all[1].RecordCount != 0 {
		t.Errorf("Beta summary = %+v", all[1])
	}

	rec = e.do("GET", "/api/v1/projects", nil, member)
	var mine []projectSummary
	e.decode(rec, &mine)
	if len(mine) != 1 || mine[0].ID != p1 {
		t.Errorf("member listing = %+v, want only Alpha", mine)
	}

	rec = e.do("GET", "/api/v1/projects", nil, outsider)
	var none []projectSummary
	e.decode(rec, &none)
	if len(none) != 0 {
		t.Errorf("outsider listing = %+v, want empty (REQ-API-007)", none)
	}
}

// TestProjectsListCarriesMode: each summary carries the project's stored mode, so the
// overview badges its boxes from the list alone (REQ-API-049, REQ-UI-070), and a mode
// changed through the mode endpoint reads back on the next list.
func TestProjectsListCarriesMode(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("admin@example.org")
	member := e.mustUser("member@example.org")
	alpha := e.mustProject("Alpha")
	beta := e.mustProject("Beta")
	mustMember(t, e, member.ID, alpha)
	mustMember(t, e, member.ID, beta)
	if rec := e.do("PUT", "/api/v1/projects/"+itoa(beta)+"/mode",
		map[string]any{"mode": "production", "keep_data": true}, admin); rec.Code != http.StatusOK {
		t.Fatalf("mode change status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec := e.do("GET", "/api/v1/projects", nil, member)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out []projectSummary
	e.decode(rec, &out)
	modes := map[string]string{}
	for _, s := range out {
		modes[s.ProjectName] = s.Mode
	}
	if modes["Alpha"] != db.ModeDevelopment || modes["Beta"] != db.ModeProduction {
		t.Errorf("modes = %v, want Alpha development and Beta production", modes)
	}
}

// TestProjectsListCarriesLastAccessedAt: each summary carries the acting user's own last
// audited activity in that project (REQ-UI-071) — its newest event rather than its first,
// null where they have none, and never another member's. The list stays alphabetical.
func TestProjectsListCarriesLastAccessedAt(t *testing.T) {
	e := newEnv(t)
	first := e.mustUser("first@example.org")
	second := e.mustUser("second@example.org")

	ctx := context.Background()
	alpha := e.mustProject("Alpha")
	beta := e.mustProject("Beta")
	mustMember(t, e, first.ID, alpha)
	mustMember(t, e, first.ID, beta)
	mustMember(t, e, second.ID, alpha)

	// Audit rows go through the writer, because that is how production appends them: on
	// SQLite audit_events stops being a table once the first write rolls the year over
	// (Audit_Logging_Design.md §6.2), so only the writer knows where a row belongs. Its
	// clock is turned back to give the projects an order worth reporting.
	at := func(daysAgo int) time.Time { return time.Now().UTC().AddDate(0, 0, -daysAgo) }
	auditAs := func(userID, projectID int64, when time.Time) {
		e.t.Helper()
		e.Audit.Now = func() time.Time { return when }
		if err := e.Audit.Insert(ctx, audit.Entry{
			EventType: audit.RecordUpdated, Source: audit.SourceAPI,
			UserID: userID, ProjectID: projectID,
		}); err != nil {
			e.t.Fatalf("audit insert: %v", err)
		}
	}
	older, newer := at(23), at(5)
	secondAt := at(1)
	auditAs(first.ID, alpha, older)
	auditAs(first.ID, alpha, newer)     // the newer of first's two events is what reads back
	auditAs(second.ID, alpha, secondAt) // second's own history, invisible to first
	auditAs(first.ID, 0, at(0))         // no project (a login): belongs to none of them

	lastOf := func(user *db.User) map[string]*string {
		e.t.Helper()
		rec := e.do("GET", "/api/v1/projects", nil, user)
		if rec.Code != http.StatusOK {
			e.t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var out []projectSummary
		e.decode(rec, &out)
		byName := map[string]*string{}
		for _, s := range out {
			byName[s.ProjectName] = s.LastAccessedAt
		}

		return byName
	}

	mine := lastOf(first)
	if len(mine) != 2 {
		t.Fatalf("first's listing = %v, want both projects", mine)
	}
	if got, want := mine["Alpha"], newer.Format(auditLayout); got == nil || *got != want {
		t.Errorf("Alpha last_accessed_at = %s, want the newer event %s", deref(got), want)
	}
	if got := mine["Beta"]; got != nil {
		t.Errorf("Beta last_accessed_at = %s, want null — first never worked there", deref(got))
	}
	if other := lastOf(second); other["Alpha"] == nil || *other["Alpha"] != secondAt.Format(auditLayout) {
		t.Errorf("second sees Alpha at %s, want their own event's time", deref(other["Alpha"]))
	}
}

// auditLayout is the stored timestamp layout (db.datetimeLayout) that
// last_accessed_at carries verbatim (REQ-UI-071).
const auditLayout = "2006-01-02 15:04:05"

// deref renders an optional string for a failure message.
func deref(v *string) string {
	if v == nil {
		return "<null>"
	}

	return *v
}

// TestProjectGetDetail: a role-less member gets full metadata plus arms with
// canonically ordered events and instruments with field counts (§4.5).
func TestProjectGetDetail(t *testing.T) {
	e := newEnv(t)
	member := e.mustUser("member@example.org")
	ctx := context.Background()
	pid := e.mustProject("8DISC")
	mustMember(t, e, member.ID, pid)
	// mustProject bypasses the API's single-arm creation — add arm 1 here.
	armID, err := e.Store.AddArm(ctx, &db.Arm{ProjectID: pid, ArmNum: 1})
	if err != nil {
		t.Fatalf("AddArm: %v", err)
	}
	if _, err := e.Store.AddEvent(ctx, &db.Event{
		ProjectID: pid, ArmID: armID, EventName: "baseline", UniqueEventName: "baseline_arm_1",
	}); err != nil {
		t.Fatalf("AddEvent: %v", err)
	}
	iid, err := e.Store.AddInstrument(ctx, &db.Instrument{ProjectID: pid, Name: "intake"})
	if err != nil {
		t.Fatalf("AddInstrument: %v", err)
	}
	if _, err := e.Store.AddField(ctx, &db.Field{
		ProjectID: pid, InstrumentID: iid, FieldName: "age", FieldType: "text",
	}); err != nil {
		t.Fatalf("AddField: %v", err)
	}
	// Two records: the detail carries the project's record count so a project
	// page needs one read for its summary (REQ-UI-017).
	for _, recordID := range []string{"r1", "r2"} {
		if err := e.Store.CreateRecordEntity(ctx, &db.RecordEntity{ProjectID: pid, RecordID: recordID}); err != nil {
			t.Fatalf("CreateRecordEntity(%s): %v", recordID, err)
		}
	}

	rec := e.do("GET", "/api/v1/projects/"+itoa(pid), nil, member)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var d projectDetail
	e.decode(rec, &d)
	if d.ProjectName != "8DISC" {
		t.Errorf("project_name = %q", d.ProjectName)
	}
	if len(d.Arms) != 1 || d.Arms[0].ArmNum != 1 || len(d.Arms[0].Events) != 1 {
		t.Fatalf("arms = %+v", d.Arms)
	}
	if ev := d.Arms[0].Events[0]; ev.UniqueEventName != "baseline_arm_1" || ev.ArmNum != 1 {
		t.Errorf("event = %+v", ev)
	}
	if len(d.Instruments) != 1 || d.Instruments[0].Name != "intake" ||
		d.Instruments[0].FieldCount != 1 {
		t.Errorf("instruments = %+v", d.Instruments)
	}
	if d.RecordCount != 2 {
		t.Errorf("record_count = %d, want 2 (REQ-UI-017)", d.RecordCount)
	}
}

// TestProjectGetAccessRules: a non-member gets the uniform 403 that never
// discloses existence; an unknown id is 404; a member whose role grants no
// data access fails the read_only floor (§4.5).
func TestProjectGetAccessRules(t *testing.T) {
	e := newEnv(t)
	outsider := e.mustUser("outsider@example.org")
	locked := e.mustUser("locked@example.org")
	pid := e.mustProject("8DISC")

	if rec := e.do("GET", "/api/v1/projects/"+itoa(pid), nil, outsider); rec.Code != http.StatusForbidden {
		t.Errorf("non-member status = %d, want 403 (REQ-API-007)", rec.Code)
	}
	if rec := e.do("GET", "/api/v1/projects/999", nil, outsider); rec.Code != http.StatusNotFound {
		t.Errorf("unknown id status = %d, want 404", rec.Code)
	}

	ctx := context.Background()
	roleID, err := e.Store.CreateRole(ctx, &db.Role{ProjectID: pid, RoleName: "observer"},
		[]db.RoleArm{{ArmNum: 1, DataAccessLevel: "no_access", ExportLevel: "export_none"}}, nil)
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	if _, err := e.Store.AddAssignment(ctx, &db.Assignment{
		UserID: locked.ID, ProjectID: pid, RoleID: nullInt64(roleID),
	}); err != nil {
		t.Fatalf("AddAssignment: %v", err)
	}
	if rec := e.do("GET", "/api/v1/projects/"+itoa(pid), nil, locked); rec.Code != http.StatusForbidden {
		t.Errorf("no-data member status = %d, want 403", rec.Code)
	}
}

// TestProjectUpdate: a role-less member (project_admin per REQ-AUTH-022)
// applies a partial update; the audit entry carries old and new values
// (§3.3); an idempotent repeat writes no second entry (REQ-API-042).
func TestProjectUpdate(t *testing.T) {
	e := newEnv(t)
	member := e.mustUser("member@example.org")
	pid := e.mustProject("8DISC")
	mustMember(t, e, member.ID, pid)

	rec := e.do("PUT", "/api/v1/projects/"+itoa(pid),
		map[string]any{"pi_name": "New PI", "dm_email": nil}, member)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var d projectDetail
	e.decode(rec, &d)
	if d.PIName != "New PI" || d.ProjectName != "8DISC" {
		t.Errorf("updated = %+v", d.projectObject)
	}

	types := e.auditTypes()
	if !hasType(types, "project_updated") {
		t.Fatalf("audit types = %v, want project_updated", types)
	}
	var details string
	if err := e.Store.DB.QueryRow(
		`SELECT details FROM audit_events WHERE event_type = 'project_updated'`).
		Scan(&details); err != nil {
		t.Fatalf("audit query: %v", err)
	}
	for _, want := range []string{`"pi_name"`, `"old":""`, `"new":"New PI"`} {
		if !contains(details, want) {
			t.Errorf("audit details = %s, want %s", details, want)
		}
	}

	before := len(e.auditTypes())
	rec = e.do("PUT", "/api/v1/projects/"+itoa(pid), map[string]any{"pi_name": "New PI"}, member)
	if rec.Code != http.StatusOK {
		t.Fatalf("idempotent PUT status = %d", rec.Code)
	}
	if len(e.auditTypes()) != before {
		t.Error("no-op PUT wrote audit entries")
	}
}

// TestProjectDescription: the optional multi-line description (REQ-DB-059) is
// stored as given on create, returned by the detail read, changed and cleared by
// PUT with an audited old/new pair, and "" means none: it reads back as null, the
// same as a project created without one.
func TestProjectDescription(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("admin@example.org")
	text := "Population cohort.\nFollow-up every second year.\n\n  Indented — æøå."

	rec := e.do("POST", "/api/v1/projects", map[string]any{
		"project_name": "DESCR", "organization": "OUS",
		"pi_name": "Ole Bull", "pi_email": "ole@example.org",
		"participant_names": "DESCR_[0-9][0-9][0-9]", "description": text,
	}, admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var created projectObject
	e.decode(rec, &created)
	if created.Description == nil || *created.Description != text {
		t.Fatalf("created description = %v, want %q", created.Description, text)
	}
	pid := itoa(created.ID)

	rec = e.do("GET", "/api/v1/projects/"+pid, nil, admin)
	var d projectDetail
	e.decode(rec, &d)
	if d.Description == nil || *d.Description != text {
		t.Errorf("detail description = %v, want %q", d.Description, text)
	}

	// Change it: audited with old and new, line breaks intact.
	changed := "Line one\nLine two"
	rec = e.do("PUT", "/api/v1/projects/"+pid, map[string]any{"description": changed}, admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}
	d = projectDetail{}
	e.decode(rec, &d)
	if d.Description == nil || *d.Description != changed {
		t.Errorf("updated description = %v, want %q", d.Description, changed)
	}
	var details string
	if err := e.Store.DB.QueryRow(`SELECT details FROM audit_events
		WHERE event_type = 'project_updated' ORDER BY id DESC LIMIT 1`).Scan(&details); err != nil {
		t.Fatalf("audit query: %v", err)
	}
	for _, want := range []string{`"description"`, `"new":"Line one\nLine two"`} {
		if !contains(details, want) {
			t.Errorf("audit details = %s, want %s", details, want)
		}
	}

	// "" clears it like null: one stored form for "none".
	rec = e.do("PUT", "/api/v1/projects/"+pid, map[string]any{"description": ""}, admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("clearing PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}
	d = projectDetail{}
	e.decode(rec, &d)
	if d.Description != nil {
		t.Errorf("description after clearing = %q, want null", *d.Description)
	}
	stored, err := e.Store.GetProject(context.Background(), created.ID)
	if err != nil || stored == nil || stored.Description.Valid {
		t.Errorf("stored description after clearing = %+v (%v), want NULL", stored, err)
	}
	before := len(e.auditTypes())
	rec = e.do("PUT", "/api/v1/projects/"+pid, map[string]any{"description": nil}, admin)
	if rec.Code != http.StatusOK || len(e.auditTypes()) != before {
		t.Errorf("clearing an absent description: status %d, audit entries %d → %d, want 200 and none",
			rec.Code, before, len(e.auditTypes()))
	}

	// A wrong type is refused; created with "" is the same as created without.
	rec = e.do("PUT", "/api/v1/projects/"+pid, map[string]any{"description": 7}, admin)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("numeric description: status = %d, want 400", rec.Code)
	}
	rec = e.do("POST", "/api/v1/projects", map[string]any{
		"project_name": "NODESCR", "organization": "OUS",
		"pi_name": "Ole Bull", "pi_email": "ole@example.org",
		"participant_names": "NODESCR_[0-9][0-9][0-9]", "description": "",
	}, admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create with empty description: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var bare projectObject
	e.decode(rec, &bare)
	if bare.Description != nil {
		t.Errorf("description created as \"\" = %q, want null", *bare.Description)
	}
}

// TestProjectRecordNaming: the detail carries record_naming, 'manual' by
// default (REQ-DB-045); PUT switches between the two modes and audits old
// and new; any other value is 400; an idempotent repeat writes nothing
// (REQ-API-151).
func TestProjectRecordNaming(t *testing.T) {
	e := newEnv(t)
	member := e.mustUser("member@example.org")
	pid := e.mustProject("8DISC")
	mustMember(t, e, member.ID, pid)

	rec := e.do("GET", "/api/v1/projects/"+itoa(pid), nil, member)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var d projectDetail
	e.decode(rec, &d)
	if d.RecordNaming != "manual" {
		t.Errorf("record_naming = %q, want manual (REQ-DB-045)", d.RecordNaming)
	}

	rec = e.do("PUT", "/api/v1/projects/"+itoa(pid), map[string]any{"record_naming": "auto"}, member)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT auto status = %d, body = %s", rec.Code, rec.Body.String())
	}
	d = projectDetail{}
	e.decode(rec, &d)
	if d.RecordNaming != "auto" {
		t.Errorf("record_naming after PUT = %q, want auto", d.RecordNaming)
	}

	var details string
	if err := e.Store.DB.QueryRow(
		`SELECT details FROM audit_events WHERE event_type = 'project_updated' ORDER BY id DESC LIMIT 1`).
		Scan(&details); err != nil {
		t.Fatalf("audit query: %v", err)
	}
	for _, want := range []string{`"record_naming"`, `"old":"manual"`, `"new":"auto"`} {
		if !contains(details, want) {
			t.Errorf("audit details = %s, want %s", details, want)
		}
	}

	for _, bad := range []any{"sequential", "", 1, nil} {
		rec := e.do("PUT", "/api/v1/projects/"+itoa(pid), map[string]any{"record_naming": bad}, member)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("record_naming %v status = %d, want 400 (REQ-API-151)", bad, rec.Code)
		}
	}

	before := len(e.auditTypes())
	rec = e.do("PUT", "/api/v1/projects/"+itoa(pid), map[string]any{"record_naming": "auto"}, member)
	if rec.Code != http.StatusOK {
		t.Fatalf("idempotent PUT status = %d", rec.Code)
	}
	if len(e.auditTypes()) != before {
		t.Error("no-op record_naming PUT wrote audit entries")
	}
}

// TestProjectUpdateGuards: renaming onto an existing name is 409; a member
// without project_admin and a non-member are both 403.
func TestProjectUpdateGuards(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("admin@example.org")
	plain := e.mustUser("plain@example.org")
	ctx := context.Background()
	p1 := e.mustProject("Alpha")
	e.mustProject("Beta")
	if _, err := e.Store.AddAssignment(ctx, &db.Assignment{UserID: plain.ID, ProjectID: p1}); err != nil {
		t.Fatalf("AddAssignment: %v", err)
	}

	// role-less member is project_admin — the duplicate rename must 409.
	if rec := e.do("PUT", "/api/v1/projects/"+itoa(p1),
		map[string]any{"project_name": "Beta"}, plain); rec.Code != http.StatusConflict {
		t.Errorf("duplicate rename status = %d, want 409", rec.Code)
	}

	roleID, err := e.Store.CreateRole(ctx, &db.Role{ProjectID: p1, RoleName: "worker"},
		[]db.RoleArm{{ArmNum: 1, DataAccessLevel: "view_edit", ExportLevel: "export_none"}}, nil)
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	worker := e.mustUser("worker@example.org")
	if _, err := e.Store.AddAssignment(ctx, &db.Assignment{
		UserID: worker.ID, ProjectID: p1, RoleID: nullInt64(roleID),
	}); err != nil {
		t.Fatalf("AddAssignment: %v", err)
	}
	if rec := e.do("PUT", "/api/v1/projects/"+itoa(p1),
		map[string]any{"pi_name": "X"}, worker); rec.Code != http.StatusForbidden {
		t.Errorf("non-project-admin status = %d, want 403", rec.Code)
	}
	if rec := e.do("PUT", "/api/v1/projects/"+itoa(p1), map[string]any{"pi_name": "X"},
		admin); rec.Code != http.StatusOK {
		t.Errorf("is_admin status = %d, want 200 (REQ-AUTH-023)", rec.Code)
	}
}

// TestProjectDetailCarriesEffectivePermissions: the project detail read returns
// the acting user's effective levels so the web layer can gate its rendering
// (REQ-API-126) — full levels for is_admin and for a role-less member
// (REQ-AUTH-023/022), otherwise the role's grants with no implicit access on an
// ungranted arm (REQ-AUTH-019) — one entry per project arm in every case.
func TestProjectDetailCarriesEffectivePermissions(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("admin@example.org")
	projectID := e.mustProject("8DISC")
	e.mustArm(projectID, 1)
	e.mustArm(projectID, 2)

	// check fetches the detail as actor and asserts its permissions block.
	check := func(actor *db.User, projectAdmin bool, want map[int][2]string) {
		t.Helper()
		rec := e.do("GET", "/api/v1/projects/"+itoa(projectID), nil, actor)
		if rec.Code != http.StatusOK {
			t.Fatalf("get as %s: %d %s", actor.Email, rec.Code, rec.Body.String())
		}
		var d projectDetail
		e.decode(rec, &d)
		p := d.Permissions
		if p.ProjectAdmin != projectAdmin {
			t.Errorf("%s: project_admin = %v, want %v", actor.Email, p.ProjectAdmin, projectAdmin)
		}
		if len(p.Arms) != len(want) {
			t.Fatalf("%s: arms = %+v, want one entry per project arm", actor.Email, p.Arms)
		}
		for _, a := range p.Arms {
			w, ok := want[a.ArmNum]
			if !ok || a.DataAccessLevel != w[0] || a.ExportLevel != w[1] {
				t.Errorf("%s: arm %d = %+v, want %v", actor.Email, a.ArmNum, a, w)
			}
		}
	}
	full := func() map[int][2]string {
		return map[int][2]string{
			1: {"view_edit", "export_full"},
			2: {"view_edit", "export_full"},
		}
	}

	// is_admin covers every arm (REQ-AUTH-023).
	check(admin, true, full())

	// A member on a role sees that role's grants; the arm the role does not
	// grant reports the no-access default instead of being absent.
	rec := e.do("POST", "/api/v1/projects/"+itoa(projectID)+"/roles", map[string]any{
		"name": "data-entry",
		"arms": map[string]any{"1": map[string]string{"data": "view_edit", "export": "export_de_identified"}},
	}, admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create role: %d %s", rec.Code, rec.Body.String())
	}
	entry := e.mustUser("entry@example.org")
	rec = e.do("PUT", "/api/v1/projects/"+itoa(projectID)+"/users/"+itoa(entry.ID),
		map[string]any{"role": "data-entry"}, admin)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("add member: %d %s", rec.Code, rec.Body.String())
	}
	check(entry, false, map[int][2]string{
		1: {"view_edit", "export_de_identified"},
		2: {"no_access", "export_none"},
	})

	// A role-less member holds full permissions including project_admin
	// (REQ-AUTH-022).
	open := e.mustUser("open@example.org")
	mustMember(t, e, open.ID, projectID)
	check(open, true, full())

	// PUT answers with the same shape, permissions included (REQ-API-126).
	rec = e.do("PUT", "/api/v1/projects/"+itoa(projectID), map[string]any{"pi_name": "New PI"}, open)
	if rec.Code != http.StatusOK {
		t.Fatalf("update: %d %s", rec.Code, rec.Body.String())
	}
	var updated projectDetail
	e.decode(rec, &updated)
	if !updated.Permissions.ProjectAdmin || len(updated.Permissions.Arms) != 2 {
		t.Errorf("PUT permissions = %+v, want the GET shape (REQ-API-126)", updated.Permissions)
	}

	// The block is disclosed to nobody the read itself is denied for: a member
	// whose role grants nothing keeps the uniform 403 of REQ-API-051/007 and
	// learns nothing from it.
	rec = e.do("POST", "/api/v1/projects/"+itoa(projectID)+"/roles",
		map[string]any{"name": "viewer-none"}, admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create empty role: %d %s", rec.Code, rec.Body.String())
	}
	none := e.mustUser("none@example.org")
	rec = e.do("PUT", "/api/v1/projects/"+itoa(projectID)+"/users/"+itoa(none.ID),
		map[string]any{"role": "viewer-none"}, admin)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("add member with empty role: %d %s", rec.Code, rec.Body.String())
	}
	for _, actor := range []*db.User{none, e.mustUser("outsider@example.org")} {
		rec = e.do("GET", "/api/v1/projects/"+itoa(projectID), nil, actor)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403", actor.Email, rec.Code)
		}
		if contains(rec.Body.String(), "permissions") {
			t.Errorf("%s: rejected read leaked permissions: %s", actor.Email, rec.Body.String())
		}
	}
}

// TestProjectDetailCarriesPairGrants pins permissions.grants[] of §4.5: one
// entry per mapped (instrument, event) pair as it resolves for the caller — its
// own grant where the role names one, the arm default otherwise — in the
// arm-then-event order of the design listing (REQ-API-126, REQ-AUTH-069), and
// the two rights where they are actually held (REQ-AUTH-070).
func TestProjectDetailCarriesPairGrants(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin := e.mustAdmin("admin@example.org")
	projectID := e.mustProject("PAIRWISE")
	armID := e.mustArm(projectID, 1)
	v1 := e.mustEvent(projectID, armID, "Visit 1", "v1_arm_1")
	addInstrument := func(name string, position int) int64 {
		e.t.Helper()
		id, err := e.Store.AddInstrument(ctx, &db.Instrument{
			ProjectID: projectID, Name: name, Position: position,
		})
		if err != nil {
			e.t.Fatalf("AddInstrument %s: %v", name, err)
		}
		return id
	}
	intake := addInstrument("intake", 1)
	feedback := addInstrument("feedback", 2)
	e.mustMap(projectID, armID,
		db.InstrumentEvent{InstrumentID: intake, EventID: v1},
		db.InstrumentEvent{InstrumentID: feedback, EventID: v1},
	)
	roleID, err := e.Store.CreateRole(ctx, &db.Role{ProjectID: projectID, RoleName: "entry"},
		[]db.RoleArm{{ArmNum: 1, DataAccessLevel: "read_only", ExportLevel: "export_full"}}, nil)
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	entry := e.mustUser("entry@example.org")
	e.mustMemberWithRole(projectID, entry, roleID)

	detail := func(actor *db.User) projectPermissions {
		t.Helper()
		rec := e.do("GET", "/api/v1/projects/"+itoa(projectID), nil, actor)
		if rec.Code != http.StatusOK {
			t.Fatalf("get detail: %d %s", rec.Code, rec.Body.String())
		}
		var d projectDetail
		e.decode(rec, &d)
		return d.Permissions
	}

	// Nothing named by the role yet: every pair reports the arm default, and an
	// arm default carries neither right (REQ-AUTH-070). The order is the design's
	// own — arm, then event, then instrument position.
	before := detail(entry)
	if len(before.Grants) != 2 {
		t.Fatalf("grants = %+v, want one row per mapped pair", before.Grants)
	}
	if before.Grants[0].Instrument != "intake" || before.Grants[1].Instrument != "feedback" {
		t.Errorf("grant order = %s, %s, want intake then feedback",
			before.Grants[0].Instrument, before.Grants[1].Instrument)
	}
	for _, g := range before.Grants {
		if g.UniqueEventName != "v1_arm_1" || g.DataAccessLevel != "read_only" ||
			g.ExportLevel != "export_full" || g.DeleteValues || g.EditSurveys {
			t.Errorf("inherited pair = %+v, want the arm default with neither right", g)
		}
	}

	// Name one pair: its levels and rights resolve there and nowhere else.
	rec := e.do("PUT", "/api/v1/projects/"+itoa(projectID)+"/roles/"+itoa(roleID), map[string]any{
		"name": "entry",
		"arms": map[string]any{"1": map[string]string{"data": "read_only", "export": "export_full"}},
		"grants": []map[string]any{{
			"event": "v1_arm_1", "instrument": "intake",
			"data": "view_edit", "export": "export_de_identified",
			"delete_values": true, "edit_surveys": false,
		}},
	}, admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("update role: %d %s", rec.Code, rec.Body.String())
	}

	var named, other projectPairPermissions
	for _, g := range detail(entry).Grants {
		if g.Instrument == "intake" {
			named = g
		} else {
			other = g
		}
	}
	if named.DataAccessLevel != "view_edit" || named.ExportLevel != "export_de_identified" ||
		!named.DeleteValues || named.EditSurveys {
		t.Errorf("granted pair = %+v, want the grant's levels with delete_values", named)
	}
	if other.DataAccessLevel != "read_only" || other.ExportLevel != "export_full" ||
		other.DeleteValues || other.EditSurveys {
		t.Errorf("neighbouring pair = %+v, want the untouched arm default", other)
	}

	// is_admin holds both rights on every arm and every pair (REQ-AUTH-023).
	full := detail(admin)
	for _, a := range full.Arms {
		if !a.DeleteValues || !a.EditSurveys {
			t.Errorf("admin arm = %+v, want both rights on the default", a)
		}
	}
	for _, g := range full.Grants {
		if !g.DeleteValues || !g.EditSurveys {
			t.Errorf("admin pair = %+v, want both rights", g)
		}
	}
}
