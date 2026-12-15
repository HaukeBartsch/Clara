package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"csms/api/internal/audit"
	"csms/api/internal/authz"
	"csms/api/internal/dataapi"
	"csms/api/internal/db"
	"csms/api/internal/validate"
)

// registerStructure mounts the project-design surface of §4: arms (§4.8),
// events (§4.9), instruments (§4.10), fields (§4.11), and the instrument–
// event mapping (§4.12). Reads need data access ≥ read_only on some arm;
// every write needs project_admin (is_admin covered by REQ-AUTH-023).

func (h *Handler) registerStructure(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/projects/{id}/arms", h.listArms)
	mux.HandleFunc("POST /api/v1/projects/{id}/arms", h.createArm)
	mux.HandleFunc("PUT /api/v1/projects/{id}/arms/order", h.orderArms)
	mux.HandleFunc("PUT /api/v1/arms/{id}", h.updateArm)
	mux.HandleFunc("DELETE /api/v1/arms/{id}", h.deleteArm)

	mux.HandleFunc("GET /api/v1/projects/{id}/events", h.listEvents)
	mux.HandleFunc("POST /api/v1/projects/{id}/events", h.createEvent)
	mux.HandleFunc("PUT /api/v1/events/{id}", h.updateEvent)
	mux.HandleFunc("DELETE /api/v1/events/{id}", h.deleteEventHTTP)
	mux.HandleFunc("PUT /api/v1/projects/{id}/events/order", h.orderEvents)

	mux.HandleFunc("GET /api/v1/projects/{id}/instruments", h.listInstruments)
	mux.HandleFunc("POST /api/v1/projects/{id}/instruments", h.createInstrument)
	mux.HandleFunc("PUT /api/v1/projects/{id}/instruments/order", h.orderInstruments)
	mux.HandleFunc("POST /api/v1/projects/{id}/instruments/import", h.importInstruments)
	mux.HandleFunc("GET /api/v1/projects/{id}/instruments/export", h.exportInstruments)
	mux.HandleFunc("PUT /api/v1/projects/{id}/instruments/{iid}", h.updateInstrument)
	mux.HandleFunc("DELETE /api/v1/projects/{id}/instruments/{iid}", h.deleteInstrumentHTTP)
	mux.HandleFunc("PUT /api/v1/projects/{id}/instruments/{iid}/repeating", h.putRepeating)

	mux.HandleFunc("GET /api/v1/validationTypes", h.validationTypes)

	mux.HandleFunc("GET /api/v1/projects/{id}/instruments/{iid}/fields", h.listFields)
	mux.HandleFunc("POST /api/v1/projects/{id}/instruments/{iid}/fields", h.createField)
	mux.HandleFunc("POST /api/v1/projects/{id}/instruments/{iid}/fields/bulk", h.createFieldsBulk)
	mux.HandleFunc("PUT /api/v1/projects/{id}/instruments/{iid}/fields/order", h.orderFields)
	mux.HandleFunc("PUT /api/v1/projects/{id}/instruments/{iid}/fields/{fid}", h.updateField)
	mux.HandleFunc("DELETE /api/v1/projects/{id}/instruments/{iid}/fields/{fid}", h.deleteField)
	mux.HandleFunc("POST /api/v1/projects/{id}/instruments/{iid}/fields/{fid}/move", h.moveField)

	mux.HandleFunc("POST /api/v1/projects/{id}/records/{record}/fields/{fid}/test", h.dataAvailable(h.testField))

	mux.HandleFunc("GET /api/v1/projects/{id}/instrument-event-mapping", h.getMapping)
	mux.HandleFunc("PUT /api/v1/projects/{id}/instrument-event-mapping", h.putMapping)
}

// --- shared gates and design context ---

// structureAccess resolves the actor, the {id} project (404 when the row is
// missing), and the effective levels; callers apply requireMember /
// requireProjectAdmin on top.
func (h *Handler) structureAccess(w http.ResponseWriter, r *http.Request) (*db.User, *authz.Levels, int64, bool) {
	u, ok := actor(r)
	if !ok {
		errForbidden(w)
		return nil, nil, 0, false
	}
	projectID, ok := pathID(r, "id")
	if !ok {
		errBadRequest(w, "invalid project id")
		return nil, nil, 0, false
	}
	p, err := h.Store.GetProject(r.Context(), projectID)
	if err != nil {
		errInternal(w)
		return nil, nil, 0, false
	}
	if p == nil {
		errNotFound(w)
		return nil, nil, 0, false
	}
	lv, err := h.access(r.Context(), u, projectID)
	if err != nil {
		errInternal(w)
		return nil, nil, 0, false
	}
	return u, lv, projectID, true
}

// requireRead guards the structure listings: membership plus data access ≥
// read_only on some arm (§4.8–§4.12); a non-member gets the uniform 403.
func (h *Handler) requireRead(w http.ResponseWriter, u *db.User, lv *authz.Levels) bool {
	if !lv.IsMember {
		errForbidden(w)
		return false
	}
	if !u.IsAdmin && !lv.AnyData(LvlReadOnly) {
		errForbidden(w)
		return false
	}
	return true
}

// designCtx is the data dictionary snapshot the §6.2/§7.2 reference rules are
// checked against: every field by name, every event by unique name, and the
// instrument–event mapping ("active at the referenced event", REQ-DB-012).
type designCtx struct {
	fields   map[string]db.Field // by field_name (project scope)
	events   map[string]db.Event // by unique_event_name
	activeAt map[string]map[int64]bool
	deps     []db.CalculatedDependency
	// firstEvent is the project's first event in canonical order (GD-15:
	// arm_num ascending, then per arm timepoint events by period, ties and
	// no-timepoint events by position) — the event a REDCap calculation's bare
	// [field] is qualified with on import (API_Endpoints_Design.md §4.10).
	// Branching logic does not use it: there a bare [field] names the form's
	// own event (§7.1, DEV-VAL-13).
	firstEvent string
	// imported names the fields an instrument import is creating (REQ-API-152),
	// box columns included. The import maps no instrument to an event, so a
	// reference to one of these fields is held to existence and value-carrying
	// only — the active-at-event rule applies once a person maps the
	// instrument (Data_Validation_Design.md §7.2). nil everywhere else.
	imported map[string]bool
	// missingTemplates, when set, collects the transfer fields whose create_project
	// names a template project this installation does not hold — field name to
	// template — instead of refusing them. Only the ODM project import sets it: a
	// project moved between installations rarely finds its template there, and the
	// import keeps the field and warns (REQ-ODM-069). nil everywhere else, where
	// REQ-DB-050's template check refuses the field.
	missingTemplates map[string]string
}

func (h *Handler) loadDesign(ctx context.Context, projectID int64) (*designCtx, error) {
	fields, err := h.Store.ListFields(ctx, projectID)
	if err != nil {
		return nil, err
	}
	events, err := h.Store.ListEvents(ctx, projectID)
	if err != nil {
		return nil, err
	}
	pairs, err := h.Store.ListInstrumentEvents(ctx, projectID)
	if err != nil {
		return nil, err
	}
	deps, err := h.Store.ListCalculatedDependencies(ctx, projectID)
	if err != nil {
		return nil, err
	}
	arms, err := h.Store.ListArms(ctx, projectID)
	if err != nil {
		return nil, err
	}
	d := &designCtx{
		fields:   make(map[string]db.Field, len(fields)),
		events:   make(map[string]db.Event, len(events)),
		activeAt: map[string]map[int64]bool{},
		deps:     deps,
	}
	// The first event in canonical order (GD-15) — what an imported REDCap
	// calculation's bare [field] is qualified with. Arms come from ListArms in
	// arm order; within an arm SortEventsCanonical is the GD-15 order.
	byArm := map[int64][]db.Event{}
	for _, e := range events {
		byArm[e.ArmID] = append(byArm[e.ArmID], e)
	}
	for _, a := range arms {
		list := byArm[a.ID]
		SortEventsCanonical(list)
		if len(list) > 0 {
			d.firstEvent = list[0].UniqueEventName
			break
		}
	}
	for _, f := range fields {
		d.fields[f.FieldName] = f
	}
	// Checkbox value columns join the view as derived entries so that stored
	// names and expression references resolve (REQ-DB-042).
	expandCheckboxFields(d.fields)
	eventID := make(map[int64]string, len(events))
	for _, e := range events {
		d.events[e.UniqueEventName] = e
		eventID[e.ID] = e.UniqueEventName
	}
	for _, p := range pairs {
		if name, ok := eventID[p.EventID]; ok {
			if d.activeAt[name] == nil {
				d.activeAt[name] = map[int64]bool{}
			}
			d.activeAt[name][p.InstrumentID] = true
		}
	}
	return d, nil
}

// designForFields loads the dictionary view validateFieldDesign checks the
// proposed fields against. Only an expression — a calculation or branching
// logic — makes a field consult more than name uniqueness (REQ-VAL-029/033),
// and uniqueness alone is answered by the cheap name→id index. Loading the
// full snapshot per request made bulk designers quadratic: a project built one
// field at a time re-read every earlier field on every call (§4.11).
func (h *Handler) designForFields(ctx context.Context, projectID int64, fs []*db.Field) (*designCtx, error) {
	for _, f := range fs {
		// A checkbox proposal needs the full dictionary: its choice columns are
		// checked for collisions against every stored field and its subs against
		// every stored checkbox (REQ-DB-042). A name carrying the separator can
		// collide with a checkbox's choice column the same way.
		if f.Calculation.String != "" || f.BranchingLogic.String != "" ||
			f.FieldType == "checkbox" || f.FieldType == "transfer" ||
			strings.Contains(f.FieldName, db.CheckboxSubSep) {
			return h.loadDesign(ctx, projectID)
		}
	}
	names, err := h.Store.ListFieldNames(ctx, projectID)
	if err != nil {
		return nil, err
	}
	d := &designCtx{fields: make(map[string]db.Field, len(names))}
	for name, id := range names {
		d.fields[name] = db.Field{ID: id, FieldName: name}
	}
	return d, nil
}

// resolves reports whether a reference names an existing, value-carrying
// field that is active at the referenced event (§6.2 rule 2, §7.2). A bare
// [field] reference (empty Event) names the event of the form it is evaluated
// on — whichever event that is (§7.1, DEV-VAL-13) — so it is held to existence
// and value-carrying only; where its field is not active it reads as absent.
func (d *designCtx) resolves(r validate.Ref) bool {
	f, ok := d.fields[r.Field]
	if !ok || !valueCarrying(f.FieldType) {
		return false
	}
	if r.Event == "" {
		return true
	}
	if _, ok := d.events[r.Event]; !ok {
		return false
	}
	return d.activeAt[r.Event][f.InstrumentID] || d.imported[r.Field]
}

// isBox reports whether name is a checkbox's choice column rather than a
// stored dictionary row (REQ-DB-042): expandCheckboxFields adds such an entry
// under a name of its own that carries its parent's id.
func (d *designCtx) isBox(name string) bool {
	f, ok := d.fields[name]
	if !ok || f.FieldType != "checkbox" {
		return false
	}
	base, _, ok := db.SplitCheckboxSub(name)
	if !ok {
		return false
	}
	p, ok := d.fields[base]
	return ok && p.ID == f.ID
}

// valueCarrying excludes the description, header and transfer field types —
// they carry no stored value and cannot be expression operands (§6.2,
// REQ-VAL-046).
func valueCarrying(fieldType string) bool {
	return fieldType != "description" && fieldType != "header" && fieldType != "transfer"
}

// designError is a rejected design-time write: an HTTP status (409 conflict
// vs 400 validation_error / invalid_request) and the machine-readable
// reason (§9).
type designError struct {
	status int
	msg    string
}

func (e *designError) Error() string { return e.msg }

func conflictf(format string, args ...any) *designError {
	return &designError{status: http.StatusConflict, msg: fmt.Sprintf(format, args...)}
}
func validationf(format string, args ...any) *designError {
	return &designError{status: http.StatusBadRequest, msg: fmt.Sprintf(format, args...)}
}

// writeDesignError renders a designError with its status code.
func writeDesignError(w http.ResponseWriter, e *designError) {
	if e.status == http.StatusConflict {
		errConflict(w, e.msg)
		return
	}
	errValidation(w, e.msg)
}

// validateCalc checks a calculated expression against the §6.2 rules:
// well-formedness, reference resolution (including the active-at-event rule),
// and acyclicity of the dependency graph with selfID's edges replaced by the
// new expression. It returns the referenced fields for dependency storage.
func (d *designCtx) validateCalc(expr string, selfID int64) ([]validate.Ref, *designError) {
	refs, err := validate.ParseCalcExpression(expr)
	if err != nil {
		return nil, validationf("expression is not well-formed: %s", err)
	}
	for _, ref := range refs {
		if !d.resolves(ref) {
			return nil, validationf("reference %s does not name an active value-carrying field at that event", ref)
		}
	}
	if derr := d.checkAcyclic(selfID, refs); derr != nil {
		return nil, derr
	}
	return refs, nil
}

// checkAcyclic builds the directed graph calculated field → referenced
// calculated field from the stored dependencies (with selfID's edges
// replaced by newRefs) and rejects a cycle through selfID (REQ-VAL-035).
// A brand-new field (selfID 0) is referenced by nothing yet, so it cannot
// close a cycle.
func (d *designCtx) checkAcyclic(selfID int64, newRefs []validate.Ref) *designError {
	if selfID == 0 {
		return nil
	}
	idOf := map[string]int64{} // field name → calculated field id
	for _, f := range d.fields {
		if f.FieldType == "calculated" {
			idOf[f.FieldName] = f.ID
		}
	}
	edges := map[int64][]int64{}
	add := func(from int64, refs []validate.Ref) {
		for _, ref := range refs {
			if to, ok := idOf[ref.Field]; ok {
				edges[from] = append(edges[from], to)
			}
		}
	}
	for _, dep := range d.deps {
		if dep.CalculatedFieldID != selfID {
			add(dep.CalculatedFieldID, []validate.Ref{{Field: dep.RefFieldName}})
		}
	}
	add(selfID, newRefs)

	// Reachability: a path from selfID back to selfID is the cycle. A node
	// already fully explored returned false, so re-visits prune safely.
	seen := map[int64]bool{}
	var visit func(id int64) bool
	visit = func(id int64) bool {
		if seen[id] {
			return id == selfID
		}
		seen[id] = true
		for _, next := range edges[id] {
			if visit(next) {
				return true
			}
		}
		return false
	}
	if visit(selfID) {
		return validationf("expression would introduce a calculation cycle")
	}
	return nil
}

// --- arms (§4.8) ---

// armEventObject is an event inside the arm listing — the §4.8 shape carries
// no arm_num (the enclosing object supplies it).
type armEventObject struct {
	ID              int64  `json:"id"`
	EventName       string `json:"event_name"`
	UniqueEventName string `json:"unique_event_name"`
	Period          *int64 `json:"period"`
	SafeRegionStart *int64 `json:"safe_region_start"`
	SafeRegionEnd   *int64 `json:"safe_region_end"`
	Position        int    `json:"position"`
}

type armObject struct {
	ID     int64            `json:"id"`
	ArmNum int              `json:"arm_num"`
	Name   string           `json:"name"`
	Events []armEventObject `json:"events"`
}

// listArms returns each arm with its events in the canonical per-arm order
// (GD-15). Data access ≥ read_only.
func (h *Handler) listArms(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireRead(w, u, lv) {
		return
	}
	if staged, err := h.stagedRead(r.Context(), projectID); err != nil {
		errInternal(w)
		return
	} else if staged != nil {
		// A staging set is open, so readers see the staged design (§4.21).
		writeJSON(w, http.StatusOK, staged.armObjects())
		return
	}
	arms, eventsByArm, err := h.CanonicalEvents(r.Context(), projectID)
	if err != nil {
		errInternal(w)
		return
	}
	out := make([]armObject, 0, len(arms))
	for _, a := range arms {
		objs := make([]armEventObject, 0, len(eventsByArm[a.ArmNum]))
		for _, e := range eventsByArm[a.ArmNum] {
			objs = append(objs, armEventObject{
				ID: e.ID, EventName: e.EventName, UniqueEventName: e.UniqueEventName,
				Period: e.Period, SafeRegionStart: e.SafeRegionStart,
				SafeRegionEnd: e.SafeRegionEnd, Position: e.Position,
			})
		}
		out = append(out, armObject{ID: a.ID, ArmNum: a.ArmNum, Name: a.Name.String, Events: objs})
	}
	writeJSON(w, http.StatusOK, out)
}

// createArm adds an arm; arm_num is the next 1-based number. project_admin.
func (h *Handler) createArm(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireProjectAdmin(w, r, lv) {
		return
	}
	ctx := r.Context()
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, "name", "acknowledge_breaking") {
		return
	}
	var body struct {
		Name *string `json:"name"`
	}
	raw, _ := json.Marshal(supplied)
	if err := json.Unmarshal(raw, &body); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	name := ""
	if body.Name != nil {
		name = *body.Name
	}
	var created stagedArm
	apply := func(d *stagedDesign) *designError {
		arm := d.putArm(db.Arm{
			ProjectID: projectID, ArmNum: d.nextArmNum(),
			Name: sql.NullString{String: name, Valid: name != ""},
		})
		created = *arm
		return nil
	}
	target, staged, breakingAcknowledged, ok := h.structureWrite(w, r, projectID, acknowledgeFrom(supplied), apply)
	if !ok {
		return
	}
	if target == writeStaged {
		// The arm joins the staged design; the live tables keep collecting
		// against the active one until commit (REQ-API-107).
		if !h.applyStagedChange(w, r, projectID, staged, apply) {
			return
		}
		writeJSON(w, http.StatusCreated, armObject{
			ID: created.ID, ArmNum: created.ArmNum, Name: name, Events: []armEventObject{},
		})
		return
	}
	arms, err := h.Store.ListArms(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	next := 1
	for _, a := range arms {
		if a.ArmNum >= next {
			next = a.ArmNum + 1
		}
	}
	if dupe, err := h.Store.GetArmByNum(ctx, projectID, next); err != nil {
		errInternal(w)
		return
	} else if dupe != nil {
		errConflict(w, "arm number already exists")
		return
	}
	arm := &db.Arm{ProjectID: projectID, ArmNum: next, Name: sql.NullString{String: name, Valid: name != ""}}
	var id int64
	if err := h.auditTxStructure(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = h.Store.AddArmTx(ctx, tx, arm)
		return err
	}, audit.Entry{
		EventType: audit.ArmCreated, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, ProjectID: projectID,
		Details: withBreakingAcknowledgement(map[string]any{"arm_num": next, "name": name}, breakingAcknowledged),
	}); err != nil {
		errInternal(w)
		return
	}
	arm.ID = id
	writeJSON(w, http.StatusCreated, armObject{ID: arm.ID, ArmNum: next, Name: name, Events: []armEventObject{}})
}

// updateArm renames an arm (path verbatim per ASM-API-1, REQ-API-150): the
// body writes only the display label — id, arm_num, position and events are
// untouched, and no uniqueness constraint applies to arm names. The rename is
// never breaking in analysis mode (§4.21: labels are decoupled from the
// unique_event_name values), yet acknowledge_breaking is accepted for
// uniformity with the other structure writes. project_admin; idempotent
// (REQ-API-042) — a PUT carrying the current name stores and audits nothing.
// 200 with the arm object; audit `arm_updated` with old and new values.
func (h *Handler) updateArm(w http.ResponseWriter, r *http.Request) {
	u, ok := actor(r)
	if !ok {
		errForbidden(w)
		return
	}
	armID, ok := pathObjectID(r, "id")
	if !ok {
		errBadRequest(w, "invalid arm id")
		return
	}
	ctx := r.Context()
	arm, err := h.Store.GetArm(ctx, armID)
	if err != nil {
		errInternal(w)
		return
	}
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, "name", "acknowledge_breaking") {
		return
	}

	// The same edit over a design snapshot: production routes it to the open
	// set, and an arm created while one is open lives only there (§4.21).
	applyEdit := func(d *stagedDesign) *designError {
		a, ok := d.armByID(armID)
		if !ok {
			return validationf("arm %d is not part of the staged design", armID)
		}
		if raw, present := supplied["name"]; present {
			var name string
			if err := json.Unmarshal(raw, &name); err != nil {
				return validationf("name must be a string")
			}
			a.Name = sql.NullString{String: name, Valid: name != ""}
		}
		return nil
	}
	// writeStagedArm answers from the snapshot that carries the rename, in the
	// §4.8 object shape; the apply closure guarantees the arm is there.
	writeStagedArm := func(d *stagedDesign) {
		for _, o := range d.armObjects() {
			if o.ID == armID {
				writeJSON(w, http.StatusOK, o)
				return
			}
		}
		errInternal(w)
	}
	if arm == nil {
		// An arm created while a staging set is open has no live row; the set
		// holding it answers for it.
		var matched *stagedDesign
		handled, err := h.stagedObjectWrite(w, r, u,
			func(d *stagedDesign) bool {
				if _, ok := d.armByID(armID); !ok {
					return false
				}
				matched = d
				return true
			},
			applyEdit, func() { writeStagedArm(matched) })
		if err != nil {
			errInternal(w)
			return
		}
		if !handled {
			errNotFound(w)
		}
		return
	}
	lv, err := h.access(ctx, u, arm.ProjectID)
	if err != nil {
		errInternal(w)
		return
	}
	if !h.requireProjectAdmin(w, r, lv) {
		return
	}
	target, staged, breakingAcknowledged, ok := h.structureWrite(w, r, arm.ProjectID, acknowledgeFrom(supplied), applyEdit)
	if !ok {
		return
	}
	if target == writeStaged {
		if !h.applyStagedChange(w, r, arm.ProjectID, staged, applyEdit) {
			return
		}
		writeStagedArm(staged)
		return
	}

	name := arm.Name.String
	if raw, present := supplied["name"]; present {
		if err := json.Unmarshal(raw, &name); err != nil {
			errBadRequest(w, "name must be a string")
			return
		}
	}
	if name != arm.Name.String {
		next := *arm
		next.Name = sql.NullString{String: name, Valid: name != ""}
		if err := h.auditTxStructure(ctx, func(tx *sql.Tx) error {
			return h.Store.UpdateArmTx(ctx, tx, &next)
		}, audit.Entry{
			EventType: audit.ArmUpdated, Source: audit.SourceUI,
			UserID: u.ID, Email: u.Email, ProjectID: arm.ProjectID,
			Details: withBreakingAcknowledgement(map[string]any{
				"arm_num": arm.ArmNum,
				"changes": map[string]any{"name": map[string]any{
					"old": arm.Name.String, "new": name,
				}},
			}, breakingAcknowledged),
		}); err != nil {
			errInternal(w)
			return
		}
	}
	events, err := h.Store.ListEventsByArm(ctx, arm.ProjectID, arm.ID)
	if err != nil {
		errInternal(w)
		return
	}
	objs := make([]armEventObject, 0, len(events))
	for _, e := range events {
		objs = append(objs, armEventObject{
			ID: e.ID, EventName: e.EventName, UniqueEventName: e.UniqueEventName,
			Period: Int64Ptr(e.Period), SafeRegionStart: Int64Ptr(e.SafeRegionStart),
			SafeRegionEnd: Int64Ptr(e.SafeRegionEnd), Position: e.Position,
		})
	}
	writeJSON(w, http.StatusOK, armObject{ID: arm.ID, ArmNum: arm.ArmNum, Name: name, Events: objs})
}

// deleteArm removes an empty arm (path verbatim per ASM-API-1). An arm that
// still has events or data → 409 (DEV-API-6). The last remaining arm of a
// project cannot go: the call renames it to "arm_1" instead and answers with
// the renamed object (200, REQ-API-128) — its arm_num, id and events stay as
// they are. project_admin.
func (h *Handler) deleteArm(w http.ResponseWriter, r *http.Request) {
	u, ok := actor(r)
	if !ok {
		errForbidden(w)
		return
	}
	armID, ok := pathObjectID(r, "id")
	if !ok {
		errBadRequest(w, "invalid arm id")
		return
	}
	ctx := r.Context()
	arm, err := h.Store.GetArm(ctx, armID)
	if err != nil {
		errInternal(w)
		return
	}
	if arm == nil {
		// An arm created while a staging set is open has no live row; the set
		// holding it answers for it.
		if handled, err := h.deleteStagedArm(w, r, u, armID); err != nil {
			errInternal(w)
			return
		} else if handled {
			return
		}
		errNotFound(w)
		return
	}
	lv, err := h.access(ctx, u, arm.ProjectID)
	if err != nil {
		errInternal(w)
		return
	}
	if !h.requireProjectAdmin(w, r, lv) {
		return
	}
	apply := func(d *stagedDesign) *designError {
		a, ok := d.armByID(armID)
		if !ok {
			return conflictf("arm %d is not part of the staged design", armID)
		}
		if len(d.Arms) <= 1 {
			// The last remaining arm returns as "arm_1" (REQ-API-128).
			a.Name = sql.NullString{String: "arm_1", Valid: true}
			return nil
		}
		if len(a.Events) > 0 {
			return conflictf("arm still has events")
		}
		d.deleteArm(armID)
		return nil
	}
	// Nothing to acknowledge here: an arm that holds events or recorded data
	// cannot be deleted at all (DEV-API-6), and the last-arm rename deletes
	// nothing, so the change is never breaking.
	target, staged, _, ok := h.structureWrite(w, r, arm.ProjectID, false, apply)
	if !ok {
		return
	}
	if target == writeStaged {
		if !h.applyStagedChange(w, r, arm.ProjectID, staged, apply) {
			return
		}
		finishArmDeleteOrRename(w, staged, armID)
		return
	}
	arms, err := h.Store.ListArms(ctx, arm.ProjectID)
	if err != nil {
		errInternal(w)
		return
	}
	if len(arms) <= 1 {
		h.renameLastArm(w, r, u, arm)
		return
	}
	events, err := h.Store.ListEventsByArm(ctx, arm.ProjectID, arm.ID)
	if err != nil {
		errInternal(w)
		return
	}
	if len(events) > 0 {
		errConflict(w, "arm still has events")
		return
	}
	var dataCount int64
	err = h.Store.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM data d WHERE d.project_id = ? AND EXISTS (
			SELECT 1 FROM events e WHERE e.project_id = d.project_id
			 AND e.unique_event_name = d.unique_event_name AND e.arm_id = ?)`,
		arm.ProjectID, armID).Scan(&dataCount)
	if err != nil {
		errInternal(w)
		return
	}
	if dataCount > 0 {
		errConflict(w, "arm still has data")
		return
	}
	if err := h.auditTxStructure(ctx, func(tx *sql.Tx) error {
		return h.Store.DeleteArmTx(ctx, tx, armID)
	}, audit.Entry{
		EventType: audit.ArmDeleted, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, ProjectID: arm.ProjectID,
		Details: map[string]any{"arm_num": arm.ArmNum, "name": arm.Name.String},
	}); err != nil {
		errInternal(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// renameLastArm answers the deletion of a project's last remaining arm: the
// arm keeps its id, arm_num and events and only takes the name "arm_1"
// (REQ-API-128). Changing arm_num would rewrite every unique_event_name and
// the stored values under them — the vision's rename is a label, not a
// renumbering. 200 + object; audit `arm_updated` with last_arm_reset.
func (h *Handler) renameLastArm(w http.ResponseWriter, r *http.Request, u *db.User, arm *db.Arm) {
	ctx := r.Context()
	if arm.Name.String != "arm_1" {
		next := *arm
		next.Name = sql.NullString{String: "arm_1", Valid: true}
		if err := h.auditTxStructure(ctx, func(tx *sql.Tx) error {
			return h.Store.UpdateArmTx(ctx, tx, &next)
		}, audit.Entry{
			EventType: audit.ArmUpdated, Source: audit.SourceUI,
			UserID: u.ID, Email: u.Email, ProjectID: arm.ProjectID,
			Details: map[string]any{
				"arm_num": arm.ArmNum, "last_arm_reset": true,
				"changes": map[string]any{"name": map[string]any{
					"old": arm.Name.String, "new": "arm_1",
				}},
			},
		}); err != nil {
			errInternal(w)
			return
		}
	}
	events, err := h.Store.ListEventsByArm(ctx, arm.ProjectID, arm.ID)
	if err != nil {
		errInternal(w)
		return
	}
	objs := make([]armEventObject, 0, len(events))
	for _, e := range events {
		objs = append(objs, armEventObject{
			ID: e.ID, EventName: e.EventName, UniqueEventName: e.UniqueEventName,
			Period: Int64Ptr(e.Period), SafeRegionStart: Int64Ptr(e.SafeRegionStart),
			SafeRegionEnd: Int64Ptr(e.SafeRegionEnd), Position: e.Position,
		})
	}
	writeJSON(w, http.StatusOK, armObject{ID: arm.ID, ArmNum: arm.ArmNum, Name: "arm_1", Events: objs})
}

// finishArmDeleteOrRename answers a staged DELETE /arms/{id}: the arm is gone
// (204), or it was the last one of the design and came back renamed to
// "arm_1" (200 + object).
func finishArmDeleteOrRename(w http.ResponseWriter, d *stagedDesign, armID int64) {
	for _, o := range d.armObjects() {
		if o.ID == armID {
			writeJSON(w, http.StatusOK, o)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- events (§4.9) ---

// listEvents returns every event of the project in canonical per-arm order,
// stamped with its arm number. Data access ≥ read_only.
func (h *Handler) listEvents(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireRead(w, u, lv) {
		return
	}
	if staged, err := h.stagedRead(r.Context(), projectID); err != nil {
		errInternal(w)
		return
	} else if staged != nil {
		writeJSON(w, http.StatusOK, staged.eventObjects())
		return
	}
	arms, eventsByArm, err := h.CanonicalEvents(r.Context(), projectID)
	if err != nil {
		errInternal(w)
		return
	}
	out := make([]EventObject, 0)
	for _, a := range arms {
		out = append(out, eventsByArm[a.ArmNum]...)
	}
	writeJSON(w, http.StatusOK, out)
}

// createEvent adds an event to an arm; the unique name is derived as
// <label>_arm_<n> (REQ-DB-011). project_admin.
func (h *Handler) createEvent(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireProjectAdmin(w, r, lv) {
		return
	}
	ctx := r.Context()
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, "arm_num", "event_name", "period",
		"safe_region_start", "safe_region_end", "acknowledge_breaking") {
		return
	}
	var body struct {
		ArmNum          *int    `json:"arm_num"`
		EventName       *string `json:"event_name"`
		Period          *int64  `json:"period"`
		SafeRegionStart *int64  `json:"safe_region_start"`
		SafeRegionEnd   *int64  `json:"safe_region_end"`
	}
	raw, _ := json.Marshal(supplied)
	if err := json.Unmarshal(raw, &body); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if body.ArmNum == nil || body.EventName == nil || *body.EventName == "" {
		errBadRequest(w, "arm_num and event_name are required")
		return
	}
	label := *body.EventName
	var created stagedEvent
	var createdArmNum int
	apply := func(d *stagedDesign) *designError {
		a, ok := d.arm(*body.ArmNum)
		if !ok {
			return validationf("unknown arm number %d", *body.ArmNum)
		}
		unique := uniqueEventName(label, a.ArmNum)
		for _, e := range a.Events {
			if e.EventName == label {
				return conflictf("event label '%s' already exists in arm %d", label, a.ArmNum)
			}
		}
		if _, _, clash := d.eventByUniqueName(unique); clash {
			return conflictf("unique event name '%s' already exists", unique)
		}
		ev, ok := d.putEvent(a.ID, db.Event{
			ProjectID: projectID, ArmID: a.ID, EventName: label, UniqueEventName: unique,
			Period:          nullInt64FromBody(body.Period),
			SafeRegionStart: nullInt64FromBody(body.SafeRegionStart),
			SafeRegionEnd:   nullInt64FromBody(body.SafeRegionEnd),
		})
		if !ok {
			return validationf("unknown arm number %d", *body.ArmNum)
		}
		created, createdArmNum = *ev, a.ArmNum
		return nil
	}
	target, staged, breakingAcknowledged, ok := h.structureWrite(w, r, projectID, acknowledgeFrom(supplied), apply)
	if !ok {
		return
	}
	if target == writeStaged {
		if !h.applyStagedChange(w, r, projectID, staged, apply) {
			return
		}
		writeJSON(w, http.StatusCreated, stagedEventObject(created, createdArmNum))
		return
	}
	arm, err := h.Store.GetArmByNum(ctx, projectID, *body.ArmNum)
	if err != nil {
		errInternal(w)
		return
	}
	if arm == nil {
		errBadRequest(w, "unknown arm number")
		return
	}
	unique := label + "_arm_" + strconv.Itoa(arm.ArmNum)
	events, err := h.Store.ListEventsByArm(ctx, projectID, arm.ID)
	if err != nil {
		errInternal(w)
		return
	}
	for _, e := range events {
		if e.EventName == label {
			errConflict(w, "event label '"+label+"' already exists in arm "+strconv.Itoa(arm.ArmNum))
			return
		}
	}
	if clash, err := h.Store.GetEventByUniqueName(ctx, projectID, unique); err != nil {
		errInternal(w)
		return
	} else if clash != nil {
		errConflict(w, "unique event name '"+unique+"' already exists")
		return
	}
	ev := &db.Event{
		ProjectID: projectID, ArmID: arm.ID, EventName: label, UniqueEventName: unique,
		Period:          nullInt64FromBody(body.Period),
		SafeRegionStart: nullInt64FromBody(body.SafeRegionStart),
		SafeRegionEnd:   nullInt64FromBody(body.SafeRegionEnd),
	}
	var id int64
	if err := h.auditTxStructure(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = h.Store.AddEventTx(ctx, tx, ev)
		return err
	}, audit.Entry{
		EventType: audit.EventCreated, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, ProjectID: projectID,
		Details: withBreakingAcknowledgement(map[string]any{
			"event_name": label, "unique_event_name": unique, "arm_num": arm.ArmNum,
		}, breakingAcknowledged),
	}); err != nil {
		errInternal(w)
		return
	}
	ev.ID = id
	obj := NewEventObject(*ev)
	obj.ArmNum = arm.ArmNum
	writeJSON(w, http.StatusCreated, obj)
}

func nullInt64FromBody(v *int64) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *v, Valid: true}
}

// updateEvent renames or re-times an event (path verbatim per ASM-API-1).
// A label change re-derives the unique name and moves stored values to it in
// the same transaction (ASM-API-4). project_admin.
func (h *Handler) updateEvent(w http.ResponseWriter, r *http.Request) {
	u, ok := actor(r)
	if !ok {
		errForbidden(w)
		return
	}
	eventID, ok := pathObjectID(r, "id")
	if !ok {
		errBadRequest(w, "invalid event id")
		return
	}
	ctx := r.Context()
	ev, err := h.Store.GetEvent(ctx, eventID)
	if err != nil {
		errInternal(w)
		return
	}
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, "event_name", "period", "safe_region_start",
		"safe_region_end", "acknowledge_breaking") {
		return
	}

	// The same edit over a design snapshot: production routes it to the open set,
	// and an event created while staging lives only there (§4.21).
	var editedArmNum int
	var edited stagedEvent
	applyEdit := func(d *stagedDesign) *designError {
		se, sa, ok := d.event(eventID)
		if !ok {
			return validationf("event %d is not part of the staged design", eventID)
		}
		if raw, present := supplied["event_name"]; present {
			var label string
			if err := json.Unmarshal(raw, &label); err != nil || label == "" {
				return validationf("event_name must be a non-empty string")
			}
			if label != se.EventName {
				unique := uniqueEventName(label, sa.ArmNum)
				for _, other := range sa.Events {
					if other.ID != se.ID && other.EventName == label {
						return conflictf("event label '%s' already exists in arm %d", label, sa.ArmNum)
					}
				}
				if _, _, clash := d.eventByUniqueName(unique); clash {
					return conflictf("unique event name '%s' already exists", unique)
				}
				// The mapping and the repeating designations name events by their
				// unique name, so they follow it (REQ-DB-047).
				d.renameMappedEvent(sa.ArmNum, se.UniqueEventName, unique)
				se.EventName, se.UniqueEventName = label, unique
			}
		}
		for _, attr := range []struct {
			key string
			dst *sql.NullInt64
		}{
			{"period", &se.Period}, {"safe_region_start", &se.SafeRegionStart},
			{"safe_region_end", &se.SafeRegionEnd},
		} {
			raw, present := supplied[attr.key]
			if !present {
				continue
			}
			var v *int64
			if err := json.Unmarshal(raw, &v); err != nil {
				return validationf("invalid value for %s", attr.key)
			}
			*attr.dst = nullInt64FromBody(v)
		}
		edited, editedArmNum = *se, sa.ArmNum
		return nil
	}
	stagedResponse := func() {
		writeJSON(w, http.StatusOK, stagedEventObject(edited, editedArmNum))
	}
	if ev == nil {
		handled, err := h.stagedObjectWrite(w, r, u,
			func(d *stagedDesign) bool { _, _, ok := d.event(eventID); return ok },
			applyEdit, stagedResponse)
		if err != nil {
			errInternal(w)
			return
		}
		if !handled {
			errNotFound(w)
		}
		return
	}
	lv, err := h.access(ctx, u, ev.ProjectID)
	if err != nil {
		errInternal(w)
		return
	}
	if !h.requireProjectAdmin(w, r, lv) {
		return
	}
	target, staged, breakingAcknowledged, ok := h.structureWrite(w, r, ev.ProjectID, acknowledgeFrom(supplied), applyEdit)
	if !ok {
		return
	}
	if target == writeStaged {
		if !h.applyStagedChange(w, r, ev.ProjectID, staged, applyEdit) {
			return
		}
		stagedResponse()
		return
	}

	next := *ev
	changes := map[string]any{}
	if raw, present := supplied["event_name"]; present {
		var label string
		if err := json.Unmarshal(raw, &label); err != nil || label == "" {
			errBadRequest(w, "event_name must be a non-empty string")
			return
		}
		if label != ev.EventName {
			arm, err := h.Store.GetArm(ctx, ev.ArmID)
			if err != nil {
				errInternal(w)
				return
			}
			if arm == nil {
				errInternal(w)
				return
			}
			newUnique := label + "_arm_" + strconv.Itoa(arm.ArmNum)
			events, err := h.Store.ListEventsByArm(ctx, ev.ProjectID, ev.ArmID)
			if err != nil {
				errInternal(w)
				return
			}
			for _, other := range events {
				if other.ID != ev.ID && other.EventName == label {
					errConflict(w, "event label '"+label+"' already exists in arm "+strconv.Itoa(arm.ArmNum))
					return
				}
			}
			if clash, err := h.Store.GetEventByUniqueName(ctx, ev.ProjectID, newUnique); err != nil {
				errInternal(w)
				return
			} else if clash != nil && clash.ID != ev.ID {
				errConflict(w, "unique event name '"+newUnique+"' already exists")
				return
			}
			changes["label"] = map[string]any{"old": ev.EventName, "new": label}
			next.EventName = label
			next.UniqueEventName = newUnique
		}
	}
	for _, attr := range []struct {
		key  string // request/audit key for period is period_days (§3.3)
		oldV sql.NullInt64
		dst  *sql.NullInt64
	}{
		{"period_days", ev.Period, &next.Period},
		{"safe_region_start", ev.SafeRegionStart, &next.SafeRegionStart},
		{"safe_region_end", ev.SafeRegionEnd, &next.SafeRegionEnd},
	} {
		raw, present := supplied[attr.key]
		if attr.key == "period_days" {
			raw, present = supplied["period"]
		}
		if !present {
			continue
		}
		var v *int64
		if err := json.Unmarshal(raw, &v); err != nil {
			errBadRequest(w, "invalid value for "+attr.key)
			return
		}
		newVal := nullInt64FromBody(v)
		if newVal == attr.oldV {
			continue
		}
		changes[attr.key] = map[string]any{"old": nullableIntJSON(attr.oldV), "new": nullableIntJSON(newVal)}
		*attr.dst = newVal
	}

	renamed := next.UniqueEventName != ev.UniqueEventName
	if len(changes) > 0 {
		tx, err := h.Store.DB.BeginTx(ctx, nil)
		if err != nil {
			errInternal(w)
			return
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx,
			`UPDATE events SET event_name = ?, unique_event_name = ?,
				period = ?, safe_region_start = ?, safe_region_end = ? WHERE id = ?`,
			next.EventName, next.UniqueEventName, nullInt64Param(next.Period),
			nullInt64Param(next.SafeRegionStart), nullInt64Param(next.SafeRegionEnd), ev.ID); err != nil {
			errInternal(w)
			return
		}
		if renamed {
			// Stored values and dependency rows follow the new unique name in
			// the same transaction (ASM-API-4).
			if _, err := tx.ExecContext(ctx,
				`UPDATE data SET unique_event_name = ? WHERE project_id = ? AND unique_event_name = ?`,
				next.UniqueEventName, ev.ProjectID, ev.UniqueEventName); err != nil {
				errInternal(w)
				return
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE calculated_dependencies SET ref_unique_event_name = ?
				 WHERE project_id = ? AND ref_unique_event_name = ?`,
				next.UniqueEventName, ev.ProjectID, ev.UniqueEventName); err != nil {
				errInternal(w)
				return
			}
		}
		if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
			EventType: audit.EventUpdated, Source: audit.SourceUI,
			UserID: u.ID, Email: u.Email, ProjectID: ev.ProjectID,
			Details: withBreakingAcknowledgement(map[string]any{"event_id": ev.ID, "changes": changes}, breakingAcknowledged),
		}); err != nil {
			errInternal(w)
			return
		}
		if err := tx.Commit(); err != nil {
			errInternal(w)
			return
		}
	}
	out := NewEventObject(next)
	if arm, err := h.Store.GetArm(ctx, ev.ArmID); err == nil && arm != nil {
		out.ArmNum = arm.ArmNum
	}
	writeJSON(w, http.StatusOK, out)
}

// deleteEventHTTP removes one event (§4.9). A project always keeps at least
// one event: deleting the last remaining one instead returns it to the plain
// baseline state — renamed to "baseline" (its stored values follow the new
// unique name, ASM-API-4), offset day reset to 0 and any safe region cleared —
// and answers with the renamed object (200, REQ-API-133). Otherwise the
// event's instrument–event mapping pairs go with it; an event that holds
// values makes them unreachable, which analysis mode acknowledges (§4.21).
// project_admin; 204 on delete. Audit `event_updated` (reset) / `event_deleted`.
func (h *Handler) deleteEventHTTP(w http.ResponseWriter, r *http.Request) {
	u, ok := actor(r)
	if !ok {
		errForbidden(w)
		return
	}
	eventID, ok := pathObjectID(r, "id")
	if !ok {
		errBadRequest(w, "invalid event id")
		return
	}
	ctx := r.Context()
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	ev, err := h.Store.GetEvent(ctx, eventID)
	if err != nil {
		errInternal(w)
		return
	}
	applyDelete := func(d *stagedDesign) *designError {
		se, sa, ok := d.event(eventID)
		if !ok {
			return validationf("event %d is not part of the staged design", eventID)
		}
		if d.totalEvents() <= 1 {
			// The last remaining event returns to the plain baseline state
			// instead of going (REQ-API-133).
			resetStagedEventToBaseline(se, sa.ArmNum)
			return nil
		}
		d.deleteEvent(eventID)
		return nil
	}
	if ev == nil {
		// An event created while a staging set is open has no live row; the
		// set holding it answers for it (same route as DELETE /arms/{id}).
		var matched *stagedDesign
		handled, err := h.stagedObjectWrite(w, r, u,
			func(d *stagedDesign) bool {
				if _, _, ok := d.event(eventID); !ok {
					return false
				}
				matched = d
				return true
			},
			applyDelete, func() { finishEventDeleteOrReset(w, matched, eventID) })
		if err != nil {
			errInternal(w)
			return
		}
		if !handled {
			errNotFound(w)
		}
		return
	}
	lv, err := h.access(ctx, u, ev.ProjectID)
	if err != nil {
		errInternal(w)
		return
	}
	if !h.requireProjectAdmin(w, r, lv) {
		return
	}
	target, staged, breakingAcknowledged, ok := h.structureWrite(
		w, r, ev.ProjectID, acknowledgeFrom(supplied), applyDelete)
	if !ok {
		return
	}
	if target == writeStaged {
		if !h.applyStagedChange(w, r, ev.ProjectID, staged, applyDelete) {
			return
		}
		finishEventDeleteOrReset(w, staged, eventID)
		return
	}
	events, err := h.Store.ListEvents(ctx, ev.ProjectID)
	if err != nil {
		errInternal(w)
		return
	}
	if len(events) <= 1 {
		h.resetLastEventToBaseline(w, r, u, ev, breakingAcknowledged)
		return
	}
	tx, err := h.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		errInternal(w)
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM instrument_events WHERE event_id = ?`, eventID); err != nil {
		errInternal(w)
		return
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM calculated_dependencies WHERE project_id = ? AND ref_unique_event_name = ?`,
		ev.ProjectID, ev.UniqueEventName); err != nil {
		errInternal(w)
		return
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM events WHERE id = ?`, eventID); err != nil {
		errInternal(w)
		return
	}
	if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
		EventType: audit.EventDeleted, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, ProjectID: ev.ProjectID,
		Details: withBreakingAcknowledgement(map[string]any{
			"event_id": eventID, "unique_event_name": ev.UniqueEventName,
		}, breakingAcknowledged),
	}); err != nil {
		errInternal(w)
		return
	}
	if err := tx.Commit(); err != nil {
		errInternal(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// resetStagedEventToBaseline returns the last remaining event of a design
// snapshot to the plain baseline state: label "baseline", offset day 0, no
// safe region (REQ-API-133). The mapping pairs are untouched — the event
// stays, only its name and timepoint change.
func resetStagedEventToBaseline(se *stagedEvent, armNum int) {
	se.EventName = "baseline"
	se.UniqueEventName = uniqueEventName("baseline", armNum)
	se.Period = sql.NullInt64{Int64: 0, Valid: true}
	se.SafeRegionStart = sql.NullInt64{}
	se.SafeRegionEnd = sql.NullInt64{}
}

// finishEventDeleteOrReset answers a staged DELETE /events/{id}: the event is
// gone (204), or it was the last one of the design and came back as the plain
// baseline event (200 + object).
func finishEventDeleteOrReset(w http.ResponseWriter, d *stagedDesign, eventID int64) {
	if se, sa, ok := d.event(eventID); ok {
		writeJSON(w, http.StatusOK, stagedEventObject(*se, sa.ArmNum))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// resetLastEventToBaseline answers the deletion of a project's last remaining
// event: it is renamed to "baseline" (stored values and dependency rows
// follow the new unique name in the same transaction, ASM-API-4), its offset
// day goes back to 0 and its safe region is cleared — the state a freshly
// created project's baseline carries. 200 + object; audit `event_updated`
// with last_event_reset (REQ-API-133).
func (h *Handler) resetLastEventToBaseline(
	w http.ResponseWriter, r *http.Request, u *db.User, ev *db.Event, breakingAcknowledged bool,
) {
	ctx := r.Context()
	arm, err := h.Store.GetArm(ctx, ev.ArmID)
	if err != nil || arm == nil {
		errInternal(w)
		return
	}
	next := *ev
	next.EventName = "baseline"
	next.UniqueEventName = uniqueEventName("baseline", arm.ArmNum)
	next.Period = sql.NullInt64{Int64: 0, Valid: true}
	next.SafeRegionStart = sql.NullInt64{}
	next.SafeRegionEnd = sql.NullInt64{}

	changes := map[string]any{}
	if ev.EventName != "baseline" {
		changes["label"] = map[string]any{"old": ev.EventName, "new": "baseline"}
	}
	if ev.Period.Int64 != 0 || !ev.Period.Valid {
		changes["period_days"] = map[string]any{
			"old": nullableIntJSON(ev.Period), "new": int64(0),
		}
	}
	for _, attr := range []struct {
		key string
		old sql.NullInt64
	}{{"safe_region_start", ev.SafeRegionStart}, {"safe_region_end", ev.SafeRegionEnd}} {
		if attr.old.Valid {
			changes[attr.key] = map[string]any{"old": attr.old.Int64, "new": nil}
		}
	}
	if len(changes) > 0 {
		tx, err := h.Store.DB.BeginTx(ctx, nil)
		if err != nil {
			errInternal(w)
			return
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx,
			`UPDATE events SET event_name = ?, unique_event_name = ?,
				period = ?, safe_region_start = ?, safe_region_end = ? WHERE id = ?`,
			next.EventName, next.UniqueEventName, nullInt64Param(next.Period),
			nullInt64Param(next.SafeRegionStart), nullInt64Param(next.SafeRegionEnd), ev.ID); err != nil {
			errInternal(w)
			return
		}
		if next.UniqueEventName != ev.UniqueEventName {
			// Stored values and dependency rows follow the new unique name in
			// the same transaction (ASM-API-4).
			if _, err := tx.ExecContext(ctx,
				`UPDATE data SET unique_event_name = ? WHERE project_id = ? AND unique_event_name = ?`,
				next.UniqueEventName, ev.ProjectID, ev.UniqueEventName); err != nil {
				errInternal(w)
				return
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE calculated_dependencies SET ref_unique_event_name = ?
				 WHERE project_id = ? AND ref_unique_event_name = ?`,
				next.UniqueEventName, ev.ProjectID, ev.UniqueEventName); err != nil {
				errInternal(w)
				return
			}
		}
		if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
			EventType: audit.EventUpdated, Source: audit.SourceUI,
			UserID: u.ID, Email: u.Email, ProjectID: ev.ProjectID,
			Details: withBreakingAcknowledgement(map[string]any{
				"event_id": ev.ID, "last_event_reset": true, "changes": changes,
			}, breakingAcknowledged),
		}); err != nil {
			errInternal(w)
			return
		}
		if err := tx.Commit(); err != nil {
			errInternal(w)
			return
		}
	}
	out := NewEventObject(next)
	out.ArmNum = arm.ArmNum
	writeJSON(w, http.StatusOK, out)
}

// nullInt64Param renders a sql.NullInt64 as an SQL parameter.
func nullInt64Param(v sql.NullInt64) any {
	if !v.Valid {
		return nil
	}
	return v.Int64
}

// nullStr renders a sql.NullString as an SQL parameter (NULL when unset).
func nullStr(ns sql.NullString) any {
	if !ns.Valid {
		return nil
	}
	return ns.String
}

// boolToIntParam writes booleans to the integer flag columns.
func boolToIntParam(b bool) int {
	if b {
		return 1
	}
	return 0
}

// nullableIntJSON renders a sql.NullInt64 for an audit changes map (null when
// the timepoint is absent).
func nullableIntJSON(v sql.NullInt64) any {
	if !v.Valid {
		return nil
	}
	return v.Int64
}

// orderEvents writes the full user order of one arm's events (REQ-API-103);
// the canonical display order GD-15 then governs listings. project_admin.
func (h *Handler) orderEvents(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireProjectAdmin(w, r, lv) {
		return
	}
	ctx := r.Context()
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, "arm_num", "order", "acknowledge_breaking") {
		return
	}
	var body struct {
		ArmNum *int    `json:"arm_num"`
		Order  []int64 `json:"order"`
	}
	raw, _ := json.Marshal(supplied)
	if err := json.Unmarshal(raw, &body); err != nil || body.ArmNum == nil {
		errBadRequest(w, "arm_num and order are required")
		return
	}
	apply := func(d *stagedDesign) *designError {
		a, ok := d.arm(*body.ArmNum)
		if !ok {
			return validationf("unknown arm number %d", *body.ArmNum)
		}
		if !d.orderEvents(a.ID, body.Order) {
			return validationf("order must list every event of the arm exactly once")
		}
		return nil
	}
	target, staged, breakingAcknowledged, ok := h.structureWrite(w, r, projectID, acknowledgeFrom(supplied), apply)
	if !ok {
		return
	}
	if target == writeStaged {
		a, found := staged.arm(*body.ArmNum)
		if !found {
			errBadRequest(w, "unknown arm number")
			return
		}
		if !h.applyStagedChange(w, r, projectID, staged, apply) {
			return
		}
		out := make([]EventObject, 0, len(a.Events))
		for _, e := range canonicalStagedEvents(a.Events) {
			out = append(out, stagedEventObject(e, a.ArmNum))
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	arm, err := h.Store.GetArmByNum(ctx, projectID, *body.ArmNum)
	if err != nil {
		errInternal(w)
		return
	}
	if arm == nil {
		errBadRequest(w, "unknown arm number")
		return
	}
	events, err := h.Store.ListEventsByArm(ctx, projectID, arm.ID)
	if err != nil {
		errInternal(w)
		return
	}
	member := map[int64]bool{}
	for _, e := range events {
		member[e.ID] = true
	}
	seen := map[int64]bool{}
	for _, id := range body.Order {
		if !member[id] || seen[id] {
			errBadRequest(w, "order must list every event of the arm exactly once")
			return
		}
		seen[id] = true
	}
	if len(body.Order) != len(events) {
		errBadRequest(w, "order must list every event of the arm exactly once")
		return
	}
	tx, err := h.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		errInternal(w)
		return
	}
	defer tx.Rollback()
	for i, id := range body.Order {
		if _, err := tx.ExecContext(ctx, `UPDATE events SET position = ? WHERE id = ?`, i+1, id); err != nil {
			errInternal(w)
			return
		}
	}
	if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
		EventType: audit.EventReordered, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, ProjectID: projectID,
		Details: withBreakingAcknowledgement(map[string]any{"arm_num": arm.ArmNum, "order": body.Order}, breakingAcknowledged),
	}); err != nil {
		errInternal(w)
		return
	}
	if err := tx.Commit(); err != nil {
		errInternal(w)
		return
	}
	// Respond with the arm's events in their new canonical order.
	events, err = h.Store.ListEventsByArm(ctx, projectID, arm.ID)
	if err != nil {
		errInternal(w)
		return
	}
	SortEventsCanonical(events)
	out := make([]EventObject, 0, len(events))
	for _, e := range events {
		o := NewEventObject(e)
		o.ArmNum = arm.ArmNum
		out = append(out, o)
	}
	writeJSON(w, http.StatusOK, out)
}

// --- instruments (§4.10) ---

type instrumentObject struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Position       int    `json:"position"`
	FieldCount     int    `json:"field_count"`
	IsSurvey       bool   `json:"is_survey"`
	BranchingLogic string `json:"branching_logic"`
	// RepeatingEvents names the events the instrument repeats at (REQ-API-154),
	// arms by number and events in canonical order; [] when it repeats nowhere.
	RepeatingEvents []string `json:"repeating_events"`
}

// listInstruments returns the project's instruments in position order with
// their field counts. Data access ≥ read_only.
func (h *Handler) listInstruments(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireRead(w, u, lv) {
		return
	}
	if staged, err := h.stagedRead(r.Context(), projectID); err != nil {
		errInternal(w)
		return
	} else if staged != nil {
		writeJSON(w, http.StatusOK, staged.instrumentObjects())
		return
	}
	ctx := r.Context()
	instruments, err := h.Store.ListInstruments(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	counts, err := h.fieldCounts(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	repeating, err := h.repeatingEventsOf(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	out := make([]instrumentObject, 0, len(instruments))
	for _, i := range instruments {
		out = append(out, instrumentObject{
			ID: i.ID, Name: i.Name, Position: i.Position, FieldCount: counts[i.ID],
			IsSurvey: i.IsSurvey, BranchingLogic: i.BranchingLogic.String,
			RepeatingEvents: repeatingOrEmpty(repeating[i.ID]),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// repeatingEventsOf maps instrument id → the events it repeats at (REQ-DB-047),
// arms by number and events in canonical order (GD-15) — the instrument
// object's repeating_events.
func (h *Handler) repeatingEventsOf(ctx context.Context, projectID int64) (map[int64][]string, error) {
	pairs, err := h.Store.ListInstrumentEvents(ctx, projectID)
	if err != nil {
		return nil, err
	}
	byEvent := map[int64][]int64{}
	for _, p := range pairs {
		if p.IsRepeating {
			byEvent[p.EventID] = append(byEvent[p.EventID], p.InstrumentID)
		}
	}
	out := map[int64][]string{}
	if len(byEvent) == 0 {
		return out, nil
	}
	arms, eventsByArm, err := h.CanonicalEvents(ctx, projectID)
	if err != nil {
		return nil, err
	}
	for _, a := range arms {
		for _, e := range eventsByArm[a.ArmNum] {
			for _, instID := range byEvent[e.ID] {
				out[instID] = append(out[instID], e.UniqueEventName)
			}
		}
	}
	return out, nil
}

// repeatingOrEmpty renders a missing list as [] rather than null.
func repeatingOrEmpty(events []string) []string {
	if events == nil {
		return []string{}
	}
	return events
}

// putRepeating designates the events one instrument repeats at (REQ-API-154):
// {"events": [unique event names]} replaces the instrument's whole set, so []
// turns repeating off everywhere. Every named event must be one the instrument
// is mapped to (400), and a survey instrument cannot repeat (409, GD-9: one link
// fills one form), nor can the instrument holding the record identifier (GD-8).
// Turning repeating off never deletes anything: the values of
// further instances stay stored, hidden until the pair repeats again
// (REQ-DB-048) — so the change is never breaking. project_admin; production
// stages it like every structure change (§4.21).
func (h *Handler) putRepeating(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireProjectAdmin(w, r, lv) {
		return
	}
	instID, ok := pathObjectID(r, "iid")
	if !ok {
		errBadRequest(w, "invalid instrument id")
		return
	}
	ctx := r.Context()
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, "events", "acknowledge_breaking") {
		return
	}
	var events []string
	raw, present := supplied["events"]
	if !present || json.Unmarshal(raw, &events) != nil || events == nil {
		errBadRequest(w, "events is required (a list of unique event names)")
		return
	}

	staged, err := h.stagedRead(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if staged != nil {
		if _, found := h.stagedInstrumentOr404(w, staged, instID); !found {
			return
		}
	}
	apply := func(d *stagedDesign) *designError {
		si, found := d.instrument(instID)
		if !found {
			return validationf("instrument %d is not part of the staged design", instID)
		}
		for _, u := range events {
			_, sa, ok := d.eventByUniqueName(u)
			if !ok {
				return validationf("unknown event name: %s", u)
			}
			if !d.mapped(sa.ArmNum, si.Name, u) {
				return validationf("instrument %s is not mapped to event %s", si.Name, u)
			}
		}
		if si.IsSurvey && len(events) > 0 {
			return conflictf("a survey instrument cannot be repeating")
		}
		if (d.isFirstInstrument(instID) || d.identifierInstrumentID() == instID) && len(events) > 0 {
			// The record identifier is its first field (GD-8) and belongs to the
			// record, never to one of several instances.
			return conflictf("the instrument holding the record identifier cannot be repeating")
		}
		d.setRepeating(si.Name, events)
		return nil
	}
	target, set, breakingAcknowledged, ok := h.structureWrite(w, r, projectID, acknowledgeFrom(supplied), apply)
	if !ok {
		return
	}
	if target == writeStaged {
		if !h.applyStagedChange(w, r, projectID, set, apply) {
			return
		}
		obj, _ := set.instrumentObjectFor(instID)
		writeJSON(w, http.StatusOK, obj)
		return
	}

	inst, err := h.Store.GetInstrument(ctx, instID)
	if err != nil {
		errInternal(w)
		return
	}
	if inst == nil || inst.ProjectID != projectID {
		errNotFound(w)
		return
	}
	// The live design as a snapshot runs the same checks the staged path does,
	// so the two cannot answer one request differently.
	live, err := h.stagedDesignOf(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	before := live.repeatingEvents(inst.Name)
	if derr := apply(live); derr != nil {
		writeDesignError(w, derr)
		return
	}
	after := live.repeatingEvents(inst.Name)
	eventIDs := make([]int64, 0, len(after))
	for _, name := range after {
		if e, _, ok := live.eventByUniqueName(name); ok {
			eventIDs = append(eventIDs, e.ID)
		}
	}
	if !equalStrings(before, after) {
		tx, err := h.Store.DB.BeginTx(ctx, nil)
		if err != nil {
			errInternal(w)
			return
		}
		defer tx.Rollback()
		if err := h.Store.SetRepeatingEventsTx(ctx, tx, instID, eventIDs); err != nil {
			errInternal(w)
			return
		}
		if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
			EventType: audit.InstrumentUpdated, Source: audit.SourceUI,
			UserID: u.ID, Email: u.Email, ProjectID: projectID,
			Details: withBreakingAcknowledgement(map[string]any{"name": inst.Name, "changes": map[string]any{
				"repeating_events": map[string]any{"old": before, "new": after},
			}}, breakingAcknowledged),
		}); err != nil {
			errInternal(w)
			return
		}
		if err := tx.Commit(); err != nil {
			errInternal(w)
			return
		}
		h.Store.BumpStructureCache()
	}
	counts, err := h.fieldCounts(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusOK, instrumentObject{
		ID: inst.ID, Name: inst.Name, Position: inst.Position, FieldCount: counts[inst.ID],
		IsSurvey: inst.IsSurvey, BranchingLogic: inst.BranchingLogic.String,
		RepeatingEvents: after,
	})
}

// equalStrings reports whether two lists hold the same names in the same order.
func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// fieldCounts maps instrument id → number of fields (one grouped query).
func (h *Handler) fieldCounts(ctx context.Context, projectID int64) (map[int64]int, error) {
	rows, err := h.Store.DB.QueryContext(ctx,
		`SELECT instrument_id, COUNT(*) FROM fields WHERE project_id = ? GROUP BY instrument_id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// createInstrument adds an instrument (name unique within the project).
// project_admin.
func (h *Handler) createInstrument(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireProjectAdmin(w, r, lv) {
		return
	}
	ctx := r.Context()
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, "name", "acknowledge_breaking") {
		return
	}
	var body struct {
		Name *string `json:"name"`
	}
	raw, _ := json.Marshal(supplied)
	if err := json.Unmarshal(raw, &body); err != nil || body.Name == nil || !validInstrumentName(*body.Name) {
		errBadRequest(w, "name must contain 1 to 255 letters, digits, spaces or underscores")
		return
	}
	name := *body.Name
	var created stagedInstrument
	apply := func(d *stagedDesign) *designError {
		if _, dup := d.instrumentByName(name); dup {
			return conflictf("instrument '%s' already exists in this project", name)
		}
		inst := d.putInstrument(db.Instrument{ProjectID: projectID, Name: name})
		created = *inst
		return nil
	}
	target, staged, breakingAcknowledged, ok := h.structureWrite(w, r, projectID, acknowledgeFrom(supplied), apply)
	if !ok {
		return
	}
	if target == writeStaged {
		if !h.applyStagedChange(w, r, projectID, staged, apply) {
			return
		}
		writeJSON(w, http.StatusCreated, instrumentObject{
			ID: created.ID, Name: name, Position: created.Position, FieldCount: 0,
			RepeatingEvents: []string{},
		})
		return
	}
	if dupe, err := h.Store.GetInstrumentByName(ctx, projectID, name); err != nil {
		errInternal(w)
		return
	} else if dupe != nil {
		errConflict(w, "instrument '"+name+"' already exists in this project")
		return
	}
	inst := &db.Instrument{ProjectID: projectID, Name: name}
	var id int64
	if err := h.auditTxStructure(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = h.Store.AddInstrumentTx(ctx, tx, inst)
		return err
	}, audit.Entry{
		EventType: audit.InstrumentCreated, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, ProjectID: projectID,
		Details: withBreakingAcknowledgement(map[string]any{"name": name, "position": inst.Position}, breakingAcknowledged),
	}); err != nil {
		errInternal(w)
		return
	}
	inst.ID = id
	writeJSON(w, http.StatusCreated, instrumentObject{
		ID: inst.ID, Name: name, Position: inst.Position, FieldCount: 0,
		RepeatingEvents: []string{},
	})
}

// orderInstruments writes the full project instrument order; the GD-8
// record-identifier invariant must survive (violation → 400). project_admin.
func (h *Handler) orderInstruments(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireProjectAdmin(w, r, lv) {
		return
	}
	ctx := r.Context()
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, "order", "acknowledge_breaking") {
		return
	}
	var body struct {
		Order []int64 `json:"order"`
	}
	raw, _ := json.Marshal(supplied)
	if err := json.Unmarshal(raw, &body); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	apply := func(d *stagedDesign) *designError {
		if !d.orderInstruments(body.Order) {
			return validationf("order must list every instrument of the project exactly once")
		}
		if len(body.Order) == 0 {
			return nil
		}
		if first, ok := d.instrument(body.Order[0]); ok && len(d.repeatingEvents(first.Name)) > 0 {
			return conflictf("a repeating instrument cannot be the first instrument")
		}
		if idInstrument := d.identifierInstrumentID(); idInstrument != 0 {
			if identifierInstrument, ok := d.instrument(idInstrument); ok && len(d.repeatingEvents(identifierInstrument.Name)) > 0 {
				return conflictf("the instrument holding the record identifier cannot be repeating")
			}
		}
		return nil
	}
	target, staged, breakingAcknowledged, ok := h.structureWrite(w, r, projectID, acknowledgeFrom(supplied), apply)
	if !ok {
		return
	}
	if target == writeStaged {
		// GD-8 is about stored records, so the live check applies unchanged.
		if len(body.Order) > 0 {
			if bad, err := h.gd8Violation(ctx, projectID, staged.firstFieldID()); err != nil {
				errInternal(w)
				return
			} else if bad {
				errBadRequest(w, "reordering would move the record identifier field (GD-8)")
				return
			}
		}
		if !h.applyStagedChange(w, r, projectID, staged, apply) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	instruments, err := h.Store.ListInstruments(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	member := map[int64]db.Instrument{}
	for _, i := range instruments {
		member[i.ID] = i
	}
	if len(body.Order) > 0 {
		repeating, err := h.repeatingEventsOf(ctx, projectID)
		if err != nil {
			errInternal(w)
			return
		}
		if len(repeating[body.Order[0]]) > 0 {
			errConflict(w, "a repeating instrument cannot be the first instrument")
			return
		}
	}
	seen := map[int64]bool{}
	for _, id := range body.Order {
		if _, ok := member[id]; !ok || seen[id] {
			errBadRequest(w, "order must list every instrument of the project exactly once")
			return
		}
		seen[id] = true
	}
	if len(body.Order) != len(instruments) {
		errBadRequest(w, "order must list every instrument of the project exactly once")
		return
	}
	// GD-8: the first field in the earliest instrument with fields is the
	// record identifier; with records present the identifier may not move.
	if len(body.Order) > 0 {
		var newFirst int64
		for _, instrumentID := range body.Order {
			fields, err := h.Store.ListFieldsByInstrument(ctx, projectID, instrumentID)
			if err != nil {
				errInternal(w)
				return
			}
			if len(fields) > 0 {
				newFirst = fields[0].ID
				break
			}
		}
		if bad, err := h.gd8Violation(ctx, projectID, newFirst); err != nil {
			errInternal(w)
			return
		} else if bad {
			errBadRequest(w, "reordering would move the record identifier field (GD-8)")
			return
		}
	}
	names := make([]string, 0, len(body.Order))
	tx, err := h.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		errInternal(w)
		return
	}
	defer tx.Rollback()
	for i, id := range body.Order {
		if _, err := tx.ExecContext(ctx, `UPDATE instruments SET position = ? WHERE id = ?`, i+1, id); err != nil {
			errInternal(w)
			return
		}
		names = append(names, member[id].Name)
	}
	if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
		EventType: audit.InstrumentReordered, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, ProjectID: projectID,
		Details: withBreakingAcknowledgement(map[string]any{"order": names}, breakingAcknowledged),
	}); err != nil {
		errInternal(w)
		return
	}
	if err := tx.Commit(); err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// gd8Violation reports whether making newFirstFieldID the first field of the
// first instrument would move an established record identifier while records
// exist (GD-8). A project without records may set its identifier freely.
func (h *Handler) gd8Violation(ctx context.Context, projectID int64, newFirstFieldID int64) (bool, error) {
	var n int64
	err := h.Store.DB.QueryRowContext(ctx,
		`SELECT (SELECT COUNT(*) FROM record_entities WHERE project_id = ?)
		     + (SELECT COUNT(*) FROM data WHERE project_id = ?)`,
		projectID, projectID).Scan(&n)
	if err != nil {
		return false, err
	}
	if n == 0 {
		return false, nil
	}
	current, err := h.recordIdentifierField(ctx, projectID)
	if err != nil {
		return false, err
	}
	if current == 0 {
		return false, nil // no identifier established yet — any placement is legal
	}
	return newFirstFieldID != current, nil
}

// recordIdentifierField returns the id of the first field in the earliest
// instrument that has fields; 0 when the project has no fields (GD-8).
func (h *Handler) recordIdentifierField(ctx context.Context, projectID int64) (int64, error) {
	fields, err := h.Store.ListFields(ctx, projectID)
	if err != nil || len(fields) == 0 {
		return 0, err
	}
	return fields[0].ID, err
}

// updateInstrument sets name, is_survey and/or branching_logic (REQ-API-101,
// REQ-API-130). A name rename keeps the name unique within the project and
// rewrites no stored value — data is keyed by field name and event, not
// instrument name. An invalid branching expression is rejected at design time
// (§7.2). project_admin.
func (h *Handler) updateInstrument(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireProjectAdmin(w, r, lv) {
		return
	}
	instID, ok := pathObjectID(r, "iid")
	if !ok {
		errBadRequest(w, "invalid instrument id")
		return
	}
	ctx := r.Context()
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, "name", "is_survey", "branching_logic", "acknowledge_breaking") {
		return
	}

	// While a set is open the instrument is the snapshot's — one created during
	// staging has no live row to read or write (REQ-API-107). With no set open the
	// gate below answers 409 in production, so the live row is resolved after it.
	staged, err := h.stagedRead(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if staged != nil {
		if _, found := h.stagedInstrumentOr404(w, staged, instID); !found {
			return
		}
	}

	// The edit over a design snapshot: production applies it to the open set, and
	// analysis mode runs it against a throwaway copy only to classify it (§4.21).
	// References resolve against the design being edited, so an expression naming a
	// staged field validates here rather than failing against the active tables.
	apply := func(d *stagedDesign) *designError {
		si, found := d.instrument(instID)
		if !found {
			return validationf("instrument %d is not part of the staged design", instID)
		}
		if raw, present := supplied["name"]; present {
			var name string
			if err := json.Unmarshal(raw, &name); err != nil || !validInstrumentName(name) {
				return validationf("name must contain 1 to 255 letters, digits, spaces or underscores")
			}
			if other, dup := d.instrumentByName(name); dup && other.ID != instID {
				return conflictf("instrument '%s' already exists in this project", name)
			}
			d.renameInstrument(instID, name) // carries the mapping entries (REQ-API-130)
		}
		if raw, present := supplied["is_survey"]; present {
			var v bool
			if err := json.Unmarshal(raw, &v); err != nil {
				return validationf("is_survey must be a boolean")
			}
			if v && !si.IsSurvey && len(d.repeatingEvents(si.Name)) > 0 {
				// One link fills one form (GD-9), so a repeating instrument is
				// never a survey (REQ-API-154).
				return conflictf("a repeating instrument cannot be a survey")
			}
			si.IsSurvey = v
		}
		if raw, present := supplied["branching_logic"]; present {
			var expr string
			if err := json.Unmarshal(raw, &expr); err != nil {
				return validationf("branching_logic must be a string")
			}
			if expr != "" {
				if verr := validate.ValidateBranching(expr, d.designContext(projectID).resolves); verr != nil {
					return validationf("branching logic is not valid: %s", verr)
				}
			}
			si.BranchingLogic = sql.NullString{String: expr, Valid: expr != ""}
		}
		return nil
	}
	target, set, breakingAcknowledged, ok := h.structureWrite(w, r, projectID, acknowledgeFrom(supplied), apply)
	if !ok {
		return
	}
	if target == writeStaged {
		if !h.applyStagedChange(w, r, projectID, set, apply) {
			return
		}
		obj, _ := set.instrumentObjectFor(instID)
		writeJSON(w, http.StatusOK, obj)
		return
	}

	inst, err := h.Store.GetInstrument(ctx, instID)
	if err != nil {
		errInternal(w)
		return
	}
	if inst == nil || inst.ProjectID != projectID {
		errNotFound(w)
		return
	}
	next := *inst
	changes := map[string]any{}
	if raw, present := supplied["name"]; present {
		var name string
		if err := json.Unmarshal(raw, &name); err != nil || !validInstrumentName(name) {
			errBadRequest(w, "name must contain 1 to 255 letters, digits, spaces or underscores")
			return
		}
		if name != inst.Name {
			if clash, err := h.Store.GetInstrumentByName(ctx, projectID, name); err != nil {
				errInternal(w)
				return
			} else if clash != nil && clash.ID != instID {
				errConflict(w, "instrument '"+name+"' already exists in this project")
				return
			}
			changes["name"] = map[string]any{"old": inst.Name, "new": name}
			next.Name = name
		}
	}
	if raw, present := supplied["is_survey"]; present {
		var v bool
		if err := json.Unmarshal(raw, &v); err != nil {
			errBadRequest(w, "is_survey must be a boolean")
			return
		}
		if v != inst.IsSurvey {
			if v {
				repeating, err := h.repeatingEventsOf(ctx, projectID)
				if err != nil {
					errInternal(w)
					return
				}
				if len(repeating[instID]) > 0 {
					// One link fills one form (GD-9), so a repeating instrument is
					// never a survey (REQ-API-154).
					errConflict(w, "a repeating instrument cannot be a survey")
					return
				}
			}
			changes["is_survey"] = map[string]any{"old": boolToIntJSON(inst.IsSurvey), "new": boolToIntJSON(v)}
			next.IsSurvey = v
		}
	}
	if raw, present := supplied["branching_logic"]; present {
		var expr string
		if err := json.Unmarshal(raw, &expr); err != nil {
			errBadRequest(w, "branching_logic must be a string")
			return
		}
		if expr != "" {
			d, err := h.loadDesign(ctx, projectID)
			if err != nil {
				errInternal(w)
				return
			}
			if verr := validate.ValidateBranching(expr, d.resolves); verr != nil {
				errValidation(w, "branching logic is not valid: "+verr.Error())
				return
			}
		}
		if expr != inst.BranchingLogic.String {
			changes["branching_logic"] = map[string]any{"old": inst.BranchingLogic.String, "new": expr}
			next.BranchingLogic = sql.NullString{String: expr, Valid: expr != ""}
		}
	}
	if len(changes) > 0 {
		tx, err := h.Store.DB.BeginTx(ctx, nil)
		if err != nil {
			errInternal(w)
			return
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx,
			`UPDATE instruments SET name = ?, position = ?, is_survey = ?, branching_logic = ? WHERE id = ?`,
			next.Name, next.Position, boolToIntParam(next.IsSurvey), nullStr(next.BranchingLogic), next.ID); err != nil {
			errInternal(w)
			return
		}
		if next.Name != inst.Name {
			// Further instances of a repeating instrument are stored under its
			// name (REQ-DB-048); they follow a rename in the same transaction.
			if _, err := tx.ExecContext(ctx,
				`UPDATE data SET repeating_instrument = ? WHERE project_id = ? AND repeating_instrument = ?`,
				next.Name, projectID, inst.Name); err != nil {
				errInternal(w)
				return
			}
		}
		if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
			EventType: audit.InstrumentUpdated, Source: audit.SourceUI,
			UserID: u.ID, Email: u.Email, ProjectID: projectID,
			Details: withBreakingAcknowledgement(map[string]any{"name": inst.Name, "changes": changes}, breakingAcknowledged),
		}); err != nil {
			errInternal(w)
			return
		}
		if err := tx.Commit(); err != nil {
			errInternal(w)
			return
		}
		h.Store.BumpStructureCache()
	}
	counts, err := h.fieldCounts(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	repeating, err := h.repeatingEventsOf(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusOK, instrumentObject{
		ID: next.ID, Name: next.Name, Position: next.Position, FieldCount: counts[next.ID],
		IsSurvey: next.IsSurvey, BranchingLogic: next.BranchingLogic.String,
		RepeatingEvents: repeatingOrEmpty(repeating[next.ID]),
	})
}

// deleteInstrumentHTTP removes one instrument (§4.10). A project always keeps
// at least one instrument: deleting the last one only deletes its fields (and
// with them the values stored in those fields) and renames the instrument
// shell back to "instrument" — its id, position, survey flag and branching
// logic stay (200 + object, REQ-API-127). Deleting any other instrument takes
// its fields, their stored values and its mapping pairs with it (204), which
// analysis mode acknowledges when values go (§4.21). An expression that
// survives the change may not name a doomed field (the single-field delete
// enforces the same rule); references inside the deleted design go with it.
// project_admin. Audit `instrument_deleted` / `instrument_updated`.
func (h *Handler) deleteInstrumentHTTP(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireProjectAdmin(w, r, lv) {
		return
	}
	instID, ok := pathObjectID(r, "iid")
	if !ok {
		errBadRequest(w, "invalid instrument id")
		return
	}
	ctx := r.Context()
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}

	// While a set is open the instrument is the snapshot's — one created
	// during staging has no live row (REQ-API-107).
	staged, err := h.stagedRead(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if staged != nil {
		if _, found := h.stagedInstrumentOr404(w, staged, instID); !found {
			return
		}
	}

	apply := func(d *stagedDesign) *designError {
		si, found := d.instrument(instID)
		if !found {
			return validationf("instrument %d is not part of the staged design", instID)
		}
		doomed := make([]string, 0, len(si.Fields))
		for _, sf := range si.Fields {
			doomed = append(doomed, storedNames(sf.FieldName, sf.FieldType, sf.Choices)...)
		}
		if len(d.Instruments) <= 1 {
			// Last instrument: only its fields go; the shell returns as
			// "instrument" (REQ-API-127).
			ids := make([]int64, len(si.Fields))
			for i, sf := range si.Fields {
				ids[i] = sf.ID
			}
			for _, id := range ids {
				d.deleteField(id)
			}
			d.renameInstrument(instID, "instrument")
		} else {
			d.deleteInstrument(instID)
		}
		for _, name := range doomed {
			referenced, err := designReferencesField(d, name)
			if err != nil {
				return &designError{status: http.StatusInternalServerError, msg: "internal"}
			}
			if referenced {
				return conflictf("field %s is referenced by an active expression; update the expression first", name)
			}
		}
		return nil
	}
	target, set, breakingAcknowledged, ok := h.structureWrite(w, r, projectID, acknowledgeFrom(supplied), apply)
	if !ok {
		return
	}
	if target == writeStaged {
		if !h.applyStagedChange(w, r, projectID, set, apply) {
			return
		}
		if obj, found := set.instrumentObjectFor(instID); found {
			writeJSON(w, http.StatusOK, obj) // the last instrument came back as "instrument"
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	inst, err := h.Store.GetInstrument(ctx, instID)
	if err != nil {
		errInternal(w)
		return
	}
	if inst == nil || inst.ProjectID != projectID {
		errNotFound(w)
		return
	}
	instruments, err := h.Store.ListInstruments(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	last := len(instruments) <= 1
	fields, err := h.Store.ListFieldsByInstrument(ctx, projectID, instID)
	if err != nil {
		errInternal(w)
		return
	}
	for _, f := range fields {
		for _, name := range storedNames(f.FieldName, f.FieldType, f.Choices) {
			referenced, err := h.fieldReferencedOutsideInstrument(ctx, projectID, instID, name, last)
			if err != nil {
				errInternal(w)
				return
			}
			if referenced {
				errConflict(w, "field "+name+" is referenced by an active expression; update the expression first")
				return
			}
		}
	}
	tx, err := h.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		errInternal(w)
		return
	}
	defer tx.Rollback()
	var valuesRemoved int64
	for _, f := range fields {
		// A checkbox's values sit under its choice columns (REQ-DB-042).
		for _, name := range storedNames(f.FieldName, f.FieldType, f.Choices) {
			var removed int64
			if err := tx.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM data WHERE project_id = ? AND field_name = ?`,
				projectID, name).Scan(&removed); err != nil {
				errInternal(w)
				return
			}
			valuesRemoved += removed
			if _, err := tx.ExecContext(ctx,
				`DELETE FROM data WHERE project_id = ? AND field_name = ?`,
				projectID, name); err != nil {
				errInternal(w)
				return
			}
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM calculated_dependencies WHERE project_id = ? AND calculated_field_id = ?`,
			projectID, f.ID); err != nil {
			errInternal(w)
			return
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM fields WHERE id = ?`, f.ID); err != nil {
			errInternal(w)
			return
		}
	}
	// The further instances stored under its name go too — those of a field
	// moved to another instrument since, which no field delete reaches
	// (REQ-DB-049).
	var instanceValues int64
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM data WHERE project_id = ? AND repeating_instrument = ?`,
		projectID, inst.Name).Scan(&instanceValues); err != nil {
		errInternal(w)
		return
	}
	if instanceValues > 0 {
		valuesRemoved += instanceValues
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM data WHERE project_id = ? AND repeating_instrument = ?`,
			projectID, inst.Name); err != nil {
			errInternal(w)
			return
		}
	}
	details := map[string]any{
		"instrument_id": instID, "name": inst.Name,
		"fields_removed": len(fields), "values_removed": valuesRemoved,
	}
	if last {
		if _, err := tx.ExecContext(ctx,
			`UPDATE instruments SET name = ? WHERE id = ?`, "instrument", instID); err != nil {
			errInternal(w)
			return
		}
		details["last_instrument_reset"] = true
		details["changes"] = map[string]any{"name": map[string]any{
			"old": inst.Name, "new": "instrument",
		}}
		if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
			EventType: audit.InstrumentUpdated, Source: audit.SourceUI,
			UserID: u.ID, Email: u.Email, ProjectID: projectID,
			Details: withBreakingAcknowledgement(details, breakingAcknowledged),
		}); err != nil {
			errInternal(w)
			return
		}
		if err := tx.Commit(); err != nil {
			errInternal(w)
			return
		}
		// The shell keeps its mapping pairs, and with them their repeating
		// designation, as it keeps its survey flag and branching logic.
		repeating, err := h.repeatingEventsOf(ctx, projectID)
		if err != nil {
			errInternal(w)
			return
		}
		writeJSON(w, http.StatusOK, instrumentObject{
			ID: inst.ID, Name: "instrument", Position: inst.Position, FieldCount: 0,
			IsSurvey: inst.IsSurvey, BranchingLogic: inst.BranchingLogic.String,
			RepeatingEvents: repeatingOrEmpty(repeating[inst.ID]),
		})
		return
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM instrument_events WHERE instrument_id = ?`, instID); err != nil {
		errInternal(w)
		return
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM instruments WHERE id = ?`, instID); err != nil {
		errInternal(w)
		return
	}
	if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
		EventType: audit.InstrumentDeleted, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, ProjectID: projectID,
		Details: withBreakingAcknowledgement(details, breakingAcknowledged),
	}); err != nil {
		errInternal(w)
		return
	}
	if err := tx.Commit(); err != nil {
		errInternal(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// fieldReferencedOutsideInstrument reports whether an expression that survives
// the deletion of instID names fieldName. Fields of instID never survive; the
// instrument's own branching logic survives only in the last-instrument reset
// (keepBranching), where it is the one expression a doomed field must not be
// named by. This mirrors what commit checks against the post-change design.
func (h *Handler) fieldReferencedOutsideInstrument(
	ctx context.Context, projectID, instID int64, fieldName string, keepBranching bool,
) (bool, error) {
	instruments, err := h.Store.ListInstruments(ctx, projectID)
	if err != nil {
		return false, err
	}
	for _, i := range instruments {
		if i.ID == instID && !keepBranching {
			continue
		}
		if i.BranchingLogic.Valid && exprNamesField(i.BranchingLogic.String, fieldName) {
			return true, nil
		}
	}
	fields, err := h.Store.ListFields(ctx, projectID)
	if err != nil {
		return false, err
	}
	for _, f := range fields {
		if f.InstrumentID == instID {
			continue
		}
		if f.Calculation.Valid && exprNamesField(f.Calculation.String, fieldName) {
			return true, nil
		}
		if f.BranchingLogic.Valid && exprNamesField(f.BranchingLogic.String, fieldName) {
			return true, nil
		}
	}
	return false, nil
}

// orderArms writes the full project arm order (REQ-API-129). Reordering moves
// positions only — every arm keeps its id and arm_num, so unique event names
// and stored values are untouched. project_admin.
func (h *Handler) orderArms(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireProjectAdmin(w, r, lv) {
		return
	}
	ctx := r.Context()
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, "order", "acknowledge_breaking") {
		return
	}
	var body struct {
		Order []int64 `json:"order"`
	}
	raw, _ := json.Marshal(supplied)
	if err := json.Unmarshal(raw, &body); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	apply := func(d *stagedDesign) *designError {
		if !d.orderArms(body.Order) {
			return validationf("order must list every arm of the project exactly once")
		}
		return nil
	}
	target, staged, breakingAcknowledged, ok := h.structureWrite(w, r, projectID, acknowledgeFrom(supplied), apply)
	if !ok {
		return
	}
	if target == writeStaged {
		if !h.applyStagedChange(w, r, projectID, staged, apply) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	arms, err := h.Store.ListArms(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	member := map[int64]db.Arm{}
	for _, a := range arms {
		member[a.ID] = a
	}
	seen := map[int64]bool{}
	for _, id := range body.Order {
		if _, ok := member[id]; !ok || seen[id] {
			errBadRequest(w, "order must list every arm of the project exactly once")
			return
		}
		seen[id] = true
	}
	if len(body.Order) != len(arms) {
		errBadRequest(w, "order must list every arm of the project exactly once")
		return
	}
	labels := make([]string, 0, len(body.Order))
	tx, err := h.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		errInternal(w)
		return
	}
	defer tx.Rollback()
	for i, id := range body.Order {
		if _, err := tx.ExecContext(ctx, `UPDATE arms SET position = ? WHERE id = ?`, i+1, id); err != nil {
			errInternal(w)
			return
		}
		labels = append(labels, armLabel(member[id].ArmNum))
	}
	if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
		EventType: audit.ArmReordered, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, ProjectID: projectID,
		Details: withBreakingAcknowledgement(map[string]any{"order": labels}, breakingAcknowledged),
	}); err != nil {
		errInternal(w)
		return
	}
	if err := tx.Commit(); err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func boolToIntJSON(b bool) int {
	if b {
		return 1
	}
	return 0
}

// --- fields (§4.11) ---

// fieldObject is the §4.11 representation. Nullable free-text attributes
// render as ""; validation_format/min/max keep JSON null when unset.
type fieldObject struct {
	ID                  int64   `json:"id"`
	FieldName           string  `json:"field_name"`
	FieldLabel          string  `json:"field_label"`
	FieldType           string  `json:"field_type"`
	SectionHeader       string  `json:"section_header"`
	Choices             string  `json:"choices"`
	FieldNote           string  `json:"field_note"`
	ValidationType      string  `json:"validation_type"`
	ValidationFormat    *string `json:"validation_format"`
	ValidationMin       *string `json:"validation_min"`
	ValidationMax       *string `json:"validation_max"`
	Required            bool    `json:"required"`
	BranchingLogic      string  `json:"branching_logic"`
	Calculation         string  `json:"calculation"`
	MatrixGroup         string  `json:"matrix_group"`
	FieldAnnotation     string  `json:"field_annotation"`
	PersonalInformation bool    `json:"personal_information"`
	DirectIdentifier    bool    `json:"direct_identifier"`
	Position            int     `json:"position"`
}

func newFieldObject(f db.Field) fieldObject {
	return fieldObject{
		ID: f.ID, FieldName: f.FieldName, FieldLabel: f.FieldLabel.String,
		FieldType: f.FieldType, SectionHeader: f.SectionHeader.String,
		Choices: f.Choices.String, FieldNote: f.FieldNote.String,
		ValidationType: f.ValidationType.String, ValidationFormat: NullStrPtr(f.ValidationFormat),
		ValidationMin: NullStrPtr(f.ValidationMin), ValidationMax: NullStrPtr(f.ValidationMax),
		Required: f.Required, BranchingLogic: f.BranchingLogic.String,
		Calculation: f.Calculation.String, MatrixGroup: f.MatrixGroup.String,
		FieldAnnotation:     f.FieldAnnotation.String,
		PersonalInformation: f.PersonalInformation, DirectIdentifier: f.DirectIdentifier,
		Position: f.Position,
	}
}

var (
	fieldNameRE   = regexp.MustCompile(`^[a-z0-9_]+$`)
	formatTokenRE = regexp.MustCompile(`^[YmdHi \-:]+$`)
	integerLitRE  = regexp.MustCompile(`^-?[0-9]+$`)
	floatLitRE    = regexp.MustCompile(`^[+-]?[0-9]+(\.[0-9]+)?$`)
)

// fieldTypes is the §1 schema vocabulary of fields.field_type.
var fieldTypes = map[string]bool{
	"text": true, "notes": true, "dropdown": true, "radio": true, "checkbox": true, "yesno": true, "matrix": true,
	"description": true, "header": true, "calculated": true, "transfer": true,
}

// checkboxSubs returns the value-column names a checkbox field expands into —
// <field_name>___<choice_code> per choice (REQ-DB-042).
func checkboxSubs(f db.Field) []string {
	if f.FieldType != "checkbox" {
		return nil
	}
	codes := validate.ChoiceCodes(f.Choices.String)
	subs := make([]string, 0, len(codes))
	for _, c := range codes {
		subs = append(subs, db.CheckboxSubName(f.FieldName, c))
	}
	return subs
}

// storedNames returns every name a field's values are stored under: its own,
// and for a checkbox each of its choice columns (REQ-DB-042). Deletes and the
// expression guards that protect them walk this list, so a checkbox leaves with
// its values and stays while an expression still reads one of its boxes.
func storedNames(fieldName, fieldType string, choices sql.NullString) []string {
	names := []string{fieldName}
	if fieldType == "checkbox" {
		for _, code := range validate.ChoiceCodes(choices.String) {
			names = append(names, db.CheckboxSubName(fieldName, code))
		}
	}
	return names
}

// expandCheckboxFields adds the derived value-column entries of every checkbox
// field to a design map. The entries carry the parent's id — so the parent's
// own edits never collide with its subs — and Choices "1$<label>", the coding
// of one checked box; instrument membership and expression resolution then see
// `base___<code>` exactly as stored data names it (REQ-DB-042).
func expandCheckboxFields(fields map[string]db.Field) {
	var subs []db.Field
	for _, f := range fields {
		if f.FieldType != "checkbox" {
			continue
		}
		for _, pair := range strings.Split(f.Choices.String, "##") {
			if pair == "" {
				continue
			}
			kv := strings.SplitN(pair, "$", 2)
			label := kv[0]
			if len(kv) == 2 {
				label = kv[1]
			}
			subs = append(subs, db.Field{
				ID: f.ID, ProjectID: f.ProjectID, InstrumentID: f.InstrumentID,
				FieldName: db.CheckboxSubName(f.FieldName, kv[0]), FieldType: "checkbox",
				Choices: sql.NullString{String: "1$" + label, Valid: true},
			})
		}
	}
	for _, s := range subs {
		if _, taken := fields[s.FieldName]; !taken {
			fields[s.FieldName] = s
		}
	}
}

// builtinValidationTypes are the four built-in structured types (§4).
var builtinValidationTypes = map[string]bool{
	"integer": true, "floating point": true, "date": true, "datetime": true,
}

// reservedFieldNames never appear in a data dictionary — the flat export row
// would otherwise be ambiguous (REQ-API-028).
var reservedFieldNames = map[string]bool{
	"redcap_event_name": true, "redcap_repeat_instrument": true, "redcap_repeat_instance": true,
}

// validateFieldDesign enforces the §9 dictionary rules on the proposed field
// state. selfID is 0 for a new field; uniqueness and cycle checks exclude it.
// d is the design the proposal is checked against — the live tables on a direct
// edit, the open set's snapshot while one is up (stagedDesign.designContext) —
// which is also what carries the uniqueness rule: field_name is unique per
// project on both sides, so the dictionary view answers for the UNIQUE constraint
// either way. It returns the validated calculation references when the field is
// calculated (nil otherwise).
func (h *Handler) validateFieldDesign(ctx context.Context, f *db.Field, selfID int64, d *designCtx) ([]validate.Ref, *designError) {
	if !fieldNameRE.MatchString(f.FieldName) {
		return nil, validationf("field_name must match ^[a-z0-9_]+$")
	}
	if reservedFieldNames[f.FieldName] {
		return nil, validationf("field_name %q is reserved", f.FieldName)
	}
	if dupe, taken := d.fields[f.FieldName]; taken && dupe.ID != selfID { // unique per project (REQ-VAL-012)
		return nil, conflictf("field_name %q already exists in this project", f.FieldName)
	}
	if !fieldTypes[f.FieldType] {
		return nil, validationf("unknown field_type %q", f.FieldType)
	}
	if f.FieldType == "transfer" {
		// A transfer field's choices attribute holds its copy instructions, not
		// a code$label list — the choices grammar would reject every config
		// (REQ-DB-050, REQ-VAL-046).
		if derr := h.validateTransferDesign(ctx, f, d); derr != nil {
			return nil, derr
		}
	} else if f.Choices.String != "" {
		if derr := validateChoices(f.Choices.String, f.FieldType); derr != nil {
			return nil, derr
		}
	}
	if f.FieldType == "checkbox" {
		// A checkbox without choices would expand to no value column at all
		// (REQ-DB-042). Its choice columns must not collide with any other
		// dictionary entry — two entries may never address one data column.
		if f.Choices.String == "" {
			return nil, validationf("a checkbox field requires at least one choice")
		}
		for _, sub := range checkboxSubs(*f) {
			if dupe, taken := d.fields[sub]; taken && dupe.ID != selfID {
				return nil, conflictf("field_name %q already exists in this project (choice column of checkbox %q)", sub, f.FieldName)
			}
		}
	}
	vt := f.ValidationType.String
	if vt != "" && !builtinValidationTypes[vt] {
		types, err := h.Store.ListValidationTypes(ctx)
		if err != nil {
			return nil, &designError{status: http.StatusInternalServerError, msg: "internal"}
		}
		found := false
		for _, t := range types {
			if t.Name == vt {
				found = true
				break
			}
		}
		if !found {
			return nil, validationf("unknown validation_type %q", vt)
		}
	}
	if vt == "integer" || vt == "floating point" {
		numRE := floatLitRE
		if vt == "integer" {
			numRE = integerLitRE
		}
		var minV, maxV *float64
		for _, pair := range []struct {
			name string
			v    sql.NullString
			dst  **float64
		}{
			{"validation_min", f.ValidationMin, &minV},
			{"validation_max", f.ValidationMax, &maxV},
		} {
			if !pair.v.Valid || pair.v.String == "" {
				continue
			}
			if !numRE.MatchString(pair.v.String) {
				return nil, validationf("%s must be a valid %s: %q", pair.name, vt, pair.v.String)
			}
			n, err := strconv.ParseFloat(pair.v.String, 64)
			if err != nil {
				return nil, validationf("%s must be a valid %s: %q", pair.name, vt, pair.v.String)
			}
			*pair.dst = &n
		}
		if minV != nil && maxV != nil && *minV > *maxV {
			return nil, validationf("validation_min must be ≤ validation_max")
		}
	} else {
		// min/max are ignored for every other type (REQ-VAL-020).
		f.ValidationMin = sql.NullString{}
		f.ValidationMax = sql.NullString{}
	}
	if vt == "date" || vt == "datetime" {
		if f.ValidationFormat.Valid && f.ValidationFormat.String != "" {
			if derr := validateFormatTokens(vt, f.ValidationFormat.String); derr != nil {
				return nil, derr
			}
		}
	} else {
		f.ValidationFormat = sql.NullString{}
	}
	var refs []validate.Ref
	calc := f.Calculation.String
	if calc != "" && f.FieldType != "calculated" {
		return nil, validationf("calculation is only allowed for calculated fields")
	}
	// The dictionary must see this field under its (possibly new) name so that
	// expression checks resolve it (§6.2). d belongs to this request alone — every
	// caller loads or derives it fresh — so the overlay cannot leak into a later read.
	d.fields[f.FieldName] = *f
	if f.FieldType == "calculated" {
		if calc == "" {
			return nil, validationf("a calculated field requires a calculation expression")
		}
		var derr *designError
		refs, derr = d.validateCalc(calc, selfID)
		if derr != nil {
			return nil, derr
		}
	}
	if f.BranchingLogic.String != "" {
		if verr := validate.ValidateBranching(f.BranchingLogic.String, d.resolves); verr != nil {
			return nil, validationf("branching logic is not valid: %s", verr)
		}
	}
	return refs, nil
}

// validateTransferDesign checks a transfer field's copy instructions at design
// time (REQ-VAL-046, REQ-DB-050): the grammar itself — through the same parser
// the executor runs — its source fields, which must be value-carrying members
// of this very instrument, and its target references against the live store:
// the project exists, the create names that project's record identifier field,
// and events and fields resolve there. An unknown target project is named here
// on purpose (REQ-DB-050): the designer must see what does not exist. At
// execution time the same miss answers only the uniform 403 (REQ-API-165), and
// every check runs again there — designs and memberships rot.
func (h *Handler) validateTransferDesign(ctx context.Context, f *db.Field, d *designCtx) *designError {
	if f.Choices.String == "" {
		return validationf("a transfer field requires copy instructions in its choices attribute")
	}
	ops, err := validate.ParseTransferConfig(f.Choices.String)
	if err != nil {
		return validationf("transfer instructions are not valid: %s", err)
	}
	for _, op := range ops {
		sf, ok := d.fields[op.SourceField]
		if !ok || !valueCarrying(sf.FieldType) || sf.InstrumentID != f.InstrumentID {
			if op.Kind == "create_project" {
				// A new project's name always comes from a field of this instrument
				// (REQ-VAL-047): the designer who types the project name itself here
				// needs told that in those words, not in type vocabulary.
				return validationf("create_project names the new project by the value of a field of this instrument: %q is not such a field", op.SourceField)
			}
			return validationf("transfer source %q is not a value-carrying field of this instrument", op.SourceField)
		}
		if sf.FieldType == "checkbox" {
			// A checkbox stores nothing under its own name — its values live
			// under the choice columns (REQ-DB-042).
			if _, _, isCol := db.SplitCheckboxSub(op.SourceField); !isCol {
				return validationf("transfer source %q is a checkbox: name one of its choice columns instead", op.SourceField)
			}
		}
		if op.Kind == "create_project" {
			if op.TokenField != "" && op.TokenField == op.IDField {
				return validationf("create_project token and project ID destinations must be different fields")
			}
			if op.SourceField == op.TokenField || op.SourceField == op.IDField {
				return validationf("create_project source and output fields must be different")
			}
			for _, name := range []string{op.TokenField, op.IDField} {
				if name == "" {
					continue
				}
				output, exists := d.fields[name]
				if !exists || !valueCarrying(output.FieldType) || output.FieldType == "calculated" ||
					output.InstrumentID != f.InstrumentID {
					return validationf("create_project destination %q is not a value-carrying field of this instrument", name)
				}
			}
		}
	}
	if err := h.Data.ResolveTransferTarget(ctx, f.Choices.String); err != nil {
		var ce *dataapi.TransferConfigError
		if errors.As(err, &ce) {
			// For create_project the only project the resolution looks up is the
			// template; every check on this instrument's own fields has run above.
			if ce.ProjectMissing && ops[0].Kind == "create_project" && d.missingTemplates != nil {
				d.missingTemplates[f.FieldName] = ops[0].Template
				return nil
			}
			return validationf("%s", ce.Msg)
		}
		return &designError{status: http.StatusInternalServerError, msg: "internal"}
	}
	return nil
}

// validateChoices checks the code$label##code$label encoding: codes are
// non-empty, unique, letters, digits, `-` and `_` — a checkbox's only
// lower-case letters, digits and `_`, so `<field>___<code>` stays a valid field
// name (REQ-DB-042) — and labels are non-empty (REQ-VAL-022).
func validateChoices(s, fieldType string) *designError {
	codeRE, rule := validate.ChoiceCodeRE, "letters, digits, - and _"
	if fieldType == "checkbox" {
		codeRE, rule = validate.CheckboxCodeRE, "lower-case letters, digits and _ for a checkbox"
	}
	seen := map[string]bool{}
	for _, part := range strings.Split(s, "##") {
		idx := strings.Index(part, "$")
		if idx <= 0 || idx == len(part)-1 {
			return validationf("choices must use the code$label##code$label encoding")
		}
		code, label := part[:idx], part[idx+1:]
		if !codeRE.MatchString(code) {
			return validationf("choice code %q may only use %s", code, rule)
		}
		if seen[code] {
			return validationf("duplicate choice code %q", code)
		}
		seen[code] = true
		if strings.TrimSpace(label) == "" {
			return validationf("choice label for code %q must not be empty", code)
		}
	}
	return nil
}

// validateFormatTokens checks a date/datetime validation_format: only the
// §4.1 tokens and separators, each token present exactly once.
func validateFormatTokens(vt, format string) *designError {
	if !formatTokenRE.MatchString(format) {
		return validationf("validation_format may only use the tokens Y m d%s with the separators - : space", map[bool]string{true: " H i"}[vt == "datetime"])
	}
	required := []byte{'Y', 'm', 'd'}
	if vt == "datetime" {
		required = append(required, 'H', 'i')
	}
	for _, tok := range required {
		if strings.Count(format, string(tok)) != 1 {
			return validationf("validation_format must contain the token %q exactly once", string(tok))
		}
	}
	return nil
}

// listFields returns one instrument's fields in position order. Data access
// ≥ read_only.
func (h *Handler) listFields(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireRead(w, u, lv) {
		return
	}
	instID, ok := pathObjectID(r, "iid")
	if !ok {
		errBadRequest(w, "invalid instrument id")
		return
	}
	ctx := r.Context()
	if staged, err := h.stagedRead(ctx, projectID); err != nil {
		errInternal(w)
		return
	} else if staged != nil {
		// The instrument may itself be staged (a provisional id), so it is
		// resolved from the set rather than the live tables.
		if _, ok := staged.instrument(instID); !ok {
			errNotFound(w)
			return
		}
		writeJSON(w, http.StatusOK, staged.fieldObjects(projectID, instID))
		return
	}
	inst, err := h.Store.GetInstrument(ctx, instID)
	if err != nil {
		errInternal(w)
		return
	}
	if inst == nil || inst.ProjectID != projectID {
		errNotFound(w)
		return
	}
	fields, err := h.Store.ListFieldsByInstrument(ctx, projectID, instID)
	if err != nil {
		errInternal(w)
		return
	}
	out := make([]fieldObject, 0, len(fields))
	for _, f := range fields {
		out = append(out, newFieldObject(f))
	}
	writeJSON(w, http.StatusOK, out)
}

// fieldInput is the §4.11 request body: any subset of the writable
// dictionary attributes (POST requires field_name and field_type).
type fieldInput struct {
	FieldName           *string `json:"field_name"`
	FieldLabel          *string `json:"field_label"`
	FieldType           *string `json:"field_type"`
	SectionHeader       *string `json:"section_header"`
	Choices             *string `json:"choices"`
	FieldNote           *string `json:"field_note"`
	ValidationType      *string `json:"validation_type"`
	ValidationFormat    *string `json:"validation_format"`
	ValidationMin       *string `json:"validation_min"`
	ValidationMax       *string `json:"validation_max"`
	Required            *bool   `json:"required"`
	BranchingLogic      *string `json:"branching_logic"`
	Calculation         *string `json:"calculation"`
	MatrixGroup         *string `json:"matrix_group"`
	FieldAnnotation     *string `json:"field_annotation"`
	PersonalInformation *bool   `json:"personal_information"`
	DirectIdentifier    *bool   `json:"direct_identifier"`
}

// fieldInputAttrs are the writable §4.11 dictionary attributes plus
// acknowledge_breaking, which every structure write accepts (§4.21: an
// analysis-mode breaking change applies only once the caller acknowledges it;
// in production and development the flag is ignored). It is not design data, so
// fieldInput has no matching attribute — decodeFieldInput reports it separately.
var fieldInputAttrs = []string{
	"field_name", "field_label", "field_type", "section_header", "choices", "field_note",
	"validation_type", "validation_format", "validation_min", "validation_max",
	"required", "branching_logic", "calculation", "matrix_group", "field_annotation",
	"personal_information", "direct_identifier", "acknowledge_breaking",
}

func (h *Handler) decodeFieldInput(w http.ResponseWriter, r *http.Request) (*fieldInput, bool, bool) {
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return nil, false, false
	}
	if !RejectUnknownAttrs(w, supplied, fieldInputAttrs...) {
		return nil, false, false
	}
	var in fieldInput
	raw, _ := json.Marshal(supplied)
	if err := json.Unmarshal(raw, &in); err != nil {
		errBadRequest(w, "malformed JSON body")
		return nil, false, false
	}
	return &in, acknowledgeFrom(supplied), true
}

// apply overlays the present attributes onto the proposed field state and
// reports which attributes actually changed (audit "changes" keys).
func (in *fieldInput) apply(f *db.Field) map[string]any {
	orig := *f
	changes := map[string]any{}
	setStr := func(key string, src *string, dst *sql.NullString) {
		if src == nil || dst.String == *src {
			return
		}
		changes[key] = map[string]any{"old": dst.String, "new": *src}
		*dst = sql.NullString{String: *src, Valid: *src != ""}
	}
	setStr("field_label", in.FieldLabel, &f.FieldLabel)
	setStr("section_header", in.SectionHeader, &f.SectionHeader)
	if in.Choices != nil {
		// REDCap's "code, label | …" form is stored in this system's encoding
		// (REQ-VAL-022), so a change is measured against what will be stored.
		normalized := validate.NormalizeChoices(*in.Choices)
		in.Choices = &normalized
	}
	setStr("choices", in.Choices, &f.Choices)
	setStr("field_note", in.FieldNote, &f.FieldNote)
	setStr("validation_type", in.ValidationType, &f.ValidationType)
	setStr("validation_format", in.ValidationFormat, &f.ValidationFormat)
	setStr("validation_min", in.ValidationMin, &f.ValidationMin)
	setStr("validation_max", in.ValidationMax, &f.ValidationMax)
	setStr("branching_logic", in.BranchingLogic, &f.BranchingLogic)
	setStr("calculation", in.Calculation, &f.Calculation)
	setStr("matrix_group", in.MatrixGroup, &f.MatrixGroup)
	setStr("field_annotation", in.FieldAnnotation, &f.FieldAnnotation)
	if in.FieldType != nil && f.FieldType != *in.FieldType {
		changes["field_type"] = map[string]any{"old": f.FieldType, "new": *in.FieldType}
		f.FieldType = *in.FieldType
	}
	setBool := func(key string, src *bool, dst *bool) {
		if src == nil || *dst == *src {
			return
		}
		changes[key] = map[string]any{"old": boolToIntJSON(*dst), "new": boolToIntJSON(*src)}
		*dst = *src
	}
	setBool("required", in.Required, &f.Required)
	setBool("personal_information", in.PersonalInformation, &f.PersonalInformation)
	setBool("direct_identifier", in.DirectIdentifier, &f.DirectIdentifier)
	if fixTypeAttrs(f) {
		// The audit names what is stored, not what the request sent.
		for key, pair := range map[string][2]sql.NullString{
			"choices":           {orig.Choices, f.Choices},
			"validation_type":   {orig.ValidationType, f.ValidationType},
			"validation_format": {orig.ValidationFormat, f.ValidationFormat},
			"validation_min":    {orig.ValidationMin, f.ValidationMin},
			"validation_max":    {orig.ValidationMax, f.ValidationMax},
		} {
			if pair[0].String == pair[1].String {
				delete(changes, key)
			} else {
				changes[key] = map[string]any{"old": pair[0].String, "new": pair[1].String}
			}
		}
	}
	return changes
}

// fixTypeAttrs sets the attributes a yesno, notes or transfer field cannot
// choose: a yesno field is the radio pair 1 = Yes, 0 = No (REQ-DB-043), a
// notes field free text without choices (REQ-DB-044), and a transfer field
// carries its copy instructions in choices (REQ-DB-050) and validates nothing;
// none keeps a validation type — dropped like min/max are for the types they
// do not apply to (§9). It runs before the direct-identifier preset reads the
// validation type, and reports whether f is one of the three types.
func fixTypeAttrs(f *db.Field) bool {
	switch f.FieldType {
	case "yesno":
		f.Choices = sql.NullString{String: validate.YesNoChoices, Valid: true}
	case "notes":
		f.Choices = sql.NullString{}
	case "transfer":
		// choices survives — it holds the instruction text (REQ-DB-050).
	default:
		return false
	}
	f.ValidationType, f.ValidationFormat = sql.NullString{}, sql.NullString{}
	f.ValidationMin, f.ValidationMax = sql.NullString{}, sql.NullString{}
	return true
}

// createField appends a field to an instrument. project_admin.
func (h *Handler) createField(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireProjectAdmin(w, r, lv) {
		return
	}
	instID, ok := pathObjectID(r, "iid")
	if !ok {
		errBadRequest(w, "invalid instrument id")
		return
	}
	ctx := r.Context()
	in, ack, ok := h.decodeFieldInput(w, r)
	if !ok {
		return
	}
	if in.FieldName == nil || in.FieldType == nil {
		errBadRequest(w, "field_name and field_type are required")
		return
	}

	// While a set is open the instrument may itself be staged — an instrument
	// created during staging has a provisional id and no live row, so it resolves
	// from the snapshot and nowhere else (REQ-API-107).
	staged, err := h.stagedRead(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if staged != nil {
		if _, found := h.stagedInstrumentOr404(w, staged, instID); !found {
			return
		}
	}

	var created stagedField
	apply := func(d *stagedDesign) *designError {
		f := &db.Field{ProjectID: projectID, InstrumentID: instID, FieldName: *in.FieldName, FieldType: *in.FieldType}
		in.apply(f)
		// AddField presets the identifier flag from a direct-identifier validation
		// type; a staged field writes no row, so the preset happens here (REQ-EXP-020).
		if !f.DirectIdentifier && validate.PresetDirectIdentifier(f.ValidationType.String) {
			f.DirectIdentifier = true
		}
		// Dictionary rules run against the snapshot: uniqueness is the project's,
		// and an expression may name a field that only exists in this set (§6.2).
		if _, derr := h.validateFieldDesign(ctx, f, 0, d.designContext(projectID)); derr != nil {
			return derr
		}
		sf, placed := d.putField(instID, *f)
		if !placed {
			return validationf("instrument %d is not part of the staged design", instID)
		}
		created = *sf
		return nil
	}
	target, set, breakingAcknowledged, ok := h.structureWrite(w, r, projectID, ack, apply)
	if !ok {
		return
	}
	if target == writeStaged {
		if !h.applyStagedChange(w, r, projectID, set, apply) {
			return
		}
		writeJSON(w, http.StatusCreated, newFieldObject(created.field(projectID)))
		return
	}

	inst, err := h.Store.GetInstrument(ctx, instID)
	if err != nil {
		errInternal(w)
		return
	}
	if inst == nil || inst.ProjectID != projectID {
		errNotFound(w)
		return
	}
	f := &db.Field{ProjectID: projectID, InstrumentID: instID, FieldName: *in.FieldName, FieldType: *in.FieldType}
	in.apply(f)
	// The dictionary view is loaded after the proposal so an expression-free
	// field can take the cheap uniqueness path (designForFields).
	design, err := h.designForFields(ctx, projectID, []*db.Field{f})
	if err != nil {
		errInternal(w)
		return
	}
	refs, derr := h.validateFieldDesign(ctx, f, 0, design)
	if derr != nil {
		writeDesignError(w, derr)
		return
	}
	// The field row and its calculation dependencies land in one transaction with
	// the audit entry: a field whose deps failed to record would silently never
	// recalculate (REQ-AUD-003).
	var id int64
	if err := h.auditTxStructure(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = h.Store.AddFieldTx(ctx, tx, f)
		if err != nil {
			return err
		}
		f.ID = id
		if len(refs) > 0 {
			return putCalcDepsTx(ctx, tx, projectID, id, refs)
		}
		return nil
	}, audit.Entry{
		EventType: audit.FieldCreated, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, ProjectID: projectID,
		Details: withBreakingAcknowledgement(map[string]any{
			"instrument": inst.Name, "field": f.FieldName, "type": f.FieldType,
		}, breakingAcknowledged),
	}); err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusCreated, newFieldObject(*f))
}

// decodeFieldInputs decodes the §4.11 bulk body { "fields": [ … ] } — every
// entry exactly as POST .../fields accepts it (REQ-API-132). acknowledge_breaking
// is read from the top level only; per-entry validation errors are answered
// with 400 and reject the whole call.
func (h *Handler) decodeFieldInputs(w http.ResponseWriter, r *http.Request) ([]fieldInput, bool, bool) {
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return nil, false, false
	}
	if !RejectUnknownAttrs(w, supplied, "fields", "acknowledge_breaking") {
		return nil, false, false
	}
	var rawFields []map[string]json.RawMessage
	if err := json.Unmarshal(supplied["fields"], &rawFields); err != nil || len(rawFields) == 0 {
		errBadRequest(w, `fields must be a non-empty array of field objects`)
		return nil, false, false
	}
	inputs := make([]fieldInput, 0, len(rawFields))
	for _, raw := range rawFields {
		if !RejectUnknownAttrs(w, raw, fieldInputAttrs...) {
			return nil, false, false
		}
		b, err := json.Marshal(raw)
		if err != nil {
			errBadRequest(w, "malformed JSON body")
			return nil, false, false
		}
		var in fieldInput
		if err := json.Unmarshal(b, &in); err != nil {
			errBadRequest(w, "malformed JSON body")
			return nil, false, false
		}
		if in.FieldName == nil || in.FieldType == nil {
			errBadRequest(w, "field_name and field_type are required")
			return nil, false, false
		}
		inputs = append(inputs, in)
	}
	return inputs, acknowledgeFrom(supplied), true
}

// createFieldsBulk appends a batch of fields to an instrument in one request
// (REQ-API-132). Every entry is validated by the same §4.11 rules as a single
// creation — against one shared dictionary view, so a name used twice inside
// the batch collides on its second occurrence like two consecutive calls — and
// the batch is all-or-nothing: the live path writes fields, calculation
// dependencies and audit entries in one transaction. Positions follow request
// order at the end of the instrument's list. project_admin.
func (h *Handler) createFieldsBulk(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireProjectAdmin(w, r, lv) {
		return
	}
	instID, ok := pathObjectID(r, "iid")
	if !ok {
		errBadRequest(w, "invalid instrument id")
		return
	}
	ctx := r.Context()
	inputs, ack, ok := h.decodeFieldInputs(w, r)
	if !ok {
		return
	}

	// Staged mode resolves the instrument from the open set, as createField does
	// (REQ-API-107).
	staged, err := h.stagedRead(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if staged != nil {
		if _, found := h.stagedInstrumentOr404(w, staged, instID); !found {
			return
		}
	}

	var created []stagedField
	apply := func(d *stagedDesign) *designError {
		created = nil
		seen := map[string]bool{}
		dc := d.designContext(projectID)
		for i := range inputs {
			f := &db.Field{ProjectID: projectID, InstrumentID: instID,
				FieldName: *inputs[i].FieldName, FieldType: *inputs[i].FieldType}
			inputs[i].apply(f)
			if !f.DirectIdentifier && validate.PresetDirectIdentifier(f.ValidationType.String) {
				f.DirectIdentifier = true
			}
			// In-batch uniqueness: the design overlay carries a new field under
			// id 0, which validateFieldDesign's self-exclusion would read as its
			// own row — the batch keeps its own name set instead.
			if seen[f.FieldName] {
				return conflictf("field_name %q already exists in this project", f.FieldName)
			}
			if _, derr := h.validateFieldDesign(ctx, f, 0, dc); derr != nil {
				return derr
			}
			seen[f.FieldName] = true
			sf, placed := d.putField(instID, *f)
			if !placed {
				return validationf("instrument %d is not part of the staged design", instID)
			}
			created = append(created, *sf)
		}
		return nil
	}
	target, set, breakingAcknowledged, ok := h.structureWrite(w, r, projectID, ack, apply)
	if !ok {
		return
	}
	if target == writeStaged {
		if !h.applyStagedChange(w, r, projectID, set, apply) {
			return
		}
		objs := make([]fieldObject, 0, len(created))
		for _, sf := range created {
			objs = append(objs, newFieldObject(sf.field(projectID)))
		}
		writeJSON(w, http.StatusCreated, objs)
		return
	}

	inst, err := h.Store.GetInstrument(ctx, instID)
	if err != nil {
		errInternal(w)
		return
	}
	if inst == nil || inst.ProjectID != projectID {
		errNotFound(w)
		return
	}
	// Validate the whole batch against one dictionary view before writing:
	// validateFieldDesign overlays each accepted name, so later entries see
	// earlier ones (in-batch uniqueness and forward references to fields in
	// the same call behave like consecutive single-field requests).
	proposed := make([]*db.Field, 0, len(inputs))
	for i := range inputs {
		f := &db.Field{ProjectID: projectID, InstrumentID: instID,
			FieldName: *inputs[i].FieldName, FieldType: *inputs[i].FieldType}
		inputs[i].apply(f)
		proposed = append(proposed, f)
	}
	design, err := h.designForFields(ctx, projectID, proposed)
	if err != nil {
		errInternal(w)
		return
	}
	refsByField := make([][]validate.Ref, 0, len(inputs))
	seen := map[string]bool{}
	for _, f := range proposed {
		if seen[f.FieldName] {
			writeDesignError(w, conflictf("field_name %q already exists in this project", f.FieldName))
			return
		}
		refs, derr := h.validateFieldDesign(ctx, f, 0, design)
		if derr != nil {
			writeDesignError(w, derr)
			return
		}
		seen[f.FieldName] = true
		refsByField = append(refsByField, refs)
	}

	tx, err := h.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		errInternal(w)
		return
	}
	defer tx.Rollback()
	var pos int
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(position), 0) + 1 FROM fields
		 WHERE project_id = ? AND instrument_id = ?`, projectID, instID).Scan(&pos); err != nil {
		errInternal(w)
		return
	}
	for i, f := range proposed {
		f.Position = pos
		pos++
		id, err := db.InsertFieldTx(ctx, tx, f)
		if err != nil {
			errInternal(w)
			return
		}
		f.ID = id
		if len(refsByField[i]) > 0 {
			if err := putCalcDepsTx(ctx, tx, projectID, id, refsByField[i]); err != nil {
				errInternal(w)
				return
			}
		}
		if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
			EventType: audit.FieldCreated, Source: audit.SourceUI,
			UserID: u.ID, Email: u.Email, ProjectID: projectID,
			Details: withBreakingAcknowledgement(map[string]any{
				"instrument": inst.Name, "field": f.FieldName, "type": f.FieldType,
			}, breakingAcknowledged),
		}); err != nil {
			errInternal(w)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		errInternal(w)
		return
	}
	h.Store.BumpStructureCache()
	objs := make([]fieldObject, 0, len(proposed))
	for _, f := range proposed {
		objs = append(objs, newFieldObject(*f))
	}
	writeJSON(w, http.StatusCreated, objs)
}

// putCalcDepsTx (re)populates calculated_dependencies for one field (§6.2).
func putCalcDepsTx(ctx context.Context, tx *sql.Tx, projectID, fieldID int64, refs []validate.Ref) error {
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM calculated_dependencies WHERE project_id = ? AND calculated_field_id = ?`,
		projectID, fieldID); err != nil {
		return err
	}
	for _, ref := range refs {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO calculated_dependencies
			 (project_id, calculated_field_id, ref_unique_event_name, ref_field_name)
			 VALUES (?, ?, ?, ?)`,
			projectID, fieldID, ref.Event, ref.Field); err != nil {
			return err
		}
	}
	return nil
}

// updateField changes any subset of a field's attributes (idempotent). A
// rename moves the stored values in the same transaction (REQ-VAL-014); a
// changed calculated expression recomputes every record in it (REQ-VAL-037).
// project_admin.
func (h *Handler) updateField(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireProjectAdmin(w, r, lv) {
		return
	}
	instID, ok := pathObjectID(r, "iid")
	if !ok {
		errBadRequest(w, "invalid instrument id")
		return
	}
	fieldID, ok := pathObjectID(r, "fid")
	if !ok {
		errBadRequest(w, "invalid field id")
		return
	}
	ctx := r.Context()
	in, ack, ok := h.decodeFieldInput(w, r)
	if !ok {
		return
	}

	// While a set is open either id may be provisional — an instrument or a field
	// created during staging exists only in the snapshot (REQ-API-107).
	staged, err := h.stagedRead(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if staged != nil {
		if _, found := h.stagedInstrumentOr404(w, staged, instID); !found {
			return
		}
		if sf, found := staged.field(fieldID); !found || sf.InstrumentID != instID {
			errNotFound(w)
			return
		}
	}

	// One edit over a design snapshot. A rename stays a rename here: the staged
	// row keeps its id and changes name, which is what commit reads as "move the
	// stored values with it" rather than a delete plus an add (REQ-VAL-014).
	var edited db.Field
	apply := func(d *stagedDesign) *designError {
		sf, found := d.field(fieldID)
		if !found || sf.InstrumentID != instID {
			return validationf("field %d is not part of the staged design", fieldID)
		}
		next := sf.field(projectID)
		changes := in.apply(&next)
		renamed := in.FieldName != nil && *in.FieldName != sf.FieldName
		if renamed {
			next.FieldName = *in.FieldName
		}
		if len(changes) == 0 && !renamed {
			edited = next // the response reports the field as it stands
			return nil    // an idempotent repeat writes nothing, as on the live path
		}
		// A validation type that names a direct identifier presets the flag the way
		// AddField does, unless the request sets it explicitly.
		if in.DirectIdentifier == nil && !next.DirectIdentifier &&
			validate.PresetDirectIdentifier(next.ValidationType.String) {
			next.DirectIdentifier = true
		}
		if _, derr := h.validateFieldDesign(ctx, &next, fieldID, d.designContext(projectID)); derr != nil {
			return derr
		}
		if _, placed := d.putField(instID, next); !placed {
			return validationf("instrument %d is not part of the staged design", instID)
		}
		edited = next
		return nil
	}
	target, set, breakingAcknowledged, ok := h.structureWrite(w, r, projectID, ack, apply)
	if !ok {
		return
	}
	if target == writeStaged {
		if !h.applyStagedChange(w, r, projectID, set, apply) {
			return
		}
		writeJSON(w, http.StatusOK, newFieldObject(edited))
		return
	}

	inst, err := h.Store.GetInstrument(ctx, instID)
	if err != nil {
		errInternal(w)
		return
	}
	if inst == nil || inst.ProjectID != projectID {
		errNotFound(w)
		return
	}
	old, err := h.Store.GetField(ctx, fieldID)
	if err != nil {
		errInternal(w)
		return
	}
	if old == nil || old.InstrumentID != instID {
		errNotFound(w)
		return
	}
	next := *old
	changes := in.apply(&next)
	var rename string
	if in.FieldName != nil && *in.FieldName != old.FieldName {
		rename = *in.FieldName
		changes["name"] = map[string]any{"old": old.FieldName, "new": rename}
		next.FieldName = rename
	}
	// A validation type that names a direct identifier presets the flag the
	// way AddField does, unless the request sets it explicitly.
	if in.DirectIdentifier == nil && !next.DirectIdentifier &&
		validate.PresetDirectIdentifier(next.ValidationType.String) {
		next.DirectIdentifier = true
		changes["direct_identifier"] = map[string]any{"old": 0, "new": 1}
	}
	calcChanged := next.FieldType == "calculated" && next.Calculation.String != old.Calculation.String
	if len(changes) > 0 {
		design, err := h.loadDesign(ctx, projectID)
		if err != nil {
			errInternal(w)
			return
		}
		refs, derr := h.validateFieldDesign(ctx, &next, fieldID, design)
		if derr != nil {
			writeDesignError(w, derr)
			return
		}
		tx, err := h.Store.DB.BeginTx(ctx, nil)
		if err != nil {
			errInternal(w)
			return
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx,
			`UPDATE fields SET field_name = ?, field_label = ?, field_type = ?,
				section_header = ?, choices = ?, field_note = ?,
				validation_type = ?, validation_format = ?, validation_min = ?, validation_max = ?,
				required = ?, branching_logic = ?, calculation = ?, matrix_group = ?, field_annotation = ?,
				personal_information = ?, direct_identifier = ?
			 WHERE id = ?`,
			next.FieldName, nullStr(next.FieldLabel), next.FieldType,
			nullStr(next.SectionHeader), nullStr(next.Choices), nullStr(next.FieldNote),
			nullStr(next.ValidationType), nullStr(next.ValidationFormat), nullStr(next.ValidationMin), nullStr(next.ValidationMax),
			boolToIntParam(next.Required), nullStr(next.BranchingLogic), nullStr(next.Calculation), nullStr(next.MatrixGroup),
			nullStr(next.FieldAnnotation), boolToIntParam(next.PersonalInformation), boolToIntParam(next.DirectIdentifier), fieldID); err != nil {
			errInternal(w)
			return
		}
		if rename != "" {
			// The stored values and every inbound dependency reference follow
			// the new name atomically (REQ-VAL-014, DEV-VAL-4). A checkbox's
			// choice columns follow too — mapped by the OLD choices, so a code
			// dropped in the same write leaves its orphan row exactly as a
			// dropped radio option does today (REQ-DB-042).
			if _, err := tx.ExecContext(ctx,
				`UPDATE data SET field_name = ? WHERE project_id = ? AND field_name = ?`,
				rename, projectID, old.FieldName); err != nil {
				errInternal(w)
				return
			}
			if old.FieldType == "checkbox" {
				for _, code := range validate.ChoiceCodes(old.Choices.String) {
					if _, err := tx.ExecContext(ctx,
						`UPDATE data SET field_name = ? WHERE project_id = ? AND field_name = ?`,
						db.CheckboxSubName(rename, code), projectID, db.CheckboxSubName(old.FieldName, code)); err != nil {
						errInternal(w)
						return
					}
				}
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE calculated_dependencies SET ref_field_name = ?
				 WHERE project_id = ? AND ref_field_name = ?`,
				rename, projectID, old.FieldName); err != nil {
				errInternal(w)
				return
			}
			if old.FieldType == "checkbox" {
				for _, code := range validate.ChoiceCodes(old.Choices.String) {
					if _, err := tx.ExecContext(ctx,
						`UPDATE calculated_dependencies SET ref_field_name = ?
						 WHERE project_id = ? AND ref_field_name = ?`,
						db.CheckboxSubName(rename, code), projectID, db.CheckboxSubName(old.FieldName, code)); err != nil {
						errInternal(w)
						return
					}
				}
			}
		}
		if calcChanged || rename != "" && next.FieldType == "calculated" {
			if err := putCalcDepsTx(ctx, tx, projectID, fieldID, refs); err != nil {
				errInternal(w)
				return
			}
		}
		if calcChanged {
			if err := h.recomputeCalcField(ctx, tx, u, projectID, inst.Name, next, design.isBox); err != nil {
				errInternal(w)
				return
			}
		}
		if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
			EventType: audit.FieldUpdated, Source: audit.SourceUI,
			UserID: u.ID, Email: u.Email, ProjectID: projectID,
			Details: withBreakingAcknowledgement(map[string]any{
				"instrument": inst.Name, "field": next.FieldName, "changes": changes,
			}, breakingAcknowledged),
		}); err != nil {
			errInternal(w)
			return
		}
		if err := tx.Commit(); err != nil {
			errInternal(w)
			return
		}
		fresh, err := h.Store.GetField(ctx, fieldID)
		if err != nil {
			errInternal(w)
			return
		}
		if fresh != nil {
			next = *fresh
		}
	}
	writeJSON(w, http.StatusOK, newFieldObject(next))
}

// recomputeCalcField evaluates the field's expression for every record of
// the project at each event where its instrument is active, overwriting the
// stored values and auditing each change (§6.3 trigger row 2, ASM-VAL-4). The
// audit entry names where the result is stored — instrument and event — so the
// record history serves it beside the values it was computed from
// (Audit_Logging_Design.md §3.2, REQ-API-079). isBox names the checkbox
// choice columns, whose absence reads as 0 (§6.3, REQ-DB-042).
func (h *Handler) recomputeCalcField(ctx context.Context, tx *sql.Tx, u *db.User, projectID int64, instrument string, f db.Field, isBox func(string) bool) error {
	return h.recomputeCalc(ctx, tx, u, projectID, instrument, f, isBox, true)
}

// recomputeCalc is recomputeCalcField; without firstInstances it recomputes the
// further instances of a repeating instrument only — what a field move changes
// (REQ-API-157), since a first instance reads first instances either way
// (REQ-VAL-045).
func (h *Handler) recomputeCalc(ctx context.Context, tx *sql.Tx, u *db.User, projectID int64, instrument string, f db.Field, isBox func(string) bool, firstInstances bool) error {
	rows, err := tx.QueryContext(ctx,
		`SELECT DISTINCT e.unique_event_name, ie.is_repeating
		 FROM events e JOIN instrument_events ie ON ie.event_id = e.id
		 WHERE ie.instrument_id = ? AND e.project_id = ?`, f.InstrumentID, projectID)
	if err != nil {
		return err
	}
	var activeEvents []string
	repeatingAt := map[string]bool{}
	for rows.Next() {
		var name string
		var repeating int
		if err := rows.Scan(&name, &repeating); err != nil {
			rows.Close()
			return err
		}
		activeEvents = append(activeEvents, name)
		repeatingAt[name] = repeating != 0
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// A further instance of a repeating instrument reads its own instrument's
	// fields at its own event from that instance, everything else from the first
	// instance (REQ-VAL-045); ownNames are the value names of the field's
	// instrument.
	ownNames := map[string]bool{}
	if len(repeatingAt) > 0 {
		// Read in the caller's transaction: a field move (REQ-API-157) changes
		// the instrument's fields inside it.
		siblings, err := tx.QueryContext(ctx,
			`SELECT field_name, field_type, choices FROM fields WHERE project_id = ? AND instrument_id = ?`,
			projectID, f.InstrumentID)
		if err != nil {
			return err
		}
		for siblings.Next() {
			var name, fieldType string
			var choices sql.NullString
			if err := siblings.Scan(&name, &fieldType, &choices); err != nil {
				siblings.Close()
				return err
			}
			for _, stored := range storedNames(name, fieldType, choices) {
				ownNames[stored] = true
			}
		}
		siblings.Close()
		if err := siblings.Err(); err != nil {
			return err
		}
	}
	recRows, err := tx.QueryContext(ctx,
		`SELECT record_id FROM record_entities WHERE project_id = ?`, projectID)
	if err != nil {
		return err
	}
	var records []string
	for recRows.Next() {
		var id string
		if err := recRows.Scan(&id); err != nil {
			recRows.Close()
			return err
		}
		records = append(records, id)
	}
	recRows.Close()
	if err := recRows.Err(); err != nil {
		return err
	}
	for _, recordID := range records {
		vals, err := loadRecordValues(ctx, tx, projectID, recordID)
		if err != nil {
			return err
		}
		if err := h.recomputeFurtherInstances(ctx, tx, u, projectID, recordID, instrument, f, isBox,
			vals, ownNames, repeatingAt); err != nil {
			return err
		}
		if !firstInstances {
			continue
		}
		for _, eventName := range activeEvents {
			value, _, err := validate.EvalCalc(f.Calculation.String, validate.UncheckedAsZero(func(ref validate.Ref) (string, bool) {
				v, ok := vals[ref.Event+"|"+ref.Field]
				return v, ok && v != ""
			}, isBox))
			if err != nil {
				return err
			}
			oldVal := vals[eventName+"|"+f.FieldName]
			if oldVal == value {
				continue
			}
			if err := upsertDataValueTx(ctx, tx, h.Store.Dialect, projectID, recordID, eventName, f.FieldName, value); err != nil {
				return err
			}
			if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
				EventType: audit.CalculatedRecomputed, Source: audit.SourceUI,
				UserID: u.ID, Email: u.Email, ProjectID: projectID, TargetRecord: recordID,
				Details: map[string]any{
					"record_id": recordID, "field": f.FieldName,
					"instrument": instrument, "event": eventName,
					"old": oldVal, "new": value,
					"trigger_field": nil, "trigger_event": nil,
				},
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// recomputeFurtherInstances is recomputeCalcField for the instances 2, 3, … of
// a repeating instrument (REQ-VAL-045): each instance stored at a repeating
// event is evaluated on its own, reading its instrument's fields at that event
// from the instance and every other reference from the first instance (vals).
// Instances at a pair that no longer repeats are hidden and left as they are
// (REQ-DB-048).
func (h *Handler) recomputeFurtherInstances(ctx context.Context, tx *sql.Tx, u *db.User, projectID int64,
	recordID, instrument string, f db.Field, isBox func(string) bool,
	vals map[string]string, ownNames map[string]bool, repeatingAt map[string]bool) error {
	repeats := false
	for _, r := range repeatingAt {
		repeats = repeats || r
	}
	if !repeats {
		return nil
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT unique_event_name, repeating_instance_number, field_name, value FROM data
		 WHERE project_id = ? AND record_id = ? AND repeating_instrument = ? AND repeating_instance_number > 1`,
		projectID, recordID, instrument)
	if err != nil {
		return err
	}
	type slot struct {
		event    string
		instance int
	}
	instances := map[slot]map[string]string{}
	var order []slot
	for rows.Next() {
		var ev, fld, val string
		var n int
		if err := rows.Scan(&ev, &n, &fld, &val); err != nil {
			rows.Close()
			return err
		}
		if !repeatingAt[ev] {
			continue
		}
		k := slot{ev, n}
		if instances[k] == nil {
			instances[k] = map[string]string{}
			order = append(order, k)
		}
		instances[k][fld] = val
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].event != order[j].event {
			return order[i].event < order[j].event
		}
		return order[i].instance < order[j].instance
	})
	for _, k := range order {
		own := instances[k]
		value, _, err := validate.EvalCalc(f.Calculation.String, validate.UncheckedAsZero(func(ref validate.Ref) (string, bool) {
			v, ok := vals[ref.Event+"|"+ref.Field]
			if ref.Event == k.event && ownNames[ref.Field] {
				v, ok = own[ref.Field]
			}
			return v, ok && v != ""
		}, isBox))
		if err != nil {
			return err
		}
		oldVal := own[f.FieldName]
		if oldVal == value {
			continue
		}
		dv := &db.DataValue{ProjectID: projectID, RecordID: recordID, UniqueEventName: k.event,
			RepeatingInstrument: instrument, RepeatingInstanceNumber: k.instance, FieldName: f.FieldName, Value: value}
		if err := h.Store.UpsertDataValueTx(ctx, tx, dv); err != nil {
			return err
		}
		if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
			EventType: audit.CalculatedRecomputed, Source: audit.SourceUI,
			UserID: u.ID, Email: u.Email, ProjectID: projectID, TargetRecord: recordID,
			Details: map[string]any{
				"record_id": recordID, "field": f.FieldName,
				"instrument": instrument, "event": k.event, "instance": k.instance,
				"old": oldVal, "new": value,
				"trigger_field": nil, "trigger_event": nil,
			},
		}); err != nil {
			return err
		}
	}
	return nil
}

// loadRecordValues loads one record's first-instance values keyed by
// "event|field" for expression resolution (REQ-DB-048).
func loadRecordValues(ctx context.Context, tx *sql.Tx, projectID int64, recordID string) (map[string]string, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT unique_event_name, field_name, value FROM data
		 WHERE project_id = ? AND record_id = ? AND repeating_instrument = ''`,
		projectID, recordID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var ev, fld, val string
		if err := rows.Scan(&ev, &fld, &val); err != nil {
			return nil, err
		}
		out[ev+"|"+fld] = val
	}
	return out, rows.Err()
}

// upsertDataValueTx writes one EAV value inside the caller's transaction;
// the conflict clause is dialect-specific (mirrors db.UpsertDataValue).
func upsertDataValueTx(ctx context.Context, tx *sql.Tx, dialect db.Dialect, projectID int64, recordID, event, field, value string) error {
	q := `INSERT INTO data (project_id, record_id, unique_event_name,
		repeating_instrument, repeating_instance_number, field_name, value)
		VALUES (?, ?, ?, '', 1, ?, ?)`
	if dialect == db.DialectMariaDB {
		q += ` ON DUPLICATE KEY UPDATE value = ?`
	} else {
		q += ` ON CONFLICT (project_id, record_id, unique_event_name,
			repeating_instrument, repeating_instance_number, field_name)
		 DO UPDATE SET value = ?`
	}
	_, err := tx.ExecContext(ctx, q, projectID, recordID, event, field, value, value)
	return err
}

// deleteField removes a field and its stored values (DEV-API-5). A field
// referenced by an active expression → 409 (§6.2 invariant). project_admin.
func (h *Handler) deleteField(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireProjectAdmin(w, r, lv) {
		return
	}
	instID, ok := pathObjectID(r, "iid")
	if !ok {
		errBadRequest(w, "invalid instrument id")
		return
	}
	fieldID, ok := pathObjectID(r, "fid")
	if !ok {
		errBadRequest(w, "invalid field id")
		return
	}
	ctx := r.Context()

	// A DELETE carries the acknowledgement in its body (§4.21 spells the retry out
	// as the same call returning with acknowledge_breaking): deleting a field is
	// breaking by construction, so without a way to acknowledge it an
	// analysis-mode project could never drop a field at all.
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}

	// While a set is open the field may be a staged one, and removing it edits the
	// snapshot — its stored values stay where they are until commit (REQ-API-107).
	staged, err := h.stagedRead(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if staged != nil {
		if _, found := h.stagedInstrumentOr404(w, staged, instID); !found {
			return
		}
		if sf, found := staged.field(fieldID); !found || sf.InstrumentID != instID {
			errNotFound(w)
			return
		}
	}

	apply := func(d *stagedDesign) *designError {
		sf, found := d.field(fieldID)
		if !found || sf.InstrumentID != instID {
			return validationf("field %d is not part of the staged design", fieldID)
		}
		// The expression guard reads the design that is about to become active, so a
		// staged expression still naming this field blocks the removal (§6.2).
		for _, name := range storedNames(sf.FieldName, sf.FieldType, sf.Choices) {
			if referenced, err := designReferencesField(d, name); err != nil {
				return &designError{status: http.StatusInternalServerError, msg: "internal"}
			} else if referenced {
				return conflictf("field is referenced by an active expression; update the expression first")
			}
		}
		d.deleteField(fieldID)
		return nil
	}
	target, set, breakingAcknowledged, ok := h.structureWrite(w, r, projectID, acknowledgeFrom(supplied), apply)
	if !ok {
		return
	}
	if target == writeStaged {
		if !h.applyStagedChange(w, r, projectID, set, apply) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	inst, err := h.Store.GetInstrument(ctx, instID)
	if err != nil {
		errInternal(w)
		return
	}
	if inst == nil || inst.ProjectID != projectID {
		errNotFound(w)
		return
	}
	f, err := h.Store.GetField(ctx, fieldID)
	if err != nil {
		errInternal(w)
		return
	}
	if f == nil || f.InstrumentID != instID {
		errNotFound(w)
		return
	}
	// A checkbox stays while an expression reads any of its boxes (REQ-DB-042).
	for _, name := range storedNames(f.FieldName, f.FieldType, f.Choices) {
		referenced, err := h.fieldReferencedByExpressions(ctx, projectID, name)
		if err != nil {
			errInternal(w)
			return
		}
		if referenced {
			errConflict(w, "field is referenced by an active expression; update the expression first")
			return
		}
	}
	tx, err := h.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		errInternal(w)
		return
	}
	defer tx.Rollback()
	// A checkbox's values live under its derived choice columns (REQ-DB-042);
	// they leave with the field exactly as the parent-named rows do.
	var removed int64
	for _, name := range storedNames(f.FieldName, f.FieldType, f.Choices) {
		var n int64
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM data WHERE project_id = ? AND field_name = ?`,
			projectID, name).Scan(&n); err != nil {
			errInternal(w)
			return
		}
		removed += n
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM data WHERE project_id = ? AND field_name = ?`,
			projectID, name); err != nil {
			errInternal(w)
			return
		}
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM calculated_dependencies WHERE project_id = ? AND calculated_field_id = ?`,
		projectID, fieldID); err != nil {
		errInternal(w)
		return
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM fields WHERE id = ?`, fieldID); err != nil {
		errInternal(w)
		return
	}
	if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
		EventType: audit.FieldDeleted, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, ProjectID: projectID,
		Details: withBreakingAcknowledgement(map[string]any{
			"instrument": inst.Name, "field": f.FieldName, "values_removed": removed,
		}, breakingAcknowledged),
	}); err != nil {
		errInternal(w)
		return
	}
	if err := tx.Commit(); err != nil {
		errInternal(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// fieldReferencedByExpressions reports whether any stored calculated or
// branching expression names the field. Stored expressions were validated
// at write time; a parse failure is skipped (it cannot name anything).
func (h *Handler) fieldReferencedByExpressions(ctx context.Context, projectID int64, fieldName string) (bool, error) {
	fields, err := h.Store.ListFields(ctx, projectID)
	if err != nil {
		return false, err
	}
	instruments, err := h.Store.ListInstruments(ctx, projectID)
	if err != nil {
		return false, err
	}
	namesRef := func(expr string) bool {
		refs, err := validate.ParseCalcExpression(expr)
		if err == nil {
			for _, r := range refs {
				if r.Field == fieldName {
					return true
				}
			}
			return false
		}
		brefs, berr := validate.ParseBranchingRefs(expr)
		if berr == nil {
			for _, r := range brefs {
				if r.Field == fieldName {
					return true
				}
			}
		}
		return false
	}
	for _, f := range fields {
		if f.Calculation.String != "" && namesRef(f.Calculation.String) {
			return true, nil
		}
		if f.BranchingLogic.String != "" && namesRef(f.BranchingLogic.String) {
			return true, nil
		}
	}
	for _, i := range instruments {
		if i.BranchingLogic.String != "" && namesRef(i.BranchingLogic.String) {
			return true, nil
		}
	}
	return false, nil
}

// orderFields writes the full field order of one instrument; the GD-8
// identifier invariant must survive. project_admin.
func (h *Handler) orderFields(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireProjectAdmin(w, r, lv) {
		return
	}
	instID, ok := pathObjectID(r, "iid")
	if !ok {
		errBadRequest(w, "invalid instrument id")
		return
	}
	ctx := r.Context()
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, "order", "acknowledge_breaking") {
		return
	}
	var body struct {
		Order []int64 `json:"order"`
	}
	raw, _ := json.Marshal(supplied)
	if err := json.Unmarshal(raw, &body); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}

	// While a set is open the instrument and its fields may both be staged, so the
	// order lands on the snapshot (REQ-API-107).
	staged, err := h.stagedRead(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if staged != nil {
		if _, found := h.stagedInstrumentOr404(w, staged, instID); !found {
			return
		}
	}

	apply := func(d *stagedDesign) *designError {
		if !d.orderFields(instID, body.Order) {
			return validationf("order must list every field of the instrument exactly once")
		}
		return nil
	}
	target, set, breakingAcknowledged, ok := h.structureWrite(w, r, projectID, acknowledgeFrom(supplied), apply)
	if !ok {
		return
	}
	if target == writeStaged {
		// GD-8 is about stored records, so the live check applies unchanged — and it
		// applies when the instrument being ordered is itself staged.
		if len(body.Order) > 0 {
			if bad, err := h.gd8Violation(ctx, projectID, set.firstFieldID()); err != nil {
				errInternal(w)
				return
			} else if bad {
				errBadRequest(w, "reordering would move the record identifier field (GD-8)")
				return
			}
		}
		if !h.applyStagedChange(w, r, projectID, set, apply) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}

	inst, err := h.Store.GetInstrument(ctx, instID)
	if err != nil {
		errInternal(w)
		return
	}
	if inst == nil || inst.ProjectID != projectID {
		errNotFound(w)
		return
	}
	fields, err := h.Store.ListFieldsByInstrument(ctx, projectID, instID)
	if err != nil {
		errInternal(w)
		return
	}
	member := map[int64]db.Field{}
	for _, f := range fields {
		member[f.ID] = f
	}
	seen := map[int64]bool{}
	for _, id := range body.Order {
		if _, ok := member[id]; !ok || seen[id] {
			errBadRequest(w, "order must list every field of the instrument exactly once")
			return
		}
		seen[id] = true
	}
	if len(body.Order) != len(fields) {
		errBadRequest(w, "order must list every field of the instrument exactly once")
		return
	}
	// Compare the identifier after reordering fields anywhere in the design.
	design, err := h.stagedDesignOf(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if !design.orderFields(instID, body.Order) {
		errBadRequest(w, "order must list every field of the instrument exactly once")
		return
	}
	if len(body.Order) > 0 {
		if bad, err := h.gd8Violation(ctx, projectID, design.firstFieldID()); err != nil {
			errInternal(w)
			return
		} else if bad {
			errBadRequest(w, "reordering would move the record identifier field (GD-8)")
			return
		}
	}
	names := make([]string, 0, len(body.Order))
	tx, err := h.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		errInternal(w)
		return
	}
	defer tx.Rollback()
	// Two-phase write: fields carry UNIQUE(project_id, instrument_id,
	// position), so intermediate positions are parked negative first.
	for i, id := range body.Order {
		if _, err := tx.ExecContext(ctx, `UPDATE fields SET position = ? WHERE id = ?`, -(i + 1), id); err != nil {
			errInternal(w)
			return
		}
	}
	for i, id := range body.Order {
		if _, err := tx.ExecContext(ctx, `UPDATE fields SET position = ? WHERE id = ?`, i+1, id); err != nil {
			errInternal(w)
			return
		}
		names = append(names, member[id].FieldName)
	}
	if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
		EventType: audit.FieldReordered, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, ProjectID: projectID,
		Details: withBreakingAcknowledgement(map[string]any{"instrument": inst.Name, "order": names}, breakingAcknowledged),
	}); err != nil {
		errInternal(w)
		return
	}
	if err := tx.Commit(); err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- validation types (§4.11, REQ-API-104) ---

// builtinTypeObjects are the four built-in structured types with their §4
// grammars; date and datetime have no single pattern (the format is per
// field), so their advisory regex is empty.
var builtinTypeObjects = []db.ValidationType{
	{Name: "integer", Regex: `^-?[0-9]+$`, Builtin: true},
	{Name: "floating point", Regex: `^[+-]?[0-9]+(\.[0-9]+)?$`, Builtin: true},
	{Name: "date", Regex: "", Builtin: true},
	{Name: "datetime", Regex: "", Builtin: true},
}

type validationTypeObject struct {
	Name    string `json:"name"`
	Regex   string `json:"regex"`
	Builtin bool   `json:"builtin"`
}

// validationTypes lists the assignable types for the designer — any
// authenticated user, read-only (REQ-API-104).
func (h *Handler) validationTypes(w http.ResponseWriter, r *http.Request) {
	if _, ok := actor(r); !ok {
		errForbidden(w)
		return
	}
	rows, err := h.Store.ListValidationTypes(r.Context())
	if err != nil {
		errInternal(w)
		return
	}
	out := make([]validationTypeObject, 0, len(builtinTypeObjects)+len(rows))
	seen := map[string]bool{}
	for _, t := range builtinTypeObjects {
		seen[t.Name] = true
		out = append(out, validationTypeObject{Name: t.Name, Regex: t.Regex, Builtin: true})
	}
	for _, t := range rows {
		if seen[t.Name] {
			continue // a registry row may never shadow a built-in (§4.2)
		}
		seen[t.Name] = true
		out = append(out, validationTypeObject{Name: t.Name, Regex: t.Regex, Builtin: t.Builtin})
	}
	writeJSON(w, http.StatusOK, out)
}

// --- design-time test action (§4.11, REQ-API-096) ---

// testField evaluates a calculated field's expression (or a supplied draft)
// against one record and returns the value with explicit problem flags
// (§6.4). It stores nothing. project_admin + record visibility (REQ-AUTH-045).
func (h *Handler) testField(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireProjectAdmin(w, r, lv) {
		return
	}
	fieldID, ok := pathObjectID(r, "fid")
	if !ok {
		errBadRequest(w, "invalid field id")
		return
	}
	recordID := r.PathValue("record")
	ctx := r.Context()
	f, err := h.Store.GetField(ctx, fieldID)
	if err != nil {
		errInternal(w)
		return
	}
	if f == nil || f.ProjectID != projectID {
		errNotFound(w)
		return
	}
	if f.FieldType != "calculated" {
		errBadRequest(w, "field is not a calculated field")
		return
	}
	visible, err := authz.RecordVisible(ctx, h.Store, u, projectID, recordID)
	if err != nil {
		errInternal(w)
		return
	}
	if !visible {
		errForbidden(w)
		return
	}
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, "expression") {
		return
	}
	expr := f.Calculation.String
	if raw, present := supplied["expression"]; present {
		if err := json.Unmarshal(raw, &expr); err != nil || expr == "" {
			errBadRequest(w, "expression must be a non-empty string")
			return
		}
	}
	// Draft expressions are checked like stored ones before evaluation.
	d, err := h.loadDesign(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if _, derr := d.validateCalc(expr, f.ID); derr != nil {
		writeDesignError(w, derr)
		return
	}
	vals, err := loadRecordValuesRead(ctx, h.Store.DB, projectID, recordID)
	if err != nil {
		errInternal(w)
		return
	}
	value, problems, err := validate.EvalCalc(expr, validate.UncheckedAsZero(func(ref validate.Ref) (string, bool) {
		v, ok := vals[ref.Event+"|"+ref.Field]
		return v, ok && v != ""
	}, d.isBox))
	if err != nil {
		errValidation(w, "expression is not well-formed: "+err.Error())
		return
	}
	out := struct {
		Value    string `json:"value"`
		Problems []struct {
			Operand string `json:"operand"`
			Problem string `json:"problem"`
		} `json:"problems"`
	}{Value: value, Problems: []struct {
		Operand string `json:"operand"`
		Problem string `json:"problem"`
	}{}}
	for _, p := range problems {
		out.Problems = append(out.Problems, struct {
			Operand string `json:"operand"`
			Problem string `json:"problem"`
		}{Operand: p.Operand, Problem: string(p.Problem)})
	}
	writeJSON(w, http.StatusOK, out)
}

// loadRecordValuesRead is the non-transactional twin of loadRecordValues.
func loadRecordValuesRead(ctx context.Context, sqlDB *sql.DB, projectID int64, recordID string) (map[string]string, error) {
	rows, err := sqlDB.QueryContext(ctx,
		`SELECT unique_event_name, field_name, value FROM data
		 WHERE project_id = ? AND record_id = ? AND repeating_instrument = ''`,
		projectID, recordID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var ev, fld, val string
		if err := rows.Scan(&ev, &fld, &val); err != nil {
			return nil, err
		}
		out[ev+"|"+fld] = val
	}
	return out, rows.Err()
}

// --- instrument–event mapping (§4.12) ---

type armMappingObject struct {
	ArmNum  int                 `json:"arm_num"`
	Mapping map[string][]string `json:"mapping"`
}

// getMapping returns the instrument × event matrix per arm (checked state,
// REQ-DB-012). Data access ≥ read_only.
func (h *Handler) getMapping(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireRead(w, u, lv) {
		return
	}
	ctx := r.Context()
	if staged, err := h.stagedRead(ctx, projectID); err != nil {
		errInternal(w)
		return
	} else if staged != nil {
		writeJSON(w, http.StatusOK, staged.mappingObjects())
		return
	}
	arms, eventsByArm, err := h.CanonicalEvents(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	instruments, err := h.Store.ListInstruments(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	pairs, err := h.Store.ListInstrumentEvents(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	checked := map[[2]int64]bool{}
	for _, p := range pairs {
		checked[[2]int64{p.InstrumentID, p.EventID}] = true
	}
	// Event ids per arm in canonical order.
	eventIDsByArm := map[int][]struct {
		id     int64
		unique string
	}{}
	for _, a := range arms {
		for _, e := range eventsByArm[a.ArmNum] {
			eventIDsByArm[a.ArmNum] = append(eventIDsByArm[a.ArmNum], struct {
				id     int64
				unique string
			}{e.ID, e.UniqueEventName})
		}
	}
	out := make([]armMappingObject, 0, len(arms))
	for _, a := range arms {
		mapping := make(map[string][]string, len(instruments))
		for _, i := range instruments {
			list := []string{}
			for _, e := range eventIDsByArm[a.ArmNum] {
				if checked[[2]int64{i.ID, e.id}] {
					list = append(list, e.unique)
				}
			}
			mapping[i.Name] = list
		}
		out = append(out, armMappingObject{ArmNum: a.ArmNum, Mapping: mapping})
	}
	writeJSON(w, http.StatusOK, out)
}

// putMapping replaces one arm's instrument–event matrix (idempotent). An
// unknown instrument or event name → 400 invalid_request. project_admin.
func (h *Handler) putMapping(w http.ResponseWriter, r *http.Request) {
	u, lv, projectID, ok := h.structureAccess(w, r)
	if !ok || !h.requireProjectAdmin(w, r, lv) {
		return
	}
	ctx := r.Context()
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, "arm_num", "mapping", "acknowledge_breaking") {
		return
	}
	var body struct {
		ArmNum  *int                `json:"arm_num"`
		Mapping map[string][]string `json:"mapping"`
	}
	raw, _ := json.Marshal(supplied)
	if err := json.Unmarshal(raw, &body); err != nil || body.ArmNum == nil {
		errBadRequest(w, "arm_num and mapping are required")
		return
	}

	// The same replace over a design snapshot: while a set is open the matrix names
	// the staged instruments and events, which may have no live row yet. Unknown
	// names are rejected here — the mutator would drop them silently, and a matrix
	// that quietly lost a row would commit as a partial answer (REQ-API-073).
	apply := func(d *stagedDesign) *designError {
		sa, found := d.arm(*body.ArmNum)
		if !found {
			return validationf("unknown arm number")
		}
		for name, eventNames := range body.Mapping {
			if _, ok := d.instrumentByName(name); !ok {
				return validationf("unknown instrument name: %s", name)
			}
			for _, evName := range eventNames {
				if _, ok := eventInArm(*sa, evName); !ok {
					return validationf("unknown event name for arm %d: %s", *body.ArmNum, evName)
				}
			}
		}
		d.setMappingForArm(*body.ArmNum, body.Mapping)
		return nil
	}
	target, set, breakingAcknowledged, ok := h.structureWrite(w, r, projectID, acknowledgeFrom(supplied), apply)
	if !ok {
		return
	}
	if target == writeStaged {
		if !h.applyStagedChange(w, r, projectID, set, apply) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}

	arm, err := h.Store.GetArmByNum(ctx, projectID, *body.ArmNum)
	if err != nil {
		errInternal(w)
		return
	}
	if arm == nil {
		errBadRequest(w, "unknown arm number")
		return
	}
	instruments, err := h.Store.ListInstruments(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	byName := map[string]int64{}
	for _, i := range instruments {
		byName[i.Name] = i.ID
	}
	events, err := h.Store.ListEventsByArm(ctx, projectID, arm.ID)
	if err != nil {
		errInternal(w)
		return
	}
	armEvent := map[string]db.Event{}
	for _, e := range events {
		armEvent[e.UniqueEventName] = e
	}
	var pairs []db.InstrumentEvent
	for name, eventNames := range body.Mapping {
		instID, ok := byName[name]
		if !ok {
			errBadRequest(w, "unknown instrument name: "+name)
			return
		}
		for _, evName := range eventNames {
			ev, ok := armEvent[evName]
			if !ok {
				errBadRequest(w, "unknown event name for arm "+strconv.Itoa(arm.ArmNum)+": "+evName)
				return
			}
			pairs = append(pairs, db.InstrumentEvent{InstrumentID: instID, EventID: ev.ID})
		}
	}
	oldPairs, err := h.Store.ListInstrumentEvents(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	// Audit the changed instruments with their full per-arm checked state
	// (1/0 over the arm's events), §3.3 mapping_updated shape. Computed before the
	// write so the entry describes the change the transaction below applies.
	oldSet := map[[2]int64]bool{}
	newSet := map[[2]int64]bool{}
	for _, p := range oldPairs {
		oldSet[[2]int64{p.InstrumentID, p.EventID}] = true
	}
	for _, p := range pairs {
		newSet[[2]int64{p.InstrumentID, p.EventID}] = true
	}
	pairsAudit := map[string]map[string]int{}
	for name, id := range byName {
		changed := false
		state := map[string]int{}
		for _, e := range events {
			was, now := oldSet[[2]int64{id, e.ID}], newSet[[2]int64{id, e.ID}]
			if was != now {
				changed = true
			}
			v := 0
			if now {
				v = 1
			}
			state[e.UniqueEventName] = v
		}
		if changed {
			pairsAudit[name] = state
		}
	}
	if err := h.auditTxStructure(ctx, func(tx *sql.Tx) error {
		return h.Store.SetInstrumentEventsForArmTx(ctx, tx, projectID, arm.ID, pairs)
	}, audit.Entry{
		EventType: audit.MappingUpdated, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, ProjectID: projectID,
		Details: withBreakingAcknowledgement(map[string]any{
			"arm_num": arm.ArmNum, "pairs": pairsAudit,
		}, breakingAcknowledged),
	}); err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
