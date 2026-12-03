package admin

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"csms/api/internal/audit"
	"csms/api/internal/db"
	"csms/api/internal/passhash"
)

// registerUsers mounts §4.4: the user listing, creation (with re-enable),
// and update. All three require is_admin; a non-admin call is 403.

func (h *Handler) registerUsers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/users", h.listUsers)
	mux.HandleFunc("GET /api/v1/users/search", h.searchUsers)
	mux.HandleFunc("POST /api/v1/users", h.createUser)
	mux.HandleFunc("PUT /api/v1/users/{id}", h.updateUser)
}

// listUsers returns every account as the full §4.3 user object, derived
// status included (REQ-API-046, GD-19).
func (h *Handler) listUsers(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	users, err := h.Store.ListUsers(r.Context())
	if err != nil {
		errInternal(w)
		return
	}
	tfaMethods, err := h.Store.ListTFAMethods(r.Context()) // one batched lookup (REQ-API-116)
	if err != nil {
		errInternal(w)
		return
	}
	now := time.Now().UTC()
	out := make([]UserObject, 0, len(users))
	for i := range users {
		obj := NewUserObject(&users[i], now)
		if m, ok := tfaMethods[users[i].ID]; ok {
			obj.TFAMethod = m
		}
		out = append(out, obj)
	}
	writeJSON(w, http.StatusOK, out)
}

// UserSearchRow is one account of the user search: the user object plus when the
// account was created and how many projects it belongs to (REQ-API-186).
type UserSearchRow struct {
	UserObject
	CreatedAt    string `json:"created_at"`
	ProjectCount int    `json:"project_count"`
}

// searchUsers answers one page of the accounts a filter selects, and how many it
// selects in all (REQ-API-186): the Control Panel's user list and the project
// members page's account search. Paging is by offset — the page shows "page 3 of
// 25" and a list of accounts is small enough for that to stay cheap; the order
// is stable, so pages do not overlap while nothing changes.
func (h *Handler) searchUsers(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	q := r.URL.Query()
	f := db.UserFilter{
		Query:  strings.TrimSpace(q.Get("q")),
		Source: q.Get("source"),
		Limit:  ParseLimit(r),
	}
	if len(f.Query) > 200 {
		errBadRequest(w, "q is longer than 200 bytes")
		return
	}
	switch f.Source {
	case "", "local", "ldap", "oauth2":
	default:
		errBadRequest(w, "source must be local, ldap or oauth2")
		return
	}
	switch q.Get("projects") {
	case "":
	case "none":
		f.NoProjects = true
	default:
		errBadRequest(w, "projects must be none or absent")
		return
	}
	switch sort := q.Get("sort"); sort {
	case "", "username", "email", "created":
		f.Sort = sort
	default:
		errBadRequest(w, "sort must be username, email or created")
		return
	}
	switch q.Get("enabled") {
	case "":
	case "1":
		f.EnabledOnly = true
	default:
		errBadRequest(w, "enabled must be 1 or absent")
		return
	}
	if v := q.Get("not_in_project"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			errBadRequest(w, "not_in_project must be a project id")
			return
		}
		f.NotInProject = id
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 1_000_000 {
			errBadRequest(w, "offset must be a whole number from 0")
			return
		}
		f.Offset = n
	}

	rows, total, err := h.Store.SearchUsers(r.Context(), f)
	if err != nil {
		errInternal(w)
		return
	}
	tfaMethods, err := h.Store.ListTFAMethods(r.Context())
	if err != nil {
		errInternal(w)
		return
	}
	now := time.Now().UTC()
	out := make([]UserSearchRow, 0, len(rows))
	for i := range rows {
		obj := NewUserObject(&rows[i].User, now)
		if m, ok := tfaMethods[rows[i].ID]; ok {
			obj.TFAMethod = m
		}
		out = append(out, UserSearchRow{UserObject: obj, CreatedAt: rows[i].CreatedAt, ProjectCount: rows[i].ProjectCount})
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out, "total": total, "limit": f.Limit, "offset": f.Offset})
}

// validUntilFromDays maps a valid_days value to the stored DATE: 0 (or an
// absent value handled by the caller) means indefinite — NULL (REQ-AUTH-052).
func validUntilFromDays(days int, now time.Time) sql.NullString {
	if days <= 0 {
		return sql.NullString{}
	}
	return sql.NullString{
		String: now.UTC().AddDate(0, 0, days).Format("2006-01-02"), Valid: true,
	}
}

// createUser creates an account, or re-enables a disabled one with the same
// username (REQ-API-047). The username is required, the address optional
// (Authentication_Authorization_Design.md §2.15); either one held by an enabled
// account, or the address held by another account, is a conflict. The
// password is optional and stored only as an argon2id hash (REQ-AUTH-050); it
// never enters the audit trail (REQ-AUTH-036).
func (h *Handler) createUser(w http.ResponseWriter, r *http.Request) {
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
	if !RejectUnknownAttrs(w, supplied, "username", "email", "display_name", "valid_days", "password") {
		return
	}
	var body struct {
		Username    *string `json:"username"`
		Email       *string `json:"email"`
		DisplayName *string `json:"display_name"`
		ValidDays   *int    `json:"valid_days"`
		Password    *string `json:"password"`
	}
	raw, _ := json.Marshal(supplied)
	if err := json.Unmarshal(raw, &body); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if body.Username == nil || strings.TrimSpace(*body.Username) == "" {
		errBadRequest(w, "username is required")
		return
	}
	username := strings.TrimSpace(*body.Username)
	if !validUsername(username) {
		errBadRequest(w, "username must be 1–64 characters without @, spaces or control characters")
		return
	}
	email := ""
	if body.Email != nil {
		email = strings.TrimSpace(*body.Email)
	}
	if email != "" && !validAddress(email) {
		errBadRequest(w, "email is not a valid address")
		return
	}
	if body.ValidDays != nil && *body.ValidDays < 0 {
		errBadRequest(w, "valid_days must be >= 0 (0 = indefinite)")
		return
	}
	displayName := ""
	if body.DisplayName != nil {
		displayName = *body.DisplayName
	}
	now := time.Now().UTC()
	validUntil := validUntilFromDays(derefInt(body.ValidDays), now)

	existing, err := h.Store.GetUserByUsername(ctx, username)
	if err != nil {
		errInternal(w)
		return
	}
	if existing != nil && existing.Enabled {
		errConflict(w, "an enabled account with this username already exists")
		return
	}
	exceptID := int64(0)
	if existing != nil {
		exceptID = existing.ID
	}
	if taken, err := db.EmailTakenTx(ctx, h.Store.DB, email, exceptID); err != nil {
		errInternal(w)
		return
	} else if taken {
		errConflict(w, "another account already has this e-mail address")
		return
	}

	var hash sql.NullString
	if body.Password != nil && *body.Password != "" {
		if msg := passwordPolicyError(*body.Password); msg != "" {
			errBadRequest(w, msg) // security finding F12 — no policy-free back door
			return
		}
		ph, err := passhash.Hash(*body.Password)
		if err != nil {
			errInternal(w)
			return
		}
		hash = sql.NullString{String: ph, Valid: true}
	}

	validJSON := any(nil)
	if validUntil.Valid {
		validJSON = validUntil.String
	}
	reEnabled := existing != nil // a disabled account with this username
	nu := &db.User{Username: username, Email: email, DisplayName: displayName, Enabled: true,
		PasswordHash: hash, ValidUntil: validUntil, UILanguage: "en"}
	if err := h.auditTx(ctx, func(tx *sql.Tx) error {
		if !reEnabled {
			id, err := h.Store.CreateUserTx(ctx, tx, nu)
			if err != nil {
				return err
			}
			nu.ID = id
			return nil
		}
		// Re-enabling resets the inactivity clock (REQ-AUTH-053).
		if _, err := tx.ExecContext(ctx,
			`UPDATE users SET enabled = 1, last_login_at = NULL, display_name = ?,
				valid_until = ? WHERE id = ?`,
			displayName, nullStr(validUntil), existing.ID); err != nil {
			return err
		}
		if email != "" && email != existing.Email {
			if err := h.Store.UpdateUserIdentityTx(ctx, tx, existing.ID, existing.Username, email); err != nil {
				return err
			}
		}
		if hash.Valid {
			return h.Store.SetUserPasswordHashTx(ctx, tx, existing.ID, hash)
		}
		return nil
	}, audit.Entry{
		EventType: audit.UserCreated, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email,
		Details: map[string]any{
			"username": username, "email": nullableEmail(email), "display_name": displayName,
			"re_enabled": reEnabled, "valid_until": validJSON,
		},
	}); err != nil {
		errInternal(w)
		return
	}
	if reEnabled {
		existing.Enabled = true
		existing.DisplayName = displayName
		existing.LastLoginAt = sql.NullString{}
		existing.ValidUntil = validUntil
		if email != "" {
			existing.Email = email
		}
		if hash.Valid {
			existing.PasswordHash = hash
		}
	} else {
		existing = nu
	}
	if reEnabled {
		writeJSON(w, http.StatusOK, h.userObject(ctx, existing, now))
		return
	}
	writeJSON(w, http.StatusCreated, h.userObject(ctx, existing, now))
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// updateUser applies any subset of {enabled, is_admin, valid_days, password}
// (REQ-API-048, REQ-API-136). enabled and is_admin are authoritative and
// idempotent; re-enabling resets the inactivity clock; an empty password
// clears the stored hash. No change that would leave zero enabled
// administrators is applied — such a call is 409 (REQ-AUTH-068). The audit
// entry records the changed attributes, never the password itself.
func (h *Handler) updateUser(w http.ResponseWriter, r *http.Request) {
	actorUser, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	userID, ok := pathID(r, "id")
	if !ok {
		errBadRequest(w, "invalid user id")
		return
	}
	ctx := r.Context()
	target, err := h.Store.GetUser(ctx, userID)
	if err != nil {
		errInternal(w)
		return
	}
	if target == nil {
		errNotFound(w)
		return
	}
	var supplied map[string]json.RawMessage
	if err := decodeBody(r, &supplied); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	if !RejectUnknownAttrs(w, supplied, "enabled", "is_admin", "valid_days", "password", "username", "email") {
		return
	}

	now := time.Now().UTC()
	next := *target
	changes := map[string]any{"username": target.Username, "email": nullableEmail(target.Email)}
	dirty := false // whether anything beyond the two naming keys is in changes
	writesIdentity := false
	writesEnabled := false
	writesIsAdmin := false
	writesValidUntil := false
	var writesPassword sql.NullString
	writePw := false

	// Username and address (REQ-API-191, §2.15): validated and checked for uniqueness
	// before anything is written; the keys' UNIQUE constraints back the check up.
	if raw, present := supplied["username"]; present {
		var v string
		if err := json.Unmarshal(raw, &v); err != nil || !validUsername(v) {
			errBadRequest(w, "username must be 1–64 characters without @, spaces or control characters")
			return
		}
		v = strings.TrimSpace(v)
		if v != target.Username {
			taken, err := db.UsernameTakenTx(ctx, h.Store.DB, v, target.ID)
			if err != nil {
				errInternal(w)
				return
			}
			if taken {
				errConflict(w, "another account already has this username")
				return
			}
			changes["username"] = map[string]any{"old": target.Username, "new": v}
			next.Username = v
			writesIdentity, dirty = true, true
		}
	}
	if raw, present := supplied["email"]; present {
		var v *string
		if err := json.Unmarshal(raw, &v); err != nil {
			errBadRequest(w, "email must be a string or null")
			return
		}
		addr := ""
		if v != nil {
			addr = strings.TrimSpace(*v)
		}
		if addr != "" && !validAddress(addr) {
			errBadRequest(w, "email is not a valid address")
			return
		}
		if addr != target.Email {
			if addr == "" {
				// The e-mail second factor needs the address it sends to (REQ-AUTH-109).
				tfa, err := h.Store.GetTFA(ctx, target.ID)
				if err != nil {
					errInternal(w)
					return
				}
				if tfa != nil && tfa.Method == "email" {
					errConflict(w, "the account's second factor is e-mail — reset it before removing the address")
					return
				}
			} else {
				taken, err := db.EmailTakenTx(ctx, h.Store.DB, addr, target.ID)
				if err != nil {
					errInternal(w)
					return
				}
				if taken {
					errConflict(w, "another account already has this e-mail address")
					return
				}
			}
			changes["email"] = map[string]any{"old": nullableEmail(target.Email), "new": nullableEmail(addr)}
			next.Email = addr
			writesIdentity, dirty = true, true
		}
	}

	if raw, present := supplied["enabled"]; present {
		var v bool
		if err := json.Unmarshal(raw, &v); err != nil {
			errBadRequest(w, "enabled must be a boolean")
			return
		}
		if v != target.Enabled {
			changes["enabled"] = map[string]any{"old": boolToIntJSON(target.Enabled), "new": boolToIntJSON(v)}
			dirty = true
			next.Enabled = v
			writesEnabled = true
			if v {
				// Re-enabling resets the inactivity clock (REQ-AUTH-053).
				next.LastLoginAt = sql.NullString{}
			}
		}
	}
	if raw, present := supplied["is_admin"]; present {
		var v bool
		if err := json.Unmarshal(raw, &v); err != nil {
			errBadRequest(w, "is_admin must be a boolean")
			return
		}
		if v != target.IsAdmin {
			changes["is_admin"] = map[string]any{"old": boolToIntJSON(target.IsAdmin), "new": boolToIntJSON(v)}
			dirty = true
			next.IsAdmin = v
			writesIsAdmin = true
		}
	}
	if raw, present := supplied["valid_days"]; present {
		var days int
		if err := json.Unmarshal(raw, &days); err != nil || days < 0 {
			errBadRequest(w, "valid_days must be an integer >= 0")
			return
		}
		vu := validUntilFromDays(days, now)
		if vu != target.ValidUntil {
			oldJSON, newJSON := any(nil), any(nil)
			if target.ValidUntil.Valid {
				oldJSON = target.ValidUntil.String
			}
			if vu.Valid {
				newJSON = vu.String
			}
			changes["valid_until"] = map[string]any{"old": oldJSON, "new": newJSON}
			dirty = true
			next.ValidUntil = vu
			writesValidUntil = true
		}
	}
	if raw, present := supplied["password"]; present {
		var pw string
		if err := json.Unmarshal(raw, &pw); err != nil {
			errBadRequest(w, "password must be a string")
			return
		}
		if pw == "" {
			writePw = true // clears the hash
			writesPassword = sql.NullString{}
		} else {
			if msg := passwordPolicyError(pw); msg != "" {
				errBadRequest(w, msg) // security finding F12 — no policy-free back door
				return
			}
			ph, err := passhash.Hash(pw)
			if err != nil {
				errInternal(w)
				return
			}
			writePw = true
			writesPassword = sql.NullString{String: ph, Valid: true}
		}
		changes["password_changed"] = true // never the value (REQ-AUTH-036)
		dirty = true
	}

	// Last-admin invariant (REQ-AUTH-068, REQ-API-136): when this call would
	// turn an enabled administrator into something that is not one — revoke,
	// disable, or both — the UPDATE itself carries the EXISTS guard, so it is
	// evaluated under the write lock and no concurrent call can race the pair
	// count-then-write down to zero administrators.
	demote := target.Enabled && target.IsAdmin && !(next.Enabled && next.IsAdmin)

	if dirty {
		tx, err := h.Store.DB.BeginTx(ctx, nil)
		if err != nil {
			errInternal(w)
			return
		}
		defer tx.Rollback()
		if writesEnabled || writesIsAdmin || writesValidUntil {
			lastLogin := any(nil)
			if next.LastLoginAt.Valid {
				lastLogin = next.LastLoginAt.String
			}
			stmt := `UPDATE users SET enabled = ?, is_admin = ?, valid_until = ?, last_login_at = ? WHERE id = ?`
			if demote {
				stmt += ` AND EXISTS (SELECT 1 FROM users AS u2
					WHERE u2.is_admin = 1 AND u2.enabled = 1 AND u2.id <> users.id)`
			}
			res, err := tx.ExecContext(ctx, stmt,
				boolToIntParam(next.Enabled), boolToIntParam(next.IsAdmin),
				nullStr(next.ValidUntil), lastLogin, target.ID)
			if err != nil {
				errInternal(w)
				return
			}
			if demote {
				n, err := res.RowsAffected()
				if err != nil {
					errInternal(w)
					return
				}
				if n == 0 {
					errConflict(w, "at least one enabled administrator must remain")
					return
				}
			}
		}
		if writesIdentity {
			// An applied rename or address change keeps the session epoch (REQ-API-191).
			if err := h.Store.UpdateUserIdentityTx(ctx, tx, target.ID, next.Username, next.Email); err != nil {
				errInternal(w)
				return
			}
		}
		if writePw {
			if _, err := tx.ExecContext(ctx,
				`UPDATE users SET password_hash = ? WHERE id = ?`,
				nullStr(writesPassword), target.ID); err != nil {
				errInternal(w)
				return
			}
		}
		// A credential write or a disable ends the account's sessions
		// (REQ-AUTH-074): committed with the change, so no session outlives it.
		if writePw || (writesEnabled && !next.Enabled) {
			if err := db.BumpSessionEpoch(ctx, tx, target.ID); err != nil {
				errInternal(w)
				return
			}
			if err := tx.QueryRowContext(ctx, `SELECT session_epoch FROM users WHERE id = ?`,
				target.ID).Scan(&next.SessionEpoch); err != nil {
				errInternal(w)
				return
			}
		}
		if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
			EventType: audit.UserUpdated, Source: audit.SourceUI,
			UserID: actorUser.ID, Email: actorUser.Email,
			Details: changes,
		}); err != nil {
			errInternal(w)
			return
		}
		if err := tx.Commit(); err != nil {
			errInternal(w)
			return
		}
	}
	writeJSON(w, http.StatusOK, h.userObject(ctx, &next, now))
}
