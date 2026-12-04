package admin

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"csms/api/internal/config"
)

// useAdminIdP configures the test provider as the PingFederate deployment of DEV-AUTH-25:
// the login name in `sub` is the username, `hf` names the hospital, and `sectrarolle`
// carrying FionaAdmin makes the account an administrator.
func (e *env) useAdminIdP(t *testing.T) (*testIdP, config.OAuth2Provider) {
	t.Helper()
	idp, _ := e.useIdP(t)
	provider := idp.withProvider(func(p *config.OAuth2Provider) {
		p.UsernameAttr = "sub"
		p.RolesAttr = "hf"
		p.AdminAttr = "sectrarolle"
		p.AdminValue = "FionaAdmin"
	})
	e.Cfg.OAuth2 = []config.OAuth2Provider{provider}
	return idp, provider
}

// adminSignIn signs in through the provider with these ID-token claims and returns the
// login response's user object.
func adminSignIn(t *testing.T, e *env, idp *testIdP, issuer string, claims map[string]any) UserObject {
	t.Helper()
	body := loginArgs("", idp.mint(claims), "")
	body["provider"] = issuer
	rec := e.do("POST", "/api/v1/auth/login", body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var obj UserObject
	e.decode(rec, &obj)
	return obj
}

// isAdminStored reads the stored flag of the account with this username.
func isAdminStored(t *testing.T, e *env, username string) bool {
	t.Helper()
	var v int
	if err := e.Store.DB.QueryRow(`SELECT is_admin FROM users WHERE username = ?`, username).Scan(&v); err != nil {
		t.Fatalf("read is_admin of %s: %v", username, err)
	}
	return v == 1
}

// TestProviderAdminClaimDecidesIsAdmin is Sequence C step 3.6 (REQ-AUTH-111): the claim
// grants on a first sign-in, revokes when the value is gone or the claim is absent, an
// unchanged outcome writes nothing, and each change is one automatic user_updated entry
// without the claim's values.
func TestProviderAdminClaimDecidesIsAdmin(t *testing.T) {
	e := newEnv(t)
	idp, provider := e.useAdminIdP(t)
	e.mustAdmin("keeper@example.org") // another enabled administrator, so revocation may apply

	obj := adminSignIn(t, e, idp, provider.Issuer,
		map[string]any{"sub": "HBUSER1", "hf": "SPHF", "sectrarolle": "FionaAdmin"})
	if obj.Username != "HBUSER1" || !obj.IsAdmin || !isAdminStored(t, e, "HBUSER1") {
		t.Fatalf("first sign-in = %+v, want HBUSER1 created as administrator", obj)
	}
	d := lastAuditDetails(t, e, "user_updated")
	if old, _ := d["is_admin"].(map[string]any); old["old"] != float64(0) || old["new"] != float64(1) ||
		d["automatic"] != true || d["source"] != "oauth2" || d["provider"] != provider.Issuer || d["username"] != "HBUSER1" {
		t.Errorf("grant details = %v", d)
	}
	updates := e.countType("user_updated")

	// Same outcome again: nothing written. A list carrying the value counts.
	obj = adminSignIn(t, e, idp, provider.Issuer,
		map[string]any{"sub": "HBUSER1", "sectrarolle": []string{"FionaUser", " FionaAdmin "}})
	if !obj.IsAdmin || e.countType("user_updated") != updates {
		t.Errorf("repeat sign-in: is_admin = %v, user_updated %d → %d", obj.IsAdmin, updates, e.countType("user_updated"))
	}

	// FionaUser only: revoked, even though nothing else changed at the provider.
	obj = adminSignIn(t, e, idp, provider.Issuer, map[string]any{"sub": "HBUSER1", "sectrarolle": "FionaUser"})
	if obj.IsAdmin || isAdminStored(t, e, "HBUSER1") {
		t.Errorf("FionaUser sign-in kept administration")
	}
	if old, _ := lastAuditDetails(t, e, "user_updated")["is_admin"].(map[string]any); old["new"] != float64(0) {
		t.Errorf("revoke details = %v", old)
	}

	// The comparison is exact: another case is another value.
	if obj = adminSignIn(t, e, idp, provider.Issuer, map[string]any{"sub": "HBUSER1", "sectrarolle": "fionaadmin"}); obj.IsAdmin {
		t.Error("a differently cased value granted administration")
	}

	// A grant made in the Control Panel lasts only until the next sign-in without the claim.
	if _, err := e.Store.DB.Exec(`UPDATE users SET is_admin = 1 WHERE username = 'HBUSER1'`); err != nil {
		t.Fatal(err)
	}
	if obj = adminSignIn(t, e, idp, provider.Issuer, map[string]any{"sub": "HBUSER1"}); obj.IsAdmin {
		t.Error("an absent claim kept a Control Panel grant; the provider is authoritative")
	}

	for _, raw := range e.auditDetailsOf(t, "user_updated", "login_success") {
		if strings.Contains(raw, "Fiona") || strings.Contains(raw, "SPHF") {
			t.Errorf("audit details carry claim values: %s", raw)
		}
	}
}

// TestProviderAdminKeepsLastAdministrator: a sign-in never revokes the only enabled
// administrator (REQ-AUTH-068) — the login completes, nothing is audited.
func TestProviderAdminKeepsLastAdministrator(t *testing.T) {
	e := newEnv(t)
	idp, provider := e.useAdminIdP(t)

	if obj := adminSignIn(t, e, idp, provider.Issuer, map[string]any{"sub": "solo", "sectrarolle": "FionaAdmin"}); !obj.IsAdmin {
		t.Fatal("grant failed")
	}
	updates := e.countType("user_updated")
	obj := adminSignIn(t, e, idp, provider.Issuer, map[string]any{"sub": "solo", "sectrarolle": "FionaUser"})
	if !obj.IsAdmin || !isAdminStored(t, e, "solo") || e.countType("user_updated") != updates {
		t.Errorf("last administrator: is_admin = %v, user_updated %d → %d, want kept and nothing audited",
			obj.IsAdmin, updates, e.countType("user_updated"))
	}
}

// TestProviderAdminFromUserinfo: a claim kept out of the ID token is read from userinfo; an
// unreachable userinfo leaves the flag as stored, one that answers without it revokes.
func TestProviderAdminFromUserinfo(t *testing.T) {
	e := newEnv(t)
	idp, provider := e.useAdminIdP(t)
	e.mustAdmin("keeper@example.org")

	idp.userInfoClaims = map[string]any{"sub": "uiuser", "sectrarolle": "FionaAdmin"}
	if obj := adminSignIn(t, e, idp, provider.Issuer, map[string]any{"sub": "uiuser"}); !obj.IsAdmin {
		t.Fatal("userinfo claim did not grant administration")
	}

	// With the address in the ID token the sign-in itself needs no userinfo, so only the
	// administrator claim meets the outage (without it, the address lookup refuses the
	// login as provider_unavailable first).
	idp.userInfoStatus = http.StatusServiceUnavailable
	withAddress := map[string]any{"sub": "uiuser", "email": "ui@example.org", "email_verified": true}
	if obj := adminSignIn(t, e, idp, provider.Issuer, withAddress); !obj.IsAdmin {
		t.Error("an unreachable userinfo revoked administration; want unchanged")
	}

	idp.userInfoStatus = http.StatusUnauthorized
	if obj := adminSignIn(t, e, idp, provider.Issuer, withAddress); obj.IsAdmin {
		t.Error("a refused userinfo kept administration; want the claim read as absent")
	}

	idp.userInfoStatus = 0
	idp.userInfoClaims = map[string]any{"sub": "someone-else", "sectrarolle": "FionaAdmin"}
	if obj := adminSignIn(t, e, idp, provider.Issuer, withAddress); obj.IsAdmin {
		t.Error("another subject's userinfo granted administration")
	}
}

// TestProviderWithoutAdminClaimLeavesIsAdmin: without OAUTH2_N_ADMIN_ATTR a sign-in never
// touches the flag, whatever the assertion carries.
func TestProviderWithoutAdminClaimLeavesIsAdmin(t *testing.T) {
	e := newEnv(t)
	idp, provider := e.useAdminIdP(t)
	provider.AdminAttr, provider.AdminValue = "", ""
	e.Cfg.OAuth2 = []config.OAuth2Provider{provider}

	if obj := adminSignIn(t, e, idp, provider.Issuer, map[string]any{"sub": "plain", "sectrarolle": "FionaAdmin"}); obj.IsAdmin {
		t.Error("an unconfigured claim granted administration")
	}
	if _, err := e.Store.DB.Exec(`UPDATE users SET is_admin = 1 WHERE username = 'plain'`); err != nil {
		t.Fatal(err)
	}
	if obj := adminSignIn(t, e, idp, provider.Issuer, map[string]any{"sub": "plain"}); !obj.IsAdmin {
		t.Error("a sign-in revoked a Control Panel grant without an administrator claim configured")
	}
}

// TestOAuthDiagnosticPreviewsAdmin: the Authentication Test says whether the claim arrived
// and what a sign-in would decide, and changes no account (§2.11).
func TestOAuthDiagnosticPreviewsAdmin(t *testing.T) {
	e := newEnv(t)
	idp, _ := e.useAdminIdP(t)
	flow := beginOAuthTransaction(t, e, idp)
	idp.tokenClaims = map[string]any{"nonce": flow["nonce"], "sub": "previewed", "sectrarolle": "FionaAdmin"}

	_, body := oauthTestWithAdmin(t, e, flow)
	var report struct {
		AdminPreview map[string]any `json:"admin_preview"`
	}
	if err := json.Unmarshal([]byte(body), &report); err != nil {
		t.Fatalf("decode: %v", err)
	}
	p := report.AdminPreview
	if p["claim"] != "sectrarolle" || p["claim_present"] != true || p["decided"] != true || p["administrator"] != true {
		t.Errorf("admin_preview = %v", p)
	}
	var n int
	if err := e.Store.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE username = 'previewed'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("the test created %d accounts (err %v), want none", n, err)
	}
}

// auditDetailsOf returns the raw details of every audit entry of these types.
func (e *env) auditDetailsOf(t *testing.T, types ...string) []string {
	t.Helper()
	var out []string
	for _, typ := range types {
		rows, err := e.Store.DB.Query(`SELECT details FROM audit_events WHERE event_type = ?`, typ)
		if err != nil {
			t.Fatalf("audit query: %v", err)
		}
		for rows.Next() {
			var raw string
			if err := rows.Scan(&raw); err != nil {
				t.Fatal(err)
			}
			out = append(out, raw)
		}
		rows.Close()
	}
	return out
}
