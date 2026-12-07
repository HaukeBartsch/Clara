package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"time"

	"csms/api/internal/audit"
	"csms/api/internal/authz"
	"csms/api/internal/db"
)

// registerProjects mounts §4.5: the visibility-filtered dashboard listing,
// project creation (is_admin, single-arm per REQ-DB-011), the full-metadata
// read (data access ≥ read_only + visibility), and the partial metadata
// update (project_admin).
func (h *Handler) registerProjects(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/projects", h.listProjects)
	mux.HandleFunc("POST /api/v1/projects", h.createProject)
	mux.HandleFunc("GET /api/v1/projects/{id}", h.getProject)
	mux.HandleFunc("PUT /api/v1/projects/{id}", h.updateProject)
}

// --- project objects (§4.5) ---

// projectObject is the metadata representation of §4.5 — the simplified
// projects table (GD-17): identity and ethics fields only.
type projectObject struct {
	ID               int64   `json:"id"`
	ProjectName      string  `json:"project_name"`
	Organization     string  `json:"organization"`
	PIName           string  `json:"pi_name"`
	PIEmail          string  `json:"pi_email"`
	DMName           *string `json:"dm_name"`
	DMEmail          *string `json:"dm_email"`
	RekNumber        *string `json:"rek_number"`
	RekStartDate     *string `json:"rek_start_date"`
	RekEndDate       *string `json:"rek_end_date"`
	StartDate        *string `json:"start_date"`
	EndDate          *string `json:"end_date"`
	ParticipantNames string  `json:"participant_names"`
	RecordNaming     string  `json:"record_naming"` // auto | manual (REQ-DB-045)
	CreationTime     string  `json:"creation_time"`
	Description      *string `json:"description"` // free multi-line text, null = none (REQ-DB-059)
}

func newProjectObject(p *db.Project) projectObject {
	return projectObject{
		ID: p.ID, ProjectName: p.ProjectName, Organization: p.Organization,
		PIName: p.PIName, PIEmail: p.PIEmail,
		DMName: NullStrPtr(p.DMName), DMEmail: NullStrPtr(p.DMEmail),
		RekNumber:    NullStrPtr(p.RekNumber),
		RekStartDate: NullStrPtr(p.RekStartDate), RekEndDate: NullStrPtr(p.RekEndDate),
		StartDate: NullStrPtr(p.StartDate), EndDate: NullStrPtr(p.EndDate),
		ParticipantNames: p.ParticipantNames, CreationTime: p.CreationTime,
		RecordNaming: p.RecordNaming, Description: NullStrPtr(p.Description),
	}
}

// projectDetail is the GET/PUT /{id} shape — full metadata plus structure
// plus the acting user's effective permissions (REQ-API-126), plus the record
// count the project home summary shows (REQ-UI-017): the web layer must not
// read every visible project's summary to fill one heading, so the count that
// the dashboard listing already computes per project rides along here.
type projectDetail struct {
	projectObject
	RecordCount int                       `json:"record_count"`
	Arms        []projectArmObject        `json:"arms"`
	Instruments []projectInstrumentObject `json:"instruments"`
	Permissions projectPermissions        `json:"permissions"`
}

// projectArmObject is one arm with its events in the canonical order of
// GD-15 (§4.9 shape, embedded per §4.5).
type projectArmObject struct {
	ArmNum int           `json:"arm_num"`
	Name   *string       `json:"name"`
	Events []EventObject `json:"events"`
}

// projectInstrumentObject is the instrument summary of the §4.5 detail,
// carrying its field count.
type projectInstrumentObject struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Position   int    `json:"position"`
	FieldCount int    `json:"field_count"`
}

// projectPermissions is the effective-permissions block of §4.5
// (REQ-API-126): the acting user's levels as authz.Effective computes them for
// every call, surfaced so the web layer can gate rendering with forbidden
// controls absent from the DOM (User_Interface_Design.md §3.1, REQ-UI-003).
// Arms carry the defaults, grants one entry per mapped (instrument, event) pair
// as it resolves (REQ-AUTH-069). It authorizes nothing — each endpoint re-checks
// at call time (REQ-AUTH-033).
type projectPermissions struct {
	ProjectAdmin bool                     `json:"project_admin"`
	Arms         []projectArmPermissions  `json:"arms"`
	Grants       []projectPairPermissions `json:"grants"`
}

// projectArmPermissions is one arm's default. Every arm of the project gets an
// entry — an ungranted arm reports no_access/export_none (REQ-AUTH-019) rather
// than being absent, so a caller never infers a level from a missing row.
type projectArmPermissions struct {
	ArmNum          int    `json:"arm_num"`
	DataAccessLevel string `json:"data_access_level"`
	ExportLevel     string `json:"export_level"`
	DeleteValues    bool   `json:"delete_values"`
	EditSurveys     bool   `json:"edit_surveys"`
}

// projectPairPermissions is one mapped (instrument, event) pair as it resolves
// for the caller: its own grant where the role carries one, the arm default
// otherwise (REQ-AUTH-069). Names rather than ids — the web layer walks this
// beside the design listing, which speaks the same names.
type projectPairPermissions struct {
	UniqueEventName string `json:"unique_event_name"`
	Instrument      string `json:"instrument"`
	DataAccessLevel string `json:"data_access_level"`
	ExportLevel     string `json:"export_level"`
	DeleteValues    bool   `json:"delete_values"`
	EditSurveys     bool   `json:"edit_surveys"`
}

// buildProjectPermissions maps the resolved levels onto the project's arms and
// onto every mapped pair, in the arm-then-event order of §4.9 with instruments
// in their own position order, so the web layer renders without sorting
// (REQ-API-126). An arm default carries neither right: a right belongs to a pair
// or it does not exist (REQ-AUTH-070), and only an unrestricted subject —
// is_admin or a role-less member — holds it everywhere (REQ-AUTH-023/022).
func buildProjectPermissions(arms []db.Arm, eventsByArm map[int][]EventObject,
	instruments []db.Instrument, mapped map[[2]int64]bool, lv *authz.Levels) projectPermissions {

	p := projectPermissions{
		ProjectAdmin: lv.ProjectAdmin,
		Arms:         make([]projectArmPermissions, 0, len(arms)),
		Grants:       make([]projectPairPermissions, 0, len(mapped)),
	}
	for _, a := range arms {
		data, export := lv.DataFor(a.ArmNum), lv.ExportFor(a.ArmNum)
		if data == "" { // arm created after the levels were resolved
			data, export = "no_access", "export_none"
		}
		p.Arms = append(p.Arms, projectArmPermissions{
			ArmNum: a.ArmNum, DataAccessLevel: data, ExportLevel: export,
			DeleteValues: lv.Unrestricted, EditSurveys: lv.Unrestricted,
		})
		for _, e := range eventsByArm[a.ArmNum] {
			for _, i := range instruments {
				if !mapped[pairKeyOf(e.ID, i.ID)] {
					continue // not part of the design: nothing to report
				}
				g := lv.PairOrArmDefault(e.ID, i.ID, a.ArmNum)
				if g.Data == "" {
					g.Data, g.Export = "no_access", "export_none"
				}
				p.Grants = append(p.Grants, projectPairPermissions{
					UniqueEventName: e.UniqueEventName, Instrument: i.Name,
					DataAccessLevel: g.Data, ExportLevel: g.Export,
					DeleteValues: g.DeleteValues, EditSurveys: g.EditSurveys,
				})
			}
		}
	}
	return p
}

// buildProjectDetail assembles the full-metadata response: arms with their
// canonically ordered events, instruments with field counts, and the acting
// user's effective permissions (lv, resolved by the caller — REQ-API-126).
func (h *Handler) buildProjectDetail(ctx context.Context, p *db.Project, lv *authz.Levels) (projectDetail, error) {
	d := projectDetail{projectObject: newProjectObject(p)}
	records, err := h.Store.CountRecordEntities(ctx, p.ID)
	if err != nil {
		return d, err
	}
	d.RecordCount = records
	arms, eventsByArm, err := h.CanonicalEvents(ctx, p.ID)
	if err != nil {
		return d, err
	}
	// The permission block needs the design as well: one entry per mapped pair
	// (REQ-API-126), so the instrument list and the mapping are read first.
	instruments, err := h.Store.ListInstruments(ctx, p.ID)
	if err != nil {
		return d, err
	}
	pairs, err := h.Store.ListInstrumentEvents(ctx, p.ID)
	if err != nil {
		return d, err
	}
	mappedPairs := make(map[[2]int64]bool, len(pairs))
	for _, mp := range pairs {
		mappedPairs[pairKeyOf(mp.EventID, mp.InstrumentID)] = true
	}

	d.Permissions = buildProjectPermissions(arms, eventsByArm, instruments, mappedPairs, lv)
	d.Arms = make([]projectArmObject, 0, len(arms))
	for _, a := range arms {
		events := eventsByArm[a.ArmNum]
		if events == nil {
			events = []EventObject{}
		}
		d.Arms = append(d.Arms, projectArmObject{
			ArmNum: a.ArmNum, Name: NullStrPtr(a.Name), Events: events,
		})
	}
	fields, err := h.Store.ListFields(ctx, p.ID)
	if err != nil {
		return d, err
	}
	fieldCount := map[int64]int{}
	for _, f := range fields {
		fieldCount[f.InstrumentID]++
	}
	d.Instruments = make([]projectInstrumentObject, 0, len(instruments))
	for _, i := range instruments {
		d.Instruments = append(d.Instruments, projectInstrumentObject{
			ID: i.ID, Name: i.Name, Position: i.Position, FieldCount: fieldCount[i.ID],
		})
	}
	return d, nil
}

// --- GET /api/v1/projects (REQ-API-049) ---

// projectSummary is the dashboard row of §4.5.
type projectSummary struct {
	ID              int64  `json:"id"`
	ProjectName     string `json:"project_name"`
	Organization    string `json:"organization"`
	RecordCount     int    `json:"record_count"`
	InstrumentCount int    `json:"instrument_count"`
	FieldCount      int    `json:"field_count"`
	// Mode is the stored GD-20 mode, the value GET …/mode reports; the overview badges
	// every box with it (REQ-UI-070) without a mode read per project.
	Mode string `json:"mode"`
	// LastAccessedAt is when the acting user last generated an audit event in this
	// project, in the stored `YYYY-MM-DD HH:MM:SS` UTC layout, or null when they never
	// have (REQ-UI-071). It is the actor's own history, so two members listing the same
	// project see different values. The list itself stays alphabetical: ordering by this
	// field is the overview's presentation decision, not the endpoint's.
	LastAccessedAt *string `json:"last_accessed_at"`
	// InPreferredRegion is true when the project's organization is the acting user's
	// effective region (REQ-API-049, REQ-DB-052). Computed per call, after the visibility
	// filter, so a region changed elsewhere regroups an open overview on its next read.
	// Like LastAccessedAt it leaves the list in name order: grouping is the page's
	// presentation (REQ-UI-076/077).
	InPreferredRegion bool `json:"in_preferred_region"`
	// Starred is true when the acting user starred the project on the overview
	// (REQ-API-049/188, REQ-DB-056). Per actor like the two fields above, read once for
	// the whole list, and like them it leaves the list in name order: showing the
	// starred projects alone is the overview's presentation (REQ-UI-087).
	Starred bool `json:"starred"`
}

// listProjects returns the projects within the acting user's visibility —
// is_admin sees all, everyone else only their memberships (REQ-AUTH-026);
// nothing outside that set appears (REQ-API-007).
func (h *Handler) listProjects(w http.ResponseWriter, r *http.Request) {
	u, ok := actor(r)
	if !ok {
		errForbidden(w)
		return
	}
	ctx := r.Context()
	var visible map[int64]bool // nil = all (is_admin)
	if !u.IsAdmin {
		assignments, err := h.Store.ListAssignmentsByUser(ctx, u.ID)
		if err != nil {
			errInternal(w)
			return
		}
		visible = make(map[int64]bool, len(assignments))
		for _, a := range assignments {
			visible[a.ProjectID] = true
		}
	}
	projects, err := h.Store.ListProjects(ctx)
	if err != nil {
		errInternal(w)
		return
	}
	// The acting user's own recency, read once for the whole list (REQ-UI-071). It is a
	// property of the actor rather than of a project, so it is never fetched per project.
	recency, err := h.Store.LatestProjectActivityByUser(ctx, u.ID)
	if err != nil {
		errInternal(w)
		return
	}
	// The actor's stars, likewise one read for the list (REQ-API-049).
	starred, err := h.Store.StarredProjectIDs(ctx, u.ID)
	if err != nil {
		errInternal(w)
		return
	}
	region := u.EffectiveRegion()
	out := make([]projectSummary, 0, len(projects))
	for _, p := range projects {
		if visible != nil && !visible[p.ID] {
			continue
		}
		// Counted, not read: the overview re-reads this list every two seconds while it is
		// open (REQ-UI-073), and loading every record to take its length would be its cost.
		records, err := h.Store.CountRecordEntities(ctx, p.ID)
		if err != nil {
			errInternal(w)
			return
		}
		instruments, err := h.Store.ListInstruments(ctx, p.ID)
		if err != nil {
			errInternal(w)
			return
		}
		fields, err := h.Store.ListFields(ctx, p.ID)
		if err != nil {
			errInternal(w)
			return
		}
		// null for a project this user has never generated an event in (REQ-UI-071).
		var lastAccessed *string
		if at, ok := recency[p.ID]; ok {
			lastAccessed = &at
		}
		out = append(out, projectSummary{
			ID: p.ID, ProjectName: p.ProjectName, Organization: p.Organization, Mode: p.Mode,
			RecordCount: records, InstrumentCount: len(instruments),
			FieldCount: len(fields), LastAccessedAt: lastAccessed,
			InPreferredRegion: region != "" && p.Organization == region,
			Starred:           starred[p.ID],
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// --- POST /api/v1/projects (REQ-API-050) ---

// projectAttrs are the creation/update attributes of §4.5. Everything else —
// including the GD-17 removals (end_provision, option_* flags,
// agreed_to_end_user_contract, event_names) — is rejected as unknown
// (REQ-API-052).
var projectAttrs = []string{
	"project_name", "organization", "pi_name", "pi_email",
	"dm_name", "dm_email", "rek_number", "rek_start_date", "rek_end_date",
	"start_date", "end_date", "participant_names", "record_naming",
	"description",
}

// projectRequest is the POST body; PUT reuses it with presence checked in
// the raw attribute map, so omitted fields stay unchanged (REQ-API-042).
type projectRequest struct {
	ProjectName      string  `json:"project_name"`
	Organization     string  `json:"organization"`
	PIName           string  `json:"pi_name"`
	PIEmail          string  `json:"pi_email"`
	DMName           *string `json:"dm_name"`
	DMEmail          *string `json:"dm_email"`
	RekNumber        *string `json:"rek_number"`
	RekStartDate     *string `json:"rek_start_date"`
	RekEndDate       *string `json:"rek_end_date"`
	StartDate        *string `json:"start_date"`
	EndDate          *string `json:"end_date"`
	ParticipantNames string  `json:"participant_names"`
	RecordNaming     *string `json:"record_naming"` // auto | manual (REQ-DB-045)
	Description      *string `json:"description"`   // optional, stored as given (REQ-DB-059)
}

// validRecordNaming accepts only the two naming modes (REQ-DB-045,
// REQ-API-151); anything else is a 400 from the caller.
func validRecordNaming(v string) bool {
	return v == db.RecordNamingAuto || v == db.RecordNamingManual
}

// validDate checks the DATE layout "YYYY-MM-DD" of the schema (§4.5 body).
func validDate(v *string) bool {
	if v == nil {
		return true
	}
	_, err := time.Parse("2006-01-02", *v)
	return err == nil
}

// createProject creates a project (is_admin — master spec). Single-arm per
// REQ-DB-011/DEV-API-4: arm 1 is created here together with its first event
// "baseline" — every project holds at least one event from creation on
// (REQ-API-050); further events come through §4.9 afterwards. A duplicate
// name is 409 conflict. 201 with the project object; audit `project_created`.
func (h *Handler) createProject(w http.ResponseWriter, r *http.Request) {
	u, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, projectAttrs...) {
		return
	}
	var body projectRequest
	raw, _ := json.Marshal(supplied)
	if err := json.Unmarshal(raw, &body); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if body.ProjectName == "" {
		errBadRequest(w, "project_name is required")
		return
	}
	for _, d := range []*string{body.RekStartDate, body.RekEndDate,
		body.StartDate, body.EndDate} {
		if !validDate(d) {
			errBadRequest(w, "dates must use the YYYY-MM-DD format")
			return
		}
	}
	if body.Description != nil && *body.Description == "" {
		body.Description = nil // an empty description is none: stored as NULL (REQ-DB-059)
	}
	recordNaming := db.RecordNamingManual // the default mode (REQ-DB-045)
	if body.RecordNaming != nil {
		if !validRecordNaming(*body.RecordNaming) {
			errBadRequest(w, "record_naming must be 'auto' or 'manual'")
			return
		}
		recordNaming = *body.RecordNaming
	}
	dupe, err := h.Store.GetProjectByName(ctx, body.ProjectName)
	if err != nil {
		errInternal(w)
		return
	}
	if dupe != nil {
		errConflict(w, "project name '"+body.ProjectName+"' already exists")
		return
	}

	p := &db.Project{
		ProjectName: body.ProjectName, Organization: body.Organization,
		PIName: body.PIName, PIEmail: body.PIEmail,
		DMName: toNullStr(body.DMName), DMEmail: toNullStr(body.DMEmail),
		RekNumber:    toNullStr(body.RekNumber),
		RekStartDate: toNullStr(body.RekStartDate), RekEndDate: toNullStr(body.RekEndDate),
		StartDate: toNullStr(body.StartDate), EndDate: toNullStr(body.EndDate),
		ParticipantNames: body.ParticipantNames,
		RecordNaming:     recordNaming,
		Description:      toNullStr(body.Description),
	}
	// Creation is single-arm (REQ-DB-011): arm 1 only, unnamed. The arm opens
	// with its first event "baseline" (timepoint day 0) and the project opens
	// with one instrument "instrument" — a project always holds at least one
	// arm, event and instrument (REQ-API-050).
	//
	// All four writes and their audit entry commit in one transaction. Each used
	// to commit on its own, so an interrupted creation left a project without its
	// arm or event and nothing in the trail said so (REQ-AUD-003). This site builds
	// the entry from the generated project id, which is why it drives the
	// transaction directly rather than through auditTx.
	tx, err := h.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		errInternal(w)
		return
	}
	defer tx.Rollback()
	id, err := h.Store.CreateProjectTx(ctx, tx, p)
	if err != nil {
		// The name check above runs before the transaction; a concurrent create
		// with the same name that commits in between is refused here by the index.
		if db.IsUniqueViolation(err) {
			errConflict(w, "project name '"+body.ProjectName+"' already exists")
			return
		}
		errInternal(w)
		return
	}
	p.ID = id
	armID, err := h.Store.AddArmTx(ctx, tx, &db.Arm{ProjectID: id, ArmNum: 1})
	if err != nil {
		errInternal(w)
		return
	}
	if _, err := h.Store.AddEventTx(ctx, tx, &db.Event{
		ProjectID: id, ArmID: armID, EventName: "baseline", UniqueEventName: "baseline_arm_1",
		Period: sql.NullInt64{Int64: 0, Valid: true},
	}); err != nil {
		errInternal(w)
		return
	}
	if _, err := h.Store.AddInstrumentTx(ctx, tx, &db.Instrument{ProjectID: id, Name: "instrument"}); err != nil {
		errInternal(w)
		return
	}
	if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
		EventType: audit.ProjectCreated, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, ProjectID: id,
		Details: map[string]any{"project_name": p.ProjectName},
	}); err != nil {
		errInternal(w)
		return
	}
	if err := tx.Commit(); err != nil {
		errInternal(w)
		return
	}
	h.Store.BumpStructureCache()
	writeJSON(w, http.StatusCreated, newProjectObject(p))
}

func toNullStr(s *string) sql.NullString {
	if s == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *s, Valid: true}
}

// --- GET /api/v1/projects/{id} (REQ-API-051) ---

// getProject returns the full metadata, the structure, and the acting user's
// effective permissions (REQ-API-126). It requires data access ≥ read_only
// (Levels.AnyData — one arm suffices, §4.5) and project visibility; is_admin
// is covered by REQ-AUTH-023. A non-member gets the uniform 403 that never
// discloses existence (REQ-API-007).
func (h *Handler) getProject(w http.ResponseWriter, r *http.Request) {
	u, ok := actor(r)
	if !ok {
		errForbidden(w)
		return
	}
	ctx := r.Context()
	projectID, ok := pathID(r, "id")
	if !ok {
		errBadRequest(w, "invalid project id")
		return
	}
	p, err := h.Store.GetProject(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if p == nil {
		errNotFound(w)
		return
	}
	lv, err := h.access(ctx, u, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if !h.requireMember(w, r, lv) {
		return
	}
	if !u.IsAdmin && !lv.AnyData(LvlReadOnly) {
		errForbidden(w)
		return
	}
	detail, err := h.buildProjectDetail(ctx, p, lv)
	if err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// --- PUT /api/v1/projects/{id} (REQ-API-052) ---

// updateProject applies any subset of the metadata fields (omitted fields
// are unchanged — idempotent, REQ-API-042). project_admin (is_admin covered
// by REQ-AUTH-023). A duplicate project_name is 409 conflict. Metadata
// changes are audit-logged with old and new values (`project_updated`,
// Audit_Logging_Design.md §3.3). 200 — the updated object, same shape as GET.
func (h *Handler) updateProject(w http.ResponseWriter, r *http.Request) {
	u, ok := actor(r)
	if !ok {
		errForbidden(w)
		return
	}
	ctx := r.Context()
	projectID, ok := pathID(r, "id")
	if !ok {
		errBadRequest(w, "invalid project id")
		return
	}
	p, err := h.Store.GetProject(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if p == nil {
		errNotFound(w)
		return
	}
	lv, err := h.access(ctx, u, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if !h.requireMember(w, r, lv) || !h.requireProjectAdmin(w, r, lv) {
		return
	}

	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, projectAttrs...) {
		return
	}

	changes := map[string]any{}
	// NOT NULL text fields: a string is required, empty is rejected.
	for _, f := range []struct {
		key string
		dst *string
	}{
		{"project_name", &p.ProjectName}, {"organization", &p.Organization},
		{"pi_name", &p.PIName}, {"pi_email", &p.PIEmail},
		{"participant_names", &p.ParticipantNames},
	} {
		raw, present := supplied[f.key]
		if !present {
			continue
		}
		var v string
		if json.Unmarshal(raw, &v) != nil || v == "" {
			errBadRequest(w, f.key+" must be a non-empty string")
			return
		}
		if v != *f.dst {
			changes[f.key] = map[string]any{"old": *f.dst, "new": v}
			*f.dst = v
		}
	}
	// An empty description is none (REQ-DB-059): "" clears it like null, so a
	// project without one always stores NULL rather than either of two forms.
	if raw, present := supplied["description"]; present {
		var v string
		if json.Unmarshal(raw, &v) == nil && v == "" {
			supplied["description"] = json.RawMessage("null")
		}
	}
	// Nullable text/DATE fields: null clears, a string sets.
	for _, f := range []struct {
		key  string
		dst  *sql.NullString
		date bool
	}{
		{"dm_name", &p.DMName, false}, {"dm_email", &p.DMEmail, false},
		{"rek_number", &p.RekNumber, false},
		{"rek_start_date", &p.RekStartDate, true}, {"rek_end_date", &p.RekEndDate, true},
		{"start_date", &p.StartDate, true}, {"end_date", &p.EndDate, true},
		{"description", &p.Description, false}, // multi-line text, stored as given (REQ-DB-059)
	} {
		raw, present := supplied[f.key]
		if !present {
			continue
		}
		var v *string
		if json.Unmarshal(raw, &v) != nil {
			errBadRequest(w, f.key+" must be a string or null")
			return
		}
		if v != nil && f.date && !validDate(v) {
			errBadRequest(w, f.key+" must use the YYYY-MM-DD format")
			return
		}
		var old any
		if f.dst.Valid {
			old = f.dst.String
		}
		if v == nil {
			if f.dst.Valid {
				changes[f.key] = map[string]any{"old": old, "new": nil}
				*f.dst = sql.NullString{}
			}
			continue
		}
		if !f.dst.Valid || f.dst.String != *v {
			changes[f.key] = map[string]any{"old": old, "new": *v}
			*f.dst = sql.NullString{String: *v, Valid: true}
		}
	}

	// The record naming mode: an allowlisted string, audited like the other
	// metadata (REQ-DB-045, REQ-API-151).
	if raw, present := supplied["record_naming"]; present {
		var v string
		if json.Unmarshal(raw, &v) != nil || !validRecordNaming(v) {
			errBadRequest(w, "record_naming must be 'auto' or 'manual'")
			return
		}
		if v != p.RecordNaming {
			changes["record_naming"] = map[string]any{"old": p.RecordNaming, "new": v}
			p.RecordNaming = v
		}
	}

	if _, changed := changes["project_name"]; changed {
		dupe, err := h.Store.GetProjectByName(ctx, p.ProjectName)
		if err != nil {
			errInternal(w)
			return
		}
		if dupe != nil && dupe.ID != p.ID {
			errConflict(w, "project name '"+p.ProjectName+"' already exists")
			return
		}
	}

	// The write and its entry commit together when there is an entry to write
	// (REQ-AUD-003); a PUT that changed nothing writes the row as before and has
	// no entry to pair with.
	if len(changes) > 0 {
		if err := h.auditTx(ctx, func(tx *sql.Tx) error {
			return h.Store.UpdateProjectTx(ctx, tx, p)
		}, audit.Entry{
			EventType: audit.ProjectUpdated, Source: audit.SourceUI,
			UserID: u.ID, Email: u.Email, ProjectID: p.ID,
			Details: map[string]any{"changes": changes},
		}); err != nil {
			errInternal(w)
			return
		}
	} else if err := h.Store.UpdateProject(ctx, p); err != nil {
		errInternal(w)
		return
	}
	detail, err := h.buildProjectDetail(ctx, p, lv)
	if err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}
