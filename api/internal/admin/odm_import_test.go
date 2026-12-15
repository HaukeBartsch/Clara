package admin

// The ODM importer's own contract (REQ-API-170, Design/ODM_Interchange_Design.md §6.2,
// §7): a document becomes a **new** project — its structure in one transaction, its
// records one each afterwards — and what cannot be represented is answered with a
// problem list while nothing is written (REQ-ODM-040/054). The round trip is the
// promise these tests hold hardest: a CLARA file imported into CLARA reproduces the
// project it came from, values included (REQ-ODM-050).

import (
	"context"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"csms/api/internal/audit"
	"csms/api/internal/db"
)

func TestODMRestoreIdentifierAllowsEmptyEarlierInstrument(t *testing.T) {
	d := &stagedDesign{Instruments: []stagedInstrument{
		{ID: 1, Name: "empty", Position: 1},
		{ID: 2, Name: "data", Position: 2, Fields: []stagedField{
			{ID: 21, InstrumentID: 2, FieldName: "other", Position: 1},
			{ID: 22, InstrumentID: 2, FieldName: "study_key", Position: 2},
		}},
	}}
	mdv := &odmMetaDataVersion{
		groups: []*odmGroupDef{{itemRefs: []odmItemRef{{oid: "key", keySequence: true}}}},
		items:  []*odmItemDef{{oid: "key", name: "study_key"}},
	}
	problems := &odmProblems{}

	if err := (&Handler{}).odmRestoreIdentifier(d, mdv, problems); err != nil {
		t.Fatalf("odmRestoreIdentifier: %v", err)
	}
	got := d.firstFieldID()
	if got != 22 {
		t.Fatalf("identifier field id = %d, want 22", got)
	}
}

// seedInterchange builds a project that exercises the parts of the design an ODM
// document has to carry: two arms with events, a coded dropdown, a checkbox, a matrix
// group, an instrument repeating at one event, and records whose values include the
// identifier row every write path stores (GD-8).
func (e *env) seedInterchange() int64 {
	e.t.Helper()
	ctx := context.Background()
	projectID := e.mustProject("Interchange source")

	arm1 := e.mustArm(projectID, 1)
	arm2 := e.mustArm(projectID, 2)
	baseline := e.mustEvent(projectID, arm1, "Baseline", "baseline_arm_1")
	followup := e.mustEvent(projectID, arm1, "Followup", "followup_arm_1")
	e.mustEvent(projectID, arm2, "Baseline", "baseline_arm_2")

	add := func(instrumentID int64, f db.Field) {
		e.t.Helper()
		f.ProjectID, f.InstrumentID = projectID, instrumentID
		if _, err := e.Store.AddField(ctx, &f); err != nil {
			e.t.Fatalf("AddField %s: %v", f.FieldName, err)
		}
	}

	demography := e.mustInstrument(projectID, "demography")
	add(demography, db.Field{FieldName: "record_id", FieldType: "text", Position: 1})
	add(demography, db.Field{FieldName: "age", FieldType: "text", Position: 2,
		ValidationType: sql.NullString{String: "integer", Valid: true},
		// Bounds travel as ODM's own RangeCheck, whose CheckValue is text in both
		// dialects — a shape the schema gate only sees if the fixture has one.
		ValidationMin: sql.NullString{String: "0", Valid: true},
		ValidationMax: sql.NullString{String: "120", Valid: true}})
	add(demography, db.Field{FieldName: "sex", FieldType: "dropdown", Position: 3,
		Choices: sql.NullString{String: "1$Male##2$Female", Valid: true}, Required: true})
	add(demography, db.Field{FieldName: "symptoms", FieldType: "checkbox", Position: 4,
		Choices: sql.NullString{String: "1$Mild##2$Severe", Valid: true}, PersonalInformation: true})

	vitals := e.mustInstrument(projectID, "vitals")
	add(vitals, db.Field{FieldName: "weight", FieldType: "text", Position: 1,
		ValidationType: sql.NullString{String: "floating point", Valid: true}})
	add(vitals, db.Field{FieldName: "sbp", FieldType: "text", Position: 2,
		MatrixGroup: sql.NullString{String: "bp_group", Valid: true}})
	add(vitals, db.Field{FieldName: "dbp", FieldType: "text", Position: 3,
		MatrixGroup: sql.NullString{String: "bp_group", Valid: true}})
	// A calculated field is the only thing that makes the export declare a MethodDef,
	// and a bounded one the only thing that makes it write a RangeCheck: both are
	// shapes each dialect spells its own way, so the schema check needs them here
	// (REQ-ODM-047).
	add(vitals, db.Field{FieldName: "bmi", FieldType: "calculated", Position: 4,
		Calculation: sql.NullString{String: "[baseline_arm_1][weight]", Valid: true}})

	adverse := e.mustInstrument(projectID, "adverse_event")
	add(adverse, db.Field{FieldName: "term", FieldType: "notes", Position: 1})

	e.mustMap(projectID, arm1,
		db.InstrumentEvent{InstrumentID: demography, EventID: baseline},
		db.InstrumentEvent{InstrumentID: vitals, EventID: baseline},
		db.InstrumentEvent{InstrumentID: vitals, EventID: followup},
		db.InstrumentEvent{InstrumentID: adverse, EventID: baseline})
	tx, err := e.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		e.t.Fatalf("BeginTx: %v", err)
	}
	if err := e.Store.SetRepeatingEventsTx(ctx, tx, adverse, []int64{baseline}); err != nil {
		e.t.Fatalf("SetRepeatingEventsTx: %v", err)
	}
	if err := tx.Commit(); err != nil {
		e.t.Fatalf("commit repeating: %v", err)
	}

	for _, record := range []string{"S1", "S2"} {
		e.mustRecord(projectID, record)
		e.mustValue(projectID, record, "baseline_arm_1", "", "record_id", record)
		e.mustValue(projectID, record, "baseline_arm_1", "", "age", "40")
		e.mustValue(projectID, record, "baseline_arm_1", "", "sex", "1")
		e.mustValue(projectID, record, "baseline_arm_1", "", "symptoms___1", "1")
		e.mustValue(projectID, record, "baseline_arm_1", "", "weight", "72.5")
		e.mustValue(projectID, record, "baseline_arm_1", "", "sbp", "120")
		e.mustValue(projectID, record, "baseline_arm_1", "", "dbp", "80")
	}
	// Two instances of the form that repeats: the second lives in its own slot
	// (REQ-DB-048), which is the part of a round trip a flat comparison would miss.
	e.mustInstanceValue(projectID, "S1", "baseline_arm_1", "adverse_event", 1, "term", "headache")
	e.mustInstanceValue(projectID, "S1", "baseline_arm_1", "adverse_event", 2, "term", "nausea")
	// Every row of a record names it (REQ-API-028), which is what the export reads
	// back and puts on each row — so the identifier is stored per event row here, as it
	// would be for a record written through the data API rather than only once.
	e.mustValue(projectID, "S2", "followup_arm_1", "", "record_id", "S2")
	e.mustValue(projectID, "S2", "followup_arm_1", "", "weight", "74.0")

	return projectID
}

// designDump lists a project's structure as sortable lines: every field with the
// attributes an interchange file carries, then every mapped pair with its flag.
func (e *env) designDump(projectID int64) []string {
	e.t.Helper()
	rows, err := e.Store.DB.QueryContext(context.Background(),
		`SELECT i.name, f.field_name, f.field_type, COALESCE(f.choices,''),
		        COALESCE(f.validation_type,''), COALESCE(f.matrix_group,''), f.required, f.position,
		        COALESCE(f.branching_logic,''), f.personal_information, f.direct_identifier, f.export_approved,
		        COALESCE(f.validation_min,''), COALESCE(f.validation_max,''), COALESCE(f.calculation,'')
		 FROM fields f JOIN instruments i ON i.id = f.instrument_id
		 WHERE f.project_id = ? ORDER BY i.position, f.position`, projectID)
	if err != nil {
		e.t.Fatalf("design dump: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var instrument, fieldName, fieldType, choices, validationType, matrixGroup, branching string
		var minBound, maxBound, calculation string
		var required, personal, identifier, approved bool
		var position int
		if err := rows.Scan(&instrument, &fieldName, &fieldType, &choices, &validationType,
			&matrixGroup, &required, &position, &branching, &personal, &identifier, &approved,
			&minBound, &maxBound, &calculation); err != nil {
			e.t.Fatalf("design scan: %v", err)
		}
		// The bounds and the expression ride here too: a RangeCheck and a MethodDef are
		// part of what an interchange file promises back (REQ-ODM-047, REQ-ODM-050).
		out = append(out, fmt.Sprintf("%s|%s|%s|choices=%s|vt=%s|matrix=%s|required=%v|pos=%d|branch=%s|pi=%v|id=%v|ok=%v|min=%s|max=%s|calc=%s",
			instrument, fieldName, fieldType, choices, validationType, matrixGroup,
			required, position, branching, personal, identifier, approved, minBound, maxBound, calculation))
	}

	mappings, err := e.Store.DB.QueryContext(context.Background(),
		`SELECT a.arm_num, i.name, e.unique_event_name, ie.is_repeating
		 FROM instrument_events ie
		 JOIN events e ON e.id = ie.event_id
		 JOIN arms a ON a.id = e.arm_id
		 JOIN instruments i ON i.id = ie.instrument_id
		 WHERE e.project_id = ? ORDER BY a.arm_num, i.name, e.unique_event_name`, projectID)
	if err != nil {
		e.t.Fatalf("mapping dump: %v", err)
	}
	defer mappings.Close()
	for mappings.Next() {
		var armNum int
		var instrument, unique string
		var repeating bool
		if err := mappings.Scan(&armNum, &instrument, &unique, &repeating); err != nil {
			e.t.Fatalf("mapping scan: %v", err)
		}
		out = append(out, fmt.Sprintf("map|%d|%s|%s|repeating=%v", armNum, instrument, unique, repeating))
	}
	return out
}

// valueDump lists every stored value of a project as a sortable line.
func (e *env) valueDump(projectID int64) []string {
	e.t.Helper()
	rows, err := e.Store.DB.QueryContext(context.Background(),
		`SELECT record_id, unique_event_name, repeating_instrument, repeating_instance_number, field_name, value
		 FROM data WHERE project_id = ?
		 ORDER BY record_id, unique_event_name, repeating_instrument, repeating_instance_number, field_name`, projectID)
	if err != nil {
		e.t.Fatalf("value dump: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var record, event, slot, fieldName, value string
		var instance int
		if err := rows.Scan(&record, &event, &slot, &instance, &fieldName, &value); err != nil {
			e.t.Fatalf("value scan: %v", err)
		}
		out = append(out, fmt.Sprintf("%s|%s|%s|%d|%s=%s", record, event, slot, instance, fieldName, value))
	}
	return out
}

func TestImportODMRoundTrip(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("odm-roundtrip@example.org")
	sourceID := e.seedInterchange()

	exported := e.do("GET", "/api/v1/projects/"+itoa(sourceID)+"/export/odm", nil, admin)
	if exported.Code != http.StatusOK {
		t.Fatalf("export status = %d: %s", exported.Code, exported.Body.String())
	}

	rec := e.do("POST", "/api/v1/projects/import/odm?project_name=Cohort%20Copy", exported.Body.String(), admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("import status = %d: %s", rec.Code, rec.Body.String())
	}
	var report odmImportReport
	e.decode(rec, &report)
	if report.DryRun || report.ProjectID == 0 || report.ProjectName != "Cohort Copy" {
		t.Errorf("report = %+v", report)
	}
	if len(report.Problems) != 0 {
		t.Errorf("a CLARA document imported with %d problems: %+v", len(report.Problems), report.Problems)
	}
	if report.Arms != 2 || report.Instruments != 3 || report.Fields != 9 || report.Events != 3 {
		t.Errorf("counts = arms %d, instruments %d, fields %d, events %d, want 2/3/9/3",
			report.Arms, report.Instruments, report.Fields, report.Events)
	}
	if report.RecordsAdded != 2 || report.RecordsFailed != 0 {
		t.Errorf("records = added %d, failed %d, want 2/0", report.RecordsAdded, report.RecordsFailed)
	}

	// Structure and values are the round trip's whole promise: compare them line by
	// line rather than trusting the counts above (REQ-ODM-050).
	wantDesign, gotDesign := e.designDump(sourceID), e.designDump(report.ProjectID)
	if len(wantDesign) != len(gotDesign) {
		t.Fatalf("the copy holds %d design lines, the source %d:\n source: %v\n copy:   %v",
			len(gotDesign), len(wantDesign), wantDesign, gotDesign)
	}
	for i := range wantDesign {
		if wantDesign[i] != gotDesign[i] {
			t.Errorf("design line %d differs\n source: %s\n copy:   %s", i, wantDesign[i], gotDesign[i])
		}
	}
	wantValues, gotValues := e.valueDump(sourceID), e.valueDump(report.ProjectID)
	if len(wantValues) != len(gotValues) {
		t.Fatalf("the copy holds %d values, the source %d:\n source: %v\n copy:   %v",
			len(gotValues), len(wantValues), wantValues, gotValues)
	}
	for i := range wantValues {
		if wantValues[i] != gotValues[i] {
			t.Errorf("value line %d differs\n source: %s\n copy:   %s", i, wantValues[i], gotValues[i])
		}
	}

	// One odm_import row for one import, holding counts and never a value (§9).
	if n := e.auditCount(audit.ODMImport, report.ProjectID); n != 1 {
		t.Errorf("odm_import audit rows = %d, want 1", n)
	}
	for _, details := range e.auditDetails(audit.ODMImport, report.ProjectID) {
		for _, key := range []string{"project_id", "dry_run", "arms", "events", "instruments", "fields",
			"records_added", "records_failed", "problems"} {
			if _, ok := details[key]; !ok {
				t.Errorf("audit details carry no %q: %+v", key, details)
			}
		}
		raw, _ := json.Marshal(details)
		for _, forbidden := range []string{"headache", "nausea", "72.5", "Male", "demography"} {
			if strings.Contains(string(raw), forbidden) {
				t.Errorf("audit details hold %q, which no value or name from the document may be: %s", forbidden, raw)
			}
		}
	}
}

// tinyODM is a complete ODM 1.3 document in the importer's own terms: one event, one
// form, two items — the identifier keyed with KeySequence (GD-8) and an integer — with
// the records substituted for %s. It carries no CLARA extension at all, which is what
// REQ-ODM-052 asks the importer to accept.
func tinyODM(records string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<ODM xmlns="http://www.cdisc.org/ns/odm/v1.3" FileType="Snapshot" ODMVersion="1.3.2" FileOID="tiny" CreationDateTime="2026-10-24T00:00:00Z">
 <Study OID="STY_tiny"><GlobalVariables><StudyName>Tiny study</StudyName></GlobalVariables>
  <MetaDataVersion OID="MDV_tiny" Name="Tiny study">
   <Protocol><StudyEventRef StudyEventOID="EVT_visit_arm_1" OrderNumber="1"/></Protocol>
   <StudyEventDef OID="EVT_visit_arm_1" Name="visit_arm_1" Type="Scheduled" Repeating="No">
    <FormRef FormOID="FRM_form" OrderNumber="1"/>
   </StudyEventDef>
   <FormDef OID="FRM_form" Name="form"><ItemGroupRef ItemGroupOID="IG_form" OrderNumber="1"/></FormDef>
   <ItemGroupDef OID="IG_form" Name="form" Repeating="No">
    <ItemRef ItemOID="IT_record_id" OrderNumber="1" KeySequence="1" Mandatory="Y"/>
    <ItemRef ItemOID="IT_age" OrderNumber="2"/>
   </ItemGroupDef>
   <ItemDef OID="IT_record_id" Name="record_id" DataType="text"/>
   <ItemDef OID="IT_age" Name="age" DataType="integer"/>
  </MetaDataVersion>
 </Study>
` + records + `
</ODM>`
}

// tinyRecords is one SubjectData of that document.
func tinyRecords(key, age string) string {
	return `<ClinicalData StudyOID="STY_tiny" MetaDataVersionOID="MDV_tiny">
 <SubjectData SubjectKey="` + key + `"><StudyEventData StudyEventOID="EVT_visit_arm_1">
  <ItemGroupData ItemGroupOID="IG_form">
   <ItemData ItemOID="IT_record_id" Value="` + key + `"/>
   <ItemData ItemOID="IT_age" Value="` + age + `"/>
  </ItemGroupData></StudyEventData></SubjectData>
</ClinicalData>`
}

func TestImportODMInstrumentNames(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("odm-instrument-names@example.org")
	tests := []struct {
		name    string
		want    string
		renamed bool
	}{
		{
			name: "Mixed Name_2026 " + strings.Repeat("A", 255-len("Mixed Name_2026 ")),
			want: "Mixed Name_2026 " + strings.Repeat("A", 255-len("Mixed Name_2026 ")),
		},
		{
			name:    strings.Repeat("B", 256),
			want:    strings.Repeat("B", 255),
			renamed: true,
		},
	}
	for i, tt := range tests {
		doc := strings.Replace(
			tinyODM(tinyRecords("S1", "40")),
			`<FormDef OID="FRM_form" Name="form">`,
			`<FormDef OID="FRM_form" Name="`+tt.name+`">`,
			1,
		)
		rec := e.do("POST", "/api/v1/projects/import/odm?project_name=Instrument+name+"+itoa(int64(i+1)), doc, admin)
		if rec.Code != http.StatusCreated {
			t.Fatalf("import instrument name %q: %d %s", tt.name, rec.Code, rec.Body.String())
		}
		var report odmImportReport
		e.decode(rec, &report)
		instruments := e.do("GET", "/api/v1/projects/"+itoa(report.ProjectID)+"/instruments", nil, admin)
		var got []instrumentObject
		e.decode(instruments, &got)
		if len(got) != 1 || got[0].Name != tt.want {
			t.Fatalf("imported instrument = %+v, want %q", got, tt.want)
		}
		renamed := false
		for _, problem := range report.Problems {
			renamed = renamed || problem.Code == "name_renamed"
		}
		if renamed != tt.renamed {
			t.Fatalf("name_renamed warning = %v, want %v: %+v", renamed, tt.renamed, report.Problems)
		}
	}
}

// A document that states nothing in the CLARA extension still imports, with CLARA's
// own creation defaults where it is silent (REQ-ODM-052).
func TestImportODMWithoutExtension(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("odm-bare@example.org")

	rec := e.do("POST", "/api/v1/projects/import/odm", tinyODM(tinyRecords("S1", "40")), admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var report odmImportReport
	e.decode(rec, &report)
	if report.ProjectName != "Tiny study" { // the document's own StudyName (REQ-ODM-044)
		t.Errorf("project_name = %q, want the document's StudyName", report.ProjectName)
	}
	if report.RecordsAdded != 1 {
		t.Errorf("records_added = %d, want 1: %+v", report.RecordsAdded, report.Problems)
	}

	// The identifier's Mandatory="Y" travels with its KeySequence="1" marker, so it
	// names GD-8 here rather than setting CLARA's required flag (§3.3, REQ-ODM-050).
	want := []string{
		"form|record_id|text|choices=|vt=|matrix=|required=false|pos=1|branch=|pi=false|id=false|ok=false|min=|max=|calc=",
		"form|age|text|choices=|vt=integer|matrix=|required=false|pos=2|branch=|pi=false|id=false|ok=false|min=|max=|calc=",
		"map|1|form|visit_arm_1|repeating=false",
	}
	if got := e.designDump(report.ProjectID); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("design differs\n want: %v\n got:  %v", want, got)
	}
	wantValues := []string{"S1|visit_arm_1||1|age=40", "S1|visit_arm_1||1|record_id=S1"}
	if got := e.valueDump(report.ProjectID); strings.Join(got, "\n") != strings.Join(wantValues, "\n") {
		t.Errorf("values differ\n want: %v\n got:  %v", wantValues, got)
	}
}

func TestImportODMProjectMetadataOverrides(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("odm-metadata@example.org")
	query := "project_name=Form+name&organization=OUS&pi_name=Form+PI&pi_email=pi%40example.org" +
		"&participant_names=FORM_%5B0-9%5D%5B0-9%5D&dm_name=Data+manager&dm_email=dm%40example.org" +
		"&rek_number=REK-42&rek_start_date=2026-01-02&rek_end_date=2026-12-31&start_date=2026-02-01&end_date=2026-11-30"
	rec := e.do("POST", "/api/v1/projects/import/odm?"+query, tinyODM(""), admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var report odmImportReport
	e.decode(rec, &report)

	project, err := e.Store.GetProject(context.Background(), report.ProjectID)
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if project == nil {
		t.Fatal("import did not create its project")
	}
	if project.ProjectName != "Form name" || project.Organization != "OUS" ||
		project.PIName != "Form PI" || project.PIEmail != "pi@example.org" ||
		project.ParticipantNames != "FORM_[0-9][0-9]" {
		t.Errorf("required metadata = %+v", project)
	}
	if project.DMName.String != "Data manager" || project.DMEmail.String != "dm@example.org" ||
		project.RekNumber.String != "REK-42" || project.RekStartDate.String != "2026-01-02" ||
		project.RekEndDate.String != "2026-12-31" || project.StartDate.String != "2026-02-01" ||
		project.EndDate.String != "2026-11-30" {
		t.Errorf("optional metadata = %+v", project)
	}
}

// TestODMProjectDescriptionRoundTrip: a multi-line description (REQ-DB-059) is the
// study's prose in each dialect — 1.3 StudyDescription, 2.0 Study/Description — and
// returns unchanged through clara:Project/@description on import (§3.1). Without one
// the study prose stays the project name, and the copy has no description either.
func TestODMProjectDescriptionRoundTrip(t *testing.T) {
	text := "Population cohort.\nFollow-up every second year.\n\n  Indented — æøå & <tags>."
	for _, tc := range []struct {
		version, query string
		prose          func(doc []byte) string
	}{
		{"1.3", "", func(doc []byte) string {
			var v struct {
				Desc string `xml:"Study>GlobalVariables>StudyDescription"`
			}
			_ = xml.Unmarshal(doc, &v)
			return v.Desc
		}},
		{"2.0", "?odm_version=2.0", func(doc []byte) string {
			var v struct {
				Desc string `xml:"Study>Description>TranslatedText"`
			}
			_ = xml.Unmarshal(doc, &v)
			return v.Desc
		}},
	} {
		t.Run(tc.version, func(t *testing.T) {
			e := newEnv(t)
			admin := e.mustAdmin("odm-description@example.org")
			sourceID := e.seedInterchange()
			ctx := context.Background()
			source, err := e.Store.GetProject(ctx, sourceID)
			if err != nil || source == nil {
				t.Fatalf("GetProject: %v", err)
			}

			// Without a description the study prose is the name, and none is invented.
			exported := e.do("GET", "/api/v1/projects/"+itoa(sourceID)+"/export/odm"+tc.query, nil, admin)
			if exported.Code != http.StatusOK {
				t.Fatalf("export status = %d: %s", exported.Code, exported.Body.String())
			}
			if got := tc.prose(exported.Body.Bytes()); got != source.ProjectName {
				t.Errorf("study prose without a description = %q, want the name %q", got, source.ProjectName)
			}
			rec := e.do("POST", "/api/v1/projects/import/odm?project_name=Bare%20Copy", exported.Body.String(), admin)
			if rec.Code != http.StatusCreated {
				t.Fatalf("import status = %d: %s", rec.Code, rec.Body.String())
			}
			var report odmImportReport
			e.decode(rec, &report)
			if copy, _ := e.Store.GetProject(ctx, report.ProjectID); copy == nil || copy.Description.Valid {
				t.Errorf("copy of a project without a description = %+v, want none", copy)
			}

			source.Description = sql.NullString{String: text, Valid: true}
			if err := e.Store.UpdateProject(ctx, source); err != nil {
				t.Fatalf("UpdateProject: %v", err)
			}
			exported = e.do("GET", "/api/v1/projects/"+itoa(sourceID)+"/export/odm"+tc.query, nil, admin)
			if exported.Code != http.StatusOK {
				t.Fatalf("export status = %d: %s", exported.Code, exported.Body.String())
			}
			if got := tc.prose(exported.Body.Bytes()); got != text {
				t.Errorf("study prose = %q, want the description %q", got, text)
			}
			rec = e.do("POST", "/api/v1/projects/import/odm?project_name=Described%20Copy", exported.Body.String(), admin)
			if rec.Code != http.StatusCreated {
				t.Fatalf("import status = %d: %s", rec.Code, rec.Body.String())
			}
			report = odmImportReport{}
			e.decode(rec, &report)
			copy, err := e.Store.GetProject(ctx, report.ProjectID)
			if err != nil || copy == nil {
				t.Fatalf("GetProject(copy): %v", err)
			}
			if copy.Description.String != text {
				t.Errorf("imported description = %q, want %q (line breaks and markup intact)", copy.Description.String, text)
			}

			// The form's value wins over the document's, and an empty one clears it (REQ-ODM-006).
			for _, o := range []struct{ query, want string }{
				{"&description=From%20the%20form%0ASecond%20line", "From the form\nSecond line"},
				{"&description=", ""},
			} {
				rec = e.do("POST", "/api/v1/projects/import/odm?project_name=Override"+itoa(int64(len(o.want)))+o.query,
					exported.Body.String(), admin)
				if rec.Code != http.StatusCreated {
					t.Fatalf("override import status = %d: %s", rec.Code, rec.Body.String())
				}
				report = odmImportReport{}
				e.decode(rec, &report)
				got, _ := e.Store.GetProject(ctx, report.ProjectID)
				if got == nil || got.Description.String != o.want || got.Description.Valid != (o.want != "") {
					t.Errorf("description with %q = %+v, want %q", o.query, got, o.want)
				}
			}
		})
	}
}

// A dry run answers what the live call would do and writes nothing at all — not even
// the project row (REQ-ODM-046).
func TestImportODMDryRun(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("odm-dry@example.org")
	before := e.projectCount()

	rec := e.do("POST", "/api/v1/projects/import/odm?project_name=Dry&dry_run=1", tinyODM(tinyRecords("S1", "40")), admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("dry-run status = %d: %s", rec.Code, rec.Body.String())
	}
	var report odmImportReport
	e.decode(rec, &report)
	if !report.DryRun || report.ProjectID != 0 {
		t.Errorf("report = %+v, want a dry run naming no project", report)
	}
	if report.Instruments != 1 || report.Fields != 2 || report.RecordsAdded != 1 {
		t.Errorf("a dry run reports what the live call would do: %+v", report)
	}
	if e.projectCount() != before {
		t.Errorf("a dry run created a project (projects %d → %d)", before, e.projectCount())
	}
	if got := e.valueDump(report.ProjectID); len(got) != 0 {
		t.Errorf("a dry run stored values: %v", got)
	}
}

// A name that exists is a conflict, never a rename of the project already there
// (REQ-ODM-044).
func TestImportODMNameConflict(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("odm-dupe@example.org")
	existing := e.mustProject("Taken")

	rec := e.do("POST", "/api/v1/projects/import/odm?project_name=Taken", tinyODM(""), admin)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if e.projectCount() != 1 { // `Taken`, and nothing else
		t.Errorf("a refused import changed the project list")
	}
	if _, err := e.Store.GetProject(context.Background(), existing); err != nil {
		t.Fatalf("the colliding project should be untouched: %v", err)
	}
}

// A document that contradicts itself, or is not ODM at all, is refused with the code
// §7 names — nothing written, nothing audited (REQ-ODM-054, REQ-AUD-004).
func TestImportODMRefusals(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("odm-refuse@example.org")

	// An ItemRef naming no ItemDef: the document contradicts itself.
	dangling := strings.Replace(tinyODM(""), `<ItemDef OID="IT_age" Name="age" DataType="integer"/>`, "", 1)

	cases := []struct{ name, body, code string }{
		{"not_odm", `<html><body>no</body></html>`, "not_odm"},
		{"dtd_forbidden", `<?xml version="1.0"?><!DOCTYPE ODM [<!ENTITY x "y">]>` +
			`<ODM xmlns="http://www.cdisc.org/ns/odm/v1.3"/>`, "dtd_forbidden"},
		{"no_metadataversion", `<ODM xmlns="http://www.cdisc.org/ns/odm/v1.3"><Study OID="S"/></ODM>`, "no_metadataversion"},
		{"dangling_ref", dangling, "dangling_ref"},
	}
	for _, tc := range cases {
		before := e.projectCount()
		rec := e.do("POST", "/api/v1/projects/import/odm?project_name=Nope", tc.body, admin)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400: %s", tc.name, rec.Code, rec.Body.String())
			continue
		}
		var body struct {
			Error    string       `json:"error"`
			Problems []odmProblem `json:"problems"`
		}
		e.decode(rec, &body)
		if body.Error != "odm_import_rejected" {
			t.Errorf("%s: error = %q", tc.name, body.Error)
		}
		found := false
		for _, p := range body.Problems {
			if p.Code == tc.code {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no %q problem in %+v", tc.name, tc.code, body.Problems)
		}
		if e.projectCount() != before {
			t.Errorf("%s: a refused import created a project", tc.name)
		}
		if n := e.auditRows(audit.ODMImport); n != 0 {
			t.Errorf("%s: a refused import audited %d rows (REQ-AUD-004)", tc.name, n)
		}
	}
}

// The refusal's `message` is the line the web layer shows, so it names what stopped
// the import — not a warning that happened to be collected first.
func TestODMRefusalMessageIsTheFatalProblem(t *testing.T) {
	problems := &odmProblems{}
	problems.add("", "old name", "name_renamed", "the item \"old name\" is imported as \"old_name\"")
	problems.add("", "xfer", "validation_error", "no project named 'Target Study'")
	if got := odmFirstProblemMessage(problems); got != "no project named 'Target Study'" {
		t.Errorf("message = %q, want the fatal problem", got)
	}

	warningsOnly := &odmProblems{}
	warningsOnly.add("", "", "element_ignored", "the element Presentation is not imported")
	if got := odmFirstProblemMessage(warningsOnly); got != "the element Presentation is not imported" {
		t.Errorf("warnings-only message = %q", got)
	}
	if got := odmFirstProblemMessage(&odmProblems{}); got != "the document cannot be imported" {
		t.Errorf("empty message = %q", got)
	}
}

// A transfer field's instructions name a target project by name (REQ-DB-050). Exported
// from one installation and imported into another that has no such project, the
// document is refused with that reason and the field it concerns — in either dialect.
func TestImportODMTransferTargetMissingIsNamed(t *testing.T) {
	for _, version := range []string{"1.3", "2.0"} {
		e, f := newTransferFixture(t)
		e.mustCreateTransferField(t, f, "xfer", xferConfig)
		exported := e.do("GET", "/api/v1/projects/"+itoa(f.src)+"/export/odm?odm_version="+version, nil, f.admin)
		if exported.Code != http.StatusOK {
			t.Fatalf("%s export status = %d: %s", version, exported.Code, exported.Body.String())
		}

		other := newEnv(t)
		admin := other.mustAdmin("elsewhere@example.org")
		rec := other.do("POST", "/api/v1/projects/import/odm?project_name=Copy", exported.Body.String(), admin)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s import status = %d, want 400: %s", version, rec.Code, rec.Body.String())
		}
		var body struct {
			Error    string       `json:"error"`
			Message  string       `json:"message"`
			Problems []odmProblem `json:"problems"`
		}
		other.decode(rec, &body)
		if body.Error != "odm_import_rejected" || body.Message != "no project named 'Target Study'" {
			t.Errorf("%s refusal = %q / %q", version, body.Error, body.Message)
		}
		if len(body.Problems) == 0 || body.Problems[0].Field != "xfer" {
			t.Errorf("%s problems = %+v, want the transfer field named", version, body.Problems)
		}
	}
}

// A create_project transfer names its template by name. A project moved to another
// installation keeps the field and its instructions, with a warning naming the
// template, rather than failing (REQ-ODM-069); where the template exists nothing is
// warned. The field designer keeps refusing a template that does not exist (REQ-DB-050):
// only the ODM import relaxes the check.
func TestImportODMTransferTemplateMissingWarns(t *testing.T) {
	const config = "create_project [project_name] [Template Study] [project_token] [project_id]"
	for _, version := range []string{"1.3", "2.0"} {
		e, f := newTransferFixture(t)
		for i, name := range []string{"project_name", "project_token", "project_id"} {
			e.mustField(f.src, f.srcInstrID, name, "text", 10+i)
		}

		if rec := e.do("POST", f.fieldsPath(f.src, f.srcInstrID), map[string]any{
			"field_name": "make_project", "field_type": "transfer", "choices": config,
		}, f.admin); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "no template project named 'Template Study'") {
			t.Fatalf("%s designer with no template: %d %s, want the 400 naming it", version, rec.Code, rec.Body.String())
		}
		e.mustProject("Template Study")
		e.mustCreateTransferField(t, f, "make_project", config)

		exported := e.do("GET", "/api/v1/projects/"+itoa(f.src)+"/export/odm?odm_version="+version, nil, f.admin)
		if exported.Code != http.StatusOK {
			t.Fatalf("%s export status = %d: %s", version, exported.Code, exported.Body.String())
		}

		// Another installation, without the template.
		other := newEnv(t)
		admin := other.mustAdmin("elsewhere@example.org")
		rec := other.do("POST", "/api/v1/projects/import/odm?project_name=Copy", exported.Body.String(), admin)
		if rec.Code != http.StatusCreated {
			t.Fatalf("%s import status = %d, want 201: %s", version, rec.Code, rec.Body.String())
		}
		var report odmImportReport
		other.decode(rec, &report)
		var warned []odmProblem
		for _, p := range report.Problems {
			if p.Code == "transfer_template_missing" {
				warned = append(warned, p)
			}
		}
		if len(warned) != 1 || warned[0].Field != "make_project" || !strings.Contains(warned[0].Message, `"Template Study"`) {
			t.Errorf("%s warnings = %+v, want one naming the field and the template", version, report.Problems)
		}
		if report.RecordsAdded != 1 || report.RecordsFailed != 0 {
			t.Errorf("%s records added/failed = %d/%d", version, report.RecordsAdded, report.RecordsFailed)
		}
		var kept string
		if err := other.Store.DB.QueryRow(`SELECT choices FROM fields WHERE project_id = ? AND field_name = 'make_project'`,
			report.ProjectID).Scan(&kept); err != nil || kept != config {
			t.Errorf("%s imported instructions = %q (%v), want them verbatim", version, kept, err)
		}

		// An installation that holds the template imports without the warning.
		withTemplate := newEnv(t)
		admin = withTemplate.mustAdmin("with-template@example.org")
		withTemplate.mustProject("Template Study")
		rec = withTemplate.do("POST", "/api/v1/projects/import/odm?project_name=Copy", exported.Body.String(), admin)
		if rec.Code != http.StatusCreated {
			t.Fatalf("%s import with template status = %d: %s", version, rec.Code, rec.Body.String())
		}
		withTemplate.decode(rec, &report)
		if len(report.Problems) != 0 {
			t.Errorf("%s import with template problems = %+v, want none", version, report.Problems)
		}
	}
}

// auditRows counts every row of one event type, whichever project it names.
func (e *env) auditRows(eventType string) int {
	e.t.Helper()
	var n int
	if err := e.Store.DB.QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM audit_events WHERE event_type = ?`, eventType).Scan(&n); err != nil {
		e.t.Fatalf("count %s: %v", eventType, err)
	}
	return n
}

// A bad value fails its own record and leaves the others alone (REQ-ODM-041), with
// validate's code inside the message — the same string the data API answers for the
// same value (REQ-ODM-042, §6.3's guard).
func TestImportODMValueFailsItsRecordOnly(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("odm-badvalue@example.org")

	body := tinyODM(`<ClinicalData StudyOID="STY_tiny" MetaDataVersionOID="MDV_tiny">
 <SubjectData SubjectKey="S1"><StudyEventData StudyEventOID="EVT_visit_arm_1">
  <ItemGroupData ItemGroupOID="IG_form">
   <ItemData ItemOID="IT_record_id" Value="S1"/><ItemData ItemOID="IT_age" Value="forty"/>
  </ItemGroupData></StudyEventData></SubjectData>
 <SubjectData SubjectKey="S2"><StudyEventData StudyEventOID="EVT_visit_arm_1">
  <ItemGroupData ItemGroupOID="IG_form">
   <ItemData ItemOID="IT_record_id" Value="S2"/><ItemData ItemOID="IT_age" Value="41"/>
  </ItemGroupData></StudyEventData></SubjectData>
</ClinicalData>`)

	rec := e.do("POST", "/api/v1/projects/import/odm?project_name=Partial", body, admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var report odmImportReport
	e.decode(rec, &report)
	if report.RecordsAdded != 1 || report.RecordsFailed != 1 {
		t.Errorf("records = added %d, failed %d, want 1/1: %+v", report.RecordsAdded, report.RecordsFailed, report.Problems)
	}
	if len(report.Problems) == 0 {
		t.Fatalf("no problem was reported for the value that failed")
	}
	problem := report.Problems[0]
	if problem.Row != "S1" || problem.Field != "age" || problem.Code != "value_invalid" {
		t.Errorf("problem = %+v, want row S1, field age, code value_invalid", problem)
	}
	if !strings.Contains(problem.Message, "TYPE_INVALID") {
		t.Errorf("the message does not carry validate's own code: %q", problem.Message)
	}

	want := []string{"S2|visit_arm_1||1|age=41", "S2|visit_arm_1||1|record_id=S2"}
	if got := e.valueDump(report.ProjectID); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the good record stored on its own\n want: %v\n got:  %v", want, got)
	}
}

// A second instance of a form the design does not designate repeating has nowhere to
// go, and saying so is the importer's job (REQ-DB-047/048).
func TestImportODMInstanceOfNonRepeatingForm(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("odm-instance@example.org")

	body := tinyODM(`<ClinicalData StudyOID="STY_tiny" MetaDataVersionOID="MDV_tiny">
 <SubjectData SubjectKey="S1"><StudyEventData StudyEventOID="EVT_visit_arm_1">
  <ItemGroupData ItemGroupOID="IG_form" ItemGroupRepeatKey="2">
   <ItemData ItemOID="IT_age" Value="40"/>
  </ItemGroupData></StudyEventData></SubjectData>
</ClinicalData>`)

	rec := e.do("POST", "/api/v1/projects/import/odm?project_name=Repeat", body, admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var report odmImportReport
	e.decode(rec, &report)
	if report.RecordsFailed != 1 {
		t.Errorf("records_failed = %d, want 1: %+v", report.RecordsFailed, report.Problems)
	}
	if len(report.Problems) == 0 || !strings.Contains(report.Problems[0].Message, "not designated repeating") {
		t.Errorf("the loss is not named: %+v", report.Problems)
	}
}

// Only an installation administrator may bring a whole study in, and a refused call
// leaves no trace (REQ-ODM-002, REQ-AUD-004).
func TestImportODMGating(t *testing.T) {
	e := newEnv(t)
	outsider := e.mustUser("odm-outsider@example.org")

	for _, path := range []string{
		"/api/v1/projects/import/odm",
		"/api/v1/projects/import/odm?dry_run=1",
	} {
		rec := e.do("POST", path, tinyODM(""), outsider)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403 (REQ-ODM-002)", path, rec.Code)
		}
	}
	if n := e.auditRows(audit.ODMImport); n != 0 {
		t.Errorf("refused imports wrote %d audit rows", n)
	}
}

// An empty body and one over the administration import bound are refused before a
// parser sees them (REQ-ODM-014).
func TestImportODMBodyBound(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("odm-body@example.org")

	if rec := e.do("POST", "/api/v1/projects/import/odm", "", admin); rec.Code != http.StatusBadRequest {
		t.Errorf("empty body: status = %d, want 400", rec.Code)
	}
	oversized := tinyODM("") + strings.Repeat(" ", importBodyLimit)
	if rec := e.do("POST", "/api/v1/projects/import/odm", oversized, admin); rec.Code != http.StatusBadRequest {
		t.Errorf("oversized body: status = %d, want 400", rec.Code)
	}
}

// projectCount is how many projects exist — the number a refused or dry-run import
// must not move.
func (e *env) projectCount() int {
	e.t.Helper()
	var n int
	if err := e.Store.DB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM projects`).Scan(&n); err != nil {
		e.t.Fatalf("count projects: %v", err)
	}
	return n
}

// odm20Document is an ODM 2.0 file as a partner writes it rather than as CLARA wrote
// one: the study named on the Study element with no GlobalVariables, an instrument as a
// Form-typed item group that holds a Section group, the event referencing both, and each
// value carried as a Value child. It carries no CLARA extension at all, so everything
// that has to survive arrives in 2.0's own spelling (REQ-ODM-015, REQ-ODM-052).
func odm20Document() string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<ODM xmlns="http://www.cdisc.org/ns/odm/v2.0" FileType="Snapshot" ODMVersion="2.0"
     FileOID="partner-20" CreationDateTime="2026-10-27T00:00:00Z">
 <Study OID="STY_p20" StudyName="Partner study" ProtocolName="A partner protocol">
  <Description><TranslatedText xml:lang="en" Type="text/plain">Written elsewhere</TranslatedText></Description>
  <MetaDataVersion OID="MDV_p20" Name="Partner study">
   <StudyEventDef OID="EVT_visit_arm_1" Name="visit_arm_1" Repeating="No" Type="Scheduled" Category="Arm 1">
    <ItemGroupRef ItemGroupOID="IG_visit" Mandatory="Yes" OrderNumber="1"/>
    <ItemGroupRef ItemGroupOID="IG_notes_group" Mandatory="No" OrderNumber="2"/>
   </StudyEventDef>
   <ItemGroupDef OID="IG_visit" Name="visit" Repeating="No" Type="Form">
    <ItemRef ItemOID="IT_record_id" Mandatory="Yes" OrderNumber="1" KeySequence="1"/>
    <ItemRef ItemOID="IT_score" Mandatory="No" OrderNumber="2"/>
    <ItemGroupRef ItemGroupOID="IG_notes_group" Mandatory="No" OrderNumber="3"/>
   </ItemGroupDef>
   <ItemGroupDef OID="IG_notes_group" Name="notes_group" Repeating="Simple" Type="Section">
    <ItemRef ItemOID="IT_note" Mandatory="No" OrderNumber="1"/>
   </ItemGroupDef>
   <ItemDef OID="IT_record_id" Name="record_id" DataType="text"/>
   <ItemDef OID="IT_score" Name="score" DataType="integer">
    <Description><TranslatedText xml:lang="en" Type="text/plain">Score</TranslatedText></Description>
    <RangeCheck Comparator="GE" SoftHard="Hard"><CheckValue>0</CheckValue></RangeCheck>
   </ItemDef>
   <ItemDef OID="IT_note" Name="note" DataType="text"/>
  </MetaDataVersion>
 </Study>
 <ClinicalData StudyOID="STY_p20" MetaDataVersionOID="MDV_p20">
  <SubjectData SubjectKey="R1"><StudyEventData StudyEventOID="EVT_visit_arm_1">
   <ItemGroupData ItemGroupOID="IG_visit">
    <ItemData ItemOID="IT_record_id"><Value>R1</Value></ItemData>
    <ItemData ItemOID="IT_score"><Value>7</Value></ItemData>
   </ItemGroupData>
   <ItemGroupData ItemGroupOID="IG_notes_group">
    <ItemData ItemOID="IT_note"><Value>seen and scored</Value></ItemData>
   </ItemGroupData>
  </StudyEventData></SubjectData>
 </ClinicalData>
</ODM>`
}

// A 2.0 document from outside CLARA imports whole: the instrument comes from the Form-typed
// item group, its matrix group from the Section nested in it, the study name from
// Study/@StudyName, and every value from a Value child (REQ-ODM-015). The reader cannot
// learn any of this from CLARA's own writer, which is why the document here is hand-written.
func TestImportODM20Document(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("odm-partner20@example.org")

	rec := e.do("POST", "/api/v1/projects/import/odm?project_name=Partner%20Copy", odm20Document(), admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("import status = %d: %s", rec.Code, rec.Body.String())
	}
	var report odmImportReport
	e.decode(rec, &report)
	for _, p := range report.Problems {
		if p.Code == "element_ignored" || p.Code == "attribute_ignored" {
			t.Errorf("a conforming 2.0 document lost %s: %s", p.Code, p.Message)
		}
	}
	if report.Instruments != 1 || report.Fields != 3 || report.RecordsAdded != 1 {
		t.Fatalf("report = %+v", report)
	}

	design := strings.Join(e.designDump(report.ProjectID), "\n")
	for _, want := range []string{
		"visit|score|text|choices=|vt=integer", // the RangeCheck's bound came across too
		"visit|note|text|choices=|vt=|matrix=notes_group",
	} {
		if !strings.Contains(design, want) {
			t.Errorf("imported design holds no %q:\n%s", want, design)
		}
	}
	if !strings.Contains(design, "min=0") {
		t.Errorf("the RangeCheck bound did not survive: %s", design)
	}
	if got := e.valueDump(report.ProjectID); !strings.Contains(strings.Join(got, "\n"), "seen and scored") {
		t.Errorf("a Value child did not reach the record: %v", got)
	}
}

// extensionODM states CLARA's own attributes: a date field, a field whose validation
// type this installation has no row for, and a checkbox arriving as two derived columns
// with their parent's grammar on clara:Choice (§3.6).
func extensionODM(records string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<ODM xmlns="http://www.cdisc.org/ns/odm/v1.3" xmlns:clara="urn:x-clara:odm-ext:v1"
     FileType="Snapshot" ODMVersion="1.3.2" FileOID="ext" CreationDateTime="2026-10-24T00:00:00Z">
 <Study OID="STY_ext"><GlobalVariables><StudyName>Extension study</StudyName></GlobalVariables>
  <MetaDataVersion OID="MDV_ext" Name="Extension study">
   <Protocol><StudyEventRef StudyEventOID="EVT_visit_arm_1" OrderNumber="1"/></Protocol>
   <StudyEventDef OID="EVT_visit_arm_1" Name="visit_arm_1" Type="Scheduled">
    <FormRef FormOID="FRM_form" OrderNumber="1"/>
   </StudyEventDef>
   <FormDef OID="FRM_form" Name="form"><ItemGroupRef ItemGroupOID="IG_form" OrderNumber="1"/></FormDef>
   <ItemGroupDef OID="IG_form" Name="form">
    <ItemRef ItemOID="IT_record_id" OrderNumber="1" KeySequence="1"/>
    <ItemRef ItemOID="IT_visited" OrderNumber="2"/>
    <ItemRef ItemOID="IT_mrno" OrderNumber="3"/>
    <ItemRef ItemOID="IT_symptoms___1" OrderNumber="4"/>
    <ItemRef ItemOID="IT_symptoms___2" OrderNumber="5"/>
   </ItemGroupDef>
   <ItemDef OID="IT_record_id" Name="record_id" DataType="text"/>
   <ItemDef OID="IT_visited" Name="visited" DataType="date"/>
   <ItemDef OID="IT_mrno" Name="mrno" DataType="text">
    <clara:Field fieldType="text" validationType="local_mrn"/>
   </ItemDef>
   <ItemDef OID="IT_symptoms___1" Name="symptoms___1" DataType="integer">
    <clara:Choice fieldName="symptoms" choices="1$Mild##2$Severe" personalInformation="1"/>
   </ItemDef>
   <ItemDef OID="IT_symptoms___2" Name="symptoms___2" DataType="integer">
    <clara:Choice fieldName="symptoms" choices="1$Mild##2$Severe" personalInformation="1"/>
   </ItemDef>
  </MetaDataVersion>
 </Study>
` + records + `
</ODM>`
}

// Every value passes the questions the data API asks, in its order: a date is stored
// canonical (GD-16), a validation type this installation has no row for is dropped with
// notice rather than kept unverifiable (§3.4), and a checkbox box answers 0 or 1 — only
// a checked box holds a row (REQ-DB-042).
func TestImportODMValueSemantics(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("odm-values@example.org")

	body := extensionODM(`<ClinicalData StudyOID="STY_ext" MetaDataVersionOID="MDV_ext">
 <SubjectData SubjectKey="S1"><StudyEventData StudyEventOID="EVT_visit_arm_1">
  <ItemGroupData ItemGroupOID="IG_form">
   <ItemData ItemOID="IT_record_id" Value="S1"/>
   <ItemData ItemOID="IT_visited" Value="2026-03-05"/>
   <ItemData ItemOID="IT_mrno" Value="X-1"/>
   <ItemData ItemOID="IT_symptoms___1" Value="1"/>
   <ItemData ItemOID="IT_symptoms___2" Value="0"/>
  </ItemGroupData></StudyEventData></SubjectData>
 <SubjectData SubjectKey="S2"><StudyEventData StudyEventOID="EVT_visit_arm_1">
  <ItemGroupData ItemGroupOID="IG_form">
   <ItemData ItemOID="IT_record_id" Value="S2"/>
   <ItemData ItemOID="IT_visited" Value="05/03/2026"/>
  </ItemGroupData></StudyEventData></SubjectData>
 <SubjectData SubjectKey="S3"><StudyEventData StudyEventOID="EVT_visit_arm_1">
  <ItemGroupData ItemGroupOID="IG_form">
   <ItemData ItemOID="IT_record_id" Value="S3"/>
   <ItemData ItemOID="IT_symptoms___1" Value="2"/>
  </ItemGroupData></StudyEventData></SubjectData>
</ClinicalData>`)

	rec := e.do("POST", "/api/v1/projects/import/odm?project_name=Values", body, admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var report odmImportReport
	e.decode(rec, &report)
	if report.RecordsAdded != 1 || report.RecordsFailed != 2 {
		t.Errorf("records = added %d, failed %d, want 1/2: %+v", report.RecordsAdded, report.RecordsFailed, report.Problems)
	}

	// The date arrives as ODM writes it and is stored canonical; the unchecked box
	// stores nothing at all (REQ-ODM-043's inverse of REQ-DB-042).
	// `mrno` keeps its value: dropping an unverifiable validation type is a design loss,
	// not a refusal of the data it would have constrained (§3.4).
	want := []string{
		"S1|visit_arm_1||1|mrno=X-1",
		"S1|visit_arm_1||1|record_id=S1",
		"S1|visit_arm_1||1|symptoms___1=1",
		"S1|visit_arm_1||1|visited=2026-03-05+00:00",
	}
	if got := e.valueDump(report.ProjectID); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("values differ\n want: %v\n got:  %v", want, got)
	}

	codes := map[string]string{}
	for _, p := range report.Problems {
		codes[p.Row] = p.Code + ": " + p.Message
	}
	if !strings.Contains(codes["S2"], "TYPE_INVALID") {
		t.Errorf("the malformed date did not answer the data API's code: %q", codes["S2"])
	}
	if !strings.Contains(codes["S3"], "CHOICE_INVALID") {
		t.Errorf("a box beyond 0 or 1 did not answer the data API's code: %q", codes["S3"])
	}

	// The unknown validation type is named and dropped; the checkbox parent exists once,
	// holding the grammar its two boxes shared (REQ-ODM-050).
	dropped := false
	for _, p := range report.Problems {
		if p.Code == "validation_dropped" && strings.Contains(p.Message, "local_mrn") {
			dropped = true
		}
	}
	if !dropped {
		t.Errorf("no validation_dropped problem for the type this installation lacks: %+v", report.Problems)
	}
	fields := map[string]string{}
	for _, line := range e.designDump(report.ProjectID) {
		if strings.HasPrefix(line, "map|") {
			continue
		}
		parts := strings.SplitN(line, "|", 3)
		fields[parts[1]] = line
	}
	if len(fields) != 4 {
		t.Fatalf("the checkbox parent was built %d times over: %v", len(fields), fields)
	}
	if !strings.Contains(fields["symptoms"], "choices=1$Mild##2$Severe") ||
		!strings.Contains(fields["symptoms"], "pi=true") {
		t.Errorf("the checkbox parent lost its grammar or flags: %s", fields["symptoms"])
	}
	if !strings.Contains(fields["mrno"], "vt=|") {
		t.Errorf("an unknown validation type was kept anyway: %s", fields["mrno"])
	}
	if !strings.Contains(fields["visited"], "vt=date|") {
		t.Errorf("the date field holds no date validation: %s", fields["visited"])
	}
}

// TestShippedODMAssetsMapEveryInstrument imports every project definition under
// assets/ and requires each of its instruments to be mapped to an event. An
// unmapped instrument has no pair to hold a value: the data API refuses every
// value written to it (REQ-API-033, DEV-API-42), so a FIONA project created from
// such a file would refuse all of FIONA's writes. The Routing and WhatIsInIDS7
// files shipped without the FormRef until 2026-11-01.
func TestShippedODMAssetsMapEveryInstrument(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "..", "assets", "*_odm*.xml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no ODM assets found (%v)", err)
	}
	e := newEnv(t)
	admin := e.mustAdmin("odm-assets@example.org")
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		rec := e.do("POST", "/api/v1/projects/import/odm", string(body), admin)
		if rec.Code != http.StatusCreated {
			t.Errorf("%s: import status = %d: %.300s", filepath.Base(file), rec.Code, rec.Body.String())
			continue
		}
		var report odmImportReport
		e.decode(rec, &report)
		rows, err := e.Store.DB.QueryContext(context.Background(),
			`SELECT i.name FROM instruments i WHERE i.project_id = ?
			 AND NOT EXISTS (SELECT 1 FROM instrument_events ie WHERE ie.instrument_id = i.id)
			 ORDER BY i.position`, report.ProjectID)
		if err != nil {
			t.Fatalf("query: %v", err)
		}
		var unmapped []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatalf("scan: %v", err)
			}
			unmapped = append(unmapped, name)
		}
		rows.Close()
		if len(unmapped) > 0 {
			t.Errorf("%s: instruments mapped to no event: %v", filepath.Base(file), unmapped)
		}
	}
}

// redcapODM is a REDCap 17 export in miniature (§6.4): REDCap's namespace on the
// root, form and event names in redcap:* attributes, display labels in Name (with
// the trailing blank REDCap keeps), one item group per form section plus the "Form
// Status" group, and the repeating list in GlobalVariables. With events=false it is
// a project without events, whose repeating list still names event_1_arm_1.
func redcapODM(name string, events bool) string {
	protocol, eventDefs := "", ""
	if events {
		protocol = `<Protocol>
    <StudyEventRef StudyEventOID="Event.dag_1_arm_1" OrderNumber="1" Mandatory="No"/>
    <StudyEventRef StudyEventOID="Event.dag_2_arm_1" OrderNumber="2" Mandatory="No"/>
   </Protocol>`
		eventDefs = `<StudyEventDef OID="Event.dag_1_arm_1" Name="Dag 1 " Type="Common" Repeating="No" redcap:EventName="Dag 1 " redcap:CustomEventLabel="" redcap:UniqueEventName="dag_1_arm_1" redcap:ArmNum="1" redcap:ArmName="Arm 1" redcap:DayOffset="1" redcap:OffsetMin="0" redcap:OffsetMax="0">
    <FormRef FormOID="Form.rmeq_87db54" OrderNumber="1" Mandatory="No" redcap:FormName="rmeq_87db54"/>
    <FormRef FormOID="Form.series" OrderNumber="2" Mandatory="No" redcap:FormName="series"/>
   </StudyEventDef>
   <StudyEventDef OID="Event.dag_2_arm_1" Name="Dag 2" Type="Common" Repeating="No" redcap:EventName="Dag 2" redcap:CustomEventLabel="" redcap:UniqueEventName="dag_2_arm_1" redcap:ArmNum="1" redcap:ArmName="Arm 1" redcap:DayOffset="2" redcap:OffsetMin="0" redcap:OffsetMax="0">
    <FormRef FormOID="Form.series" OrderNumber="1" Mandatory="No" redcap:FormName="series"/>
   </StudyEventDef>`
	}
	repeatEvent := "event_1_arm_1"
	if events {
		repeatEvent = "dag_2_arm_1"
	}
	return `<?xml version="1.0" encoding="UTF-8" ?>
<ODM xmlns="http://www.cdisc.org/ns/odm/v1.3" xmlns:ds="http://www.w3.org/2000/09/xmldsig#" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:redcap="https://projectredcap.org" ODMVersion="1.3.1" FileOID="000-00-0000" FileType="Snapshot" Description="` + name + `" SourceSystem="REDCap" SourceSystemVersion="17.6.7">
<Study OID="Project.` + name + `">
<GlobalVariables>
	<StudyName>` + name + `</StudyName>
	<StudyDescription>This file contains the metadata of a REDCap project.</StudyDescription>
	<ProtocolName>` + name + `</ProtocolName>
	<redcap:SurveysEnabled>0</redcap:SurveysEnabled>
	<redcap:RepeatingInstrumentsAndEvents>
		<redcap:RepeatingInstruments>
			<redcap:RepeatingInstrument redcap:UniqueEventName="` + repeatEvent + `" redcap:RepeatInstrument="series" redcap:CustomLabel="[series_description]"/>
		</redcap:RepeatingInstruments>
	</redcap:RepeatingInstrumentsAndEvents>
</GlobalVariables>
<MetaDataVersion OID="Metadata.` + name + `" Name="` + name + `" redcap:RecordIdField="record_id">
   ` + protocol + `
   ` + eventDefs + `
	<FormDef OID="Form.rmeq_87db54" Name="R-MEQ" Repeating="No" redcap:FormName="rmeq_87db54">
		<ItemGroupRef ItemGroupOID="rmeq_87db54.record_id" Mandatory="No"/>
		<ItemGroupRef ItemGroupOID="rmeq_87db54.rmeq_87db54_complete" Mandatory="No"/>
	</FormDef>
	<FormDef OID="Form.series" Name="Series" Repeating="No" redcap:FormName="series">
		<ItemGroupRef ItemGroupOID="series.series_description" Mandatory="No"/>
		<ItemGroupRef ItemGroupOID="series.series_complete" Mandatory="No"/>
	</FormDef>
	<ItemGroupDef OID="rmeq_87db54.record_id" Name="R-MEQ" Repeating="No">
		<ItemRef ItemOID="record_id" Mandatory="No" redcap:Variable="record_id"/>
	</ItemGroupDef>
	<ItemGroupDef OID="rmeq_87db54.rmeq_87db54_complete" Name="Form Status" Repeating="No">
		<ItemRef ItemOID="rmeq_87db54_complete" Mandatory="No" redcap:Variable="rmeq_87db54_complete"/>
	</ItemGroupDef>
	<ItemGroupDef OID="series.series_description" Name="Series" Repeating="No">
		<ItemRef ItemOID="series_description" Mandatory="No" redcap:Variable="series_description"/>
	</ItemGroupDef>
	<ItemGroupDef OID="series.series_complete" Name="Form Status" Repeating="No">
		<ItemRef ItemOID="series_complete" Mandatory="No" redcap:Variable="series_complete"/>
	</ItemGroupDef>
	<ItemDef OID="record_id" Name="record_id" DataType="text" Length="999" redcap:Variable="record_id" redcap:FieldType="text">
		<Question><TranslatedText>Record ID</TranslatedText></Question>
	</ItemDef>
	<ItemDef OID="rmeq_87db54_complete" Name="rmeq_87db54_complete" DataType="text" Length="1" redcap:Variable="rmeq_87db54_complete" redcap:FieldType="select" redcap:SectionHeader="Form Status">
		<Question><TranslatedText>Complete?</TranslatedText></Question>
		<CodeListRef CodeListOID="rmeq_87db54_complete.choices"/>
	</ItemDef>
	<ItemDef OID="series_description" Name="series_description" DataType="text" Length="999" redcap:Variable="series_description" redcap:FieldType="text">
		<Question><TranslatedText>Series description</TranslatedText></Question>
	</ItemDef>
	<ItemDef OID="series_complete" Name="series_complete" DataType="text" Length="1" redcap:Variable="series_complete" redcap:FieldType="select" redcap:SectionHeader="Form Status">
		<Question><TranslatedText>Complete?</TranslatedText></Question>
		<CodeListRef CodeListOID="series_complete.choices"/>
	</ItemDef>
	<CodeList OID="rmeq_87db54_complete.choices" Name="rmeq_87db54_complete" DataType="text" redcap:Variable="rmeq_87db54_complete">
		<CodeListItem CodedValue="0"><Decode><TranslatedText>Incomplete</TranslatedText></Decode></CodeListItem>
		<CodeListItem CodedValue="2"><Decode><TranslatedText>Complete</TranslatedText></Decode></CodeListItem>
	</CodeList>
	<CodeList OID="series_complete.choices" Name="series_complete" DataType="text" redcap:Variable="series_complete">
		<CodeListItem CodedValue="0"><Decode><TranslatedText>Incomplete</TranslatedText></Decode></CodeListItem>
		<CodeListItem CodedValue="2"><Decode><TranslatedText>Complete</TranslatedText></Decode></CodeListItem>
	</CodeList>
</MetaDataVersion>
</Study>
</ODM>`
}

// A REDCap export imports under REDCap's own names (§6.4, REQ-ODM-067): forms by redcap:FormName,
// events by redcap:UniqueEventName with the trimmed label, the repeating list applied,
// and the form status items left to CLARA's own completion.
func TestImportODMREDCapNamesAndRepeating(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("odm-redcap@example.org")

	t.Run("longitudinal", func(t *testing.T) {
		rec := e.do("POST", "/api/v1/projects/import/odm", redcapODM("BATCAT", true), admin)
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
		}
		var report odmImportReport
		e.decode(rec, &report)
		want := []string{
			"rmeq_87db54|record_id|text|choices=|vt=|matrix=|required=false|pos=1|branch=|pi=false|id=false|ok=false|min=|max=|calc=",
			"series|series_description|text|choices=|vt=|matrix=|required=false|pos=1|branch=|pi=false|id=false|ok=false|min=|max=|calc=",
			"map|1|rmeq_87db54|dag_1_arm_1|repeating=false",
			"map|1|series|dag_1_arm_1|repeating=false",
			"map|1|series|dag_2_arm_1|repeating=true",
		}
		if got := e.designDump(report.ProjectID); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("design differs\n want: %v\n got:  %v", want, got)
		}
		var events []struct {
			UniqueEventName string `json:"unique_event_name"`
			EventName       string `json:"event_name"`
		}
		e.decode(e.do("GET", "/api/v1/projects/"+itoa(report.ProjectID)+"/events", nil, admin), &events)
		if len(events) != 2 || events[0].EventName != "Dag 1" || events[0].UniqueEventName != "dag_1_arm_1" {
			t.Errorf("events = %+v, want Dag 1 / dag_1_arm_1 first", events)
		}
		for _, p := range report.Problems {
			if p.Code == "name_renamed" || p.Code == "event_flattened" {
				t.Errorf("a REDCap name needs no rewrite and a Common event no flattening: %+v", p)
			}
		}
		statusNotes := 0
		for _, p := range report.Problems {
			if p.Code == "element_ignored" && strings.Contains(p.Message, "form status") {
				statusNotes++
			}
		}
		if statusNotes != 2 {
			t.Errorf("form status notes = %d, want 2: %+v", statusNotes, report.Problems)
		}
	})

	t.Run("without events", func(t *testing.T) {
		rec := e.do("POST", "/api/v1/projects/import/odm", redcapODM("Incoming", false), admin)
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
		}
		var report odmImportReport
		e.decode(rec, &report)
		if report.Events != 1 {
			t.Errorf("events = %d, want REDCap's implied event_1_arm_1", report.Events)
		}
		want := []string{
			"rmeq_87db54|record_id|text|choices=|vt=|matrix=|required=false|pos=1|branch=|pi=false|id=false|ok=false|min=|max=|calc=",
			"series|series_description|text|choices=|vt=|matrix=|required=false|pos=1|branch=|pi=false|id=false|ok=false|min=|max=|calc=",
			"map|1|rmeq_87db54|event_1_arm_1|repeating=false",
			"map|1|series|event_1_arm_1|repeating=true",
		}
		if got := e.designDump(report.ProjectID); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("design differs\n want: %v\n got:  %v", want, got)
		}
		var events []struct {
			UniqueEventName string `json:"unique_event_name"`
			EventName       string `json:"event_name"`
		}
		e.decode(e.do("GET", "/api/v1/projects/"+itoa(report.ProjectID)+"/events", nil, admin), &events)
		if len(events) != 1 || events[0].EventName != "Event 1" {
			t.Errorf("events = %+v, want one \"Event 1\"", events)
		}
	})

	t.Run("without events and nothing repeating", func(t *testing.T) {
		doc := strings.Replace(redcapODM("Routing", false),
			`<redcap:RepeatingInstrument redcap:UniqueEventName="event_1_arm_1" redcap:RepeatInstrument="series" redcap:CustomLabel="[series_description]"/>`, "", 1)
		rec := e.do("POST", "/api/v1/projects/import/odm", doc, admin)
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
		}
		var report odmImportReport
		e.decode(rec, &report)
		if report.Events != 0 {
			t.Errorf("events = %d: a REDCap project without events and without repetition stays without events", report.Events)
		}
	})
}

// redcapFieldsODM is one REDCap form holding a field of every kind REDCap's ODM
// export writes (§6.4), spelt exactly as REDCap 17 spells them: the label in
// Question, the rest in redcap:* attributes, a checkbox as one item per box with
// the whole choice list on the box's CodeList, a soft min/max RangeCheck with its
// ErrorMessage, and one item group per section.
func redcapFieldsODM() string {
	yes := `<CodeListItem CodedValue="1"><Decode><TranslatedText>Checked</TranslatedText></Decode></CodeListItem>
		<CodeListItem CodedValue="0"><Decode><TranslatedText>Unchecked</TranslatedText></Decode></CodeListItem>`
	scale := `<CodeListItem CodedValue="0"><Decode><TranslatedText>Never</TranslatedText></Decode></CodeListItem>
		<CodeListItem CodedValue="1"><Decode><TranslatedText>Often</TranslatedText></Decode></CodeListItem>`
	return `<?xml version="1.0" encoding="UTF-8" ?>
<ODM xmlns="http://www.cdisc.org/ns/odm/v1.3" xmlns:redcap="https://projectredcap.org" ODMVersion="1.3.1" FileOID="000-00-0000" FileType="Snapshot" SourceSystem="REDCap">
<Study OID="Project.Fields">
<GlobalVariables><StudyName>Fields</StudyName><StudyDescription>x</StudyDescription><ProtocolName>Fields</ProtocolName></GlobalVariables>
<MetaDataVersion OID="Metadata.Fields" Name="Fields" redcap:RecordIdField="record_id">
	<FormDef OID="Form.transfers" Name="Transfers" Repeating="No" redcap:FormName="transfers">
		<ItemGroupRef ItemGroupOID="transfers.record_id" Mandatory="No"/>
		<ItemGroupRef ItemGroupOID="transfers.transfer_date" Mandatory="No"/>
		<ItemGroupRef ItemGroupOID="transfers.gad_1" Mandatory="No"/>
	</FormDef>
	<ItemGroupDef OID="transfers.record_id" Name="Transfers" Repeating="No">
		<ItemRef ItemOID="record_id" Mandatory="No" redcap:Variable="record_id"/>
		<ItemRef ItemOID="intro" Mandatory="No" redcap:Variable="intro"/>
		<ItemRef ItemOID="mrn" Mandatory="No" redcap:Variable="mrn"/>
		<ItemRef ItemOID="comment" Mandatory="No" redcap:Variable="comment"/>
		<ItemRef ItemOID="active" Mandatory="No" redcap:Variable="active"/>
		<ItemRef ItemOID="rek_doc" Mandatory="No" redcap:Variable="rek_doc"/>
	</ItemGroupDef>
	<ItemGroupDef OID="transfers.transfer_date" Name=" The following fields are filled out by FIONA." Repeating="No">
		<ItemRef ItemOID="transfer_date" Mandatory="No" redcap:Variable="transfer_date"/>
		<ItemRef ItemOID="transfer_error___1" Mandatory="No" redcap:Variable="transfer_error"/>
		<ItemRef ItemOID="transfer_error___2" Mandatory="No" redcap:Variable="transfer_error"/>
		<ItemRef ItemOID="num_files" Mandatory="No" redcap:Variable="num_files"/>
	</ItemGroupDef>
	<ItemGroupDef OID="transfers.gad_1" Name="GAD" Repeating="No">
		<ItemRef ItemOID="gad_1" Mandatory="No" redcap:Variable="gad_1"/>
		<ItemRef ItemOID="gad_2" Mandatory="No" redcap:Variable="gad_2"/>
	</ItemGroupDef>
	<ItemDef OID="record_id" Name="record_id" DataType="text" Length="999" redcap:Variable="record_id" redcap:FieldType="text">
		<Question><TranslatedText>Record ID</TranslatedText></Question>
	</ItemDef>
	<ItemDef OID="intro" Name="intro" DataType="text" Length="999" redcap:Variable="intro" redcap:FieldType="descriptive">
		<Question><TranslatedText>Please fill out this form.</TranslatedText></Question>
	</ItemDef>
	<ItemDef OID="mrn" Name="mrn" DataType="text" Length="999" redcap:Variable="mrn" redcap:FieldType="text" redcap:Identifier="y" redcap:RequiredField="y">
		<Question><TranslatedText>MRN</TranslatedText></Question>
	</ItemDef>
	<ItemDef OID="comment" Name="comment" DataType="text" Length="999" redcap:Variable="comment" redcap:FieldType="textarea" redcap:BranchingLogic="[active] = &#039;1&#039;">
		<Question><TranslatedText>Comment</TranslatedText></Question>
	</ItemDef>
	<ItemDef OID="active" Name="active" DataType="boolean" Length="1" redcap:Variable="active" redcap:FieldType="yesno" redcap:CustomAlignment="RH">
		<Question><TranslatedText>Active?</TranslatedText></Question>
		<CodeListRef CodeListOID="active.choices"/>
	</ItemDef>
	<ItemDef OID="rek_doc" Name="rek_doc" DataType="text" Length="999" redcap:Variable="rek_doc" redcap:FieldType="file">
		<Question><TranslatedText>REK document</TranslatedText></Question>
	</ItemDef>
	<ItemDef OID="transfer_date" Name="transfer_date" DataType="partialDatetime" Length="999" redcap:Variable="transfer_date" redcap:FieldType="text" redcap:TextValidationType="date_dmy" redcap:FieldNote="automatically filled in" redcap:SectionHeader=" The following fields are filled out by FIONA." redcap:FieldAnnotation="@READONLY">
		<Question><TranslatedText>Transfer date</TranslatedText></Question>
	</ItemDef>
	<ItemDef OID="transfer_error___1" Name="transfer_error___1" DataType="boolean" Length="1" redcap:Variable="transfer_error" redcap:FieldType="checkbox" redcap:FieldAnnotation="@READONLY">
		<Question><TranslatedText>Transfer errors</TranslatedText></Question>
		<CodeListRef CodeListOID="transfer_error___1.choices"/>
	</ItemDef>
	<ItemDef OID="transfer_error___2" Name="transfer_error___2" DataType="boolean" Length="1" redcap:Variable="transfer_error" redcap:FieldType="checkbox" redcap:FieldAnnotation="@READONLY">
		<Question><TranslatedText>Transfer errors</TranslatedText></Question>
		<CodeListRef CodeListOID="transfer_error___2.choices"/>
	</ItemDef>
	<ItemDef OID="num_files" Name="num_files" DataType="integer" Length="999" redcap:Variable="num_files" redcap:FieldType="text" redcap:TextValidationType="int" redcap:BranchingLogic="[transfers_complete] = &#039;2&#039;">
		<Question><TranslatedText>Number of files</TranslatedText></Question>
		<RangeCheck Comparator="GE" SoftHard="Soft">
			<CheckValue>0</CheckValue>
			<ErrorMessage><TranslatedText>The value is below the suggested minimum of 0.</TranslatedText></ErrorMessage>
		</RangeCheck>
	</ItemDef>
	<ItemDef OID="gad_1" Name="gad_1" DataType="text" Length="1" redcap:Variable="gad_1" redcap:FieldType="radio" redcap:MatrixGroupName="gad_7">
		<Question><TranslatedText>1. Nervous</TranslatedText></Question>
		<CodeListRef CodeListOID="gad_1.choices"/>
	</ItemDef>
	<ItemDef OID="gad_2" Name="gad_2" DataType="text" Length="1" redcap:Variable="gad_2" redcap:FieldType="radio" redcap:MatrixGroupName="gad_7">
		<Question><TranslatedText>2. Worrying</TranslatedText></Question>
		<CodeListRef CodeListOID="gad_2.choices"/>
	</ItemDef>
	<CodeList OID="active.choices" Name="active" DataType="boolean" redcap:Variable="active">
		<CodeListItem CodedValue="1"><Decode><TranslatedText>Yes</TranslatedText></Decode></CodeListItem>
		<CodeListItem CodedValue="0"><Decode><TranslatedText>No</TranslatedText></Decode></CodeListItem>
	</CodeList>
	<CodeList OID="transfer_error___1.choices" Name="transfer_error___1" DataType="boolean" redcap:Variable="transfer_error" redcap:CheckboxChoices="1, Anonymization error | 2, Send error">
		` + yes + `
	</CodeList>
	<CodeList OID="transfer_error___2.choices" Name="transfer_error___2" DataType="boolean" redcap:Variable="transfer_error" redcap:CheckboxChoices="1, Anonymization error | 2, Send error">
		` + yes + `
	</CodeList>
	<CodeList OID="gad_1.choices" Name="gad_1" DataType="text" redcap:Variable="gad_1">
		` + scale + `
	</CodeList>
	<CodeList OID="gad_2.choices" Name="gad_2" DataType="text" redcap:Variable="gad_2">
		` + scale + `
	</CodeList>
</MetaDataVersion>
</Study>
<ClinicalData StudyOID="Project.Fields" MetaDataVersionOID="Metadata.Fields">
	<SubjectData SubjectKey="1" redcap:RecordIdentifier="1">
		<StudyEventData StudyEventOID="Event.event_1_arm_1" StudyEventRepeatKey="1" redcap:UniqueEventName="event_1_arm_1">
			<FormData FormOID="Form.transfers" FormRepeatKey="1">
				<ItemGroupData ItemGroupOID="transfers.record_id" ItemGroupRepeatKey="1">
					<ItemData ItemOID="record_id" Value="1"/>
					<ItemData ItemOID="rek_doc" Value="1234"/>
				</ItemGroupData>
				<ItemGroupData ItemGroupOID="transfers.transfer_date" ItemGroupRepeatKey="1">
					<ItemData ItemOID="transfer_error___1" Value="1"/>
					<ItemData ItemOID="transfer_error___2" Value="0"/>
					<ItemData ItemOID="num_files" Value="12"/>
				</ItemGroupData>
				<ItemGroupData ItemGroupOID="transfers.gad_1" ItemGroupRepeatKey="1">
					<ItemData ItemOID="gad_1" Value="1"/>
				</ItemGroupData>
			</FormData>
		</StudyEventData>
	</SubjectData>
</ClinicalData>
</ODM>`
}

// A REDCap field imports as the REDCap field it is (§6.4): its type, label, note,
// section header, matrix group, branching logic, annotation, validation and bounds,
// required and identifier flags, through the dictionary import's own conversion.
func TestImportODMREDCapFieldAttributes(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("odm-redcap-fields@example.org")

	rec := e.do("POST", "/api/v1/projects/import/odm", redcapFieldsODM(), admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var report odmImportReport
	e.decode(rec, &report)

	rows, err := e.Store.DB.QueryContext(context.Background(),
		`SELECT field_name, field_type, COALESCE(field_label,''), COALESCE(field_note,''),
		        COALESCE(section_header,''), COALESCE(choices,''), COALESCE(validation_type,''),
		        COALESCE(validation_format,''), COALESCE(validation_min,''), COALESCE(matrix_group,''),
		        COALESCE(branching_logic,''), COALESCE(field_annotation,''), required, direct_identifier
		 FROM fields WHERE project_id = ? ORDER BY position`, report.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var name, kind, label, note, section, choices, vt, vf, vmin, matrix, branch, annotation string
		var required, identifier bool
		if err := rows.Scan(&name, &kind, &label, &note, &section, &choices, &vt, &vf, &vmin, &matrix,
			&branch, &annotation, &required, &identifier); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%s|%s|label=%s|note=%s|section=%s|choices=%s|vt=%s|vf=%s|min=%s|matrix=%s|branch=%s|ann=%s|req=%v|id=%v",
			name, kind, label, note, section, choices, vt, vf, vmin, matrix, branch, annotation, required, identifier))
	}
	want := []string{
		"record_id|text|label=Record ID|note=|section=|choices=|vt=|vf=|min=|matrix=|branch=|ann=|req=false|id=false",
		"intro|description|label=Please fill out this form.|note=|section=|choices=|vt=|vf=|min=|matrix=|branch=|ann=|req=false|id=false",
		"mrn|text|label=MRN|note=|section=|choices=|vt=|vf=|min=|matrix=|branch=|ann=|req=true|id=true",
		"comment|notes|label=Comment|note=|section=|choices=|vt=|vf=|min=|matrix=|branch=[active] = '1'|ann=|req=false|id=false",
		"active|yesno|label=Active?|note=|section=|choices=1$Yes##0$No|vt=|vf=|min=|matrix=|branch=|ann=|req=false|id=false",
		"transfer_date|text|label=Transfer date|note=automatically filled in|section=The following fields are filled out by FIONA.|choices=|vt=date|vf=d-m-Y|min=|matrix=|branch=|ann=@READONLY|req=false|id=false",
		"transfer_error|checkbox|label=Transfer errors|note=|section=|choices=1$Anonymization error##2$Send error|vt=|vf=|min=|matrix=|branch=|ann=@READONLY|req=false|id=false",
		"num_files|text|label=Number of files|note=|section=|choices=|vt=integer|vf=|min=0|matrix=|branch=|ann=|req=false|id=false",
		"gad_1|matrix|label=1. Nervous|note=|section=|choices=0$Never##1$Often|vt=|vf=|min=|matrix=gad_7|branch=|ann=|req=false|id=false",
		"gad_2|matrix|label=2. Worrying|note=|section=|choices=0$Never##1$Often|vt=|vf=|min=|matrix=gad_7|branch=|ann=|req=false|id=false",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("fields differ\n want:\n%s\n got:\n%s", strings.Join(want, "\n"), strings.Join(got, "\n"))
	}

	// The record's values land in those fields: the checkbox's boxes in its value
	// columns, the file upload's value passed over without a per-record complaint.
	if report.RecordsAdded != 1 || report.RecordsFailed != 0 {
		t.Errorf("records added/failed = %d/%d: %+v", report.RecordsAdded, report.RecordsFailed, report.Problems)
	}
	values := strings.Join(e.valueDump(report.ProjectID), "\n")
	for _, v := range []string{"transfer_error___1=1", "num_files=12", "gad_1=1"} {
		if !strings.Contains(values, v) {
			t.Errorf("value %s missing:\n%s", v, values)
		}
	}
	for _, p := range report.Problems {
		if p.Code == "unknown_item" {
			t.Errorf("no item of a REDCap document is unknown: %+v", p)
		}
	}
	notes := map[string]bool{}
	for _, p := range report.Problems {
		notes[p.Code+"|"+p.Field] = true
	}
	// num_files' branching names REDCap's form status, which is no field here: the
	// logic is dropped and named, the field and the import stand.
	for _, want := range []string{"element_ignored|rek_doc", "attribute_ignored|active", "attribute_ignored|num_files"} {
		if !notes[want] {
			t.Errorf("report lacks %s: %+v", want, report.Problems)
		}
	}
}
