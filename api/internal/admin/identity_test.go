package admin

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"csms/api/internal/db"
	"csms/api/internal/passhash"
)

// Account identity (Authentication_Authorization_Design.md §2.15, REQ-AUTH-106…110,
// DEV-AUTH-24): the username names the account, the address is optional.

func TestValidUsername(t *testing.T) {
	for s, want := range map[string]bool{
		"hbar": true, " hbar ": true, "Kari.Nordmann": true, "ærlig-ø_1": true,
		strings.Repeat("é", 64): true, strings.Repeat("a", 65): false,
		"": false, "a@b": false, "two words": false, "tab\there": false, "ctl\x01": false,
	} {
		if got := validUsername(s); got != want {
			t.Errorf("validUsername(%q) = %v, want %v", s, got, want)
		}
	}
}

// A local account without an address signs in by its username, in any letter case.
func TestLocalLoginByUsernameWithoutAddress(t *testing.T) {
	e := newEnv(t)
	hash, err := passhash.Hash("hunter2")
	if err != nil {
		t.Fatal(err)
	}
	u := &db.User{Username: "Kari", DisplayName: "Kari", Enabled: true, AuthSource: "local"}
	u.PasswordHash.String, u.PasswordHash.Valid = hash, true
	if _, err := e.Store.CreateUser(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"Kari", "kari", " KARI "} {
		rec := e.do("POST", "/api/v1/auth/login", map[string]any{
			"identifier": id, "source": "local", "password": "hunter2",
		}, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%q: %d %s", id, rec.Code, rec.Body.String())
		}
		var obj UserObject
		e.decode(rec, &obj)
		if obj.Username != "Kari" || obj.Email != nil {
			t.Errorf("%q signed in as %+v", id, obj)
		}
	}
	if d := lastAuditDetails(t, e, "login_success"); d["username"] != "Kari" {
		t.Errorf("login_success details = %v, want username Kari", d)
	}
	// The lockout is per account however it is spelled (Sequence E).
	for i := 0; i < lockoutThreshold; i++ {
		e.do("POST", "/api/v1/auth/verify-password", map[string]any{"identifier": "KARI", "password": "x"}, nil)
	}
	rec := e.do("POST", "/api/v1/auth/login", map[string]any{
		"identifier": "kari", "source": "local", "password": "hunter2",
	}, nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("after %d failures as KARI, kari = %d, want 429", lockoutThreshold, rec.Code)
	}
}

func ldapUserLogin(username, email string) map[string]any {
	body := map[string]any{"username": username, "source": "ldap", "provider": "ldap-1"}
	if email != "" {
		body["email"] = email
	}
	return body
}

// LDAP: a valid UID_ATTR value is the username; the address is optional; a later
// sign-in finds the account by username even when the directory address changed.
func TestLDAPAssertedUsername(t *testing.T) {
	e := newEnv(t)
	rec := e.do("POST", "/api/v1/auth/login", ldapUserLogin("hbar", ""), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("first sign-in: %d %s", rec.Code, rec.Body.String())
	}
	var obj UserObject
	e.decode(rec, &obj)
	if obj.Username != "hbar" || obj.Email != nil || obj.DisplayName != "hbar" {
		t.Errorf("created %+v, want username hbar without address, display name hbar", obj)
	}
	d := lastAuditDetails(t, e, "user_created")
	if d["username"] != "hbar" || d["email"] != nil || d["automatic"] != true {
		t.Errorf("user_created details = %v", d)
	}

	rec = e.do("POST", "/api/v1/auth/login", ldapUserLogin("HBAR", "h.bar@hospital.example.org"), nil)
	var again UserObject
	e.decode(rec, &again)
	if rec.Code != http.StatusOK || again.ID != obj.ID || again.Email != nil {
		t.Errorf("second sign-in = %d %+v; want the same account, address not filled in (REQ-AUTH-110)", rec.Code, again)
	}
	if countUsers(t, e) != 1 {
		t.Errorf("accounts = %d, want 1", countUsers(t, e))
	}
}

// LDAP links by username without a setting: a local account with the directory
// username is the person's account (DEV-AUTH-24).
func TestLDAPLinksToLocalAccountByUsername(t *testing.T) {
	e := newEnv(t)
	local := &db.User{Username: "ola", DisplayName: "Ola", Enabled: true, AuthSource: "local"}
	id, err := e.Store.CreateUser(context.Background(), local)
	if err != nil {
		t.Fatal(err)
	}
	local.ID = id
	rec := e.do("POST", "/api/v1/auth/login", ldapUserLogin("ola", "ola@hospital.example.org"), nil)
	var obj UserObject
	e.decode(rec, &obj)
	if rec.Code != http.StatusOK || obj.ID != local.ID || countUsers(t, e) != 1 {
		t.Errorf("sign-in = %d %+v; want the local account %d", rec.Code, obj, local.ID)
	}
}

// A UID_ATTR value that is not a username (a userPrincipalName) derives the username
// from the address; with neither, the sign-in is refused username_invalid.
func TestLDAPDerivedAndInvalidUsername(t *testing.T) {
	e := newEnv(t)
	e.mustUser("kari@other.example.org") // holds "kari"

	rec := e.do("POST", "/api/v1/auth/login", ldapUserLogin("kari@hospital.example.org", "Kari@hospital.example.org"), nil)
	var obj UserObject
	e.decode(rec, &obj)
	if rec.Code != http.StatusOK || obj.Username != "kari-2" || strOf(obj.Email) != "Kari@hospital.example.org" {
		t.Errorf("derived = %d %+v; want kari-2 with the directory address", rec.Code, obj)
	}

	rec = e.do("POST", "/api/v1/auth/login", ldapUserLogin("x@y", ""), nil)
	if rec.Code != http.StatusUnauthorized || decodeError(t, rec) != "account_not_found" {
		t.Errorf("invalid = %d %s, want 401 account_not_found", rec.Code, rec.Body.String())
	}
	if got := lastAuditDetails(t, e, "login_failure")["reason"]; got != "username_invalid" {
		t.Errorf("reason = %v, want username_invalid", got)
	}
}

// OAuth2 with OAUTH2_N_USERNAME_ATTR: the claim is the username, an unverified or
// absent address is disregarded, a taken username is refused unless the provider links
// by username.
func TestOAuthUsernameClaim(t *testing.T) {
	e := newEnv(t)
	idp, provider := e.useIdP(t)
	provider.UsernameAttr = "sub"
	e.Cfg.OAuth2[0] = provider

	signIn := func(claims map[string]any) (int, UserObject, string) {
		body := loginArgs("", idp.mint(claims), "")
		body["provider"] = provider.Issuer
		rec := e.do("POST", "/api/v1/auth/login", body, nil)
		var obj UserObject
		code := ""
		if rec.Code == http.StatusOK {
			e.decode(rec, &obj)
		} else {
			code = decodeError(t, rec)
		}
		return rec.Code, obj, code
	}

	// PingFederate as observed: sub is the username, no address claim at all.
	status, obj, _ := signIn(map[string]any{"sub": "HBUSER1", "hf": "SPHF"})
	if status != http.StatusOK || obj.Username != "HBUSER1" || obj.Email != nil {
		t.Fatalf("first sign-in = %d %+v", status, obj)
	}
	if d := lastAuditDetails(t, e, "login_success"); d["address_source"] != addressFromIDToken && d["address_source"] != addressDisregarded {
		t.Errorf("login_success address_source = %v", d["address_source"])
	}

	// An unverified address is disregarded, not refused and not stored.
	status, obj, _ = signIn(map[string]any{"sub": "hbuser2", "email": "u2@example.org", "email_verified": false})
	if status != http.StatusOK || obj.Email != nil {
		t.Errorf("unverified address = %d %+v, want signed in without address", status, obj)
	}

	// A username held by a local account is refused while linking is off.
	if _, err := e.Store.CreateUser(context.Background(), &db.User{
		Username: "taken", DisplayName: "T", Enabled: true, AuthSource: "local",
	}); err != nil {
		t.Fatal(err)
	}
	status, _, code := signIn(map[string]any{"sub": "TAKEN"})
	if status != http.StatusUnauthorized || code != "account_not_found" {
		t.Errorf("taken = %d %s, want 401 account_not_found", status, code)
	}
	if got := lastAuditDetails(t, e, "login_failure")["reason"]; got != "username_taken" {
		t.Errorf("reason = %v, want username_taken", got)
	}

	// With OAUTH2_N_LINK_BY_USERNAME=1 the same sign-in takes the local account.
	e.Cfg.OAuth2[0].LinkByUsername = true
	status, obj, _ = signIn(map[string]any{"sub": "TAKEN"})
	if status != http.StatusOK || obj.Username != "taken" {
		t.Errorf("linked = %d %+v, want the local account", status, obj)
	}

	// A username claim that is absent or not valid refuses the sign-in.
	e.Cfg.OAuth2[0].UsernameAttr = "uid"
	status, _, code = signIn(map[string]any{"sub": "s-9", "uid": "has space"})
	if status != http.StatusUnauthorized || code != reasonUsernameInvalid {
		t.Errorf("invalid claim = %d %s, want 401 %s", status, code, reasonUsernameInvalid)
	}
}

// PUT /api/v1/users/{id} renames and changes or removes the address (REQ-API-191).
func TestUpdateUsernameAndAddress(t *testing.T) {
	e := newEnv(t)
	admin := e.mustAdmin("admin@example.org")
	target := e.mustUser("target@example.org")
	e.mustUser("other@example.org")
	path := "/api/v1/users/" + itoa(target.ID)

	for _, c := range []struct {
		body string
		want int
	}{
		{`{"username":"OTHER"}`, http.StatusConflict},
		{`{"email":"Other@example.org"}`, http.StatusConflict},
		{`{"username":"a b"}`, http.StatusBadRequest},
		{`{"email":"not-an-address"}`, http.StatusBadRequest},
		{`{"username":"renamed"}`, http.StatusOK},
		{`{"email":"new@example.org"}`, http.StatusOK},
		{`{"email":null}`, http.StatusOK},
		{`{"email":"again@example.org"}`, http.StatusOK},
		{`{"username":"renamed","email":""}`, http.StatusOK},
	} {
		rec := e.do("PUT", path, c.body, admin)
		if rec.Code != c.want {
			t.Errorf("PUT %s = %d %s, want %d", c.body, rec.Code, rec.Body.String(), c.want)
		}
	}
	if d := lastAuditDetails(t, e, "user_updated"); d["email"] == nil {
		t.Errorf("user_updated details = %v, want an email {old,new}", d)
	}
	u, _ := e.Store.GetUser(context.Background(), target.ID)
	if u.Username != "renamed" || u.Email != "" {
		t.Errorf("stored = (%q, %q), want (renamed, no address)", u.Username, u.Email)
	}

	// Without an address: no invitation, no e-mail second factor (REQ-AUTH-109).
	e.Handler.SendMail = func(string, string, string) error { return nil }
	rec := e.do("POST", path+"/invite", map[string]any{}, admin)
	if rec.Code != http.StatusConflict || decodeError(t, rec) != "no_address" {
		t.Errorf("invite = %d %s, want 409 no_address", rec.Code, rec.Body.String())
	}
	rec = e.do("POST", "/api/v1/users/me/tfa/email/start", map[string]any{}, u)
	if rec.Code != http.StatusConflict || decodeError(t, rec) != "no_address" {
		t.Errorf("tfa email start = %d %s, want 409 no_address", rec.Code, rec.Body.String())
	}

	// Removing the address while the second factor is e-mail is refused.
	other, _ := e.Store.GetUserByUsername(context.Background(), "other")
	e.exec(`INSERT INTO user_two_factor (user_id, method, recovery_codes) VALUES (?, 'email', '[]')`, other.ID)
	rec = e.do("PUT", "/api/v1/users/"+itoa(other.ID), `{"email":null}`, admin)
	if rec.Code != http.StatusConflict {
		t.Errorf("remove address under e-mail 2FA = %d, want 409", rec.Code)
	}
}
