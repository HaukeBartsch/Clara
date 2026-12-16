# System Configuration — Design

**Project:** CLARA — Clinical Logbook for Automated Research Assistance (REDCap API Replacement)\
**Implements:** `Requirements/System_Configuration_Requirements.md`\
**Created:** 2026-09-21

## 1. Purpose

Defines the complete configuration variable inventory, the defaults, and the startup validation rules for both components. §3 is the **canonical inventory** that REQ-CFG-003 points to: the Go API and the PHP app read exactly these variable names, so a single `.env` file configures the whole system (ASM-CFG-1).

> **Key constraints** — a summary for quick orientation; the cited IDs and sections are normative.
>
> - **§3 is the single variable inventory** both components read (REQ-CFG-003). A new variable is added to §3, to §5, and to the repository's `.env.example` in the same change.
> - **Production refuses development defaults**, such as the development service token (§3.3, §4.1).
> - **The startup dump logs non-secret values only** (§4.4, REQ-CFG-021, REQ-CFG-022).

## 2. Mechanism (REQ-CFG-001…006)

- Environment variables exclusively; optionally loaded from a `.env` file in the working directory of each component. `.env` is git-ignored; the repository ships `.env.example` (REQ-CFG-001).
- Precedence: process environment **overrides** `.env` values (REQ-CFG-002).
- Configuration is read once at process start and is immutable at runtime; there is no reload endpoint — a restart applies changes (REQ-CFG-006, ASM-CFG-2).
- Secrets are never written to logs; the startup dump masks them (§4.4, REQ-CFG-021/022).

## 3. Variable Inventory (canonical)

`Required` = startup fails without it (REQ-CFG-004/005). `—` = no default; required only where stated. `dev` = development defaults, `prod` = production defaults (REQ-CFG-007).

### 3.1 Core

| Variable | Component | Type | Default | Required | Description |
|---|---|---|---|---|---|
| `APP_ENV` | both | `development`\|`production` | `development` | — | environment switch; selects the defaults marked `dev`/`prod` (REQ-CFG-007) |
| `API_ADDR` | api | host:port | `127.0.0.1:8080` | — | listen address (internal only, §5 of `Technology_Stack_Design.md`) |
| `API_ALLOW_REMOTE` | api | `0`\|`1` | `0` | — | names the exception required before `API_ADDR` may bind an address other hosts can reach: production refuses a non-loopback bind without it (§4.1, REQ-CFG-033), because `INTERNAL_SERVICE_TOKEN` plus the actor header is the whole credential for every account (§3.3). A loopback bind never needs it; `development` ignores it |
| `WEB_PUBLIC_URL` | web (api: docs links) | absolute URL | — | prod | public base URL; used for the OAuth2 redirect URI, survey link URLs, and documentation links (REQ-CFG-018) |
| `LOG_LEVEL_API` | api | `debug`\|`info`\|`warn`\|`error` | dev: `debug`, prod: `info` | — | (REQ-CFG-019) |
| `LOG_LEVEL_WEB` | web | `debug`\|`info`\|`warn`\|`error` | dev: `debug`, prod: `info` | — | (REQ-CFG-019) |

### 3.2 Database

| Variable | Component | Type | Default | Required | Description |
|---|---|---|---|---|---|
| `DB_CONNECTION` | api | `sqlite`\|`mariadb` | dev: `sqlite`, prod: `mariadb` | — | engine selector (REQ-CFG-008) |
| `DB_DATABASE` | api | path (sqlite) / name (mariadb) | dev: `./data/app.sqlite` | — | for `sqlite`: file path, may point at a per-developer or per-test file (REQ-CFG-009); for `mariadb`: database name |
| `DB_HOST` | api | host | `127.0.0.1` | mariadb | (REQ-CFG-008) |
| `DB_PORT` | api | port | `3306` | mariadb | |
| `DB_USERNAME` | api | string | — | mariadb | |
| `DB_PASSWORD` | api | string (secret) | — | mariadb | |

### 3.3 Service boundary and bootstrap

| Variable | Component | Type | Default | Required | Description |
|---|---|---|---|---|---|
| `INTERNAL_SERVICE_TOKEN` | both (web sends, api verifies) | string (secret) | dev: `dev-internal-token` (accepted **only** when `APP_ENV=development`) | prod | shared secret for `X-Internal-Service-Token` (REQ-CFG-013, REQ-AUTH-011); no production default |
| `ADMIN_BOOTSTRAP_EMAIL` | api | email | — | — | bootstrap administrator (GD-4, REQ-CFG-014); promoted on first login (REQ-AUTH-007) |
| `ADMIN_BOOTSTRAP_EMAIL_2` | api | email | empty | — | second bootstrap administrator (GD-4, REQ-CFG-042): the same login-time rule as `ADMIN_BOOTSTRAP_EMAIL` (REQ-AUTH-007); never provisioned at startup and never given `ADMIN_BOOTSTRAP_PASSWORD`. Startup error when set without `ADMIN_BOOTSTRAP_EMAIL`, when it is not one address, or when it equals the first (case-insensitive) |
| `ADMIN_BOOTSTRAP_PASSWORD` | api | string (secret) | — (no default) | if no OAuth2 provider **and** no LDAP server (§4.1) | local password of the bootstrap administrator (GD-18, REQ-CFG-025, REQ-AUTH-051); stored only as an argon2id hash in `users.password_hash`; never logged (§4.4) |
| `LOCAL_LOGIN_NAMES` | web | comma-separated display names | unset → implicit default set | — | names the table-based (local) source is selected by on the login page — the local kind exists at most once but may carry several names (master spec "Authentication order", REQ-CFG-032, REQ-AUTH-064; `Authentication_Authorization_Design.md` §2.9) |

### 3.4 OAuth2 (providers 1–3; at least one provider or one LDAP server required)

Per provider `N` (1…3):

| Variable | Component | Type | Default | Required | Description |
|---|---|---|---|---|---|
| `OAUTH2_N_ISSUER` | both | absolute URL | — | if provider N used | the provider's OpenID Connect issuer, copied from its discovery document. The API reads every endpoint (authorize, token, userinfo, `jwks_uri`) from `<issuer>/.well-known/openid-configuration` and requires that document's own `issuer` to equal this value; nothing is derived from the issuer path (REQ-AUTH-082, ASM-AUTH-1) |
| `OAUTH2_N_CLIENT_ID` | api (web: display only) | string | — | if provider N used | sent in the authorization request; the ID token's `aud` must equal it (REQ-CFG-011, REQ-AUTH-076) |
| `OAUTH2_N_CLIENT_SECRET` | api | string (secret) | — | if provider N used | used only for the server-side code exchange; never held in PHP's configuration object (REQ-CFG-011, REQ-AUTH-086) |
| `OAUTH2_N_REDIRECT_URI` | api (web: display only) | absolute URL | `WEB_PUBLIC_URL + /auth/callback` | — | must match the provider's registration character for character (REQ-CFG-011) |
| `OAUTH2_N_EMAIL_ATTR` | api (web: display only) | string | `email` | — | claim mapped to the system user, read from the verified ID token, else from userinfo (REQ-CFG-011, REQ-AUTH-004, REQ-AUTH-078) |
| `OAUTH2_N_USERNAME_ATTR` | api (web: display only) | claim name | empty | — | the claim carrying the account's username, read from the verified ID token, else from userinfo; empty = the username is derived from the address and the address stays required; set = an absent or unverified address no longer refuses the sign-in (REQ-CFG-044, REQ-AUTH-107, `Authentication_Authorization_Design.md` §2.15) |
| `OAUTH2_N_LINK_BY_USERNAME` | both (web: configuration check) | `0`\|`1` | `0` | — | `1` lets a first sign-in whose subject and address name no account take the existing account with the same username; requires `OAUTH2_N_USERNAME_ATTR`; reported as hardening by the configuration check (REQ-CFG-044, REQ-AUTH-108) |
| `OAUTH2_N_SUBJECT_ATTR` | api | string | `sub` | — | claim carrying the stable provider subject stored in `provider_subject_links`; empty is a startup error (REQ-CFG-035, REQ-AUTH-080) |
| `OAUTH2_N_REQUIRE_EMAIL_VERIFIED` | api | `0`\|`1` | `1` | — | `1` refuses an address whose `email_verified` is not the JSON boolean `true` (REQ-CFG-035, REQ-AUTH-078) |
| `OAUTH2_N_MIN_ACR` | api | comma-separated values | empty | — | assurance gate: `acr` must be one of these or `amr` must contain one; empty = no gate (REQ-CFG-035, REQ-AUTH-081) |
| `OAUTH2_N_NONCE_REQUIRED` | api | `0`\|`1` | `0` | — | `1` refuses an ID token without `nonce`; `0` means "not yet observed", not "satisfied" (REQ-CFG-035, REQ-AUTH-079) |
| `OAUTH2_N_ID_TOKEN_ALG` | api | JWS algorithm | `RS256` | — | the pinned signing algorithm; any value outside the asymmetric RS/PS/ES/EdDSA set — including `none` and the HMAC family — is a startup error (REQ-CFG-035, REQ-AUTH-077) |
| `OAUTH2_N_ROLES_ATTR` | api (web: display only) | claim name | empty | — | the claim carrying the provider's role values for the preferred-region default, read from the verified ID token, else from userinfo; empty = the provider's roles are not read (REQ-CFG-037, REQ-AUTH-088, `Authentication_Authorization_Design.md` §2.12) |
| `OAUTH2_N_ADMIN_ATTR` | api (web: display, configuration check) | claim name | empty | with `OAUTH2_N_ADMIN_VALUE` | the claim whose value decides `is_admin` at every sign-in through the provider, read from the verified ID token, else from userinfo; empty = the Control Panel decides (REQ-CFG-045, REQ-AUTH-111, `Authentication_Authorization_Design.md` §2.16) |
| `OAUTH2_N_ADMIN_VALUE` | api (web: display, configuration check) | string | empty | with `OAUTH2_N_ADMIN_ATTR` | the claim value that makes the account an administrator, compared exactly after trimming, for example `FionaAdmin` (REQ-CFG-045) |
| `OAUTH2_N_POST_LOGOUT_REDIRECT_URI` | api (web: display only) | absolute URL | — | if `OIDC_SINGLE_SIGN_OUT=1` | the address of CLARA's `GET /auth/logged-out` (normally `WEB_PUBLIC_URL + /auth/logged-out`), registered at the provider character for character; `https`, except `http` under `APP_ENV=development`; no fragment. Sent as `post_logout_redirect_uri` by Sequence L1 (REQ-CFG-036, REQ-AUTH-097, REQ-API-189) |
| `OAUTH2_N_BACKCHANNEL_LOGOUT_PATH` | web | path | — | if `OIDC_SINGLE_SIGN_OUT=1` | where the provider POSTs its logout token: `/auth/backchannel-logout/` plus one segment of letters, digits, `-` or `_` (for example `/auth/backchannel-logout/ping`), distinct per provider. The provider is registered with `WEB_PUBLIC_URL` + this path (REQ-CFG-036, REQ-AUTH-098) |
| `OAUTH2_N_RESPONSE_MODE` | both | `query`\|`form_post` | `query` | — | how the provider returns the authorization response (REQ-CFG-041). `form_post`: the API adds `response_mode=form_post` to the authorization request and refuses the start (`response_mode_unsupported`) when discovery does not list it; PHP opens `POST /auth/callback`, which hands the response to `GET /auth/callback` through a single-use handle (`Authentication_Authorization_Design.md` §2.1 step 3a). `GET /auth/callback` takes query responses either way |
| `OAUTH2_N_SCOPES` | api (web: display only) | space-separated scope tokens | `openid email profile` | — | the complete scope list of the authorization request, repeats dropped, order kept (REQ-CFG-039). It must contain `openid`, and every token must match RFC 6749 §3.3's scope-token grammar (a comma is legal inside a token, so a comma-separated list reads as one token and fails the `openid` check); either fault refuses startup. Claims are still read only from the verified assertion through the configured attribute names (REQ-AUTH-076) |
| `OAUTH2_N_DISCOVERY_URL` | api (web: display only) | absolute URL | `<issuer>/.well-known/openid-configuration` | — | where the provider's metadata document is read when it is not under the issuer (REQ-CFG-040): absolute, no credentials, no fragment, `https` except under `APP_ENV=development`; a query is kept. The document's `issuer` must equal `OAUTH2_N_ISSUER` exactly — a mismatch is the same `provider_issuer_mismatch` as at the conventional address (REQ-AUTH-082). Discovery is cached per document address, not per issuer; the response is bounded at 1 MiB |
| `OAUTH2_N_NAMES` | web | comma-separated display names | unset → implicit default set | — | names this provider is selected by on the login page (master spec "Authentication order", REQ-CFG-032, REQ-AUTH-063/064); entries empty after trimming rejected at startup (§4.1) |

Shared by all providers: `OAUTH2_JWKS_TTL` (api; positive integer seconds; default `3600`) bounds how long a fetched provider key set is reused before a scheduled refetch; an unknown `kid` refetches at once (REQ-CFG-035, REQ-AUTH-077).

Single sign-out, shared by all providers: `OIDC_SINGLE_SIGN_OUT` (both; `0`|`1`; default `0`) turns on Sequence L (`Authentication_Authorization_Design.md` §2.14) for every configured OAuth2 provider. With it at `0`, neither the end-session call nor the back-channel route exists, and the configuration check says that signing out of CLARA leaves the provider session alive, and that a sign-out or revocation at the provider does not end a CLARA session before it expires (REQ-CFG-036, REQ-AUTH-083). Anything but `0` or `1` is a startup error, because a sign-out that silently does not reach the provider is the failure this setting exists to prevent. Each component checks the settings it reads (§4.1): the API checks the switch, the post-logout addresses and the subject claims, and PHP checks the switch and the back-channel paths. Either one refuses to start on its own half, so a half-configured installation never starts. Both read the switch from the same environment, so they cannot disagree about it.

### 3.5 LDAP (servers 1–3, tried in parallel within the selected source name; 2 and 3 optional)

Per server `N` (1…3):

| Variable | Component | Type | Default | Required | Description |
|---|---|---|---|---|---|
| `LDAP_SERVER_N_URL` | web | `ldap://…`\|`ldaps://…` | — | if server N used | (REQ-CFG-010/012) |
| `LDAP_SERVER_N_BIND_DN` | web | string | `""` (anonymous search) | — | directory-read bind DN (REQ-CFG-012, ASM-AUTH-2) |
| `LDAP_SERVER_N_BIND_PASSWORD` | web | string (secret) | `""` | — | (REQ-CFG-012) |
| `LDAP_SERVER_N_SEARCH_BASE` | web | DN | — | if server N used | (REQ-CFG-012) |
| `LDAP_SERVER_N_UID_ATTR` | web | attribute | `uid` | — | the login-name search attribute; its value is also the account's username when it is a valid one (REQ-CFG-012, REQ-AUTH-107) |
| `LDAP_SERVER_N_EMAIL_ATTR` | web | attribute | `mail` | — | the account's optional address; required only when the `UID_ATTR` value is not a valid username (REQ-AUTH-004/107) |
| `LDAP_SERVER_N_NAME_ATTR` | web | attribute | `cn` | — | display name (REQ-CFG-012) |
| `LDAP_SERVER_N_NAMES` | web | comma-separated display names | unset → implicit default set | — | names this server is selected by on the login page (REQ-CFG-032, REQ-AUTH-063/064); all LDAP servers under the selected name are tried in parallel (`Authentication_Authorization_Design.md` §2.9) |

### 3.6 Anonymization (api)

| Variable | Component | Type | Default | Required | Description |
|---|---|---|---|---|---|
| `ANON_SALT` | api | string (secret) | dev: `dev-anon-salt` (accepted **only** in development) | prod | salt for the date-shift algorithm (REQ-CFG-015; `Database_Schema_Design.md` §8); no production default |
| `ANON_DATE_SHIFT_MIN` | api | integer ≥ 0 | `0` | — | (REQ-CFG-016) |
| `ANON_DATE_SHIFT_MAX` | api | integer ≥ MIN | `364` | — | (REQ-CFG-016); `offset_days = MIN + SHA-256(project_id‖':'‖record_id‖':'‖ANON_SALT) mod (MAX − MIN + 1)` — with the defaults this is exactly the `mod 365` of `Database_Schema_Design.md` §8 |

### 3.7 Data validation (api)

| Variable | Component | Type | Default | Required | Description |
|---|---|---|---|---|---|
| `MAX_VALUE_BYTES` | api | integer ≥ 1 | unset → no application cap | — | optional finite cap for the content policy step 3 (`Data_Validation_Design.md` §5.1; REQ-VAL-021/ASM-VAL-2) |

### 3.8 Sessions and CSRF (web)

| Variable | Component | Type | Default | Required | Description |
|---|---|---|---|---|---|
| `SESSION_DIR` | web | directory path | OS temp dir | — | MUST be a directory, never the application database file (REQ-CFG-017) |
| `SESSION_COOKIE_NAME` | web | string | `csms_session` | — | letters, digits, `_` (REQ-CFG-017); sent as `__Host-<name>` whenever the cookie is `Secure` (REQ-AUTH-075) |
| `SESSION_LIFETIME` | web | seconds ≥ 60 | `28800` (8 h) | — | absolute lifetime from sign-in, however active the session (REQ-CFG-017, REQ-AUTH-015) |
| `SESSION_IDLE_TIMEOUT` | web | seconds: `0` or ≥ 60 | `1800` (30 min) | — | ends a session with no request for this long; `0` = off (REQ-CFG-017, REQ-AUTH-015) |
| `SESSION_ROTATE_INTERVAL` | web | seconds: `0` or ≥ 120 | `900` (15 min) | — | moves a signed-in session to a new id this often; the replaced id follows its successor for 60 s, after which it counts as a replay (REQ-AUTH-072/073); `0` = off, which also disables replay detection; the minimum is twice the grace window |
| `SESSION_COOKIE_SECURE` | web | `0`\|`1` | dev: `0`, prod: `1` | — | `Secure` flag; `0` is refused under `APP_ENV=production` (REQ-CFG-007, REQ-TECH-019, REQ-AUTH-075) |
| `LOGOUT_LANDING_URL` | web | absolute `https` URL or same-site path | empty → `/login` | — | where the browser goes after a sign-out with no client return — Sequence D step 5, Sequence L1 step 3, and `POST /sso/logout` for a client without `SSO_CLIENT_N_LOGOUT_URI` (REQ-CFG-043, `Authentication_Authorization_Design.md` §2.4/§2.14). It replaces only the `/login` default; a client's return address still wins. A same-site path follows `Response::isSameSitePath` (one leading `/`, no backslash, no control character); an absolute URL has a host and no credentials or fragment. Read from configuration only, never from a request. With it set, no sign-out line (REQ-UI-088) is queued, because the browser leaves the login page out |

### 3.9 Rate limiting (api, web)

| Variable | Component | Type | Default | Required | Description |
|---|---|---|---|---|---|
| `TRUSTED_PROXY_CIDRS` | api, web | comma-separated CIDR list | `127.0.0.0/8,::1` | — | address ranges whose `X-Real-IP` header may name the caller (REQ-API-125); loopback covers the same-host nginx + PHP-FPM deployment (`Technology_Stack_Design.md` §5) |

Both components read this one list and apply the same rule to their own direct peer: the API keys its limiter on a forwarded address only when the TCP peer sits inside the list (`dataapi.SourceIP`), and the web layer decides what it forwards by the same test (`Request::clientIp`, `Clara\TrustedProxies`). A header arriving from anywhere else is ignored in both, so a browser cannot choose the address it is limited by or written into an audit entry however nginx handles `fastcgi_param HTTP_X_REAL_IP` (finding F9). An unset value keeps the default; a malformed entry refuses startup like any other variable (§4.1).

The rate-limit **thresholds are not environment variables**: `rate_limit_enabled` (default off), `rate_limit_rpm` (default 600 requests per minute per source IP) and `rate_limit_block_minutes` (default 10 minutes an over-budget source IP stays blocked, REQ-API-113) are system settings stored in the database and edited in the administration interface, effective without a restart (REQ-CFG-020, REQ-API-112, REQ-DB-037, `API_Endpoints_Design.md` §4.22). The former keys `RATE_LIMIT_ENABLED`/`RATE_LIMIT_RPM` are removed (DEV-CFG-3).

### 3.10 Account policy and time (api)

| Variable | Component | Type | Default | Required | Description |
|---|---|---|---|---|---|
| `AUTH_INACTIVITY_LIMIT_DAYS` | api | integer ≥ 0 | `180` | — | inactivity auto-disable limit (GD-19, REQ-CFG-024, REQ-AUTH-053): `last_login_at` older than this → auto-disabled at the next authentication check; `0` = rule off |
| `AUTH_PASSWORD_TOKEN_TTL_DAYS` | api | integer ≥ 1 | `7` | — | validity in days of invite and password-reset tokens (GD-22/GD-23, REQ-CFG-030, REQ-AUTH-060/062; `password_tokens.expires_at`, `Authentication_Authorization_Design.md` §2.8) |
| `APP_TIMEZONE` | api | IANA timezone name | `UTC` | — | default collection timezone (GD-16, REQ-CFG-026, REQ-VAL-041): the offset used for date/date-time values imported without an explicit zone (no browser zone, no `tz` parameter); resolved to the `±HH:MM` offset at the value's date (DST-aware) |

### 3.11 Two-factor authentication (api)

| Variable | Component | Type | Default | Required | Description |
|---|---|---|---|---|---|
| `AUTH_REQUIRE_2FA` | api | `0`\|`1` | `0` | — | installation-wide mandate (GD-21, REQ-CFG-027, REQ-AUTH-059): accounts without an enrolled method are directed to enroll after first-factor success |
| `TOTP_ISSUER` | api | string | `CLARA` | — | issuer label in authenticator apps / `otpauth://` URIs (REQ-CFG-029) |
| `TFA_EMAIL_CODE_TTL` | api | integer seconds > 0 | `600` | — | email one-time-code lifetime (GD-21, REQ-CFG-029, REQ-AUTH-057) |
| `SMTP_HOST` | api | host | — | — | SMTP relay for email codes; **all SMTP keys unset → the `email` method is unavailable** (REQ-CFG-028) |
| `SMTP_PORT` | api | integer | `587` | — | relay port |
| `SMTP_SECURITY` | api | `starttls`\|`tls`\|`none` | `starttls` | — | transport security to the relay |
| `SMTP_USERNAME` / `SMTP_PASSWORD` | api | string | — | — | optional relay credentials; `SMTP_PASSWORD` is a secret — never logged, redacted in the startup dump (REQ-CFG-021) |
| `OTP_MAIL_FROM` | api | address | — | — | sender of code emails (required when `SMTP_HOST` is set) |

### 3.12 Appearance (web)

| Variable | Component | Type | Default | Required | Description |
|---|---|---|---|---|---|
| `UI_THEME` | web | one of `bootstrap`, `darkly`, `yeti`, `slate`, `united`, `materia` | `bootstrap` | — | installation-wide default Bootstrap theme (GD-26, REQ-CFG-031, REQ-TECH-027): the stylesheet rendered for every user without a personal override (`users.ui_theme`, REQ-DB-008); an unknown value refuses startup (§4.1); the web layer resolves the effective theme at render time and links exactly one same-origin stylesheet (REQ-UI-040) |

### 3.13 Monitoring (web)

| Variable | Component | Type | Default | Required | Description |
|---|---|---|---|---|---|
| `MONITORING_PERIOD_MINUTES` | web | integer minutes, 1…1440 | `10` | — | how far back the Control Panel's Monitoring charts reach (REQ-CFG-034, REQ-UI-064): the page samples once a second while it is visible and drops every timepoint older than this period, so an open tab carries one bounded buffer instead of everything since it was opened. The web layer validates it at boot and passes it to `monitoring.js` as the charts row's `data-clara-mon-period-minutes` — the browser never reads the environment (REQ-UI-002); a value outside the range refuses startup (§4.1) |

### 3.14 Sign-in for registered applications (api, web — Sequence K)

Per client `N` (1…3); a client exists when its `ID` is set.

| Variable | Component | Type | Default | Required | Description |
|---|---|---|---|---|---|
| `SSO_CLIENT_N_ID` | api, web | `[a-z0-9][a-z0-9_-]{0,63}` | — | for client N | the `client_id` the client sends (REQ-CFG-038, REQ-AUTH-092); unique across clients; written into audit details as it is |
| `SSO_CLIENT_N_NAME` | api, web | string | the id | — | the name CLARA's sign-out page shows (REQ-UI-083) |
| `SSO_CLIENT_N_SECRET` | api only | string (secret) | — | for client N | the client's secret, compared in constant time on `/sso/token` and `/sso/check`; production requires at least 32 bytes; masked in the dump. The web layer does not read it (REQ-AUTH-092) |
| `SSO_CLIENT_N_REDIRECT_URI` | api, web | absolute URL | — | for client N | the client page codes are sent to, compared byte for byte with the request's `redirect_uri` (REQ-AUTH-093); no user info, no fragment; `https` in production |
| `SSO_CLIENT_N_LOGOUT_URI` | api, web | absolute URL | empty → `/login` | — | where `POST /sso/logout` returns the browser (REQ-AUTH-094); same rules as the redirect URI |

### 3.15 Clara assistant (web)

| Variable | Component | Type | Default | Required | Description |
|---|---|---|---|---|---|
| `ASSISTANT_ALLOW_WRITE` | web | `0`\|`1` | `1` | — | whether the Clara assistant may change anything on this installation (REQ-CFG-046, REQ-AI-017). With `0` the Assistant page shows no "Enable changes" switch and says that changes are disabled here, `POST /admin?action=assistant_mode` leaves the session read-only, `tools/list` offers only the read tools, and the MCP dispatcher refuses every write tool whatever the session flag says (`AI_Assistant_Design.md` §3, §6). Anything but `0` or `1` refuses startup (§4.1) |

## 4. Validation Rules and Startup Behavior

### 4.1 Required-at-startup matrix

| Condition | `development` | `production` |
|---|---|---|
| `INTERNAL_SERVICE_TOKEN` | default acceptable (§3.3) | **absent → refuse to start** (REQ-CFG-013) |
| `API_ADDR` reachable from the host only (loopback), or `API_ALLOW_REMOTE=1` naming the exception | any bind allowed | **non-loopback bind without `API_ALLOW_REMOTE=1` → refuse to start** (REQ-CFG-033) |
| `ANON_SALT` | default acceptable (§3.6) | **absent → refuse to start** (REQ-CFG-015) |
| `WEB_PUBLIC_URL` | optional | **absent → refuse to start** (redirect URIs must be absolute) |
| `DB_HOST`/`DB_USERNAME`/`DB_PASSWORD` (when `DB_CONNECTION=mariadb`) | required | required |
| an authentication path exists: at least one of `OAUTH2_N_ISSUER`, `LDAP_SERVER_N_URL` — **or** table-based bootstrap (GD-18, REQ-CFG-025): if **neither** an OAuth2 provider **nor** an LDAP server is configured, then `ADMIN_BOOTSTRAP_EMAIL` and `ADMIN_BOOTSTRAP_PASSWORD` | **required** (the system must be loggable-in on a first installation) | **required** |
| `OAUTH2_N_CLIENT_ID`/`CLIENT_SECRET` for every provider with a set `ISSUER` | required | required |
| `LDAP_SERVER_N_SEARCH_BASE` for every server with a set `URL` | required | required (REQ-CFG-012) |
| every entry of `OAUTH2_N_NAMES` / `LDAP_SERVER_N_NAMES` / `LOCAL_LOGIN_NAMES` non-empty after trimming; duplicate entries within one list ignored | required | required (REQ-CFG-032) |
| `ANON_DATE_SHIFT_MIN ≤ ANON_DATE_SHIFT_MAX` | required | required |
| `SESSION_DIR` is a directory path and not equal to `DB_DATABASE` | required (REQ-CFG-017) | required |
| `SESSION_IDLE_TIMEOUT` is `0` or an integer ≥ 60; `SESSION_ROTATE_INTERVAL` is `0` or an integer ≥ 120 | required (REQ-CFG-017) | required |
| `SESSION_COOKIE_SECURE=1` | — (`0` allowed) | required — `0` refuses startup (REQ-AUTH-075) |
| every entry of `TRUSTED_PROXY_CIDRS` is a CIDR range or a bare address (an unset value keeps the default, §3.9) | required | required (REQ-API-125) |
| `AUTH_INACTIVITY_LIMIT_DAYS` is an integer ≥ 0 (default 180; 0 = rule off) | required | required (REQ-CFG-024) |
| `APP_TIMEZONE` is a resolvable IANA timezone name (default `UTC`) | required | required (REQ-CFG-026) |
| `AUTH_REQUIRE_2FA` ∈ {`0`,`1`} (default `0`); `TFA_EMAIL_CODE_TTL` integer > 0; `SMTP_SECURITY` ∈ {`starttls`,`tls`,`none`} | required | required (GD-21, REQ-CFG-027/028/029) |
| when `SMTP_HOST` is set: `OTP_MAIL_FROM` set and parseable (email method active; unset SMTP → method unavailable, no startup failure) | required | required (REQ-CFG-028) |
| `UI_THEME` ∈ {`bootstrap`, `darkly`, `yeti`, `slate`, `united`, `materia`} (default `bootstrap`) | required | required (GD-26, REQ-CFG-031) |
| `MONITORING_PERIOD_MINUTES` is an integer ≥ 1 and ≤ 1440 (default `10`) | required | required (REQ-CFG-034) |
| **web**: `ASSISTANT_ALLOW_WRITE` ∈ {`0`,`1`} (default `1`) | required | required (REQ-CFG-046) |
| `OAUTH2_N_ROLES_ATTR`, when set, is one claim name — no whitespace, no comma | required | required (REQ-CFG-037) |
| **api**: `OAUTH2_N_ADMIN_ATTR` and `OAUTH2_N_ADMIN_VALUE` are both set or both empty; `OAUTH2_N_ADMIN_ATTR`, when set, is one claim name — no whitespace, no comma | required | required (REQ-CFG-045) |
| **api**: every `OAUTH2_N_USERNAME_ATTR`, when set, is one claim name — no whitespace, no comma; `OAUTH2_N_LINK_BY_USERNAME` ∈ {`0`,`1`} (default `0`), and `1` only with `OAUTH2_N_USERNAME_ATTR` set | required | required (REQ-CFG-044) |
| `OIDC_SINGLE_SIGN_OUT` ∈ {`0`,`1`} (default `0`), checked by both components | required | required (REQ-CFG-036) |
| every `OAUTH2_N_RESPONSE_MODE` ∈ {`query`,`form_post`} (default `query`), checked by both components | required | required (REQ-CFG-041) |
| **api**: every `OAUTH2_N_SCOPES`, when set, contains `openid` and only RFC 6749 scope tokens | required | required (REQ-CFG-039) |
| **api**: every `OAUTH2_N_DISCOVERY_URL`, when set, is an absolute URL without credentials or fragment | required, `http` allowed | required, `https` only (REQ-CFG-040) |
| **web**: `LOGOUT_LANDING_URL`, when set, is an absolute `https` URL (host, no credentials, no fragment) or a same-site path | required | required (REQ-CFG-043) |
| **api**, with `OIDC_SINGLE_SIGN_OUT=1`: every provider with a set `ISSUER` has `POST_LOGOUT_REDIRECT_URI` set (absolute URL, no fragment) and `SUBJECT_ATTR` at `sub` | required | required, plus an `https` post-logout address (REQ-CFG-036) |
| **web**, with `OIDC_SINGLE_SIGN_OUT=1`: every provider with a set `ISSUER` has `BACKCHANNEL_LOGOUT_PATH` set, matching the pattern of §3.4 and unique across providers | required | required (REQ-CFG-036) |
| every client with `SSO_CLIENT_N_ID` set: the id matches its pattern and is not repeated; `SECRET` set; `REDIRECT_URI` an absolute URL without user info or fragment; `LOGOUT_URI` unset or the same | required | required, plus `https` addresses and a secret of at least 32 bytes (REQ-CFG-038) |

The API refuses to start with a non-zero exit and a message naming each missing/invalid variable (REQ-CFG-004); the PHP app fails at entry-point boot with an operator-readable page and no stack trace in production (REQ-CFG-005).

### 4.2 Engine-specific applicability (REQ-CFG-008)

When `DB_CONNECTION=sqlite`: `DB_HOST`, `DB_PORT`, `DB_USERNAME`, `DB_PASSWORD` are ignored (warn at startup). When `mariadb`: `DB_DATABASE` is a database name, not a path.

### 4.3 Invariants (REQ-CFG-006)

Configuration is snapshotted at startup; there is no runtime mutation path and no reload endpoint.

### 4.4 Startup dump and redaction (REQ-CFG-021/022)

At `info` level both components log the effective **non-secret** configuration (env, engine, listen address, log level, rate-limit state, provider/server *names*, session lifetime, account policy, collection timezone). Secret values — `INTERNAL_SERVICE_TOKEN`, `OAUTH2_N_CLIENT_SECRET`, `LDAP_SERVER_N_BIND_PASSWORD`, `DB_PASSWORD`, `ANON_SALT`, `ADMIN_BOOTSTRAP_PASSWORD` — are printed as `***` in any configuration dump (REQ-CFG-021) and never appear in logs otherwise (REQ-API-005).

## 5. `.env.example` (complete)

```dotenv
# core
APP_ENV=development
API_ADDR=127.0.0.1:8080
# production refuses a non-loopback bind unless this names the exception (REQ-CFG-033, §4.1);
# ignored when APP_ENV=development
#API_ALLOW_REMOTE=0
WEB_PUBLIC_URL=http://localhost:8000
LOG_LEVEL_API=debug
LOG_LEVEL_WEB=debug

# database (sqlite) — or DB_CONNECTION=mariadb with DB_HOST/DB_PORT/DB_USERNAME/DB_PASSWORD
DB_CONNECTION=sqlite
DB_DATABASE=./data/app.sqlite

# service boundary
INTERNAL_SERVICE_TOKEN=dev-internal-token
ADMIN_BOOTSTRAP_EMAIL=admin@example.org
# optional second bootstrap administrator (GD-4, REQ-CFG-042): promoted at its first
# sign-in like the first address; it never gets ADMIN_BOOTSTRAP_PASSWORD
#ADMIN_BOOTSTRAP_EMAIL_2=deputy@example.org
# required at startup when NO OAuth2 provider and NO LDAP server are configured (GD-18)
ADMIN_BOOTSTRAP_PASSWORD=***

# OAuth2 provider 1 (optional — table-based authentication is always available, GD-18)
OAUTH2_1_ISSUER=https://idp.example.org
OAUTH2_1_CLIENT_ID=csms
OAUTH2_1_CLIENT_SECRET=***
OAUTH2_1_REDIRECT_URI=http://localhost:8000/auth/callback
OAUTH2_1_EMAIL_ATTR=email
# names shown on the login page; sources may share names, one source may carry several (REQ-CFG-032)
OAUTH2_1_NAMES=Hospital 1
# OpenID Connect assertion checks (REQ-CFG-035) — defaults shown
#OAUTH2_1_SUBJECT_ATTR=sub
# username claim (REQ-CFG-044) — empty = derived from the address, which then stays required
#OAUTH2_1_USERNAME_ATTR=
# 1 = a first sign-in may take an existing account with the same username (hardening finding)
#OAUTH2_1_LINK_BY_USERNAME=0
#OAUTH2_1_REQUIRE_EMAIL_VERIFIED=1
#OAUTH2_1_MIN_ACR=
#OAUTH2_1_NONCE_REQUIRED=0
#OAUTH2_1_ID_TOKEN_ALG=RS256
#OAUTH2_JWKS_TTL=3600
# claim with the provider's role values; mapped to a preferred region in the Control Panel (REQ-CFG-037) — empty = not read
#OAUTH2_1_ROLES_ATTR=
# claim and value that decide is_admin at every sign-in through this provider (REQ-CFG-045) — both empty = the Control Panel decides
#OAUTH2_1_ADMIN_ATTR=
#OAUTH2_1_ADMIN_VALUE=
# single sign-out with the provider (REQ-CFG-036) — off by default; with 1 both lines below are required per provider
#OIDC_SINGLE_SIGN_OUT=0
#OAUTH2_1_POST_LOGOUT_REDIRECT_URI=http://localhost:8000/auth/logged-out
#OAUTH2_1_BACKCHANNEL_LOGOUT_PATH=/auth/backchannel-logout/idp1
# how the provider returns the sign-in (REQ-CFG-041): query (default) or form_post — the
# provider's discovery document must list form_post in response_modes_supported
#OAUTH2_1_RESPONSE_MODE=query
# the whole scope list (REQ-CFG-039); must include openid
#OAUTH2_1_SCOPES=openid email profile
# metadata address when not at <issuer>/.well-known/openid-configuration (REQ-CFG-040)
#OAUTH2_1_DISCOVERY_URL=

# local (table-based) source names — optional; unset everywhere = one implicit default set
#LOCAL_LOGIN_NAMES=Clinic A

# LDAP server 1 (optional — tried in parallel with the other sources under its name, REQ-AUTH-065)
#LDAP_SERVER_1_NAMES=Hospital 2
#LDAP_SERVER_1_URL=ldap://dir.example.org:389
#LDAP_SERVER_1_SEARCH_BASE=ou=people,dc=example,dc=org
#LDAP_SERVER_1_UID_ATTR=uid
#LDAP_SERVER_1_EMAIL_ATTR=mail
#LDAP_SERVER_1_NAME_ATTR=cn

# anonymization
ANON_SALT=dev-a…n-salt
ANON_DATE_SHIFT_MIN=0
ANON_DATE_SHIFT_MAX=364

# data validation
#MAX_VALUE_BYTES=1048576

# sessions (web)
SESSION_DIR=/tmp/csms-sessions
SESSION_COOKIE_NAME=csms_session
SESSION_LIFETIME=28800
SESSION_IDLE_TIMEOUT=1800
SESSION_ROTATE_INTERVAL=900
SESSION_COOKIE_SECURE=0
# after sign-out instead of /login (REQ-CFG-043): https URL or same-site path; a client's return wins
#LOGOUT_LANDING_URL=

# rate limiting (api, web) — thresholds live in system_settings, edited in the admin interface;
# both components take a forwarded X-Real-IP only from these addresses
TRUSTED_PROXY_CIDRS=127.0.0.0/8,::1

# account policy and time (api)
AUTH_INACTIVITY_LIMIT_DAYS=180
AUTH_PASSWORD_TOKEN_TTL_DAYS=7
APP_TIMEZONE=UTC

# appearance (web) — installation default theme: bootstrap | darkly | yeti |
# slate | united | materia (GD-26);
# users may override it personally; an unknown value refuses startup
UI_THEME=bootstrap

# monitoring charts (web) — how far back the Monitoring page's charts reach, in minutes;
# timepoints older than this period are dropped (REQ-CFG-034). 1…1440, default 10
MONITORING_PERIOD_MINUTES=10

# Clara assistant (web) — 0 keeps the assistant read-only for everyone: no "Enable changes"
# switch, every write tool refused (REQ-CFG-046, REQ-AI-017). 0 or 1, default 1
#ASSISTANT_ALLOW_WRITE=1

# sign-in for registered applications (api, web; REQ-CFG-038) — up to three clients
#SSO_CLIENT_1_ID=fiona
#SSO_CLIENT_1_NAME=FIONA
#SSO_CLIENT_1_SECRET=
#SSO_CLIENT_1_REDIRECT_URI=https://fiona.example.org/applications/User/login.php
#SSO_CLIENT_1_LOGOUT_URI=https://fiona.example.org/index.php

# two-factor authentication (api, GD-21) — email method unavailable without SMTP_HOST
AUTH_REQUIRE_2FA=0
TOTP_ISSUER=CLARA
TFA_EMAIL_CODE_TTL=600
SMTP_HOST=
SMTP_PORT=587
SMTP_SECURITY=starttls
SMTP_USERNAME=
SMTP_PASSWORD=
OTP_MAIL_FROM=
```

## 6. Resolved Deferred Items

| Deferred in | Resolution here |
|---|------|
| `anon_salt` configuration key (`Database_Schema_Design.md` §12) | `ANON_SALT` + range keys, §3.6 |
| finite value-length cap key (`Data_Validation_Design.md` §12) | `MAX_VALUE_BYTES`, §3.7 |
| date-shift "sane defaults" (REQ-CFG-016) | 0…364 days, §3.6 |
| rate-limit keys (REQ-CFG-020) | not environment keys (master spec "Rate limitter", DEV-CFG-3): enable flag and per-source-IP threshold live in `system_settings` edited in the admin interface (`API_Endpoints_Design.md` §4.22); env keeps only `TRUSTED_PROXY_CIDRS`, §3.9 |
| session settings (REQ-CFG-017) | §3.8, 8 h default per REQ-AUTH-015; idle timeout (30 min) and rotation interval (15 min) (DEV-AUTH-17) |
| bootstrap local password (GD-18, master spec "Details") | `ADMIN_BOOTSTRAP_PASSWORD`, §3.3; startup rule §4.1; redaction §4.4 |
| inactivity auto-disable rule key (GD-19, master spec "Details") | `AUTH_INACTIVITY_LIMIT_DAYS` (default 180, 0 = off), §3.10 |
| default collection timezone (GD-16, master spec "Details") | `APP_TIMEZONE` (IANA name, default `UTC`), §3.10 |
| two-factor mandate, code lifetime, and mail relay (GD-21, master spec "Details") | `AUTH_REQUIRE_2FA`, `TOTP_ISSUER`, `TFA_EMAIL_CODE_TTL`, SMTP keys, §3.11; posture keys stay environment-only (DEV-CFG-4) |
| authentication-source display names (master spec "Authentication order") | `OAUTH2_N_NAMES` (§3.4), `LDAP_SERVER_N_NAMES` (§3.5), `LOCAL_LOGIN_NAMES` (§3.3); validation §4.1; REQ-CFG-032, DEV-CFG-6 |

## 7. Open Items

None. The drafted settings of 2026-11-13 are designed in §3.4 (`OAUTH2_N_SCOPES`, `OAUTH2_N_DISCOVERY_URL`) and §3.8 (`LOGOUT_LANDING_URL`); the owner settled the landing page's open question the same day — it replaces only the `/login` default, never a client return (REQ-CFG-043).

Login button texts need no setting: they come from the source names (`OAUTH2_N_NAMES`, `LDAP_SERVER_N_NAMES`, `LOCAL_LOGIN_NAMES`) and the translation catalog (`login.provider.submit`).

## 8. Rationale and Trade-offs

Why configuration works this way, and what each choice costs. The decision records DEV-CFG-1…8 (`Requirements/System_Configuration_Requirements.md` §4) carry the requirement-level reasoning.

- **Environment variables only, read once** (§2, §4.3). One mechanism for both components, no configuration files to parse and no reload path to secure. The cost: every change needs a restart (ASM-CFG-2).
- **Fail at startup, not at first use** (§4.1). A missing or invalid value refuses startup with a message naming each problem, so a misconfiguration is found by whoever deploys, not by the first user who reaches the affected feature.
- **Production refuses development defaults** (§4.1). The development service token, an absent salt, a non-`Secure` session cookie and an unexplained non-loopback bind are each fatal under `APP_ENV=production`; development stays convenient without the convenience leaking into production.
- **Security posture stays in the environment; tunables may live in the database** (§3.9, DEV-CFG-3, DEV-CFG-4). Rate-limit thresholds are edited in the administration interface; the trusted-proxy range, the 2FA mandate and code lifetimes are not, because an administrator able to change them at runtime could weaken the boundary they protect.
- **Secrets never appear in output** (§4.4). The startup dump prints the effective non-secret configuration and masks every secret as `***`, so the dump is safe to paste into a support request.
- **No identity provider is required** (§4.1, DEV-CFG-1). Without OAuth2 or LDAP the bootstrap administrator's password is required instead, so a fresh installation always has one way in.

## 9. Edge Cases and Failure Modes

| Situation | Behavior | Specified in |
|---|---|---|
| A required variable is missing or invalid | The API exits non-zero naming each problem; PHP shows an operator-readable boot page, without a stack trace in production | §4.1, REQ-CFG-004/005 |
| A variable is set both in the process environment and in `.env` | The process environment wins | §2, REQ-CFG-002 |
| `APP_ENV=production` with the development `INTERNAL_SERVICE_TOKEN`, or one under 32 bytes | Startup is refused | §3.3, §4.1 |
| `API_ADDR` binds a non-loopback address in production without `API_ALLOW_REMOTE=1` | Startup is refused | §3.1, §4.1, REQ-CFG-033 |
| `ANON_SALT` or `WEB_PUBLIC_URL` absent in production | Startup is refused | §4.1 |
| `SESSION_COOKIE_SECURE=0` in production | Startup is refused | §3.8, §4.1, REQ-AUTH-075 |
| Neither an OAuth2 provider nor an LDAP server, and no `ADMIN_BOOTSTRAP_PASSWORD` | Startup is refused | §4.1, DEV-CFG-1 |
| `SMTP_HOST` unset | The email second factor is unavailable; startup continues | §4.1, REQ-CFG-028 |
| `SMTP_HOST` set without a parseable `OTP_MAIL_FROM` | Startup is refused | §4.1 |
| `UI_THEME` names an unknown theme, or `MONITORING_PERIOD_MINUTES` is outside 1…1440 | Startup is refused | §3.12, §3.13, §4.1 |
| A `*_NAMES` entry is empty after trimming | Rejected at startup | §3.4, §4.1 |
| `OAUTH2_JWKS_TTL=0`, or `OAUTH2_N_ID_TOKEN_ALG` set to `none` or an HMAC algorithm | Startup is refused | §3.4 |
| `OAUTH2_N_REQUIRE_EMAIL_VERIFIED` or `OAUTH2_N_NONCE_REQUIRED` is not a boolean | Ignored; the default applies | §3.4 |
| `DB_CONNECTION=sqlite` with `DB_HOST`/`DB_PORT`/`DB_USERNAME`/`DB_PASSWORD` set | Ignored, with a startup warning | §4.2 |
| An `X-Real-IP` header from an address outside `TRUSTED_PROXY_CIDRS` | Ignored by both components; the connection address is used | §3.9 |
