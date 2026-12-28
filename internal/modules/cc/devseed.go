package cc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"golang.org/x/oauth2"

	"github.com/alexberardi/jarvis-server/internal/platform/db"
)

// SeededSignIn is a member's sign-in as the E2E journey lane seeds it (SeedAccountSignIn).
type SeededSignIn struct {
	Household    string
	UserID       int64
	Provider     string
	Email        string
	Scopes       string // space-separated, as granted
	ClientID     string // the test's own OAuth app: refreshes go straight to the provider, never the relay
	ClientSecret string
	RefreshToken string
}

// SeedAccountSignIn stores s in an install's database (home is its JARVIS_HOME, for the token
// cipher's key) as if the member had signed in through their own app, and makes it the home
// sign-in. Only tools/journeyseed calls it, from outside jarvisd against a sandbox: jarvisd
// has no route or command that reaches it (TestNothingInJarvisdSeedsASignIn).
func SeedAccountSignIn(ctx context.Context, d *db.DB, home string, s SeededSignIn) error {
	if _, ok := signInProviders[s.Provider]; !ok {
		return errors.New("cc: unknown sign-in provider " + s.Provider)
	}
	if s.Household == "" || s.UserID <= 0 || s.ClientID == "" || s.ClientSecret == "" || s.RefreshToken == "" {
		return errors.New("cc: a seeded sign-in needs a household, a member, a client id and secret and a refresh token")
	}
	if s.ClientID == signInProviders[s.Provider].ClientID {
		return errors.New("cc: a seeded sign-in must use its own app, not the built-in one (its refreshes go through the relay)")
	}
	// Expired: the first use refreshes it with the seeded app.
	b, err := json.Marshal(accountTokens{ClientID: s.ClientID, ClientSecret: s.ClientSecret,
		Token: &oauth2.Token{RefreshToken: s.RefreshToken, Expiry: time.Unix(1, 0)}})
	if err != nil {
		return err
	}
	enc, err := newTokenCipher(home).encrypt(string(b))
	if err != nil {
		return err
	}
	now := dbTime(time.Now())
	return d.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE cc_account_signins SET home = 0 WHERE household_id = ? AND provider = ?`,
			s.Household, s.Provider); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO cc_account_signins
			(household_id, user_id, provider, email, scopes, secret_enc, home, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?)
			ON CONFLICT (household_id, user_id, provider) DO UPDATE SET
			email = excluded.email, scopes = excluded.scopes, secret_enc = excluded.secret_enc, home = 1, updated_at = excluded.updated_at`,
			s.Household, s.UserID, s.Provider, s.Email, s.Scopes, enc, now, now)
		return err
	})
}
