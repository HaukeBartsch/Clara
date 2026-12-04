package admin

// Sequence J — provider assertion verification (REQ-AUTH-076…082, DEV-AUTH-18,
// Authentication_Authorization_Design.md §2.10).
//
// This is the file that makes an OAuth2 login testable inside the API instead of
// something the web layer asserts. The authorization-code round trip is the API's own
// now — oauthflow.go discovers, builds the authorization request and redeems the code
// (REQ-AUTH-086) — and what this file does is satisfy the API itself that the token the
// issuer returned is genuine before a single user row is read (finding F8). Verification uses
// github.com/coreos/go-oidc/v3 — admitted for this purpose by
// Design/Technology_Stack_Design.md §3 under GD-25/REQ-TECH-026 — rather than
// hand-written JOSE, because this is the one place in the system where a parsing
// mistake opens a session.
//
// What the library does NOT do, and this file therefore does: the nonce comparison
// (go-oidc documents it as the caller's responsibility), the bounded clock skew, the
// type-strict `email_verified` rule, the acr/amr assurance gate, and the JWKS reuse
// bound OAUTH2_JWKS_TTL asks for. Those are CLARA policy, and they stay visible here.

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"csms/api/internal/config"
)

// assertionClockSkew is the bounded allowance Sequence J step 5 fixes at 120
// seconds: a five-minute ID-token lifetime makes an uncorrected clock look like an
// attack, and a refusal that says "invalid" teaches nobody to check their NTP.
//
// go-oidc has no leeway field — it compares against Config.Now — so the allowance is
// expressed by presenting the verifier with a clock that runs skew late. That widens
// `exp` by the allowance and `nbf` by the same amount, which is what a ±skew window
// means; it does not widen anything else, because this function is the only clock an
// assertion check sees. It is deliberately not configurable: an operator raising it
// would be quietly extending how long a stolen token stays usable.
const assertionClockSkew = 120 * time.Second

// verifiedAssertion is what Sequence J establishes about one provider login. Only
// the fields the audit trail and account resolution need are carried forward, and no
// token material is among them (REQ-AUTH-036, REQ-AUTH-084).
type verifiedAssertion struct {
	Issuer  string
	Subject string // the configured subject claim, stored and compared verbatim (REQ-AUTH-080)
	Email   string // the configured email claim, lower-cased; "" when disregarded (§2.15)
	// Username is the OAUTH2_N_USERNAME_ATTR claim, read by the address's response rules;
	// empty when the provider names no username claim and the username is derived.
	Username      string
	EmailVerified bool // whether `email_verified` was the JSON boolean true
	// AddressSource names the response the address and its attestation came from, per
	// REQ-AUTH-078's "same provider response" rule: `id_token`, or `userinfo` when the
	// ID token carried no address and the discovered userinfo endpoint did. Recorded so
	// an operator can see which half of a split PingFederate claim release is in use.
	AddressSource string
	Acr           string // observed assurance claims — recorded, never interpreted again
	Amr           []string
	NonceChecked  bool // a nonce claim was present and matched (REQ-AUTH-079)
	// DisplayName is the person's name as the provider releases it (`name`, else
	// `given_name` + `family_name`), used only when a first sign-in creates the
	// account (REQ-AUTH-091). Like the role values, it stays out of auditDetails.
	DisplayName string

	// The provider's role values for the preferred-region default (REQ-AUTH-088), read
	// from the claim OAUTH2_N_ROLES_ATTR names. They are not claim material for the audit
	// trail — auditDetails leaves them out (REQ-AUTH-084) — and authorize nothing
	// (REQ-AUTH-089). RolesPresent is false when the provider reads no roles claim or the
	// assertion did not carry it; the two counts are what normalization skipped.
	RoleValues     []string
	RolesPresent   bool
	RolesTooLong   int
	RolesOverLimit int

	// The administrator claim's outcome (REQ-AUTH-111, §2.16), read from the claim
	// OAUTH2_N_ADMIN_ATTR names. AdminConfigured is false for a provider without the
	// setting; AdminDecided is false when the claim was not in the ID token and userinfo
	// could not be reached (transport failure, 5xx), and the stored flag then stays. Admin is whether a
	// value equals OAUTH2_N_ADMIN_VALUE. The claim's values stay out of auditDetails
	// like the role values (REQ-AUTH-084).
	AdminConfigured   bool
	AdminDecided      bool
	AdminClaimPresent bool
	Admin             bool
}

// assertionFailure is a refusal from Sequence J: the reason goes to the audit trail,
// the status and message to the caller. Reasons are stable identifiers because
// REQ-AUTH-084 requires an assertion refusal to be distinguishable in the audit log
// from one the provider itself produced.
type assertionFailure struct {
	reason  string
	status  int
	message string
	// observed carries whatever Sequence J had established when it refused, so a
	// login_failure audit entry can name the issuer, subject and assurance claims it
	// turned away (REQ-AUTH-084) without inventing any it never parsed. A refusal at
	// the algorithm pin has nothing to carry, and says so by leaving this nil.
	observed *verifiedAssertion
}

// newFailure builds a refusal. It is a constructor rather than a composite literal so
// that the call sites stay positional and readable while `observed` stays an optional
// attachment (see withObserved).
func newFailure(reason string, status int, message string) *assertionFailure {
	return &assertionFailure{reason: reason, status: status, message: message}
}

// withObserved attaches what had been established at the point of refusal, for the
// audit trail (REQ-AUTH-084).
func (f *assertionFailure) withObserved(a *verifiedAssertion) *assertionFailure {
	f.observed = a
	return f
}

// auditDetails is the REQ-AUTH-084 detail set: issuer, provider subject, the
// assurance claims observed, and whether the address was verified — never a token, a
// signature, or any other claim material (REQ-AUTH-036). Nil-safe, because a refusal
// that came before any claim could be read has none of it.
func (a *verifiedAssertion) auditDetails() map[string]any {
	if a == nil {
		return nil
	}
	out := map[string]any{
		"provider_issuer":  a.Issuer,
		"provider_subject": a.Subject,
		"email_verified":   a.EmailVerified,
	}
	if a.AddressSource != "" {
		out["address_source"] = a.AddressSource
	}
	if a.Username != "" {
		out["provider_username"] = a.Username
	}
	if a.Acr != "" {
		out["acr"] = a.Acr
	}
	if len(a.Amr) > 0 {
		out["amr"] = a.Amr
	}
	return out
}

// Reason codes for the refusals below. `provider_unavailable` is deliberately not
// folded into `assertion_invalid`: an IdP that cannot be reached is an outage to fix,
// while an invalid assertion is either a misconfiguration or an attempt, and an
// administrator reading one audit trail has to be able to tell them apart.
const (
	reasonAssertionInvalid = "assertion_invalid"
	reasonEmailUnverified  = "email_unverified"
	reasonUsernameInvalid  = "username_invalid"
	reasonAssuranceMissing = "assurance_insufficient"
	reasonNonceMismatch    = "nonce_mismatch"
	reasonProviderUnavail  = "provider_unavailable"
	reasonIssuerMismatch   = "provider_issuer_mismatch"
	reasonUnknownProvider  = "unknown_provider"
)

// providerVerifiers caches one verifier per discovery document for the life of the
// process — the document's address, which is the issuer's conventional one unless
// OAUTH2_N_DISCOVERY_URL moved it (REQ-CFG-040).
//
// Caching is required, not merely fast: go-oidc's remote key set fetches and caches
// keys precisely so that it is long lived ("reuse a single remote key set rather than
// creating a new one for each verification"), and a fresh one per login would put a
// round trip to the identity provider in front of every sign-in. A cached entry is
// dropped when its provider turns out to be unreachable, so a document that gets
// fixed — or a key set that starts answering again — is picked up on the next
// attempt without a restart (REQ-AUTH-082).
type providerVerifiers struct {
	mu          sync.Mutex
	byDiscovery map[string]*providerRuntime
}

type providerRuntime struct {
	provider *oidc.Provider
	verifier *oidc.IDTokenVerifier
	oauth    *oauth2.Config
	jwksURI  string
	userinfo string
	// keys is the same reuse-bounded key set the verifier uses, kept so a back-channel
	// logout token is checked against the provider's keys through one cache (Sequence L2,
	// REQ-AUTH-098) rather than a second fetch path.
	keys *reuseBoundedKeySet
	// endSession is the discovery document's end_session_endpoint, empty when it names
	// none — Sequence L1 then cannot send the browser to the provider (REQ-AUTH-097).
	endSession string
	// responseModes is the discovery document's response_modes_supported. Absent, OpenID
	// Connect Discovery §3 defines it as query and fragment — form_post is then not offered.
	responseModes []string
}

// offersResponseMode reports whether discovery lists the mode (REQ-CFG-041). "query" is
// always offered: it is the default of the authorization-code flow.
func (r *providerRuntime) offersResponseMode(mode string) bool {
	if mode == "" || mode == config.ResponseModeQuery {
		return true
	}
	for _, m := range r.responseModes {
		if m == mode {
			return true
		}
	}
	return false
}

func newProviderVerifiers() *providerVerifiers {
	return &providerVerifiers{byDiscovery: map[string]*providerRuntime{}}
}

// runtimeFor resolves discovery once and shares the resulting endpoints, key source,
// and verifier between authorization-code exchange and assertion verification.
func (c *providerVerifiers) runtimeFor(ctx context.Context, p config.OAuth2Provider, jwksReuse time.Duration) (*providerRuntime, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if runtime, ok := c.byDiscovery[p.DiscoveryDocument()]; ok {
		return runtime, nil
	}

	provider, document, err := discoverProvider(ctx, p)
	if err != nil {
		return nil, err
	}

	// REQ-AUTH-082: the discovery document must name a jwks_uri. go-oidc would
	// otherwise build a key set with an empty URL and fail later as a verification
	// error that reads like a bad token; failing here names the provider instead,
	// which is exactly what withdrawing the conventional-path fallback was for.
	var discovered struct {
		JWKSURI     string `json:"jwks_uri"`
		UserInfoURL string `json:"userinfo_endpoint"`
		EndSession  string `json:"end_session_endpoint"`
		// Decoded loosely so a provider listing something odd here still signs people in;
		// only form_post's presence matters (REQ-CFG-041).
		ResponseModes []string `json:"response_modes_supported"`
	}
	if err := json.Unmarshal(document, &discovered); err != nil || strings.TrimSpace(discovered.JWKSURI) == "" {
		return nil, fmt.Errorf("discovery document for %s names no jwks_uri (REQ-AUTH-082)", p.Issuer)
	}
	endpoint := provider.Endpoint()
	if strings.TrimSpace(endpoint.AuthURL) == "" || strings.TrimSpace(endpoint.TokenURL) == "" {
		return nil, fmt.Errorf("discovery document for %s names no authorization or token endpoint", p.Issuer)
	}

	cfg := &oidc.Config{
		ClientID: p.ClientID,
		// Pinned from configuration on purpose. Built any other way from a Provider,
		// go-oidc defaults this to the set the provider advertises — and providers
		// advertise `none` and the HMAC family, which is the failure REQ-AUTH-077
		// exists to prevent (an algorithm an attacker can sign themselves).
		SupportedSigningAlgs: []string{p.IDTokenAlg},
		Now:                  func() time.Time { return time.Now().Add(assertionClockSkew) },
	}

	// go-oidc's own key set caches until it sees an unknown kid and never on a timer,
	// so OAUTH2_JWKS_TTL is honoured by rebuilding it when its reuse window closes.
	keySet := newReuseBoundedKeySet(ctx, discovered.JWKSURI, jwksReuse)
	runtime := &providerRuntime{
		provider: provider,
		verifier: oidc.NewVerifier(p.Issuer, keySet, cfg),
		oauth: &oauth2.Config{
			ClientID:     p.ClientID,
			ClientSecret: p.ClientSecret,
			Endpoint:     endpoint,
			RedirectURL:  p.RedirectURI,
			Scopes:       requestScopes(p), // OAUTH2_N_SCOPES, always with openid (REQ-CFG-039)
		},
		jwksURI:       discovered.JWKSURI,
		userinfo:      discovered.UserInfoURL,
		keys:          keySet,
		endSession:    strings.TrimSpace(discovered.EndSession),
		responseModes: discovered.ResponseModes,
	}
	c.byDiscovery[p.DiscoveryDocument()] = runtime
	return runtime, nil
}

// requestScopes is the authorization request's scope list (REQ-CFG-039). Load always
// fills it; the default covers a provider assembled without Load, as tests do.
func requestScopes(p config.OAuth2Provider) []string {
	if len(p.Scopes) == 0 {
		return config.DefaultScopes
	}
	return p.Scopes
}

// discoveryDocumentLimit bounds a metadata document read from an OAUTH2_N_DISCOVERY_URL.
// Real documents are a few kilobytes; the bound keeps a misdirected address from
// streaming something unbounded into memory.
const discoveryDocumentLimit = 1 << 20

// discoverProvider reads provider p's metadata and returns the provider with the raw
// document. Without OAUTH2_N_DISCOVERY_URL this is go-oidc's own discovery at
// <issuer>/.well-known/openid-configuration. With it (REQ-CFG-040) the document comes
// from that address instead, and its issuer must still equal the configured one exactly:
// the override moves where metadata is read, never whom tokens are trusted from
// (REQ-AUTH-082). A mismatch is reported as go-oidc's own IssuerMismatchError, so both
// paths reach the administrator under the same reason. The HTTP client is the one the
// context carries, as go-oidc's is, so the diagnostic's recorder observes either fetch.
func discoverProvider(ctx context.Context, p config.OAuth2Provider) (*oidc.Provider, []byte, error) {
	if p.DiscoveryURL == "" {
		provider, err := oidc.NewProvider(ctx, p.Issuer)
		if err != nil {
			return nil, nil, err
		}
		var document json.RawMessage
		if err := provider.Claims(&document); err != nil {
			return nil, nil, err
		}
		return provider, document, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.DiscoveryURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", "application/json")
	client := http.DefaultClient
	if c, ok := ctx.Value(oauth2.HTTPClient).(*http.Client); ok && c != nil {
		client = c
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err // a *url.Error: reported as unreachable, not as a bad document
	}
	defer resp.Body.Close()
	document, err := io.ReadAll(io.LimitReader(resp.Body, discoveryDocumentLimit+1))
	if err != nil {
		return nil, nil, fmt.Errorf("reading the discovery document at %s: %w", p.DiscoveryURL, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("discovery document at %s answered %s", p.DiscoveryURL, resp.Status)
	}
	if len(document) > discoveryDocumentLimit {
		return nil, nil, fmt.Errorf("discovery document at %s is larger than %d bytes", p.DiscoveryURL, discoveryDocumentLimit)
	}
	var metadata oidc.ProviderConfig
	if err := json.Unmarshal(document, &metadata); err != nil {
		return nil, nil, fmt.Errorf("discovery document at %s is not JSON: %w", p.DiscoveryURL, err)
	}
	if metadata.IssuerURL != p.Issuer {
		return nil, nil, &oidc.IssuerMismatchError{Provided: p.Issuer, Discovered: metadata.IssuerURL}
	}
	return metadata.NewProvider(ctx), document, nil
}

// forget drops a cached verifier so the next attempt rediscovers. Called when a
// provider could not be reached, so an outage does not fossilise into a permanent
// refusal (REQ-AUTH-082's "honest failure" is about being honest *and* recoverable).
func (c *providerVerifiers) forget(p config.OAuth2Provider) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.byDiscovery, p.DiscoveryDocument())
}

// reuseBoundedKeySet wraps go-oidc's remote key set so fetched keys are reused for at
// most a configured interval (OAUTH2_JWKS_TTL, REQ-CFG-035). Inside the window every
// verification hits the in-process cache; an unknown kid still triggers the library's
// own immediate refetch, which is the rotation path that actually matters.
type reuseBoundedKeySet struct {
	jwksURL string
	ttl     time.Duration
	ctx     context.Context

	mu        sync.Mutex
	inner     *oidc.RemoteKeySet
	expiresAt time.Time
}

func newReuseBoundedKeySet(ctx context.Context, jwksURL string, ttl time.Duration) *reuseBoundedKeySet {
	return &reuseBoundedKeySet{jwksURL: jwksURL, ttl: ttl, ctx: ctx}
}

// VerifySignature implements oidc.KeySet for oidc.NewVerifier. A new inner key set is
// swapped in when the reuse window closes — a fresh one has an empty cache, so the
// next verification refetches and replaces what is held.
func (k *reuseBoundedKeySet) VerifySignature(ctx context.Context, jwt string) ([]byte, error) {
	return k.current().VerifySignature(ctx, jwt)
}

func (k *reuseBoundedKeySet) current() *oidc.RemoteKeySet {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.inner == nil || time.Now().After(k.expiresAt) {
		k.inner = oidc.NewRemoteKeySet(k.ctx, k.jwksURL)
		k.expiresAt = time.Now().Add(k.ttl)
	}
	return k.inner
}

// Where Sequence J step 6 found the address, recorded in the audit entry so an operator
// can tell "the ID token says so" from "userinfo says so" without storing any claim
// material (REQ-AUTH-078, REQ-AUTH-084).
const (
	addressFromIDToken  = "id_token"
	addressFromUserinfo = "userinfo"
	// addressDisregarded marks an address a provider with a username claim released
	// without passing step 6 — absent, not an address or unattested. It is dropped, not
	// refused (Authentication_Authorization_Design.md §2.15).
	addressDisregarded = "disregarded"
)

// oauthRequestTimeout bounds the outbound calls this package makes itself — today the
// userinfo read, since discovery and JWKS fetches run through go-oidc. A provider that
// accepts the connection and then says nothing must not hold a login open indefinitely:
// REQ-AUTH-082 asks for a failure that is honest *and* prompt.
const oauthRequestTimeout = 10 * time.Second

var oauthHTTPClient = &http.Client{Timeout: oauthRequestTimeout}

// userInfoBodyLimit caps how much of a userinfo response is read: the caller wants a
// claim set, not an arbitrarily large body from a server that is, at this moment,
// unauthenticated to us.
const userInfoBodyLimit = 1 << 20

// addressAttestation reads the configured email claim and the provider's attestation of
// it out of ONE claim set. REQ-AUTH-078 judges an address by the response that supplies
// it, so the pair always comes from the same map: an address read from the ID token is
// never paired with an `email_verified` borrowed from userinfo, or the reverse.
//
// The attestation is compared against the JSON literal `true`, so the check is by type as
// well as value — `false`, `null`, `1` and the string `"true"` all fail it, which is what
// REQ-AUTH-078 means by "a string \"true\" is not true" and what keeps finding F10 shut.
func addressAttestation(claims map[string]json.RawMessage, emailAttr string) (string, bool) {
	var email string
	if raw, present := claims[emailAttr]; present {
		_ = json.Unmarshal(raw, &email) // a non-string claim leaves it empty → refused by the caller
	}
	verified := false
	if raw, present := claims["email_verified"]; present {
		verified = string(bytes.TrimSpace(raw)) == "true"
	}
	return strings.ToLower(strings.TrimSpace(email)), verified
}

// userInfoOutcome separates "the provider answered without claims" from "the provider
// could not be reached". The difference decides whether a refusal spends the address's
// brute-force budget (REQ-AUTH-035) and what an operator reads in the audit trail.
type userInfoOutcome int

const (
	userInfoOK          userInfoOutcome = iota // a claim set came back, address or not
	userInfoRefused                            // answered, but with nothing readable to use
	userInfoUnavailable                        // transport failure or a 5xx: an outage
)

// userInfo reads the endpoint this provider's own discovery document named, with the access
// token that arrived from the same exchange as the ID token — never a path derived from
// the issuer root (REQ-AUTH-082).
//
// The response is unsigned. It is trusted only on the strength of the channel it arrives
// on: TLS to the issuer named in configuration, bound to this browser by PKCE and to this
// client by its credentials — the assumption REQ-AUTH-078 makes when it admits userinfo as
// a source for the address, and the reason the subject cross-check below is not optional.
func (h *Handler) userInfo(ctx context.Context, endpoint, accessToken string) (map[string]json.RawMessage, int, userInfoOutcome) {
	if strings.TrimSpace(endpoint) == "" || strings.TrimSpace(accessToken) == "" {
		return nil, 0, userInfoRefused
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, userInfoRefused
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return nil, 0, userInfoUnavailable
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, userInfoBodyLimit))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode >= 500 {
		return nil, resp.StatusCode, userInfoUnavailable
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, userInfoRefused
	}

	var claims map[string]json.RawMessage
	if err := json.NewDecoder(io.LimitReader(resp.Body, userInfoBodyLimit)).Decode(&claims); err != nil {
		return nil, resp.StatusCode, userInfoRefused
	}
	return claims, resp.StatusCode, userInfoOK
}

// userInfoSubjectMatches reports whether a userinfo response speaks about the same person
// the verified ID token does. OIDC makes `sub` optional there, so an absent claim is
// agreement; a present one that differs means the two halves of this exchange describe
// different accounts, and nothing about the session may proceed on either reading
// (REQ-AUTH-078, REQ-AUTH-080). A provider that publishes `iss` must name the same issuer.
func userInfoSubjectMatches(claims map[string]json.RawMessage, issuer, subject string) bool {
	if raw, present := claims["sub"]; present {
		var seen string
		if json.Unmarshal(raw, &seen) == nil && strings.TrimSpace(seen) != "" && seen != subject {
			return false
		}
	}
	if raw, present := claims["iss"]; present {
		var seen string
		if json.Unmarshal(raw, &seen) == nil && strings.TrimSpace(seen) != "" && seen != issuer {
			return false
		}
	}
	return true
}

// providerByIssuer finds the configuration a named provider is checked against
// (Sequence C carries the issuer as `provider`, §2.3). Exact string equality: the
// issuer is what the token's own `iss` has to equal, so trimming or case-folding it
// here would invent a second notion of what identifies a provider.
func (h *Handler) providerByIssuer(issuer string) (config.OAuth2Provider, bool) {
	for _, p := range h.Cfg.OAuth2 {
		if p.Issuer == issuer {
			return p, true
		}
	}
	return config.OAuth2Provider{}, false
}

// verifyAssertion runs Sequence J steps 1–7 (parse, pin, keys, signature, audience
// and time, nonce, address attestation, assurance) over one ID token, including the
// address attestation's userinfo fallback.
// Steps 8 and 9 — resolving the account from (`iss`, `sub`) and auditing — belong to
// the login handler, which owns the store and the audit writer.
//
// expectedNonce is the nonce the API generated for this browser transaction in
// Sequence A step 1; it arrives on the login call because only that browser session
// holds it. An empty expected value is not "no nonce required" — that question is what
// OAUTH2_N_NONCE_REQUIRED answers (REQ-AUTH-079). accessToken is the access token from
// the same exchange, used only if the ID token carries no address; pass an empty string
// where there is none, which leaves the fallback unavailable (REQ-AUTH-078).
func (h *Handler) verifyAssertion(ctx context.Context, issuer, rawAssertion, expectedNonce, accessToken string) (*verifiedAssertion, *assertionFailure) {
	provider, ok := h.providerByIssuer(issuer)
	if !ok {
		// The login names a provider this installation did not configure. Nothing
		// about the token can be checked against an unknown issuer, and saying so is
		// more useful than pretending the signature was wrong.
		return nil, newFailure(reasonUnknownProvider, http.StatusUnauthorized,
			"this authentication provider is not configured")
	}
	if strings.TrimSpace(rawAssertion) == "" {
		return nil, newFailure(reasonAssertionInvalid, http.StatusUnauthorized,
			"an OAuth2 login requires the provider's ID token")
	}

	reuse := time.Duration(h.Cfg.OAuthJWKSTTLSec) * time.Second
	if reuse <= 0 {
		reuse = time.Hour // config's own default; guards a zero-valued Config in tests
	}
	runtime, err := h.assertions.runtimeFor(ctx, provider, reuse)
	if err != nil {
		h.assertions.forget(provider)
		return nil, discoveryFailure(err)
	}

	idToken, err := runtime.verifier.Verify(ctx, rawAssertion)
	if err != nil {
		if isTransportFailure(err) {
			// Keys could not be fetched: the provider is unreachable, which is neither
			// this user's fault nor an invalid token. Drop the cached verifier so the
			// next attempt starts from discovery again.
			h.assertions.forget(provider)
			return nil, newFailure(reasonProviderUnavail, http.StatusBadGateway,
				"the authentication provider could not be reached")
		}
		// Signature, algorithm, issuer, audience, expiry: one answer for all of them.
		// The differences tell an attacker which check to evade next, and none of them
		// is actionable by a user — the configuration check is where they surface.
		return nil, newFailure(reasonAssertionInvalid, http.StatusUnauthorized,
			"the provider's assertion could not be verified")
	}

	var claims map[string]json.RawMessage
	if err := idToken.Claims(&claims); err != nil {
		return nil, newFailure(reasonAssertionInvalid, http.StatusUnauthorized,
			"the provider's assertion could not be read")
	}

	// found accumulates what has been established as the checks proceed. A refusal
	// further down still knows the issuer and subject it turned away, and REQ-AUTH-084
	// wants exactly that in the audit entry — no more of the claim set than that.
	found := &verifiedAssertion{Issuer: idToken.Issuer, Subject: idToken.Subject}

	// Step 5 (REQ-AUTH-079): a nonce the payload carries must be the one this browser
	// was sent. Absent is a policy question — an unset OAUTH2_N_NONCE_REQUIRED records
	// "not observed", and treating that as satisfied would make the claim optional in
	// exactly the deployments where it matters.
	nonceChecked := false
	if raw, present := claims["nonce"]; present {
		var tokenNonce string
		if err := json.Unmarshal(raw, &tokenNonce); err != nil {
			return nil, newFailure(reasonAssertionInvalid, http.StatusUnauthorized,
				"the provider's assertion could not be verified").withObserved(found)
		}
		if subtle.ConstantTimeCompare([]byte(tokenNonce), []byte(expectedNonce)) != 1 {
			return nil, newFailure(reasonNonceMismatch, http.StatusUnauthorized,
				"the provider's assertion does not belong to this sign-in attempt").withObserved(found)
		}
		nonceChecked = true
	} else if provider.NonceRequired {
		return nil, newFailure(reasonNonceMismatch, http.StatusUnauthorized,
			"the provider's assertion carries no nonce, which this installation requires").withObserved(found)
	}

	// Step 6 (REQ-AUTH-078): the address and the provider's attestation of it, read out of
	// ONE response — never stitched from two. The ID token is asked first. A provider that
	// releases its claim sets separately gets the other endpoint queried before anything is
	// refused: PingFederate configures the ID-token claims and `/idp/userinfo.openid`
	// independently, so a client that names `email` only for userinfo is a working
	// deployment, not a broken one.
	email, emailVerified := addressAttestation(claims, provider.EmailAttr)
	addressSource := addressFromIDToken
	// uiClaims keeps a userinfo response read here, so the username and roles claims
	// below can come from it without a second request (§2.12). It holds a response only
	// once its subject has been checked against the verified token.
	var uiClaims map[string]json.RawMessage
	uiFetched := false
	// uiUnavailable records that userinfo could not be reached — a transport failure or a
	// 5xx — for the claims that never refuse a sign-in. Only the administrator claim cares
	// (§2.16): an outage leaves the flag as it is, while a userinfo that answered without
	// the claim, or with nothing usable, means the claim is absent.
	uiUnavailable := false
	fetchUserinfo := func() *assertionFailure {
		if uiFetched || accessToken == "" {
			return nil
		}
		uiFetched = true
		fetched, _, outcome := h.userInfo(ctx, runtime.userinfo, accessToken)
		switch outcome {
		case userInfoUnavailable:
			// An unreachable userinfo endpoint is an outage, not an unverified address:
			// it must not spend this person's brute-force budget (REQ-AUTH-035) or read as
			// a refused credential. The cached verifier stays — the keys are fine, this
			// endpoint is what failed.
			return newFailure(reasonProviderUnavail, http.StatusBadGateway,
				"the authentication provider could not be reached").withObserved(found)
		case userInfoOK:
			if !userInfoSubjectMatches(fetched, idToken.Issuer, idToken.Subject) {
				// The endpoint answered about somebody other than the subject the verified
				// token names. None of that claim set is used, and the refusal says only
				// "could not be verified": whether this is a provider fault or an attempt is
				// nobody holding a browser can act on (REQ-AUTH-080).
				return newFailure(reasonAssertionInvalid, http.StatusUnauthorized,
					"the provider's assertion could not be verified").withObserved(found)
			}
			uiClaims = fetched
		case userInfoRefused:
			// No endpoint published, a 4xx, an unreadable body: the provider named nothing
			// here, which falls through to the refusal below and is what the diagnostic
			// report (REQ-AUTH-085) tells an administrator to fix.
		}
		return nil
	}
	// optionalUserinfo is the read of the claims that never refuse a sign-in — the roles
	// claim (§2.12) and the administrator claim (§2.16). A failure is logged with its
	// status alone and leaves uiClaims empty; at most one request is made per assertion.
	optionalUserinfo := func() {
		if uiFetched || accessToken == "" {
			return
		}
		uiFetched = true
		fetched, status, outcome := h.userInfo(ctx, runtime.userinfo, accessToken)
		switch {
		case outcome != userInfoOK:
			uiUnavailable = outcome == userInfoUnavailable
			slog.Warn("optional claims: userinfo not read", "issuer", provider.Issuer, "status", status)
		case !userInfoSubjectMatches(fetched, idToken.Issuer, idToken.Subject):
			slog.Warn("optional claims: userinfo names another subject; ignored", "issuer", provider.Issuer)
		default:
			uiClaims = fetched
		}
	}
	if email == "" {
		if f := fetchUserinfo(); f != nil {
			return nil, f
		}
		if uiEmail, uiVerified := addressAttestation(uiClaims, provider.EmailAttr); uiEmail != "" {
			email, emailVerified, addressSource = uiEmail, uiVerified, addressFromUserinfo
		}
	}
	found.Email, found.AddressSource, found.EmailVerified = email, addressSource, emailVerified

	if provider.UsernameAttr != "" {
		// The username claim (REQ-AUTH-107): a JSON string from the ID token, else from
		// userinfo held to the token's subject. Absent, not a string or not a valid
		// username refuses — there is nothing else to name the account by.
		raw, present := claims[provider.UsernameAttr]
		if !present {
			if f := fetchUserinfo(); f != nil {
				return nil, f
			}
			raw, present = uiClaims[provider.UsernameAttr]
		}
		var username string
		if present {
			_ = json.Unmarshal(raw, &username)
		}
		username = strings.TrimSpace(username)
		if !validUsername(username) {
			return nil, newFailure(reasonUsernameInvalid, http.StatusUnauthorized,
				"the provider's assertion names no valid username for this installation").withObserved(found)
		}
		found.Username = username
		// The address is optional here: one that is absent, not an address or unattested
		// is disregarded — not stored, not looked up, not compared (§2.15).
		if email == "" || !validAddress(email) || (!provider.AllowUnverifiedEmail && !emailVerified) {
			found.Email, found.AddressSource = "", addressDisregarded
		}
	} else {
		if email == "" {
			return nil, newFailure(reasonEmailUnverified, http.StatusUnauthorized,
				"the provider's assertion names no address for this installation").withObserved(found)
		}
		// An absent `email_verified` fails exactly like a false one — REQ-AUTH-078 calls that a
		// provider-configuration fault rather than an unverified login, and the diagnostic
		// report (REQ-AUTH-085) is where an administrator sees which of the two a deployment is
		// living with.
		if !provider.AllowUnverifiedEmail && !emailVerified {
			return nil, newFailure(reasonEmailUnverified, http.StatusUnauthorized,
				"the provider did not verify this address").withObserved(found)
		}
		if !validAddress(email) {
			// A value that is not an address names nobody to derive a username from.
			return nil, newFailure(reasonEmailUnverified, http.StatusUnauthorized,
				"the provider's assertion names no address for this installation").withObserved(found)
		}
	}

	// Step 7 (REQ-AUTH-081): the assurance gate, failing closed. This is what makes
	// the OAuth2 exemption from CLARA's own second factor a checked fact rather than
	// an assumption — and an assertion with no assurance claim at all is refused, not
	// waved through as "nothing required".
	var acr string
	if raw, present := claims["acr"]; present {
		_ = json.Unmarshal(raw, &acr)
	}
	var amr []string
	if raw, present := claims["amr"]; present {
		_ = json.Unmarshal(raw, &amr)
	}
	found.Acr, found.Amr = acr, amr
	if provider.AssuranceGate() && !assuranceAccepted(acr, amr, provider.MinACR) {
		return nil, newFailure(reasonAssuranceMissing, http.StatusForbidden,
			"the provider's assertion does not meet the configured authentication context").withObserved(found)
	}

	// Step 8's input: the subject. Read from the configured claim so a provider that
	// names its stable identifier something other than `sub` still binds; stored and
	// compared verbatim, never parsed or derived (REQ-AUTH-080).
	subject := idToken.Subject
	if raw, present := claims[provider.SubjectAttr]; present {
		var s string
		if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
			subject = s
		}
	}
	if strings.TrimSpace(subject) == "" {
		return nil, newFailure(reasonAssertionInvalid, http.StatusUnauthorized,
			"the provider's assertion names no subject to bind").withObserved(found)
	}
	found.Subject = subject
	found.NonceChecked = nonceChecked
	found.DisplayName = displayNameOf(claims)
	if found.DisplayName == "" && uiClaims != nil {
		found.DisplayName = displayNameOf(uiClaims)
	}

	// The roles claim for the preferred region (REQ-AUTH-088, §2.12): from the verified ID
	// token, else from userinfo held to the same subject — PingFederate releases the two
	// claim sets independently. Nothing here refuses: a missing, unreadable or unreachable
	// claim is "no region information", and the login proceeds without it.
	if provider.RolesAttr != "" {
		raw, present := claims[provider.RolesAttr]
		if !present {
			optionalUserinfo()
			raw, present = uiClaims[provider.RolesAttr]
		}
		if present {
			found.RolesPresent = true
			found.RoleValues, found.RolesTooLong, found.RolesOverLimit = normalizeRoleValues(raw)
		}
	}

	// The administrator claim (REQ-AUTH-111, §2.16): read like the roles claim, and like it
	// never a refusal. Absent means "not an administrator" — the provider is authoritative —
	// except when the only place it could have been, userinfo, could not be reached.
	if provider.AdminAttr != "" {
		found.AdminConfigured = true
		raw, present := claims[provider.AdminAttr]
		if !present {
			optionalUserinfo()
			raw, present = uiClaims[provider.AdminAttr]
		}
		found.AdminClaimPresent = present
		found.AdminDecided = present || !uiUnavailable
		found.Admin = present && claimCarries(raw, provider.AdminValue)
	}

	return found, nil
}

// claimCarries reports whether a claim — a JSON string, or an array whose string
// elements are considered — has a value equal to want after trimming (REQ-AUTH-111).
// Any other type carries nothing.
func claimCarries(raw json.RawMessage, want string) bool {
	if want == "" {
		return false
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return strings.TrimSpace(one) == want
	}
	var many []any
	if json.Unmarshal(raw, &many) != nil {
		return false
	}
	for _, item := range many {
		if s, ok := item.(string); ok && strings.TrimSpace(s) == want {
			return true
		}
	}
	return false
}

// displayNameOf reads a person's name from one claim set: `name`, else `given_name`
// and `family_name` joined. A claim that is not a string contributes nothing.
func displayNameOf(claims map[string]json.RawMessage) string {
	str := func(key string) string {
		var v string
		if raw, ok := claims[key]; ok {
			_ = json.Unmarshal(raw, &v)
		}
		return strings.TrimSpace(v)
	}
	if name := str("name"); name != "" {
		return name
	}
	return strings.TrimSpace(str("given_name") + " " + str("family_name"))
}

// assuranceAccepted reports whether an assertion's acr/amr satisfy a configured gate.
// A configured value matches either claim — OAUTH2_N_MIN_ACR lists context names, and
// providers put the same identifiers in `acr`, in `amr`, or in both depending on how
// they were built (REQ-AUTH-081).
func assuranceAccepted(acr string, amr []string, required []string) bool {
	if acr == "" && len(amr) == 0 {
		return false // fail closed on a missing claim, not open on an empty one
	}
	for _, want := range required {
		if acr != "" && acr == want {
			return true
		}
		for _, seen := range amr {
			if seen == want {
				return true
			}
		}
	}
	return false
}

// discoveryFailure turns a discovery error into a refusal with the shape REQ-AUTH-082
// asks for: an issuer that disagrees with the configured one is a named provider
// error, not a generic "could not connect". go-oidc has checked that equality since
// admitting IssuerMismatchError; the distinction survives here as the operator-facing
// message.
func discoveryFailure(err error) *assertionFailure {
	// An issuer that disagrees with the configured one is a configuration fault, not
	// an outage, and it gets its own reason so the audit trail says which. The
	// discovered value goes to the log rather than the response: REQ-AUTH-082 asks for
	// a named provider error, and naming it for the operator is the part that helps.
	var mismatch *oidc.IssuerMismatchError
	if errors.As(err, &mismatch) {
		slog.Warn("oauth discovery issuer mismatch",
			"configured", mismatch.Provided, "discovered", mismatch.Discovered) // not token material (REQ-AUTH-036)
		return newFailure(reasonIssuerMismatch, http.StatusBadGateway,
			"the provider's issuer does not match the one configured for it")
	}
	if isTransportFailure(err) {
		// The response says only "could not be reached"; the error names the discovery URL
		// and the cause — refused, DNS, TLS, timeout — which is what the operator acts on.
		slog.Warn("oauth provider unreachable", "error", err) // a discovery URL, not token material (REQ-AUTH-036)
		return newFailure(reasonProviderUnavail, http.StatusBadGateway,
			"the authentication provider could not be reached")
	}
	slog.Warn("oauth discovery document unusable", "error", err)
	return newFailure(reasonProviderUnavail, http.StatusBadGateway,
		"the authentication provider's configuration document is not usable")
}

// isTransportFailure reports whether an error came from failing to talk to the
// provider — as opposed to talking to it and being told the token is no good. The two
// deserve different answers: one is a 502 an administrator acts on, the other a 401
// that also spends the address's lockout budget (REQ-AUTH-035).
func isTransportFailure(err error) bool {
	var urlErr *url.Error
	return errors.As(err, &urlErr)
}
