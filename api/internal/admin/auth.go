package admin

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"csms/api/internal/audit"
	"csms/api/internal/authz"
	"csms/api/internal/dataapi"
	"csms/api/internal/db"
	"csms/api/internal/passhash"
)

// registerAuth mounts the session endpoints of §4.3: login, the
// side-effect-free verify step of the named-source credential race, and
// logout. These run without an acting user — together with the three
// Sequence H pre-authentication endpoints in passwords.go they form the
// REQ-API-041 exception set (the exemption list lives in httpapi;
// DEV-API-16/17). The API is stateless: no session is created or stored (GD-1).
func (h *Handler) registerAuth(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/auth/login", h.login)
	mux.HandleFunc("POST /api/v1/auth/verify-password", h.verifyPassword)
	mux.HandleFunc("POST /api/v1/auth/logout", h.logout)
	mux.HandleFunc("POST /api/v1/auth/session-replay", h.sessionReplay)
	mux.HandleFunc("POST /api/v1/auth/oauth/start", h.oauthStart)
	mux.HandleFunc("POST /api/v1/auth/oauth/test", h.oauthTest)
	// Sequence L, single sign-out with the provider (singlesignout.go, REQ-API-189/190).
	mux.HandleFunc("POST /api/v1/auth/oauth/end-session", h.oauthEndSession)
	mux.HandleFunc("POST /api/v1/auth/oauth/retry-end-session", h.oauthRetryEndSession)
	mux.HandleFunc("POST /api/v1/auth/oauth/backchannel-logout", h.oauthBackchannelLogout)
}

// loginRequest is the §4.3 body: provider only for oauth2/ldap, password
// only for source "local" (GD-18). mfa_code is supplied on the second call
// of a two-factor challenge (REQ-API-114); codes are never logged or audited
// (REQ-AUTH-036, REQ-AUTH-059). source_name is the authentication-source
// name the user selected on the login page — recorded in the audit details
// and nothing else (REQ-AUTH-067). attempts carries the per-source outcomes
// of a failed named-source credential race so the single finalizing call
// yields exactly one login_failure with the losing attempts' detail
// (Audit_Logging_Design.md §3.1, DEV-AUD-5); it never contains credentials.
// first_factor replaces password on the second call of a two-factor challenge:
// the signed proof verify-password issued for an account a second factor still
// guards, so the challenge completes without the password being typed twice or
// stored anywhere (REQ-API-131, firstfactor.go).
type loginRequest struct {
	// Identifier is what the credential form was given: a username or an address
	// (source local, and every call carrying attempts — REQ-AUTH-087).
	Identifier string `json:"identifier"`
	// Username and Email are the directory's answer on the ldap leg: the entry's
	// UID_ATTR and EMAIL_ATTR values (REQ-AUTH-107). Email doubles as the identifier of
	// a caller that still sends the pre-0026 body.
	Username    string            `json:"username"`
	Email       string            `json:"email"`
	Source      string            `json:"source"`
	Provider    string            `json:"provider"`
	Password    string            `json:"password"`
	MFACode     string            `json:"mfa_code"`
	SourceName  string            `json:"source_name"`
	Attempts    map[string]string `json:"attempts"`
	FirstFactor string            `json:"first_factor"`
	// DisplayName is the name the directory entry carries (LDAP_SERVER_n_NAME_ATTR),
	// sent beside the address the directory returned. It is used once: as the
	// display name of the account a first directory sign-in creates (REQ-AUTH-091).
	// An oauth2 call's is ignored: that name comes from the verified claims.
	DisplayName string `json:"display_name"`
	// AssertionNonce is the nonce PHP stored with the state and PKCE verifier.
	// The API exchanges the code and verifies the returned ID token itself.
	AssertionNonce    string `json:"assertion_nonce"`
	AuthorizationCode string `json:"authorization_code"`
	CodeVerifier      string `json:"code_verifier"`

	// lock is the Sequence E key this request counts against (§2.15): the account's
	// username key once the account is known. Set by the handler, never decoded.
	lock string
}

// login implements POST /api/v1/auth/login (REQ-AUTH-016) with the processing order of
// Authentication_Authorization_Design.md §2.3 (Sequence C, step 0 for local).
func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var body loginRequest
	if err := decodeBody(r, &body); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	switch body.Source {
	case "oauth2", "ldap", "local":
	default:
		errBadRequest(w, "source must be one of oauth2, ldap, local")
		return
	}
	ctx := r.Context()

	// Who is signing in (Authentication_Authorization_Design.md §2.15). A credential
	// form value — source local, and the record of a failed race — is resolved by
	// address or username (Sequence F); a directory's answer by the resolution order of
	// REQ-AUTH-108; a provider's only after its assertion is verified (Sequence J).
	var (
		u             *db.User
		ident         signInIdentity
		resolvedBySub bool
		assertion     *verifiedAssertion
	)
	credential := body.Source == "local" || len(body.Attempts) > 0
	switch {
	case credential:
		typed := body.Identifier
		if strings.TrimSpace(typed) == "" {
			typed = body.Email // the pre-0026 body named the identifier `email`
		}
		if strings.TrimSpace(typed) == "" {
			errBadRequest(w, "identifier is required")
			return
		}
		var err error
		if u, body.lock, err = h.resolveCredential(ctx, typed); err != nil {
			errInternal(w)
			return
		}
		// The audit entry names the account when the identifier resolved, else keeps
		// what was typed (Audit_Logging_Design.md §3 "Accounts in details").
		if u != nil {
			body.Username, body.Email = u.Username, u.Email
		} else {
			body.Username, body.Email = "", strings.TrimSpace(typed)
		}
	case body.Source == "ldap":
		if strings.TrimSpace(body.Username) == "" && strings.TrimSpace(body.Email) == "" {
			errBadRequest(w, "username is required")
			return
		}
		var ok bool
		if ident, ok = ldapIdentity(body.Username, body.Email); !ok {
			// Neither a valid UID_ATTR value nor an address to derive one from.
			h.loginFailure(ctx, &body, "username_invalid")
			APIError(w, http.StatusUnauthorized, "account_not_found", "the directory entry names no usable username")
			return
		}
		body.Username, body.Email = ident.Username, ident.Email
	}

	// Sequence J (REQ-AUTH-076, DEV-AUTH-18): on the oauth2 leg the provider's own
	// signature is satisfied first. The order is the point — no user row is read, no
	// active check runs and no session material is issued on an unproven assertion,
	// which is what "PHP vouches for it" used to mean (finding F8).
	if body.Source == "oauth2" && !credential {
		token, failure := h.exchangeOAuthCode(r, body.Provider, body.AuthorizationCode, body.CodeVerifier)
		if failure != nil {
			h.loginFailureExtra(ctx, &body, failure.reason, nil)
			APIError(w, failure.status, failure.reason, failure.message)
			return
		}
		a, af := h.verifyAssertion(ctx, body.Provider, idTokenOf(token), body.AssertionNonce, token.AccessToken)
		if af != nil {
			h.loginFailureExtra(ctx, &body, af.reason, af.observed.auditDetails())
			APIError(w, af.status, af.reason, af.message)
			return
		}
		assertion = a
		p, _ := h.providerByIssuer(assertion.Issuer)
		ident = assertionIdentity(assertion, p.LinkByUsername)
		// Never the body's values: the identity is the verified assertion's.
		body.Username, body.Email = ident.Username, ident.Email

		// Step 1 (REQ-AUTH-080, §2.15): the account is the one this provider subject is
		// bound to; only when no such binding exists do the address and the username get
		// consulted. Preferring the binding is what stops a mail attribute edited or
		// reassigned at the identity provider from moving an account into different hands.
		link2, err := h.Store.GetProviderLinkBySubject(ctx, assertion.Issuer, assertion.Subject)
		if err != nil {
			errInternal(w)
			return
		}
		if link2 != nil {
			u, err = h.Store.GetUser(ctx, link2.UserID)
			if err != nil {
				errInternal(w)
				return
			}
			if u == nil {
				// The binding names an account that no longer exists. Falling back to the
				// address would give this provider identity to whoever holds the mailbox
				// now, so it fails closed and stays an administrator's decision.
				body.lock = ident.lockKey()
				h.loginFailureExtra(ctx, &body, "account_not_found", assertion.auditDetails())
				APIError(w, http.StatusUnauthorized, "account_not_found", "no account for this identity")
				return
			}
			resolvedBySub = true
		}
	}

	// Steps 2–3 (REQ-AUTH-108): by address, then by an asserted username the source may
	// link by. A derived username never links.
	if !credential && u == nil {
		found, reason, err := h.resolveSignIn(ctx, ident)
		if err != nil {
			errInternal(w)
			return
		}
		if reason != "" {
			body.lock = ident.lockKey()
			h.loginFailureExtra(ctx, &body, reason, assertion.auditDetails())
			APIError(w, http.StatusUnauthorized, "account_not_found", "no account for this identity")
			return
		}
		u = found
	}
	if !credential {
		if u != nil {
			body.lock = lockKey(u)
			body.Username = u.Username
		} else {
			body.lock = ident.lockKey()
		}
	}

	// Sequence E: one lockout key per account, checked before any credential is
	// examined on the local leg and after verification on the oauth2 leg (§2.5).
	if body.lock != "" && h.lockouts.locked(body.lock, time.Now()) {
		h.loginFailure(ctx, &body, "rate_limited")
		APIError(w, http.StatusTooManyRequests, "rate_limited",
			"too many failed attempts for this account — try again later")
		return
	}

	// The address a provider login is judged by is the one its assertion verified, not
	// the string that arrived beside it. DEV-AUTH-15 narrowed bootstrap promotion
	// precisely because an IdP-controlled mail attribute could name the administrator,
	// and re-opening that through a body field would be a poor way to spend a signature.
	// A disregarded address is not compared either (§2.15).
	bootstrapEmail := body.Email
	if credential && u == nil && !strings.Contains(bootstrapEmail, "@") {
		bootstrapEmail = ""
	}

	// A call carrying attempts is the record of a *failed* named-source
	// credential race (Authentication_Authorization_Design.md §2.9): it exists to
	// write the submission's one login_failure and must never authenticate
	// (REQ-API-135). Falling through would be worst exactly where attempts
	// matter — for source "ldap" the API trusts PHP's word, so a race that
	// reached no directory and bound nobody would stamp last_login_at and return
	// a user object on an unverified first factor, or open a two-factor
	// challenge nobody earned at step 1.5.
	if len(body.Attempts) > 0 {
		h.failedRace(ctx, w, &body, u)
		return
	}

	// Step 0 (GD-18, REQ-AUTH-050): local hash check. A missing hash and a
	// mismatch are indistinguishable to the caller; the argon2id comparison is
	// constant-time per hash. A first_factor handle from verify-password stands
	// in for the password only where a second factor still guards the account,
	// so it can never complete a login by itself (REQ-API-131).
	if body.Source == "local" {
		if u == nil {
			h.loginFailure(ctx, &body, "account_not_found")
			APIError(w, http.StatusUnauthorized, "account_not_found", "no account for this identifier")
			return
		}
		switch {
		case body.FirstFactor != "":
			guarded, err := h.secondFactorGuards(ctx, u)
			if err != nil {
				errInternal(w)
				return
			}
			if !guarded || !h.acceptFirstFactor(body.FirstFactor, u, time.Now()) {
				// Unknown format, wrong signature, wrong account, expired, or
				// presented where no second factor guards the account: one
				// answer for all of them — sign in again.
				h.loginFailure(ctx, &body, "first_factor_expired")
				APIError(w, http.StatusUnauthorized, "first_factor_expired",
					"the first-factor proof is no longer valid — sign in again")
				return
			}
		case !u.PasswordHash.Valid || !passhash.Verify(u.PasswordHash.String, body.Password):
			h.loginFailure(ctx, &body, "bad_credentials")
			APIError(w, http.StatusUnauthorized, "bad_password", "invalid username or password")
			return
		}
	} else if u == nil && !h.isBootstrapEmail(bootstrapEmail) {
		// A directory that bound the user, or a provider whose assertion Sequence J has
		// verified, is the authority on who they are (REQ-AUTH-004): a first sign-in
		// creates the account — enabled, not an administrator, in no project — and the
		// user waits on the information page until an administrator adds them to one
		// (REQ-AUTH-091, REQ-AUTH-028). On the oauth2 leg the address and the name come
		// from the verified assertion, never from the request body.
		displayName := body.DisplayName
		if assertion != nil {
			displayName = assertion.DisplayName
		}
		created, reason, err := h.signInAccount(ctx, &body, ident, displayName)
		if err != nil {
			errInternal(w)
			return
		}
		if created == nil {
			if assertion != nil {
				h.loginFailureExtra(ctx, &body, reason, assertion.auditDetails())
			} else {
				h.loginFailure(ctx, &body, reason)
			}
			APIError(w, http.StatusUnauthorized, "account_not_found", "no account for this identity")
			return
		}
		u = created
		body.lock, body.Username = lockKey(u), u.Username
	}

	// A binding for a different subject on the account the address names is two
	// identities claiming one account. REQ-AUTH-080 refuses to guess which one a
	// directory edit meant: not a silent rebind, and not a silent lockout of whoever
	// was there first — an audit entry an administrator resolves.
	if assertion != nil && !resolvedBySub && u != nil {
		links, err := h.Store.ListProviderLinksByUser(ctx, u.ID)
		if err != nil {
			errInternal(w)
			return
		}
		for _, l := range links {
			if l.Issuer == assertion.Issuer && l.Subject != assertion.Subject {
				h.loginFailureExtra(ctx, &body, "subject_conflict", assertion.auditDetails())
				APIError(w, http.StatusForbidden, "subject_conflict",
					"this account is already bound to a different identity at that provider")
				return
			}
		}
	}

	// Step 2 (REQ-AUTH-007, DEV-AUTH-15): bootstrap promotion, narrowed — a
	// login creates the row only in the first-installation case, never
	// re-enables a disabled account, and promotes an existing enabled row only
	// for a local login or while no other enabled administrator exists. The
	// startup ensure (cmd/server) stays the operator's setup path. A provider
	// login whose subject is already bound to an account is not a first
	// installation for that person, whatever address it names (REQ-AUTH-080).
	if h.isBootstrapEmail(bootstrapEmail) && !resolvedBySub {
		enabledAdmins, err := h.Store.CountEnabledAdmins(ctx)
		if err != nil {
			errInternal(w)
			return
		}
		promote := body.Source == "local" || enabledAdmins == 0
		if _, err := h.Store.EnsureBootstrapForLogin(ctx, bootstrapEmail, "Administrator", promote); err != nil {
			errInternal(w)
			return
		}
		if u, err = h.Store.GetUserByEmail(ctx, bootstrapEmail); err != nil || u == nil {
			errInternal(w)
			return
		}
		body.lock, body.Username = lockKey(u), u.Username
	}

	// Step 1 (Authentication_Authorization_Design.md §4.4): account-active
	// rule; the inactivity case has already written account_auto_disabled
	// inside CheckActive — do not double-write it here (REQ-AUTH-053).
	now := time.Now().UTC()
	state, err := authz.CheckActive(ctx, h.Store, h.Audit, h.Cfg, u, now)
	if err != nil {
		errInternal(w)
		return
	}
	switch state {
	case authz.AccountExpired:
		h.loginFailure(ctx, &body, "account_expired")
		APIError(w, http.StatusForbidden, "account_expired", "this account has expired")
		return
	case authz.AccountDisabled:
		h.loginFailure(ctx, &body, "account_disabled")
		APIError(w, http.StatusForbidden, "account_disabled", "this account is disabled")
		return
	}

	// Step 1.5 (Sequence G, GD-21): the second factor guards local and LDAP
	// logins; the OAuth2 path is exempt because the identity provider owns
	// its own second factor.
	mfaFactor := ""
	if body.Source != "oauth2" {
		var proceed bool
		_, mfaFactor, proceed = h.secondFactor(w, r, &body, u)
		if !proceed {
			return
		}
	}

	// Steps 3–5: stamp auth_source + last_login_at (REQ-AUTH-005), audit
	// login_success with the source (§3.1), respond with the user object.
	h.lockouts.success(body.lock) // a success clears the counter (§2.5)
	if err := h.Store.TouchLastLogin(ctx, u.ID, body.Source); err != nil {
		errInternal(w)
		return
	}
	if assertion != nil {
		// First verified login for this (iss, sub): record the binding, so the next one
		// resolves by subject and an address edited at the provider can no longer move
		// the account (REQ-AUTH-080). It is idempotent — two concurrent logins of one
		// person write one row. A failure here does not take back a login the assertion
		// already satisfied; the binding is retried on the next sign-in, so it is logged
		// and the request goes through.
		if err := h.Store.EnsureProviderLink(ctx, assertion.Issuer, assertion.Subject, u.ID, now); err != nil {
			slog.Error("provider subject link not recorded",
				"issuer", assertion.Issuer, "user_id", u.ID, "err", err)
		}
		// Step 3.5 (REQ-AUTH-088): the role values this sign-in carried, and the automatic
		// region they map to. Never a reason to refuse the login (§2.12).
		h.applyProviderRegion(ctx, assertion, u, now)
		// Step 3.6 (REQ-AUTH-111): the provider's administrator claim decides is_admin.
		// Never a reason to refuse the login either (§2.16).
		h.applyProviderAdmin(ctx, assertion, u)
	}
	u.LastLoginAt = sql.NullString{String: now.Format("2006-01-02 15:04:05"), Valid: true}
	u.AuthSource = body.Source
	details := map[string]any{"source": body.Source, "username": u.Username, "display_name": u.DisplayName}
	if body.Provider != "" {
		details["provider"] = body.Provider
	}
	if body.SourceName != "" {
		details["source_name"] = body.SourceName // REQ-AUTH-067
	}
	if mfaFactor != "" {
		details["mfa"] = mfaFactor // totp | email | recovery (Audit_Logging_Design.md §3.1)
	}
	if assertion != nil {
		// REQ-AUTH-084: the issuer, the provider subject, the assurance claims seen and
		// whether the address was verified — and no token, signature or other claim
		// material beside it (REQ-AUTH-036).
		for k, v := range assertion.auditDetails() {
			details[k] = v
		}
	}
	if err := h.Audit.Insert(ctx, audit.Entry{
		EventType: audit.LoginSuccess, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, Details: details,
	}); err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusOK, h.userObject(ctx, u, now)) // tfa_method per REQ-API-116
}

// signInAccount creates the account of an LDAP or OAuth2 sign-in that resolution steps
// 1–3 did not find (REQ-AUTH-108 step 4, REQ-AUTH-091): enabled, not an administrator,
// no password, in no project, `auth_source` the sign-in's source. It carries the
// sign-in's username, its usable address if any (its key is free, since step 2 missed)
// and the directory entry's or the provider's display name, falling back to the
// username; user_created records it with `automatic: true` in the same transaction. On
// the oauth2 leg the caller has already verified the assertion the identity comes from
// (Sequence J); the provider subject binding follows at the end of the login like any
// first verified sign-in.
//
// An asserted username whose key another account holds is refused `username_taken` and
// nothing is written (§2.15) — linking to it is step 3's decision, already made. A
// derived username takes the first free suffix. A first sign-in racing a second one of
// the same person loses the insert to a UNIQUE key and reads the winner's row.
func (h *Handler) signInAccount(ctx context.Context, body *loginRequest, id signInIdentity, displayName string) (*db.User, string, error) {
	if id.Asserted {
		taken, err := db.UsernameTakenTx(ctx, h.Store.DB, id.Username, 0)
		if err != nil {
			return nil, "", err
		}
		if taken {
			return nil, "username_taken", nil
		}
	}

	display := strings.TrimSpace(displayName)
	if display == "" {
		display = id.Username
	}
	if len(display) > 255 {
		// Cut on a character boundary: a name is UTF-8 (æ, ø, å are two bytes).
		cut := 255
		for cut > 0 && !utf8.RuneStart(display[cut]) {
			cut--
		}
		display = display[:cut]
	}
	nu := &db.User{Email: id.Email, DisplayName: display, Enabled: true, AuthSource: body.Source, UILanguage: "en"}
	tx, err := h.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()
	var newID int64
	if id.Asserted {
		nu.Username = id.Username
		newID, err = h.Store.CreateUserTx(ctx, tx, nu)
	} else {
		newID, err = h.Store.CreateUserDerivedTx(ctx, tx, nu, id.Username)
	}
	if err != nil {
		// A UNIQUE key: a concurrent first sign-in created the row first.
		_ = tx.Rollback()
		existing, _, lookupErr := h.resolveSignIn(ctx, id)
		if lookupErr != nil {
			return nil, "", err
		}
		if existing != nil {
			return existing, "", nil
		}
		if id.Asserted {
			if taken, _ := db.UsernameTakenTx(ctx, h.Store.DB, id.Username, 0); taken {
				return nil, "username_taken", nil
			}
		}
		return nil, "", err
	}
	nu.ID = newID
	details := map[string]any{
		"username": nu.Username, "email": nullableEmail(id.Email), "display_name": display,
		"re_enabled": false, "valid_until": nil, "automatic": true, "source": body.Source,
	}
	if body.Provider != "" {
		details["provider"] = body.Provider
	}
	if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
		EventType: audit.UserCreated, Source: audit.SourceUI,
		UserID: newID, Email: id.Email, Details: details,
	}); err != nil {
		return nil, "", err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}
	stored, err := h.Store.GetUser(ctx, newID)
	return stored, "", err
}

// nullableEmail is an address for an audit payload: null for an account without one.
func nullableEmail(email string) any {
	if email == "" {
		return nil
	}
	return email
}

// plausibleAddress is the shape check for an address a directory returned: one
// "@" with something on both sides and no whitespace. Deliverability is the
// directory's business.
func plausibleAddress(s string) bool {
	at := strings.IndexByte(s, '@')
	return at > 0 && at < len(s)-1 && strings.Count(s, "@") == 1 && !strings.ContainsAny(s, " \t\r\n")
}

// isBootstrapEmail reports whether the email equals one of the two configured bootstrap
// administrators, ADMIN_BOOTSTRAP_EMAIL or ADMIN_BOOTSTRAP_EMAIL_2 (REQ-AUTH-007, GD-4);
// unset config never matches. Both addresses get the same narrow login-time rule.
func (h *Handler) isBootstrapEmail(email string) bool {
	if email == "" {
		return false
	}
	return email == h.Cfg.AdminBootstrapEmail || email == h.Cfg.AdminBootstrapEmail2
}

// verifyPassword implements POST /api/v1/auth/verify-password (REQ-API-123,
// DEV-API-17): the side-effect-free verify step of the named-source
// credential race (Authentication_Authorization_Design.md §2.9). It runs
// Sequence C steps 0–1 only — the argon2id hash check and the account-active
// rule — and answers ok / bad_password / account_disabled / account_expired.
// No last_login_at or auth_source write and no user object: that is what
// makes it safe to fire alongside the LDAP binds of a race, with login
// remaining the single place login side effects happen (REQ-AUTH-065).
// An unknown account and a wrong password are not distinguished (§2.6).
// The brute-force rule (Sequence E) is enforced here, not delegated to PHP
// (security finding F1): a locked address is rejected before any credential
// probing, every failed attempt counts toward the shared lockout, and each
// rejection writes the login_failure entry the guessing trail needs — the
// same budget login spends, so splitting the flow across the two endpoints
// cannot double it. The password is never logged (REQ-AUTH-036).
// For an account a second factor still guards the ok answer also
// carries a first-factor handle — the proof the challenge's second login call
// presents in place of the password, so no layer has to hold one (REQ-API-131).
func (h *Handler) verifyPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Identifier string `json:"identifier"`
		Email      string `json:"email"` // the pre-0026 name of identifier
		Password   string `json:"password"`
	}
	if err := decodeBody(r, &body); err != nil {
		errBadRequest(w, "malformed JSON body")
		return
	}
	typed := body.Identifier
	if strings.TrimSpace(typed) == "" {
		typed = body.Email
	}
	if strings.TrimSpace(typed) == "" {
		errBadRequest(w, "identifier is required")
		return
	}
	ctx := r.Context()

	// Same resolution as login (Sequence F, REQ-AUTH-087): this endpoint carries the
	// lockout for the credential race, so the key has to be the account's, however it
	// was spelled.
	u, key, err := h.resolveCredential(ctx, typed)
	if err != nil {
		errInternal(w)
		return
	}
	who, addr := "", strings.TrimSpace(typed)
	if u != nil {
		who, addr = u.Username, u.Email
	}

	// Sequence E before any credential probing (security finding F1): the
	// web login fires this endpoint first, so without the check here an
	// attacker could guess indefinitely without ever reaching login's lock.
	if h.lockouts.locked(key, time.Now()) {
		h.verifyFailure(ctx, who, addr, "rate_limited")
		APIError(w, http.StatusTooManyRequests, "rate_limited",
			"too many failed attempts for this account — try again later")
		return
	}

	if u == nil || !u.PasswordHash.Valid || !passhash.Verify(u.PasswordHash.String, body.Password) {
		// Count toward the lock and leave the audit trail (security finding
		// F1); an unknown account counts identically, so neither outcome is
		// distinguishable (§2.6). A rate_limited rejection never counts —
		// a locked address must not extend its own lockout (REQ-AUTH-035).
		h.lockouts.failure(key, time.Now())
		h.verifyFailure(ctx, who, addr, "bad_password")
		APIError(w, http.StatusUnauthorized, "bad_password", "invalid username or password")
		return
	}

	state, err := authz.CheckActive(ctx, h.Store, h.Audit, h.Cfg, u, time.Now())
	if err != nil {
		errInternal(w)
		return
	}
	switch state {
	case authz.AccountExpired:
		APIError(w, http.StatusForbidden, "account_expired", "this account has expired")
		return
	case authz.AccountDisabled:
		APIError(w, http.StatusForbidden, "account_disabled", "this account is disabled")
		return
	}

	resp := map[string]any{"status": "ok"}

	// An account a second factor still guards gets back the proof that lets the
	// challenge's second call carry no password (REQ-API-131). None is issued
	// otherwise: there is no challenge to complete, and login would refuse it —
	// an unguarded account authenticates with its password alone.
	guarded, err := h.secondFactorGuards(ctx, u)
	if err != nil {
		errInternal(w)
		return
	}
	if guarded {
		if handle := h.issueFirstFactor(u, time.Now()); handle != "" {
			resp["first_factor"] = handle
			resp["expires_in"] = int(firstFactorTTL.Seconds())
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// verifyFailure writes the login_failure entry for a rejected
// verify-password attempt (security finding F1): the guessing trail lives in
// the audit log, so the verify leg of the race can no longer be hammered
// without a trace. It only audits — the lockout counter is recorded by the
// caller exactly where the attempt is a credential failure, never for a
// rate_limited rejection (REQ-AUTH-035). Reason vocabulary per §3.1; never
// the password (REQ-AUTH-036).
func (h *Handler) verifyFailure(ctx context.Context, username, email, reason string) {
	details := map[string]any{"source": "local", "email": email, "reason": reason}
	if username != "" {
		details["username"] = username
	}
	_ = h.Audit.Insert(ctx, audit.Entry{
		EventType: audit.LoginFailure, Source: audit.SourceUI,
		Email:   auditAddress(email),
		Details: details,
	})
}

// auditAddress is the value for the audit row's fixed email column: an address, or
// nothing — a typed username is not one (Audit_Logging_Design.md §3).
func auditAddress(s string) string {
	if strings.Contains(s, "@") {
		return s
	}
	return ""
}

// loginFailure writes the login_failure entry (§3.1): source, email and a
// stable reason — never the password (REQ-AUTH-036). The rejection response
// is written by the caller; an audit write failure does not mask it. For a
// failed named-source credential race the finalizing call carries the
// per-source outcomes in attempts: they ride along in details, and a plain
// credential rejection settles as bad_credentials — or provider_unavailable
// when no source could be reached (Audit_Logging_Design.md §3.1, DEV-AUD-5).
// Account-state rejections keep their specific reason (REQ-AUTH-065).
func (h *Handler) loginFailure(ctx context.Context, body *loginRequest, reason string) {
	h.loginFailureExtra(ctx, body, reason, nil)
}

// providerSideReasons are refusals that say something about the installation or the
// identity provider rather than about the person trying to sign in: an unreachable
// provider, a discovery document whose issuer disagrees with the configured one, an
// issuer nobody configured. None of them spends the address's brute-force budget
// (REQ-AUTH-035) — an outage at the IdP must not lock every one of its users out of
// CLARA on top of locking them out of everything else.
var providerSideReasons = map[string]bool{
	"rate_limited":         true,
	"first_factor_expired": true,
	reasonProviderUnavail:  true,
	reasonIssuerMismatch:   true,
	reasonUnknownProvider:  true,
	// The source's answer names no usable or no free username: a directory or provider
	// configuration matter, not a guessed credential (§2.15).
	reasonUsernameInvalid: true,
	"username_taken":      true,
}

// loginFailureExtra records a refused login with details beyond the standard set.
// `extra` carries what Sequence J established when it has established anything —
// issuer, subject, assurance claims observed (REQ-AUTH-084) — and never token
// material, which is why the assertion type does not hold any to begin with
// (REQ-AUTH-036).
func (h *Handler) loginFailureExtra(ctx context.Context, body *loginRequest, reason string, extra map[string]any) {
	// The lockout rejection must not extend itself, and neither does a stale
	// first-factor handle: taking a minute over a code is not a credential
	// attempt, and it must not spend the address's lockout budget (REQ-AUTH-035).
	if !providerSideReasons[reason] && body.lock != "" {
		h.lockouts.failure(body.lock, time.Now())
	}
	if len(body.Attempts) > 0 {
		switch reason {
		case "bad_password", "account_not_found":
			// A failed race is one credential failure, not one per losing
			// attempt — or an outage, when no source could be reached at all.
			reason = "bad_credentials"
			if allAttemptsUnreachable(body.Attempts) {
				reason = "provider_unavailable"
			}
		}
	}
	details := map[string]any{"source": body.Source, "email": body.Email, "reason": reason}
	if body.Username != "" {
		details["username"] = body.Username
	}
	if body.SourceName != "" {
		details["source_name"] = body.SourceName // REQ-AUTH-067
	}
	if len(body.Attempts) > 0 {
		details["attempts"] = body.Attempts
	}
	for k, v := range extra {
		details[k] = v
	}
	_ = h.Audit.Insert(ctx, audit.Entry{
		EventType: audit.LoginFailure, Source: audit.SourceUI,
		Email:   auditAddress(body.Email),
		Details: details,
	})
}

// failedRace records the single login_failure of a named-source credential race
// whose attempts all settled as failed, and answers the rejection the login page
// shows (REQ-API-135, Authentication_Authorization_Design.md §2.9 "All failed").
// It authenticates nothing by construction: no hash check, no reading of the
// password attribute, no last_login_at or auth_source write, no bootstrap
// promotion, and no arrival at the two-factor gate — a first factor nobody
// verified must not open a challenge (REQ-AUTH-055).
//
// Two things still distinguish themselves from the generic credential line. An
// account that is disabled or expired says so, because there the account rather
// than the password is the problem (§2.6 step 4). And an attempt set in which
// every source was unreachable answers provider_unavailable, so the page reports
// an outage instead of implying the user mistyped something (§2.9 step 5).
func (h *Handler) failedRace(ctx context.Context, w http.ResponseWriter, body *loginRequest, u *db.User) {
	if u != nil {
		state, err := authz.CheckActive(ctx, h.Store, h.Audit, h.Cfg, u, time.Now().UTC())
		switch {
		case err != nil:
			errInternal(w)
			return
		case state == authz.AccountExpired:
			h.loginFailure(ctx, body, "account_expired")
			APIError(w, http.StatusForbidden, "account_expired", "this account has expired")
			return
		case state == authz.AccountDisabled:
			h.loginFailure(ctx, body, "account_disabled")
			APIError(w, http.StatusForbidden, "account_disabled", "this account is disabled")
			return
		}
	}

	if allAttemptsUnreachable(body.Attempts) {
		// The audit reason comes from the attempts map (DEV-AUD-5); the response
		// code is the one the web layer maps to "the authentication service is
		// unavailable".
		h.loginFailure(ctx, body, "bad_password")
		APIError(w, http.StatusUnauthorized, "provider_unavailable",
			"the authentication service could not be reached")
		return
	}

	h.loginFailure(ctx, body, "bad_password")
	APIError(w, http.StatusUnauthorized, "bad_password", "invalid username or password")
}

// allAttemptsUnreachable reports whether every attempt of a race settled as
// unreachable — nothing could be contacted, which is an outage rather than a
// wrong password (Audit_Logging_Design.md §3.1). An empty map answers false: that
// is a plain credential rejection, not a race that failed to run.
func allAttemptsUnreachable(attempts map[string]string) bool {
	if len(attempts) == 0 {
		return false
	}
	for _, outcome := range attempts {
		if outcome != "unreachable" {
			return false
		}
	}

	return true
}

// logout implements POST /api/v1/auth/logout (REQ-AUTH-008/015): it records
// the logout event — the PHP layer destroys the session after this call —
// and stores no state itself (GD-1).
func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	u, ok := actor(r)
	if !ok {
		errForbidden(w)
		return
	}
	if err := h.Audit.Insert(r.Context(), audit.Entry{
		EventType: audit.Logout, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email, Details: map[string]any{},
	}); err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// sessionReplay implements POST /api/v1/auth/session-replay (REQ-API-148,
// REQ-AUTH-073). The web layer rotates a session's id every
// SESSION_ROTATE_INTERVAL and keeps the old id only as a pointer to its
// successor; when that old id comes back after the grace window, two parties
// held the same session and one of them should not have. Nothing tells the
// API which one, so it ends every session of the acting account by raising
// its epoch (REQ-AUTH-074) and records session_replay_detected with the
// address that presented the old id. Like logout it keeps no state of its own
// (GD-1): the epoch lives on the users row.
func (h *Handler) sessionReplay(w http.ResponseWriter, r *http.Request) {
	u, ok := actor(r)
	if !ok {
		errForbidden(w)
		return
	}
	ctx := r.Context()
	tx, err := h.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		errInternal(w)
		return
	}
	defer tx.Rollback()
	if err := db.BumpSessionEpoch(ctx, tx, u.ID); err != nil {
		errInternal(w)
		return
	}
	if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
		EventType: audit.SessionReplayDetected, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email,
		// Never the session id: the old one is dead, the new one is not ours to log.
		Details: map[string]any{"ip": dataapi.SourceIP(h.Cfg, r)},
	}); err != nil {
		errInternal(w)
		return
	}
	if err := tx.Commit(); err != nil {
		errInternal(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
