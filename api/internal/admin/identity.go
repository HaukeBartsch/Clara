package admin

import (
	"context"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"csms/api/internal/db"
)

// Account identity rules (Authentication_Authorization_Design.md §2.15, REQ-AUTH-106…110,
// DEV-AUTH-24). An account is named by its username; the address is optional. Sequences
// C, E, F and J and the users endpoints call these instead of restating them.

// validUsername is the username shape of REQ-AUTH-106: trimmed, 1–64 code points, no
// "@", no whitespace and no control character.
func validUsername(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || !utf8.ValidString(s) || utf8.RuneCountInString(s) > db.MaxUsernameLen {
		return false
	}
	for _, r := range s {
		if r == '@' || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// validAddress is the address shape: one "@" with text on both sides, no whitespace.
func validAddress(s string) bool {
	s = strings.TrimSpace(s)
	return len(s) <= 254 && plausibleAddress(s)
}

// lockKey is the Sequence E key of an account: its username key.
func lockKey(u *db.User) string { return db.UsernameKey(u.Username) }

// resolveCredential resolves what the credential form was given (Sequence F,
// REQ-AUTH-087): a value with "@" by address, anything else by username. It returns the
// account, or nil, and the lockout key — the account's username key on a hit, the
// lower-cased typed value on a miss, so an unknown identifier is refused exactly as an
// unknown account and spelling an account two ways is not two guessing budgets.
func (h *Handler) resolveCredential(ctx context.Context, typed string) (*db.User, string, error) {
	t := strings.TrimSpace(typed)
	if t == "" {
		return nil, "", nil
	}
	var (
		u   *db.User
		err error
	)
	if strings.Contains(t, "@") {
		u, err = h.Store.GetUserByEmail(ctx, t)
	} else {
		u, err = h.Store.GetUserByUsername(ctx, t)
	}
	if err != nil {
		return nil, "", err
	}
	if u == nil {
		return nil, strings.ToLower(t), nil
	}
	return u, lockKey(u), nil
}

// signInIdentity is what an LDAP or OAuth2 sign-in brings (REQ-AUTH-107): a username,
// asserted by the source or derived from the address, and a usable address or none.
type signInIdentity struct {
	Username string // asserted username, or the derivation base (the address's local part)
	Asserted bool
	Email    string // usable address, "" when there is none or it was disregarded
	// LinkByUsername lets resolution step 3 run for an asserted username: always on LDAP,
	// on OAuth2 only with OAUTH2_N_LINK_BY_USERNAME=1 (REQ-AUTH-108).
	LinkByUsername bool
}

// ldapIdentity reads the directory's answer from the login body. The UID_ATTR value is
// the username when it is a valid one; otherwise (a userPrincipalName with "@", say) the
// username is derived from the EMAIL_ATTR address, which is then required. ok is false
// when neither yields an identity — the sign-in is refused `username_invalid`.
func ldapIdentity(username, email string) (signInIdentity, bool) {
	username, email = strings.TrimSpace(username), strings.TrimSpace(email)
	if !validAddress(email) {
		email = ""
	}
	if validUsername(username) {
		return signInIdentity{Username: username, Asserted: true, Email: email, LinkByUsername: true}, true
	}
	if email == "" {
		return signInIdentity{}, false
	}
	return signInIdentity{Username: strings.ToLower(db.LocalPart(email)), Email: email}, true
}

// assertionIdentity reads the verified assertion (Sequence J): the username claim when the
// provider names one, else the username derived from the address.
func assertionIdentity(a *verifiedAssertion, linkByUsername bool) signInIdentity {
	if a.Username != "" {
		return signInIdentity{Username: a.Username, Asserted: true, Email: a.Email, LinkByUsername: linkByUsername}
	}
	return signInIdentity{Username: strings.ToLower(db.LocalPart(a.Email)), Email: a.Email}
}

// lockKey is the Sequence E key before an account is known.
func (id signInIdentity) lockKey() string {
	if id.Asserted {
		return db.UsernameKey(id.Username)
	}
	return db.EmailKey(id.Email)
}

// resolveSignIn runs resolution steps 2 and 3 of REQ-AUTH-108 (step 1, the provider
// subject link, is the caller's): the account holding the address, else — for an
// asserted username the source may link by — the account holding the username. It
// returns "account_ambiguous" when two accounts answer to the address; email_key is
// unique, so that is a defensive check only.
func (h *Handler) resolveSignIn(ctx context.Context, id signInIdentity) (*db.User, string, error) {
	if id.Email != "" {
		u, n, err := h.Store.GetUserByEmailFold(ctx, id.Email)
		if err != nil {
			return nil, "", err
		}
		if n > 1 {
			return nil, "account_ambiguous", nil
		}
		if u != nil {
			return u, "", nil
		}
	}
	if id.Asserted && id.LinkByUsername {
		u, err := h.Store.GetUserByUsername(ctx, id.Username)
		return u, "", err
	}
	return nil, "", nil
}

// errNoAddress answers a function that needs an address on an account without one
// (REQ-AUTH-109): 409 no_address.
func errNoAddress(w http.ResponseWriter) {
	APIError(w, http.StatusConflict, "no_address", "this account has no e-mail address")
}
