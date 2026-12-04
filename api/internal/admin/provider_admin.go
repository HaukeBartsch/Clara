package admin

import (
	"context"
	"log/slog"

	"csms/api/internal/audit"
	"csms/api/internal/db"
)

// applyProviderAdmin is Sequence C step 3.6 (Authentication_Authorization_Design.md §2.16,
// REQ-AUTH-111): a provider configured with an administrator claim decides the account's
// is_admin at every sign-in through it, overriding the Control Panel. A change is written
// with its user_updated audit entry in one transaction. A revocation carries the
// last-administrator guard of PUT /api/v1/users/{id} (REQ-API-136, REQ-AUTH-068) and is
// skipped when it would leave no enabled administrator. Like the region step it never
// refuses a login: every failure is logged and the sign-in completes with the flag as
// stored. u is updated in place so the login response carries the flag.
func (h *Handler) applyProviderAdmin(ctx context.Context, a *verifiedAssertion, u *db.User) {
	if a == nil || !a.AdminConfigured {
		return
	}
	if !a.AdminDecided {
		slog.Warn("administrator claim not readable; is_admin unchanged", "issuer", a.Issuer, "user_id", u.ID)
		return
	}
	if a.Admin == u.IsAdmin {
		return
	}

	tx, err := h.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		slog.Error("provider administrator status not stored", "issuer", a.Issuer, "user_id", u.ID, "err", err)
		return
	}
	defer tx.Rollback()
	stmt := `UPDATE users SET is_admin = ? WHERE id = ?`
	if !a.Admin {
		stmt += ` AND EXISTS (SELECT 1 FROM users AS u2
			WHERE u2.is_admin = 1 AND u2.enabled = 1 AND u2.id <> users.id)`
	}
	res, err := tx.ExecContext(ctx, stmt, boolToIntParam(a.Admin), u.ID)
	if err != nil {
		slog.Error("provider administrator status not stored", "issuer", a.Issuer, "user_id", u.ID, "err", err)
		return
	}
	n, err := res.RowsAffected()
	if err != nil {
		slog.Error("provider administrator status not stored", "issuer", a.Issuer, "user_id", u.ID, "err", err)
		return
	}
	if n == 0 {
		slog.Warn("provider revocation of the last enabled administrator not applied",
			"issuer", a.Issuer, "user_id", u.ID)
		return
	}
	if err := h.Audit.InsertTx(ctx, tx, audit.Entry{
		EventType: audit.UserUpdated, Source: audit.SourceUI,
		UserID: u.ID, Email: u.Email,
		Details: map[string]any{
			"username":  u.Username,
			"email":     nullableEmail(u.Email),
			"is_admin":  map[string]any{"old": boolToIntJSON(u.IsAdmin), "new": boolToIntJSON(a.Admin)},
			"automatic": true,
			"source":    "oauth2",
			"provider":  a.Issuer,
		},
	}); err != nil {
		slog.Error("provider administrator status not stored", "issuer", a.Issuer, "user_id", u.ID, "err", err)
		return
	}
	if err := tx.Commit(); err != nil {
		slog.Error("provider administrator status not stored", "issuer", a.Issuer, "user_id", u.ID, "err", err)
		return
	}
	u.IsAdmin = a.Admin
}
