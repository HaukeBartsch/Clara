// Package config implements the Go API's configuration: the canonical
// variable inventory, the defaults, and the startup validation matrix of
// System_Configuration_Design.md §2–§4 (REQ-CFG-001…029).
//
// Normative rules implemented here:
//   - environment variables exclusively; optionally loaded from a .env file
//     in the component's working directory (REQ-CFG-001)
//   - process environment overrides .env values (REQ-CFG-002)
//   - read once at process start, immutable at runtime (REQ-CFG-006)
//   - startup failure names every missing/invalid variable (REQ-CFG-004)
//   - secrets never written to logs; the startup dump masks them (REQ-CFG-021/022)
//   - secrets have no value in source; they come from the environment only (REQ-TECH-017)
package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// minInternalServiceTokenBytes is the shortest secret the service boundary accepts
// outside development. The token lets its holder act as any user (X-Internal-User-Id
// on the admin API), so a length floor is enforced rather than assumed — INSTALL.md §6
// instructs `openssl rand -hex 32`, which is 64 characters, and nothing checked it
// (master-spec finding F8). PHP refuses the same values, per REQ-CFG-004.
const minInternalServiceTokenBytes = 32

// OAuth2Provider is one configured provider (System_Configuration_Design.md §3.4).
type OAuth2Provider struct {
	N            int
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURI  string
	EmailAttr    string
	Names        []string // OAUTH2_N_NAMES — login-page display names (REQ-CFG-032)

	// Sequence J assertion settings (REQ-CFG-035, DEV-AUTH-18). These configure
	// what the API requires of a provider's ID token — the verification itself
	// lives in admin/assertion.go. They are deliberately not read from the
	// provider's own metadata: an IdP advertising `none` or an HMAC algorithm
	// must not be able to describe its way into being believed (REQ-AUTH-077).
	SubjectAttr string // OAUTH2_N_SUBJECT_ATTR, default `sub`
	// AllowUnverifiedEmail is the inverse of OAUTH2_N_REQUIRE_EMAIL_VERIFIED on purpose:
	// a security check must not be switched off by a zero value. Storing it as
	// "require…" would make an unset or hand-built provider accept an unverified
	// address, which is finding F10; stored this way, silence means strict.
	AllowUnverifiedEmail bool     // OAUTH2_N_REQUIRE_EMAIL_VERIFIED=0 (REQ-AUTH-078)
	MinACR               []string // OAUTH2_N_MIN_ACR; empty means no assurance gate (REQ-AUTH-081)
	NonceRequired        bool     // OAUTH2_N_NONCE_REQUIRED, default 0 until the provider is observed echoing it (REQ-AUTH-079)
	IDTokenAlg           string   // OAUTH2_N_ID_TOKEN_ALG, default RS256; asymmetric set only (REQ-AUTH-077)

	// RolesAttr names the claim carrying the provider's role values, which the region
	// mapping turns into a user's automatic preferred region (OAUTH2_N_ROLES_ATTR,
	// REQ-CFG-037, REQ-AUTH-088). Empty — the default — leaves the provider's roles
	// unread. It orders the project overview and grants nothing (REQ-AUTH-089).
	RolesAttr string

	// UsernameAttr names the claim carrying the account's username (OAUTH2_N_USERNAME_ATTR,
	// REQ-CFG-044, REQ-AUTH-107). Empty — the default — derives the username from the
	// address, which then stays required. Set, the address becomes optional: one that is
	// absent or unattested is disregarded instead of refusing the sign-in.
	UsernameAttr string
	// LinkByUsername lets a first sign-in whose subject and address name no account take
	// the existing account with the same username (OAUTH2_N_LINK_BY_USERNAME, REQ-AUTH-108).
	// Only meaningful with UsernameAttr; the configuration check reports it as hardening.
	LinkByUsername bool

	// AdminAttr and AdminValue let the provider decide the account's administrator flag
	// (OAUTH2_N_ADMIN_ATTR / OAUTH2_N_ADMIN_VALUE, REQ-CFG-045, REQ-AUTH-111): every sign-in
	// through it sets is_admin to whether the AdminAttr claim carries AdminValue. Both
	// empty — the default — leave administration to the Control Panel; startup refuses one
	// without the other.
	AdminAttr  string
	AdminValue string

	// PostLogoutRedirectURI is CLARA's GET /auth/logged-out as registered at the provider
	// (OAUTH2_N_POST_LOGOUT_REDIRECT_URI, REQ-CFG-036): sent as post_logout_redirect_uri when
	// Sequence L1 sends the browser to the provider's end_session_endpoint (REQ-AUTH-097).
	// Required for every provider once OIDC_SINGLE_SIGN_OUT=1; empty otherwise.
	PostLogoutRedirectURI string

	// ResponseMode is how the provider returns the authorization response
	// (OAUTH2_N_RESPONSE_MODE, REQ-CFG-041): "query" (default) — a redirect to
	// GET /auth/callback — or "form_post", which asks the provider to POST it, so the code
	// never appears in a URL. The web layer's callback accepts both either way.
	ResponseMode string

	// Scopes is the scope list of the authorization request (OAUTH2_N_SCOPES,
	// REQ-CFG-039): `openid email profile` unless configured, and always carrying
	// `openid`. More scopes change only what the provider may release; claims are still
	// read from the verified assertion through the configured attribute names (REQ-AUTH-076).
	Scopes []string

	// DiscoveryURL is where the provider's metadata document is read when it is not
	// served under the issuer (OAUTH2_N_DISCOVERY_URL, REQ-CFG-040); empty means the
	// conventional address. The document's issuer must still equal Issuer (REQ-AUTH-082):
	// the override moves where metadata is read, never whom tokens are trusted from.
	DiscoveryURL string
}

// DefaultScopes is the scope list of a provider without OAUTH2_N_SCOPES (REQ-CFG-039).
var DefaultScopes = []string{"openid", "email", "profile"}

// discoveryPathSuffix is the conventional location of the metadata document under an
// issuer (OpenID Connect Discovery §4), the one go-oidc derives.
const discoveryPathSuffix = "/.well-known/openid-configuration"

// DiscoveryDocument is the address the provider's metadata is read from: the
// configured override, or the conventional one under the issuer.
func (p OAuth2Provider) DiscoveryDocument() string {
	if p.DiscoveryURL != "" {
		return p.DiscoveryURL
	}
	return strings.TrimSuffix(p.Issuer, "/") + discoveryPathSuffix
}

// scopeTokenRE is RFC 6749 §3.3's scope-token: %x21 / %x23-5B / %x5D-7E, one or more.
var scopeTokenRE = regexp.MustCompile(`^[\x21\x23-\x5B\x5D-\x7E]+$`)

// parseScopes reads OAUTH2_N_SCOPES (REQ-CFG-039): space-separated scope tokens,
// repeats dropped, order kept. A token outside the grammar is returned as bad; a list
// without openid reports noOpenID. Either way scopes is nil.
func parseScopes(raw string) (scopes []string, bad string, noOpenID bool) {
	seen := map[string]bool{}
	for _, s := range strings.Fields(raw) {
		if !scopeTokenRE.MatchString(s) {
			return nil, s, false
		}
		if !seen[s] {
			seen[s] = true
			scopes = append(scopes, s)
		}
	}
	if !seen["openid"] {
		return nil, "", true
	}
	return scopes, "", false
}

// Response modes OAUTH2_N_RESPONSE_MODE accepts (REQ-CFG-041).
const (
	ResponseModeQuery    = "query"
	ResponseModeFormPost = "form_post"
)

// MinACRSet reports whether an assurance gate is configured for this provider.
func (p OAuth2Provider) AssuranceGate() bool { return len(p.MinACR) > 0 }

// asymmetricAlgs is the set OAUTH2_N_ID_TOKEN_ALG accepts, keyed by its
// upper-cased spelling and mapped to the canonical JOSE name go-oidc expects.
// `none` and the HMAC family (HS256/384/512) are excluded by construction, so a
// typo in the environment cannot configure an algorithm that verifies nothing —
// the point of REQ-AUTH-077's startup rule, and the reason the list is
// asymmetric-only rather than "any JOSE algorithm the library knows".
var asymmetricAlgs = map[string]string{
	"RS256": "RS256", "RS384": "RS384", "RS512": "RS512",
	"PS256": "PS256", "PS384": "PS384", "PS512": "PS512",
	"ES256": "ES256", "ES384": "ES384", "ES512": "ES512",
	"EDDSA": "EdDSA",
}

// LDAPServer is one configured server. Servers no longer carry an evaluation
// order (§3.5, DEV-CFG-6): the credential race for a selected source name
// tries all servers registered under it in parallel
// (Authentication_Authorization_Design.md §2.9).
type LDAPServer struct {
	N            int
	URL          string
	BindDN       string
	BindPassword string
	SearchBase   string
	UIDAttr      string
	EmailAttr    string
	NameAttr     string
	Names        []string // LDAP_SERVER_N_NAMES — login-page display names (REQ-CFG-032)
}

// Config is the complete, immutable configuration snapshot (REQ-CFG-006).
type Config struct {
	// §3.1 core
	AppEnv       string
	APIAddr      string
	WebPublicURL string
	LogLevelAPI  string
	LogLevelWeb  string

	// §3.2 database
	DBConnection string
	DBDatabase   string
	DBHost       string
	DBPort       string
	DBUsername   string
	DBPassword   string

	// §3.3 service boundary and bootstrap
	InternalServiceToken   string
	AdminBootstrapEmail    string
	AdminBootstrapPassword string
	// AdminBootstrapEmail2 is the second bootstrap administrator (GD-4, REQ-CFG-042):
	// promoted at login by the same narrow rule as the first (REQ-AUTH-007), never given
	// ADMIN_BOOTSTRAP_PASSWORD, which belongs to the first address alone.
	AdminBootstrapEmail2 string
	LocalLoginNames      []string // LOCAL_LOGIN_NAMES — names the local source is selected by (REQ-CFG-032)

	// §3.4/§3.5 authentication
	OAuth2 []OAuth2Provider
	LDAP   []LDAPServer
	// OAuthJWKSTTLSec bounds how long a fetched provider key set may be reused
	// before a scheduled refetch (OAUTH2_JWKS_TTL, REQ-CFG-035). An unknown `kid`
	// still triggers an immediate refresh on its own (REQ-AUTH-077).
	OAuthJWKSTTLSec int
	// OIDCSingleSignOut turns on Sequence L — sign-out coordinated with every configured
	// OAuth2 provider (OIDC_SINGLE_SIGN_OUT, REQ-CFG-036, REQ-AUTH-083/097…099). Off, the
	// end-session and back-channel endpoints answer 409 single_sign_out_disabled.
	OIDCSingleSignOut bool

	// §3.6 anonymization
	AnonSalt         string
	AnonDateShiftMin int
	AnonDateShiftMax int

	// §3.7 data validation (0 = unset, no application cap)
	MaxValueBytes int

	// §3.8 sessions and CSRF (read here for the startup matrix; owned by the web app)
	SessionDir          string
	SessionCookieName   string
	SessionLifetime     int
	SessionCookieSecure bool

	// §3.9 rate limiting — trusted-proxy ranges only; the enable flag and
	// per-source-IP threshold are system settings in the database
	// (REQ-CFG-020, REQ-API-112/125, DEV-CFG-3)
	TrustedProxyCIDRs []*net.IPNet
	trustedProxyRaw   string

	// §3.10 account policy and time
	AuthInactivityLimitDays  int
	AuthPasswordTokenTTLDays int // AUTH_PASSWORD_TOKEN_TTL_DAYS — invite/reset link lifetime (REQ-CFG-030)
	AppTimezone              string
	appLocation              *time.Location // resolved APP_TIMEZONE, for value offsets

	// §3.11 two-factor authentication (REQ-CFG-027/028/029, GD-21)
	AuthRequire2FA  bool   // AUTH_REQUIRE_2FA — installation-wide mandate
	TotpIssuer      string // label in otpauth:// URIs
	TFAEmailCodeTTL int    // seconds an emailed code stays valid
	SMTPHost        string
	SMTPPort        int
	SMTPSecurity    string // starttls | tls | none
	SMTPUsername    string
	SMTPPassword    string // masked in dump and logs (REQ-CFG-021)
	OTPMailFrom     string // sender of login codes; required with SMTP_HOST

	// §3.12 appearance (web; validated here for the shared matrix)
	UITheme string // UI_THEME — installation default theme (GD-26, REQ-CFG-031)

	// §3.14 sign-in for registered clients (REQ-CFG-038, Sequence K): the other
	// applications of this installation — FIONA — that CLARA signs users in to.
	SSOClients []SSOClient
}

// SSOClient is one registered client of Sequence K (REQ-AUTH-092,
// Authentication_Authorization_Design.md §2.13). CLARA is its sign-in page: the
// client sends the browser to /sso/authorize and redeems the code it gets back.
type SSOClient struct {
	N           int
	ID          string // SSO_CLIENT_N_ID — the client_id the client presents
	Name        string // SSO_CLIENT_N_NAME, default ID — shown to the user
	Secret      string // SSO_CLIENT_N_SECRET — masked in dump and logs (REQ-CFG-021)
	RedirectURI string // SSO_CLIENT_N_REDIRECT_URI — compared exactly, never as a prefix
	LogoutURI   string // SSO_CLIENT_N_LOGOUT_URI — where sign-out returns; optional
}

// SSOClientByID returns the registered client with this client_id, or nil.
func (c *Config) SSOClientByID(id string) *SSOClient {
	if id == "" {
		return nil
	}
	for i := range c.SSOClients {
		if c.SSOClients[i].ID == id {
			return &c.SSOClients[i]
		}
	}
	return nil
}

// ssoClientIDPattern is the shape of SSO_CLIENT_N_ID: short, lower case, safe in a
// URL and an audit detail without escaping.
var ssoClientIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// validClientURI reports whether raw is an absolute http(s) URL without a fragment.
// Plain http is accepted only outside production: the code and the user travel on it.
func validClientURI(raw string, production bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Fragment != "" || u.User != nil {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && !production)
}

// UIThemes is the set of installed theme identifiers (REQ-TECH-027): the
// standard stylesheet plus the vendored Bootswatch themes. The web layer
// serves exactly one of these per page; a personal override on the user row
// must name one of them or be NULL (REQ-API-122). Growing the set means
// vendoring a theme file and appending here — no schema change.
var UIThemes = []string{"bootstrap", "darkly", "yeti", "slate", "united", "materia"}

// ValidUITheme reports whether id names an installed theme.
func ValidUITheme(id string) bool {
	for _, t := range UIThemes {
		if t == id {
			return true
		}
	}
	return false
}

// SMTPConfigured reports whether the relay needed to deliver email login
// codes is usable (REQ-AUTH-057).
func (c *Config) SMTPConfigured() bool { return c.SMTPHost != "" }

// AppLocation returns the resolved timezone location for the default
// collection offset (REQ-CFG-026, REQ-VAL-041).
func (c *Config) AppLocation() *time.Location {
	if c.appLocation != nil {
		return c.appLocation
	}
	return time.UTC
}

// IsTrustedProxy reports whether ip sits inside a configured trusted-proxy
// range — only then may the proxy-provided X-Real-IP header be authoritative
// for rate limiting (REQ-API-125).
func (c *Config) IsTrustedProxy(ip net.IP) bool {
	if ip == nil {
		return false
	}
	for _, n := range c.TrustedProxyCIDRs {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// Load parses the environment and .env file, applies the defaults of §3,
// and runs the required-at-startup matrix of §4.1. The returned error
// names every missing or invalid variable (REQ-CFG-004).
func Load() (*Config, error) {
	file := loadDotEnv(".env")

	get := func(key string) string {
		if v, ok := os.LookupEnv(key); ok {
			return v
		}
		return file[key]
	}

	cfg := &Config{}
	var errs []string
	fail := func(format string, args ...any) {
		errs = append(errs, fmt.Sprintf(format, args...))
	}

	// §3.1 core
	cfg.AppEnv = getOr(get, "APP_ENV", "development")
	switch cfg.AppEnv {
	case "development", "production":
	default:
		fail("APP_ENV: %q (want development or production)", cfg.AppEnv)
	}
	production := cfg.AppEnv == "production"
	cfg.APIAddr = getOr(get, "API_ADDR", "127.0.0.1:8080")
	// The administration surface takes its actor from two headers the PHP layer sets — a shared
	// service token proving the caller is this application, and an id naming the account to act
	// as (Authentication_Authorization_Design.md §2.3). That makes one secret the entire
	// credential: whoever reaches this port holding it may act as any account, root included.
	// The default bind keeps that answerable only from the host itself (REQ-CFG-033). Rebinding is something an
	// operator may genuinely want (the API on its own host), but in production it has to be asked
	// for by name rather than arrive as a side effect of editing one line of .env.
	if production && !isLoopbackAddr(cfg.APIAddr) && get("API_ALLOW_REMOTE") != "1" {
		fail("API_ADDR: %q binds outside the host, and production refuses that without API_ALLOW_REMOTE=1 — "+
			"the internal service token is all that stands between this port and acting as any account; "+
			"bind to 127.0.0.1, or set API_ALLOW_REMOTE=1 only behind mTLS or a host you control end to end",
			cfg.APIAddr)
	}
	cfg.WebPublicURL = strings.TrimRight(get("WEB_PUBLIC_URL"), "/")
	if production && cfg.WebPublicURL == "" {
		fail("WEB_PUBLIC_URL: missing (required in production — redirect URIs must be absolute)")
	}
	defaultLevel := "debug"
	if production {
		defaultLevel = "info"
	}
	cfg.LogLevelAPI = getOr(get, "LOG_LEVEL_API", defaultLevel)
	cfg.LogLevelWeb = getOr(get, "LOG_LEVEL_WEB", defaultLevel)
	for name, level := range map[string]string{"LOG_LEVEL_API": cfg.LogLevelAPI, "LOG_LEVEL_WEB": cfg.LogLevelWeb} {
		switch level {
		case "debug", "info", "warn", "error":
		default:
			fail("%s: %q (want debug, info, warn or error)", name, level)
		}
	}

	// §3.2 database
	defaultEngine := "sqlite"
	if production {
		defaultEngine = "mariadb"
	}
	cfg.DBConnection = getOr(get, "DB_CONNECTION", defaultEngine)
	switch cfg.DBConnection {
	case "sqlite", "mariadb":
	default:
		fail("DB_CONNECTION: %q (want sqlite or mariadb)", cfg.DBConnection)
	}
	cfg.DBDatabase = getOr(get, "DB_DATABASE", "./data/app.sqlite")
	cfg.DBHost = getOr(get, "DB_HOST", "127.0.0.1")
	cfg.DBPort = getOr(get, "DB_PORT", "3306")
	cfg.DBUsername = get("DB_USERNAME")
	cfg.DBPassword = get("DB_PASSWORD")
	if cfg.DBConnection == "mariadb" {
		for _, key := range []string{"DB_HOST", "DB_USERNAME", "DB_PASSWORD"} {
			if get(key) == "" {
				fail("%s: missing (required when DB_CONNECTION=mariadb)", key)
			}
		}
	}

	// §3.3 service boundary and bootstrap
	cfg.InternalServiceToken = getOr(get, "INTERNAL_SERVICE_TOKEN", "dev-internal-token")
	if production && cfg.InternalServiceToken == "" {
		fail("INTERNAL_SERVICE_TOKEN: missing (required in production — no default)")
	}
	if production && cfg.InternalServiceToken == "dev-internal-token" {
		fail("INTERNAL_SERVICE_TOKEN: the development default is accepted only when APP_ENV=development")
	}
	if production && len(cfg.InternalServiceToken) < minInternalServiceTokenBytes {
		fail("INTERNAL_SERVICE_TOKEN: %d bytes is under the %d-byte minimum — openssl rand -hex 32 issues one",
			len(cfg.InternalServiceToken), minInternalServiceTokenBytes)
	}
	cfg.AdminBootstrapEmail = get("ADMIN_BOOTSTRAP_EMAIL")
	cfg.AdminBootstrapPassword = get("ADMIN_BOOTSTRAP_PASSWORD")
	cfg.AdminBootstrapEmail2 = get("ADMIN_BOOTSTRAP_EMAIL_2")
	if cfg.AdminBootstrapEmail2 != "" {
		switch {
		case cfg.AdminBootstrapEmail == "":
			fail("ADMIN_BOOTSTRAP_EMAIL_2: set without ADMIN_BOOTSTRAP_EMAIL — name the first administrator first")
		case !looksLikeEmail(cfg.AdminBootstrapEmail2):
			fail("ADMIN_BOOTSTRAP_EMAIL_2: %q is not an email address", cfg.AdminBootstrapEmail2)
		case strings.EqualFold(cfg.AdminBootstrapEmail2, cfg.AdminBootstrapEmail):
			fail("ADMIN_BOOTSTRAP_EMAIL_2: the same address as ADMIN_BOOTSTRAP_EMAIL")
		}
	}
	rawLocalNames := get("LOCAL_LOGIN_NAMES")
	names, ok := parseNameList(rawLocalNames)
	if !ok {
		fail("LOCAL_LOGIN_NAMES: %q contains an entry that is empty after trimming (REQ-CFG-032)", rawLocalNames)
	}
	cfg.LocalLoginNames = names

	// OAUTH2_JWKS_TTL (REQ-CFG-035) bounds how long a fetched provider key set may
	// be reused. A non-positive value is rejected rather than defaulted: "0" reads
	// like "no cache" and means "never refetch", which is the opposite of what an
	// operator typing it intends. An unknown `kid` refreshes immediately whatever
	// this says (REQ-AUTH-077).
	cfg.OAuthJWKSTTLSec = 3600
	if raw := get("OAUTH2_JWKS_TTL"); raw != "" {
		ttl, err := strconv.Atoi(raw)
		switch {
		case err != nil || ttl < 1:
			fail("OAUTH2_JWKS_TTL: %q is not a positive number of seconds (REQ-CFG-035)", raw)
		default:
			cfg.OAuthJWKSTTLSec = ttl
		}
	}

	// §3.4 OAuth2 providers 1–3
	for n := 1; n <= 3; n++ {
		issuer := get(fmt.Sprintf("OAUTH2_%d_ISSUER", n))
		if issuer == "" {
			continue
		}
		p := OAuth2Provider{N: n, Issuer: issuer, EmailAttr: getOr(get, fmt.Sprintf("OAUTH2_%d_EMAIL_ATTR", n), "email")}
		p.ClientID = get(fmt.Sprintf("OAUTH2_%d_CLIENT_ID", n))
		p.ClientSecret = get(fmt.Sprintf("OAUTH2_%d_CLIENT_SECRET", n))
		if p.ClientID == "" {
			fail("OAUTH2_%d_CLIENT_ID: missing (required for a provider with OAUTH2_%d_ISSUER)", n, n)
		}
		if p.ClientSecret == "" {
			fail("OAUTH2_%d_CLIENT_SECRET: missing (required for a provider with OAUTH2_%d_ISSUER)", n, n)
		}
		p.RedirectURI = getOr(get, fmt.Sprintf("OAUTH2_%d_REDIRECT_URI", n), cfg.WebPublicURL+"/auth/callback")
		rawNames := get(fmt.Sprintf("OAUTH2_%d_NAMES", n))
		names, ok := parseNameList(rawNames)
		if !ok {
			fail("OAUTH2_%d_NAMES: %q contains an entry that is empty after trimming (REQ-CFG-032)", n, rawNames)
		}
		p.Names = names

		// Sequence J: what this provider's assertion has to satisfy (REQ-CFG-035).
		// The signing algorithm is validated rather than defaulted-on-error — an
		// installation that asks for PS256 and quietly accepts whatever the token
		// header names instead would have no algorithm pin at all (REQ-AUTH-077).
		p.SubjectAttr = strings.TrimSpace(getOr(get, fmt.Sprintf("OAUTH2_%d_SUBJECT_ATTR", n), "sub"))
		if p.SubjectAttr == "" {
			fail("OAUTH2_%d_SUBJECT_ATTR: empty — name the claim carrying the stable provider subject, or unset it for `sub` (REQ-CFG-035)", n)
			p.SubjectAttr = "sub"
		}
		p.AllowUnverifiedEmail = !getBool(get, fmt.Sprintf("OAUTH2_%d_REQUIRE_EMAIL_VERIFIED", n), true) // inverted: see the field comment
		if raw := get(fmt.Sprintf("OAUTH2_%d_MIN_ACR", n)); raw != "" {
			for _, v := range strings.Split(raw, ",") {
				if t := strings.TrimSpace(v); t != "" {
					p.MinACR = append(p.MinACR, t)
				}
			}
		}
		// Absent means "not yet observed", not "satisfied": REQ-AUTH-079 reports an
		// unset value as unknown rather than treating a missing nonce as harmless.
		p.NonceRequired = getBool(get, fmt.Sprintf("OAUTH2_%d_NONCE_REQUIRED", n), false)
		rawAlg := strings.TrimSpace(getOr(get, fmt.Sprintf("OAUTH2_%d_ID_TOKEN_ALG", n), "RS256"))
		alg, ok := asymmetricAlgs[strings.ToUpper(rawAlg)]
		if !ok {
			fail("OAUTH2_%d_ID_TOKEN_ALG: %q is not an asymmetric signing algorithm — `none` and the HMAC family cannot be configured (REQ-AUTH-077)", n, rawAlg)
			alg = "RS256"
		}
		p.IDTokenAlg = alg

		// One claim name or nothing (REQ-CFG-037): a list or a value with spaces is a
		// misreading of the key, and guessing which claim was meant would make sign-in
		// regions depend on that guess.
		p.RolesAttr = strings.TrimSpace(get(fmt.Sprintf("OAUTH2_%d_ROLES_ATTR", n)))
		if strings.ContainsAny(p.RolesAttr, " \t,") {
			fail("OAUTH2_%d_ROLES_ATTR: %q is not a single claim name (REQ-CFG-037)", n, p.RolesAttr)
			p.RolesAttr = ""
		}

		// The username claim (REQ-CFG-044): one claim name, like the roles claim. Linking
		// by it is an opt-in that needs the claim — without one there is no asserted
		// username to link by, and a derived one never links (REQ-AUTH-108).
		p.UsernameAttr = strings.TrimSpace(get(fmt.Sprintf("OAUTH2_%d_USERNAME_ATTR", n)))
		if strings.ContainsAny(p.UsernameAttr, " \t,") {
			fail("OAUTH2_%d_USERNAME_ATTR: %q is not a single claim name (REQ-CFG-044)", n, p.UsernameAttr)
			p.UsernameAttr = ""
		}
		switch raw := strings.TrimSpace(get(fmt.Sprintf("OAUTH2_%d_LINK_BY_USERNAME", n))); raw {
		case "", "0":
		case "1":
			p.LinkByUsername = true
			if p.UsernameAttr == "" {
				fail("OAUTH2_%d_LINK_BY_USERNAME=1 needs OAUTH2_%d_USERNAME_ATTR — a username derived from the address never links (REQ-CFG-044)", n, n)
			}
		default:
			fail("OAUTH2_%d_LINK_BY_USERNAME: %q (want 0 or 1 — REQ-CFG-044)", n, raw)
		}

		// The administrator claim (REQ-CFG-045): a claim name and the value that grants
		// administration, both or neither. Half a setting would either grant nothing while
		// looking configured or match a value nobody chose.
		p.AdminAttr = strings.TrimSpace(get(fmt.Sprintf("OAUTH2_%d_ADMIN_ATTR", n)))
		p.AdminValue = strings.TrimSpace(get(fmt.Sprintf("OAUTH2_%d_ADMIN_VALUE", n)))
		switch {
		case strings.ContainsAny(p.AdminAttr, " \t,"):
			fail("OAUTH2_%d_ADMIN_ATTR: %q is not a single claim name (REQ-CFG-045)", n, p.AdminAttr)
			p.AdminAttr, p.AdminValue = "", ""
		case p.AdminAttr != "" && p.AdminValue == "":
			fail("OAUTH2_%d_ADMIN_ATTR needs OAUTH2_%d_ADMIN_VALUE — the value that makes an account an administrator (REQ-CFG-045)", n, n)
			p.AdminAttr = ""
		case p.AdminAttr == "" && p.AdminValue != "":
			fail("OAUTH2_%d_ADMIN_VALUE needs OAUTH2_%d_ADMIN_ATTR — the claim to look for it in (REQ-CFG-045)", n, n)
			p.AdminValue = ""
		}

		p.PostLogoutRedirectURI = strings.TrimSpace(get(fmt.Sprintf("OAUTH2_%d_POST_LOGOUT_REDIRECT_URI", n)))
		if p.PostLogoutRedirectURI != "" && !validClientURI(p.PostLogoutRedirectURI, production) {
			fail("OAUTH2_%d_POST_LOGOUT_REDIRECT_URI: %q (want an absolute https URL without a fragment; http only when APP_ENV=development — REQ-CFG-036)",
				n, p.PostLogoutRedirectURI)
		}

		switch mode := strings.TrimSpace(get(fmt.Sprintf("OAUTH2_%d_RESPONSE_MODE", n))); mode {
		case "", ResponseModeQuery:
			p.ResponseMode = ResponseModeQuery
		case ResponseModeFormPost:
			p.ResponseMode = ResponseModeFormPost
		default:
			fail("OAUTH2_%d_RESPONSE_MODE: %q (want query or form_post — REQ-CFG-041)", n, mode)
		}

		// The whole scope list, not an addition to it (REQ-CFG-039). Without `openid` the
		// provider answers as plain OAuth2 and no ID token arrives — a comma-separated list
		// is one token to RFC 6749, so it lands here too — and a token outside the grammar (a
		// quote, a backslash) cannot be sent at all. Both refuse startup rather than fail at
		// the provider's sign-in page.
		p.Scopes = append([]string(nil), DefaultScopes...)
		if raw := strings.TrimSpace(get(fmt.Sprintf("OAUTH2_%d_SCOPES", n))); raw != "" {
			scopes, bad, noOpenID := parseScopes(raw)
			switch {
			case bad != "":
				fail("OAUTH2_%d_SCOPES: %q is not a scope token (RFC 6749 §3.3; separate scopes with spaces — REQ-CFG-039)", n, bad)
			case noOpenID:
				fail("OAUTH2_%d_SCOPES: %q leaves out openid, which every request must carry (REQ-CFG-039)", n, raw)
			default:
				p.Scopes = scopes
			}
		}

		// Where discovery is read when the provider does not serve it under the issuer
		// (REQ-CFG-040). Same address rules as the post-logout address: absolute, no
		// credentials or fragment, https except under APP_ENV=development.
		p.DiscoveryURL = strings.TrimSpace(get(fmt.Sprintf("OAUTH2_%d_DISCOVERY_URL", n)))
		if p.DiscoveryURL != "" && !validClientURI(p.DiscoveryURL, production) {
			fail("OAUTH2_%d_DISCOVERY_URL: %q (want an absolute https URL without credentials or a fragment; http only when APP_ENV=development — REQ-CFG-040)",
				n, p.DiscoveryURL)
		}

		cfg.OAuth2 = append(cfg.OAuth2, p)
	}

	// Single sign-out (REQ-CFG-036). Only 0 or 1: a sign-out that silently does not reach
	// the provider is the failure this switch exists to prevent, so a value that could be
	// read either way refuses startup instead of falling back to a default. With 1, each
	// provider needs the post-logout address it registered (the other half — the back-channel
	// path — is the web layer's to check), and its subject claim must be `sub`: a logout token
	// names its subject as `sub`, so links stored from another claim would never match
	// (REQ-AUTH-099).
	switch raw := strings.TrimSpace(get("OIDC_SINGLE_SIGN_OUT")); raw {
	case "", "0":
	case "1":
		cfg.OIDCSingleSignOut = true
	default:
		fail("OIDC_SINGLE_SIGN_OUT: %q (want 0 or 1 — REQ-CFG-036)", raw)
	}
	if cfg.OIDCSingleSignOut {
		for _, p := range cfg.OAuth2 {
			if p.PostLogoutRedirectURI == "" {
				fail("OAUTH2_%d_POST_LOGOUT_REDIRECT_URI: missing (required with OIDC_SINGLE_SIGN_OUT=1 — normally WEB_PUBLIC_URL + /auth/logged-out, REQ-CFG-036)", p.N)
			}
			if p.SubjectAttr != "sub" {
				fail("OAUTH2_%d_SUBJECT_ATTR: %q cannot be combined with OIDC_SINGLE_SIGN_OUT=1 — a logout token names its subject as `sub` (REQ-CFG-036, REQ-AUTH-099)", p.N, p.SubjectAttr)
			}
		}
	}

	// §3.5 LDAP servers 1–3
	for n := 1; n <= 3; n++ {
		url := get(fmt.Sprintf("LDAP_SERVER_%d_URL", n))
		if url == "" {
			continue
		}
		s := LDAPServer{
			N:            n,
			URL:          url,
			SearchBase:   get(fmt.Sprintf("LDAP_SERVER_%d_SEARCH_BASE", n)),
			UIDAttr:      getOr(get, fmt.Sprintf("LDAP_SERVER_%d_UID_ATTR", n), "uid"),
			EmailAttr:    getOr(get, fmt.Sprintf("LDAP_SERVER_%d_EMAIL_ATTR", n), "mail"),
			NameAttr:     getOr(get, fmt.Sprintf("LDAP_SERVER_%d_NAME_ATTR", n), "cn"),
			BindDN:       getOr(get, fmt.Sprintf("LDAP_SERVER_%d_BIND_DN", n), ""),
			BindPassword: get(fmt.Sprintf("LDAP_SERVER_%d_BIND_PASSWORD", n)),
		}
		if s.SearchBase == "" {
			fail("LDAP_SERVER_%d_SEARCH_BASE: missing (required when LDAP_SERVER_%d_URL is set)", n, n)
		}
		rawNames := get(fmt.Sprintf("LDAP_SERVER_%d_NAMES", n))
		names, ok := parseNameList(rawNames)
		if !ok {
			fail("LDAP_SERVER_%d_NAMES: %q contains an entry that is empty after trimming (REQ-CFG-032)", n, rawNames)
		}
		s.Names = names
		cfg.LDAP = append(cfg.LDAP, s)
	}

	// §4.1: an authentication path must exist — an IdP, an LDAP server, or
	// the table-based bootstrap (GD-18, REQ-CFG-025).
	if len(cfg.OAuth2) == 0 && len(cfg.LDAP) == 0 {
		if cfg.AdminBootstrapEmail == "" {
			fail("ADMIN_BOOTSTRAP_EMAIL: missing (required when no OAuth2 provider and no LDAP server are configured)")
		}
		if cfg.AdminBootstrapPassword == "" {
			fail("ADMIN_BOOTSTRAP_PASSWORD: missing (required when no OAuth2 provider and no LDAP server are configured)")
		}
	}

	// §3.6 anonymization
	cfg.AnonSalt = getOr(get, "ANON_SALT", "dev-anon-salt")
	if production && cfg.AnonSalt == "" {
		fail("ANON_SALT: missing (required in production — no default)")
	}
	if production && cfg.AnonSalt == "dev-anon-salt" {
		fail("ANON_SALT: the development default is accepted only when APP_ENV=development")
	}
	cfg.AnonDateShiftMin = getInt(get, "ANON_DATE_SHIFT_MIN", 0)
	cfg.AnonDateShiftMax = getInt(get, "ANON_DATE_SHIFT_MAX", 364)
	if cfg.AnonDateShiftMin < 0 {
		fail("ANON_DATE_SHIFT_MIN: %d (want >= 0)", cfg.AnonDateShiftMin)
	}
	if cfg.AnonDateShiftMax < cfg.AnonDateShiftMin {
		fail("ANON_DATE_SHIFT_MAX: %d (want >= ANON_DATE_SHIFT_MIN = %d)", cfg.AnonDateShiftMax, cfg.AnonDateShiftMin)
	}

	// §3.7 data validation
	cfg.MaxValueBytes = getInt(get, "MAX_VALUE_BYTES", 0)
	if cfg.MaxValueBytes < 0 {
		fail("MAX_VALUE_BYTES: %d (want >= 0; 0 = no cap)", cfg.MaxValueBytes)
	}

	// §3.8 sessions and CSRF (web-owned; validated here for the shared matrix)
	cfg.SessionDir = getOr(get, "SESSION_DIR", os.TempDir())
	cfg.SessionCookieName = getOr(get, "SESSION_COOKIE_NAME", "csms_session")
	cfg.SessionLifetime = getInt(get, "SESSION_LIFETIME", 28800)
	cfg.SessionCookieSecure = getBool(get, "SESSION_COOKIE_SECURE", production)
	if cfg.SessionLifetime <= 0 {
		fail("SESSION_LIFETIME: %d (want > 0 seconds)", cfg.SessionLifetime)
	}
	// REQ-CFG-017: SESSION_DIR must be a directory and never the application database file.
	if cfg.DBConnection == "sqlite" && filepath.Clean(cfg.SessionDir) == filepath.Clean(cfg.DBDatabase) {
		fail("SESSION_DIR: %q is the application database file (must be a separate directory)", cfg.SessionDir)
	}
	if fi, err := os.Stat(cfg.SessionDir); err == nil && !fi.IsDir() {
		fail("SESSION_DIR: %q is not a directory", cfg.SessionDir)
	}

	// §3.9 rate limiting — trusted-proxy ranges only; thresholds live in
	// system_settings, edited in the administration interface (REQ-CFG-020).
	cfg.trustedProxyRaw = getOr(get, "TRUSTED_PROXY_CIDRS", "127.0.0.0/8,::1")
	for _, part := range strings.Split(cfg.trustedProxyRaw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if _, n, err := net.ParseCIDR(part); err == nil {
			cfg.TrustedProxyCIDRs = append(cfg.TrustedProxyCIDRs, n)
			continue
		}
		if ip := net.ParseIP(part); ip != nil { // bare address = single-host range
			mask := net.CIDRMask(32, 32)
			if ip.To4() == nil {
				mask = net.CIDRMask(128, 128)
			}
			cfg.TrustedProxyCIDRs = append(cfg.TrustedProxyCIDRs, &net.IPNet{IP: ip, Mask: mask})
			continue
		}
		fail("TRUSTED_PROXY_CIDRS: %q is not a CIDR range or IP address", part)
	}

	// §3.10 account policy and time
	cfg.AuthInactivityLimitDays = getInt(get, "AUTH_INACTIVITY_LIMIT_DAYS", 180)
	if cfg.AuthInactivityLimitDays < 0 {
		fail("AUTH_INACTIVITY_LIMIT_DAYS: %d (want >= 0; 0 = rule off)", cfg.AuthInactivityLimitDays)
	}
	cfg.AuthPasswordTokenTTLDays = getInt(get, "AUTH_PASSWORD_TOKEN_TTL_DAYS", 7)
	if cfg.AuthPasswordTokenTTLDays <= 0 {
		fail("AUTH_PASSWORD_TOKEN_TTL_DAYS: %d (want > 0 days — Sequence H token lifetime)", cfg.AuthPasswordTokenTTLDays)
	}
	cfg.AppTimezone = getOr(get, "APP_TIMEZONE", "UTC")
	if loc, err := time.LoadLocation(cfg.AppTimezone); err != nil {
		fail("APP_TIMEZONE: %q is not a resolvable IANA timezone (%v)", cfg.AppTimezone, err)
	} else {
		cfg.appLocation = loc
	}

	// §3.11 two-factor authentication (REQ-CFG-027/028/029)
	cfg.AuthRequire2FA = getBool(get, "AUTH_REQUIRE_2FA", false)
	cfg.TotpIssuer = getOr(get, "TOTP_ISSUER", "CLARA")
	cfg.TFAEmailCodeTTL = getInt(get, "TFA_EMAIL_CODE_TTL", 600)
	if cfg.TFAEmailCodeTTL <= 0 {
		fail("TFA_EMAIL_CODE_TTL: %d (want > 0 seconds)", cfg.TFAEmailCodeTTL)
	}
	cfg.SMTPHost = get("SMTP_HOST")
	cfg.SMTPPort = getInt(get, "SMTP_PORT", 587)
	cfg.SMTPSecurity = strings.ToLower(getOr(get, "SMTP_SECURITY", "starttls"))
	switch cfg.SMTPSecurity {
	case "starttls", "tls", "none":
	default:
		fail("SMTP_SECURITY: %q (want starttls, tls or none)", cfg.SMTPSecurity)
	}
	cfg.SMTPUsername = get("SMTP_USERNAME")
	cfg.SMTPPassword = get("SMTP_PASSWORD")
	cfg.OTPMailFrom = get("OTP_MAIL_FROM")
	if cfg.SMTPHost != "" {
		if cfg.OTPMailFrom == "" {
			fail("OTP_MAIL_FROM: missing (required when SMTP_HOST is set — login codes need a sender address)")
		}
		if cfg.SMTPPort < 1 || cfg.SMTPPort > 65535 {
			fail("SMTP_PORT: %d (want 1…65535)", cfg.SMTPPort)
		}
	}

	// §3.12 appearance (web-owned; validated here for the shared matrix).
	// The API never serves CSS — it only refuses an unknown installation
	// default so the web layer can trust the value (GD-26, REQ-CFG-031).
	cfg.UITheme = getOr(get, "UI_THEME", "bootstrap")
	if !ValidUITheme(cfg.UITheme) {
		fail("UI_THEME: %q (want one of %s)", cfg.UITheme, strings.Join(UIThemes, ", "))
	}

	// §3.14 registered sign-in clients 1–3 (REQ-CFG-038, Sequence K). A client is
	// registered by its ID; the rest is then required, because a client CLARA cannot
	// authenticate or whose return address it cannot pin is not a client but an open
	// redirect with a name.
	for n := 1; n <= 3; n++ {
		id := strings.TrimSpace(get(fmt.Sprintf("SSO_CLIENT_%d_ID", n)))
		if id == "" {
			continue
		}
		c := SSOClient{
			N:           n,
			ID:          id,
			Name:        strings.TrimSpace(getOr(get, fmt.Sprintf("SSO_CLIENT_%d_NAME", n), id)),
			Secret:      get(fmt.Sprintf("SSO_CLIENT_%d_SECRET", n)),
			RedirectURI: strings.TrimSpace(get(fmt.Sprintf("SSO_CLIENT_%d_REDIRECT_URI", n))),
			LogoutURI:   strings.TrimSpace(get(fmt.Sprintf("SSO_CLIENT_%d_LOGOUT_URI", n))),
		}
		if !ssoClientIDPattern.MatchString(c.ID) {
			fail("SSO_CLIENT_%d_ID: %q (want 1–64 characters of a-z, 0-9, _ and -, starting with a letter or digit)", n, c.ID)
		}
		if other := cfg.SSOClientByID(c.ID); other != nil {
			fail("SSO_CLIENT_%d_ID: %q is already SSO_CLIENT_%d_ID (each client id names one client)", n, c.ID, other.N)
		}
		switch {
		case c.Secret == "":
			fail("SSO_CLIENT_%d_SECRET: missing (required for a client with SSO_CLIENT_%d_ID)", n, n)
		case production && len(c.Secret) < minInternalServiceTokenBytes:
			fail("SSO_CLIENT_%d_SECRET: %d bytes is under the %d-byte minimum — openssl rand -hex 32 issues one",
				n, len(c.Secret), minInternalServiceTokenBytes)
		}
		if !validClientURI(c.RedirectURI, production) {
			fail("SSO_CLIENT_%d_REDIRECT_URI: %q (required — an absolute https URL without a fragment; http only when APP_ENV=development)",
				n, c.RedirectURI)
		}
		if c.LogoutURI != "" && !validClientURI(c.LogoutURI, production) {
			fail("SSO_CLIENT_%d_LOGOUT_URI: %q (want an absolute https URL without a fragment, or unset; http only when APP_ENV=development)",
				n, c.LogoutURI)
		}
		cfg.SSOClients = append(cfg.SSOClients, c)
	}

	if len(errs) > 0 {
		return nil, fmt.Errorf("configuration invalid:\n  %s", strings.Join(errs, "\n  "))
	}
	return cfg, nil
}

// isLoopbackAddr reports whether a listen address can only be reached on the host itself. An
// empty host (":8080") binds every interface, so it reads like a local default while answering
// on the network — hence the explicit false. Names are resolved by parse, not lookup: "localhost"
// is taken at its word and anything else that is not an IP is treated as remote-capable, which is
// the safe direction for a check whose failure mode is impersonation.
func isLoopbackAddr(addr string) bool {
	i := strings.LastIndex(addr, ":")
	if i < 0 {
		return false // no port: net/http could not bind it anyway
	}
	host := strings.Trim(addr[:i], "[]")
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Production reports whether APP_ENV is production.
func (c *Config) Production() bool { return c.AppEnv == "production" }

// Mask returns a copy of the config with every secret value replaced by
// "***" (REQ-CFG-021), safe to log or render.
func (c *Config) Masked() *Config {
	m := *c
	m.InternalServiceToken = mask
	m.AdminBootstrapPassword = mask
	m.DBPassword = mask
	m.AnonSalt = mask
	m.SMTPPassword = mask
	// Deep-copy the slices so masking them does not mutate the snapshot.
	if len(c.OAuth2) > 0 {
		m.OAuth2 = make([]OAuth2Provider, len(c.OAuth2))
		copy(m.OAuth2, c.OAuth2)
	}
	if len(c.LDAP) > 0 {
		m.LDAP = make([]LDAPServer, len(c.LDAP))
		copy(m.LDAP, c.LDAP)
	}
	for i := range m.OAuth2 {
		m.OAuth2[i].ClientSecret = mask
	}
	for i := range m.LDAP {
		m.LDAP[i].BindPassword = mask
	}
	if len(c.SSOClients) > 0 {
		m.SSOClients = make([]SSOClient, len(c.SSOClients))
		copy(m.SSOClients, c.SSOClients)
	}
	for i := range m.SSOClients {
		m.SSOClients[i].Secret = mask
	}
	return &m
}

// Dump returns the effective configuration as KEY=VALUE lines for the
// startup log (REQ-CFG-021/022). Secret values are masked as "***".
func (c *Config) Dump() []string {
	m := "***"
	none := func(s string) string {
		if s == "" {
			return "(unset)"
		}
		return s
	}
	out := []string{
		"APP_ENV=" + c.AppEnv,
		"API_ADDR=" + c.APIAddr,
		"WEB_PUBLIC_URL=" + none(c.WebPublicURL),
		"LOG_LEVEL_API=" + c.LogLevelAPI,
		"LOG_LEVEL_WEB=" + c.LogLevelWeb,
		"DB_CONNECTION=" + c.DBConnection,
		"DB_DATABASE=" + c.DBDatabase,
	}
	if c.DBConnection == "mariadb" {
		out = append(out,
			"DB_HOST="+c.DBHost,
			"DB_PORT="+c.DBPort,
			"DB_USERNAME="+none(c.DBUsername),
			"DB_PASSWORD="+m,
		)
	}
	out = append(out,
		"INTERNAL_SERVICE_TOKEN="+m,
		"ADMIN_BOOTSTRAP_EMAIL="+none(c.AdminBootstrapEmail),
		"ADMIN_BOOTSTRAP_EMAIL_2="+none(c.AdminBootstrapEmail2),
		"ADMIN_BOOTSTRAP_PASSWORD="+m,
		"LOCAL_LOGIN_NAMES="+namesStr(c.LocalLoginNames)+" (local source; unset → implicit default set)",
		"ANON_SALT="+m,
		"ANON_DATE_SHIFT_MIN="+itoa(c.AnonDateShiftMin),
		"ANON_DATE_SHIFT_MAX="+itoa(c.AnonDateShiftMax),
		"MAX_VALUE_BYTES="+itoa(c.MaxValueBytes)+" (0 = no cap)",
		"SESSION_DIR="+c.SessionDir,
		"SESSION_COOKIE_NAME="+c.SessionCookieName,
		"SESSION_LIFETIME="+itoa(c.SessionLifetime),
		"SESSION_COOKIE_SECURE="+boolStr(c.SessionCookieSecure),
		"TRUSTED_PROXY_CIDRS="+c.trustedProxyRaw+" (thresholds in system_settings)",
		"AUTH_INACTIVITY_LIMIT_DAYS="+itoa(c.AuthInactivityLimitDays)+" (0 = off)",
		"AUTH_PASSWORD_TOKEN_TTL_DAYS="+itoa(c.AuthPasswordTokenTTLDays),
		"OAUTH2_JWKS_TTL="+itoa(c.OAuthJWKSTTLSec)+" (bound on provider key reuse, REQ-CFG-035)",
		"OIDC_SINGLE_SIGN_OUT="+boolStr(c.OIDCSingleSignOut)+" (sign-out with the provider, REQ-CFG-036)",
		"APP_TIMEZONE="+c.AppTimezone,
		"AUTH_REQUIRE_2FA="+boolStr(c.AuthRequire2FA),
		"TOTP_ISSUER="+c.TotpIssuer,
		"TFA_EMAIL_CODE_TTL="+itoa(c.TFAEmailCodeTTL),
		"SMTP_HOST="+none(c.SMTPHost),
		"SMTP_PORT="+itoa(c.SMTPPort),
		"SMTP_SECURITY="+c.SMTPSecurity,
		"SMTP_USERNAME="+none(c.SMTPUsername),
		"SMTP_PASSWORD="+m,
		"OTP_MAIL_FROM="+none(c.OTPMailFrom),
		"UI_THEME="+c.UITheme+" (web; per-user override on the user row)",
	)
	for _, p := range c.OAuth2 {
		out = append(out,
			fmt.Sprintf("OAUTH2_%d_ISSUER=%s", p.N, p.Issuer),
			fmt.Sprintf("OAUTH2_%d_CLIENT_ID=%s", p.N, none(p.ClientID)),
			fmt.Sprintf("OAUTH2_%d_CLIENT_SECRET=%s", p.N, m),
			fmt.Sprintf("OAUTH2_%d_EMAIL_ATTR=%s", p.N, p.EmailAttr),
			fmt.Sprintf("OAUTH2_%d_NAMES=%s", p.N, namesStr(p.Names)),
			// Sequence J assertion settings (REQ-CFG-035): what a provider's ID token
			// must satisfy here, so an operator can read the gate off the report
			// rather than infer it from a code comment (REQ-AUTH-081).
			fmt.Sprintf("OAUTH2_%d_SUBJECT_ATTR=%s (REQ-AUTH-080)", p.N, p.SubjectAttr),
			fmt.Sprintf("OAUTH2_%d_REQUIRE_EMAIL_VERIFIED=%s (REQ-AUTH-078)", p.N, boolStr(!p.AllowUnverifiedEmail)),
			fmt.Sprintf("OAUTH2_%d_ID_TOKEN_ALG=%s (pinned, REQ-AUTH-077)", p.N, p.IDTokenAlg),
			fmt.Sprintf("OAUTH2_%d_NONCE_REQUIRED=%s (REQ-AUTH-079; 0 means unobserved, not satisfied)", p.N, boolStr(p.NonceRequired)),
			fmt.Sprintf("OAUTH2_%d_MIN_ACR=%s (empty = no assurance gate, REQ-AUTH-081)", p.N, none(strings.Join(p.MinACR, ", "))),
			fmt.Sprintf("OAUTH2_%d_ROLES_ATTR=%s (preferred-region roles, REQ-CFG-037)", p.N, none(p.RolesAttr)),
			fmt.Sprintf("OAUTH2_%d_USERNAME_ATTR=%s (empty = derived from the address, REQ-CFG-044)", p.N, none(p.UsernameAttr)),
			fmt.Sprintf("OAUTH2_%d_LINK_BY_USERNAME=%s (REQ-CFG-044)", p.N, boolStr(p.LinkByUsername)),
			fmt.Sprintf("OAUTH2_%d_ADMIN_ATTR=%s (empty = the Control Panel decides is_admin, REQ-CFG-045)", p.N, none(p.AdminAttr)),
			fmt.Sprintf("OAUTH2_%d_ADMIN_VALUE=%s (REQ-CFG-045)", p.N, none(p.AdminValue)),
			fmt.Sprintf("OAUTH2_%d_POST_LOGOUT_REDIRECT_URI=%s (REQ-CFG-036)", p.N, none(p.PostLogoutRedirectURI)),
			fmt.Sprintf("OAUTH2_%d_RESPONSE_MODE=%s (REQ-CFG-041)", p.N, p.ResponseMode),
			fmt.Sprintf("OAUTH2_%d_SCOPES=%s (REQ-CFG-039)", p.N, strings.Join(p.Scopes, " ")),
			fmt.Sprintf("OAUTH2_%d_DISCOVERY_URL=%s (REQ-CFG-040)", p.N, p.DiscoveryDocument()),
		)
	}
	for _, s := range c.LDAP {
		out = append(out,
			fmt.Sprintf("LDAP_SERVER_%d_URL=%s", s.N, s.URL),
			fmt.Sprintf("LDAP_SERVER_%d_SEARCH_BASE=%s", s.N, none(s.SearchBase)),
			fmt.Sprintf("LDAP_SERVER_%d_BIND_DN=%s", s.N, none(s.BindDN)),
			fmt.Sprintf("LDAP_SERVER_%d_BIND_PASSWORD=%s", s.N, m),
			fmt.Sprintf("LDAP_SERVER_%d_NAMES=%s", s.N, namesStr(s.Names)),
		)
	}
	for _, c := range c.SSOClients {
		out = append(out,
			fmt.Sprintf("SSO_CLIENT_%d_ID=%s", c.N, c.ID),
			fmt.Sprintf("SSO_CLIENT_%d_NAME=%s", c.N, c.Name),
			fmt.Sprintf("SSO_CLIENT_%d_SECRET=%s", c.N, m),
			fmt.Sprintf("SSO_CLIENT_%d_REDIRECT_URI=%s", c.N, c.RedirectURI),
			fmt.Sprintf("SSO_CLIENT_%d_LOGOUT_URI=%s", c.N, none(c.LogoutURI)),
		)
	}
	return out
}

// --- helpers ---

const mask = "***"

// getOr returns the value of key, or def when it is unset/empty.
func getOr(get func(string) string, key, def string) string {
	if v := get(key); v != "" {
		return v
	}
	return def
}

// parseNameList parses a comma-separated authentication-source display-name
// list (REQ-CFG-032): entries are trimmed, duplicates within one list are
// ignored, and an entry that is empty after trimming reports the list
// invalid — startup rejects it. An unset/empty value yields no names: the
// source then belongs to the implicit default set (REQ-AUTH-067).
func parseNameList(raw string) (names []string, ok bool) {
	if raw == "" {
		return nil, true
	}
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, false
		}
		if !seen[part] {
			seen[part] = true
			names = append(names, part)
		}
	}
	return names, true
}

// namesStr renders a display-name list for the startup dump.
func namesStr(names []string) string {
	if len(names) == 0 {
		return "(unset)"
	}
	return strings.Join(names, ", ")
}

// getInt returns key parsed as an integer, or def when unset/empty/unparseable.
func getInt(get func(string) string, key string, def int) int {
	if v := get(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// getBool returns key parsed as a boolean, or def when unset/empty/unparseable.
func getBool(get func(string) string, key string, def bool) bool {
	if v := get(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

func itoa(n int) string { return strconv.Itoa(n) }
func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// loadDotEnv reads a KEY=VALUE .env file (REQ-CFG-001). A missing or
// unreadable file yields an empty map — the .env file is optional. Blank
// lines and `#` comments are skipped; an optional `export ` prefix and
// surrounding quotes on the value are stripped; later keys win.
func loadDotEnv(path string) map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])
		if len(val) >= 2 {
			if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
				val = val[1 : len(val)-1]
			}
		}
		if key != "" {
			out[key] = val
		}
	}
	return out
}

// looksLikeEmail is the shape check for an address given in configuration: one `@` with
// text on both sides and no whitespace. Whether it is deliverable is not configuration's
// business.
func looksLikeEmail(s string) bool {
	at := strings.IndexByte(s, '@')
	return at > 0 && at < len(s)-1 && strings.Count(s, "@") == 1 && !strings.ContainsAny(s, " \t\r\n,;")
}
