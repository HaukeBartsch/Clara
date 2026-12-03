package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"

	"csms/api/internal/audit"
	"csms/api/internal/db"
)

// registerMembers mounts §4.6: the member listing and the single mutation
// point for membership (REQ-API-053…055), the record of a just-issued token
// being shown (REQ-API-160), plus the self-service token fetch (REQ-API-102),
// and the account page's own memberships and audited token reveal
// (REQ-API-161/162). The three administrative endpoints require is_admin; the
// self-service ones require only that the acting user is the member.
func (h *Handler) registerMembers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/projects/{id}/users", h.listMembers)
	mux.HandleFunc("PUT /api/v1/projects/{id}/users/{uid}", h.putMember)
	mux.HandleFunc("POST /api/v1/projects/{id}/users/{uid}/token-viewed", h.tokenViewed)
	mux.HandleFunc("GET /api/v1/projects/{id}/users/{uid}/token", h.fetchOwnToken)
	mux.HandleFunc("GET /api/v1/users/me/projects", h.listMyMemberships)
	mux.HandleFunc("POST /api/v1/users/me/projects/{id}/token-reveal", h.revealOwnToken)
}

// --- member objects (§4.6) ---

// memberObject is the list representation: token_present reports existence
// without revealing the value (REQ-API-005); role is null for a role-less
// member, who then holds full permissions (REQ-AUTH-022).
//
// groups and active_group_id carry the member's data access groups (REQ-API-141)
// in the same vocabulary as the REQ-API-089 body, so the members page renders a
// row from this read and posts it back to that endpoint after one toggle rather
// than rebuilding a second shape. An empty list is `[]`, never null: "holds no
// group" is a value, not an absent field (REQ-AUTH-044).
type memberObject struct {
	UserID        int64   `json:"user_id"`
	Username      string  `json:"username"`
	Email         *string `json:"email"` // null without an address
	DisplayName   string  `json:"display_name"`
	Role          *string `json:"role"`
	TokenPresent  bool    `json:"token_present"`
	Enabled       bool    `json:"enabled"`
	Groups        []int64 `json:"groups"`
	ActiveGroupID *int64  `json:"active_group_id"`
}

// memberWithToken is the add/rotation response — the only place the token
// value appears (REQ-API-055); never logged, never in audit details.
type memberWithToken struct {
	UserID      int64   `json:"user_id"`
	Username    string  `json:"username"`
	Email       *string `json:"email"` // null without an address
	DisplayName string  `json:"display_name"`
	Role        *string `json:"role"`
	Token       string  `json:"token"`
}

// roleName resolves a role id to its name (nil = role-less).
func roleName(roles map[int64]string, roleID sql.NullInt64) *string {
	if !roleID.Valid {
		return nil
	}
	if n, ok := roles[roleID.Int64]; ok {
		return &n
	}
	return nil
}

// projectRoles maps the project's role ids to names for member listings.
func (h *Handler) projectRoles(ctx context.Context, projectID int64) (map[int64]string, error) {
	roles, err := h.Store.ListRoles(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]string, len(roles))
	for _, r := range roles {
		out[r.ID] = r.RoleName
	}
	return out, nil
}

// --- GET /api/v1/projects/{id}/users (REQ-API-053) ---

// listMembers returns the project's members. is_admin only.
func (h *Handler) listMembers(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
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
	assignments, err := h.Store.ListAssignments(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	roles, err := h.projectRoles(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	// One read for every member's groups (REQ-API-141): the listing costs a query
	// per page, not per row.
	memberships, err := h.Store.ListDAGMembershipsByProject(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	groups := dagGroupsByAssignment(memberships)
	out := make([]memberObject, 0, len(assignments))
	for _, a := range assignments {
		u, err := h.Store.GetUser(ctx, a.UserID)
		if err != nil {
			errInternal(w)
			return
		}
		if u == nil { // dangling membership — never happens under FK integrity
			continue
		}
		set, held := groups[a.ID]
		if !held {
			// A member with no group is `[]` plus a null active group, not an absent
			// field: "no group" means they see every record of the project (GD-10).
			set = memberGroupSet{groups: []int64{}}
		}
		out = append(out, memberObject{
			UserID: u.ID, Username: u.Username, Email: optionalEmail(u.Email), DisplayName: u.DisplayName,
			Role: roleName(roles, a.RoleID), TokenPresent: a.Token != "",
			Enabled: u.Enabled,
			Groups:  set.groups, ActiveGroupID: set.activeGroupID,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// memberGroupSet is one member's data access groups as §4.6 reports them
// (REQ-API-141): the group ids they hold and which of them is active.
type memberGroupSet struct {
	groups        []int64
	activeGroupID *int64
}

// dagGroupsByAssignment indexes a project's memberships by assignment id, from the
// single project-wide read of REQ-API-141. Rows arrive ordered by assignment then
// group, so each member's ids keep that order without a second sort.
func dagGroupsByAssignment(memberships []db.DagMembership) map[int64]memberGroupSet {
	out := make(map[int64]memberGroupSet, len(memberships))
	for _, m := range memberships {
		set, seen := out[m.AssignmentID]
		if !seen {
			set = memberGroupSet{groups: []int64{}}
		}
		set.groups = append(set.groups, m.GroupID)
		if m.IsActive {
			active := m.GroupID
			set.activeGroupID = &active
		}
		out[m.AssignmentID] = set
	}
	return out
}

// --- PUT /api/v1/projects/{id}/users/{uid} (REQ-API-054/055) ---

// memberRequest is the §4.6 single mutation point: at most one of role
// (null or omitted = role-less), rotate_token, adopt_token, remove — a bare
// body adds or keeps a role-less member.
type memberRequest struct {
	Role        *json.RawMessage `json:"role"`
	RotateToken bool             `json:"rotate_token"`
	AdoptToken  *string          `json:"adopt_token"`
	Remove      bool             `json:"remove"`
}

// memberMutations are the attributes of which a body carries at most one.
var memberMutations = []string{"role", "rotate_token", "adopt_token", "remove"}

// redcapToken is the one form an adopted token may take (REQ-AUTH-090): REDCap's
// 32 upper-case hexadecimal characters, 128 bits like the UUIDs CLARA issues.
var redcapToken = regexp.MustCompile(`^[0-9A-F]{32}$`)

// putMember is the single mutation point for membership (REQ-API-054):
// add (201 + new token), role change (200), token rotation (200 + new
// token), token adoption (200, no token), removal (200). is_admin only.
func (h *Handler) putMember(w http.ResponseWriter, r *http.Request) {
	actorUser, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	projectID, ok := pathID(r, "id")
	if !ok {
		errBadRequest(w, "invalid project id")
		return
	}
	userID, ok := pathID(r, "uid")
	if !ok {
		errBadRequest(w, "invalid user id")
		return
	}

	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, memberMutations...) {
		return
	}
	var body memberRequest
	raw, _ := json.Marshal(supplied)
	if err := json.Unmarshal(raw, &body); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	// The mutations are mutually exclusive; a bare body is the role mutation
	// with a null role (omitted = role-less, REQ-AUTH-022).
	actions := 0
	for _, k := range memberMutations {
		if _, present := supplied[k]; present {
			actions++
		}
	}
	if actions > 1 {
		errBadRequest(w, `"role", "rotate_token", "adopt_token" and "remove" are mutually exclusive`)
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
	target, err := h.Store.GetUser(ctx, userID)
	if err != nil {
		errInternal(w)
		return
	}
	if target == nil {
		errNotFound(w)
		return
	}

	switch {
	case body.Remove:
		h.removeMember(w, ctx, actorUser, projectID, target)
	case body.RotateToken:
		h.rotateMemberToken(w, ctx, actorUser, projectID, target)
	case supplied["adopt_token"] != nil:
		h.adoptMemberToken(w, ctx, actorUser, projectID, target, body.AdoptToken)
	default:
		h.addOrChangeRole(w, ctx, actorUser, projectID, target, supplied["role"])
	}
}

// auditMember writes one §3.4 administration entry for a membership change;
// the token value never enters details (REQ-API-005).
func (h *Handler) auditMember(ctx context.Context, actorUser *db.User, projectID int64, eventType string, details map[string]any) error {
	return h.Audit.Insert(ctx, audit.Entry{
		EventType: eventType, Source: audit.SourceUI,
		UserID: actorUser.ID, Email: actorUser.Email, ProjectID: projectID,
		Details: details,
	})
}

// removeMember deletes the membership; its token is invalid immediately
// (REQ-API-055, REQ-AUTH-030). Idempotent: removing a non-member is a 200
// no-op without audit entries (REQ-API-042).
func (h *Handler) removeMember(w http.ResponseWriter, ctx context.Context, actorUser *db.User, projectID int64, target *db.User) {
	a, err := h.Store.GetAssignment(ctx, target.ID, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if a == nil {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}
	if err := h.Store.RemoveAssignment(ctx, target.ID, projectID); err != nil {
		errInternal(w)
		return
	}
	if err := h.auditMember(ctx, actorUser, projectID, audit.MembershipChanged, map[string]any{
		"member_username": target.Username, "member_email": nullableEmail(target.Email), "action": "remove", "role": nil,
	}); err != nil {
		errInternal(w)
		return
	}
	if err := h.auditMember(ctx, actorUser, projectID, audit.TokenRevoked, map[string]any{
		"member_username": target.Username, "member_email": nullableEmail(target.Email), "reason": "member_removed",
	}); err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// rotateMemberToken replaces the member's token; the previous one is invalid
// immediately (REQ-AUTH-030, REQ-API-055). The new value is returned once.
func (h *Handler) rotateMemberToken(w http.ResponseWriter, ctx context.Context, actorUser *db.User, projectID int64, target *db.User) {
	a, err := h.Store.GetAssignment(ctx, target.ID, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if a == nil {
		errNotFound(w)
		return
	}
	token, err := h.Store.RotateAssignmentToken(ctx, target.ID, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if err := h.auditMember(ctx, actorUser, projectID, audit.TokenRotated, map[string]any{
		"member_username": target.Username, "member_email": nullableEmail(target.Email),
	}); err != nil {
		errInternal(w)
		return
	}
	roles, err := h.projectRoles(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusOK, memberWithToken{
		UserID: target.ID, Username: target.Username, Email: optionalEmail(target.Email), DisplayName: target.DisplayName,
		Role: roleName(roles, a.RoleID), Token: token,
	})
}

// adoptMemberToken sets the member's token to an existing REDCap token value so
// a client that has it hard-coded keeps working (REQ-AUTH-090, DEV-AUTH-20). The
// previous token is invalid immediately, as on a rotation. The value is the
// caller's own, so it is not returned, and it never enters the audit details or a
// log: the answer is the member object, as for a role change.
func (h *Handler) adoptMemberToken(w http.ResponseWriter, ctx context.Context, actorUser *db.User, projectID int64, target *db.User, value *string) {
	if value == nil || !redcapToken.MatchString(*value) {
		errBadRequest(w, "adopt_token must be a REDCap API token: 32 characters 0-9 and A-F")
		return
	}
	a, err := h.Store.GetAssignment(ctx, target.ID, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if a == nil {
		errNotFound(w)
		return
	}
	changed, err := h.Store.AdoptAssignmentToken(ctx, target.ID, projectID, *value)
	if errors.Is(err, db.ErrTokenInUse) {
		errConflict(w, "token already in use")
		return
	}
	if err != nil {
		errInternal(w)
		return
	}
	// Adopting the value the member already holds changes nothing and records
	// nothing (REQ-API-042).
	if changed {
		if err := h.auditMember(ctx, actorUser, projectID, audit.TokenRotated, map[string]any{
			"member_username": target.Username, "member_email": nullableEmail(target.Email), "adopted": true,
		}); err != nil {
			errInternal(w)
			return
		}
	}
	roles, err := h.projectRoles(ctx, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	obj, err := h.memberObjectOf(ctx, target, a, roleName(roles, a.RoleID))
	if err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusOK, obj)
}

// memberObjectOf is one member's list representation (§4.6) with its groups
// read back, so a client that posts the groups on from this answer keeps them
// (REQ-API-141).
func (h *Handler) memberObjectOf(ctx context.Context, target *db.User, a *db.Assignment, role *string) (memberObject, error) {
	mine, err := h.Store.ListDAGMembershipsByAssignment(ctx, a.ID)
	if err != nil {
		return memberObject{}, err
	}
	set, held := dagGroupsByAssignment(mine)[a.ID]
	if !held {
		set = memberGroupSet{groups: []int64{}}
	}
	return memberObject{
		UserID: target.ID, Username: target.Username, Email: optionalEmail(target.Email), DisplayName: target.DisplayName,
		Role: role, TokenPresent: a.Token != "", Enabled: target.Enabled,
		Groups: set.groups, ActiveGroupID: set.activeGroupID,
	}, nil
}

// addOrChangeRole applies the role mutation: an existing membership gets a
// role change (200, no token in the response); a missing one is added with
// a fresh token (201, REQ-API-055). A null or omitted role means role-less =
// full permissions (REQ-AUTH-022).
func (h *Handler) addOrChangeRole(w http.ResponseWriter, ctx context.Context, actorUser *db.User, projectID int64, target *db.User, roleRaw json.RawMessage) {
	roleNameStr, roleID, ok := h.resolveRole(w, ctx, projectID, roleRaw)
	if !ok {
		return
	}
	a, err := h.Store.GetAssignment(ctx, target.ID, projectID)
	if err != nil {
		errInternal(w)
		return
	}

	if a != nil {
		if err := h.Store.SetAssignmentRole(ctx, target.ID, projectID, roleID); err != nil {
			errInternal(w)
			return
		}
		if err := h.auditMember(ctx, actorUser, projectID, audit.MembershipChanged, map[string]any{
			"member_username": target.Username, "member_email": nullableEmail(target.Email), "action": "role_change", "role": roleNameStr,
		}); err != nil {
			errInternal(w)
			return
		}
		// The role mutation leaves the member's groups untouched, and the response says so
		// with their real values rather than an empty list a client might post back and
		// thereby clear (REQ-API-141).
		obj, err := h.memberObjectOf(ctx, target, a, roleNameStr)
		if err != nil {
			errInternal(w)
			return
		}
		writeJSON(w, http.StatusOK, obj)
		return
	}

	// The membership, the region placeholder it may set, and both audit entries commit
	// together (REQ-API-179, REQ-AUD-003).
	newAssignment := &db.Assignment{UserID: target.ID, ProjectID: projectID, RoleID: roleID}
	if err := h.addMemberTx(ctx, actorUser, projectID, target, newAssignment, roleNameStr); err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusCreated, memberWithToken{
		UserID: target.ID, Username: target.Username, Email: optionalEmail(target.Email), DisplayName: target.DisplayName,
		Role: roleNameStr, Token: newAssignment.Token,
	})
}

// addMemberTx adds a membership in one transaction with its audit entries. When the new
// member has no region at all and the administrator has one, the administrator's region
// becomes the member's placeholder (REQ-API-179): the update is conditional on both region
// columns still being NULL, so a region derived at a concurrent sign-in or chosen by the
// member is never overwritten, and membership_changed names the placeholder it set.
// Adding oneself sets nothing — an administrator's own region needs no placeholder.
func (h *Handler) addMemberTx(ctx context.Context, actorUser *db.User, projectID int64, target *db.User,
	a *db.Assignment, roleNameStr *string) error {
	tx, err := h.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := h.Store.AddAssignmentTx(ctx, tx, a); err != nil {
		return err
	}
	details := map[string]any{"member_username": target.Username, "member_email": nullableEmail(target.Email), "action": "add", "role": roleNameStr}
	region := actorUser.EffectiveRegion()
	if region != "" && target.ID != actorUser.ID && !target.PreferredRegion.Valid && !target.AutomaticRegion.Valid {
		set, err := h.Store.SetRegionPlaceholderTx(ctx, tx, target.ID, region)
		if err != nil {
			return err
		}
		if set {
			details["region_placeholder"] = region
		}
	}
	for _, e := range []struct {
		eventType string
		details   map[string]any
	}{
		{audit.MembershipChanged, details},
		{audit.TokenIssued, map[string]any{"member_username": target.Username, "member_email": nullableEmail(target.Email)}},
	} {
		if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
			EventType: e.eventType, Source: audit.SourceUI,
			UserID: actorUser.ID, Email: actorUser.Email, ProjectID: projectID,
			Details: e.details,
		}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// resolveRole maps the body's role attribute to (name, role id). null or
// omitted = role-less (REQ-AUTH-022); a name must exist in this project —
// an unknown one is an invalid attribute (400 invalid_request).
func (h *Handler) resolveRole(w http.ResponseWriter, ctx context.Context, projectID int64, roleRaw json.RawMessage) (*string, sql.NullInt64, bool) {
	var name *string
	if len(roleRaw) > 0 {
		if err := json.Unmarshal(roleRaw, &name); err != nil {
			errBadRequest(w, "role must be a string or null")
			return nil, sql.NullInt64{}, false
		}
	}
	if name == nil {
		return nil, sql.NullInt64{}, true
	}
	role, err := h.Store.GetRoleByProjectName(ctx, projectID, *name)
	if err != nil {
		errInternal(w)
		return nil, sql.NullInt64{}, false
	}
	if role == nil {
		errBadRequest(w, "unknown role for this project")
		return nil, sql.NullInt64{}, false
	}
	return &role.RoleName, sql.NullInt64{Int64: role.ID, Valid: true}, true
}

// --- POST /api/v1/projects/{id}/users/{uid}/token-viewed (REQ-API-160) ---

// tokenViewed records that the administrator unmasked a member's just-issued
// token (REQ-AUD-033) — an entry of its own, beside the membership_changed
// and token_issued/token_rotated entries of the add or rotation. The value
// itself is neither sent nor returned: the UI holds it from the add/rotation
// response and shows it only after this call succeeds, and offers no copy of
// it before (User_Interface_Design.md §3.5). The body is empty or `{}`.
// is_admin only; a non-member is 404, with nothing written.
func (h *Handler) tokenViewed(w http.ResponseWriter, r *http.Request) {
	actorUser, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	projectID, ok := pathID(r, "id")
	if !ok {
		errBadRequest(w, "invalid project id")
		return
	}
	userID, ok := pathID(r, "uid")
	if !ok {
		errBadRequest(w, "invalid user id")
		return
	}
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied) {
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
	target, err := h.Store.GetUser(ctx, userID)
	if err != nil {
		errInternal(w)
		return
	}
	if target == nil {
		errNotFound(w)
		return
	}
	a, err := h.Store.GetAssignment(ctx, target.ID, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if a == nil {
		errNotFound(w)
		return
	}
	if err := h.auditMember(ctx, actorUser, projectID, audit.TokenViewed, map[string]any{
		"member_username": target.Username, "member_email": nullableEmail(target.Email),
	}); err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- GET /api/v1/projects/{id}/users/{uid}/token (REQ-API-102) ---

// fetchOwnToken is the self-service token fetch: uid must equal the acting
// user and the acting user must be a member; every other case is the uniform
// 403 that never discloses existence (REQ-API-007). No audit event — the
// data-API calls carrying the token log it in the fixed token column.
func (h *Handler) fetchOwnToken(w http.ResponseWriter, r *http.Request) {
	u, ok := actor(r)
	if !ok {
		errForbidden(w)
		return
	}
	projectID, ok := pathID(r, "id")
	if !ok {
		errForbidden(w)
		return
	}
	userID, ok := pathID(r, "uid")
	if !ok || userID != u.ID {
		errForbidden(w)
		return
	}
	a, err := h.Store.GetAssignment(r.Context(), u.ID, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if a == nil {
		errForbidden(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": a.Token})
}

// --- GET /api/v1/users/me/projects (REQ-API-161) ---

// membershipObject is one of the acting user's own memberships, as the
// account page lists them beside a masked token (User_Interface_Design.md
// §2.8). It carries no token value — only that one exists, which every
// membership has (REQ-API-005) — and the role name, null for a role-less
// member with full permissions (REQ-AUTH-022).
type membershipObject struct {
	ProjectID   int64   `json:"project_id"`
	ProjectName string  `json:"project_name"`
	Role        *string `json:"role"`
}

// listMyMemberships lists the projects the acting user is a member of, in
// project-id order. It is membership, not visibility: an administrator sees
// every project (REQ-API-049) but holds a token only where they are a member,
// so this list is theirs alone. Any authenticated user; nothing is audited —
// it discloses no value.
func (h *Handler) listMyMemberships(w http.ResponseWriter, r *http.Request) {
	u, ok := actor(r)
	if !ok {
		errForbidden(w)
		return
	}
	ctx := r.Context()
	assignments, err := h.Store.ListAssignmentsByUser(ctx, u.ID)
	if err != nil {
		errInternal(w)
		return
	}
	out := make([]membershipObject, 0, len(assignments))
	for _, a := range assignments {
		p, err := h.Store.GetProject(ctx, a.ProjectID)
		if err != nil {
			errInternal(w)
			return
		}
		if p == nil {
			continue
		}
		roles, err := h.projectRoles(ctx, a.ProjectID)
		if err != nil {
			errInternal(w)
			return
		}
		out = append(out, membershipObject{
			ProjectID: p.ID, ProjectName: p.ProjectName, Role: roleName(roles, a.RoleID),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// --- POST /api/v1/users/me/projects/{id}/token-reveal (REQ-API-162) ---

// revealOwnToken returns the acting member's own token for project {id} and
// records that they viewed it, as one token_viewed entry naming themselves
// (REQ-AUD-033). The entry is written first and the value is answered only
// once it is stored, so a reveal the trail does not hold cannot happen. Each
// call is one view. The body is empty or `{}`; a project the acting user is
// not a member of — unknown or not — is the uniform 403 (REQ-API-007), with
// nothing written.
func (h *Handler) revealOwnToken(w http.ResponseWriter, r *http.Request) {
	u, ok := actor(r)
	if !ok {
		errForbidden(w)
		return
	}
	projectID, ok := pathID(r, "id")
	if !ok {
		errForbidden(w)
		return
	}
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied) {
		return
	}
	ctx := r.Context()
	a, err := h.Store.GetAssignment(ctx, u.ID, projectID)
	if err != nil {
		errInternal(w)
		return
	}
	if a == nil {
		errForbidden(w)
		return
	}
	if err := h.auditMember(ctx, u, projectID, audit.TokenViewed, map[string]any{
		"member_username": u.Username, "member_email": nullableEmail(u.Email),
	}); err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": a.Token})
}
