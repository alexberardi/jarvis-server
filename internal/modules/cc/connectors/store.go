package connectors

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/db"
)

// Auth is how jarvisd signs in to a connector's server (Q11).
const (
	AuthNone = "none"
	AuthKey  = "key" // a fixed key, sent as a bearer token
)

// Connector is one of a member's MCP servers (cc_connectors). SecretEnc never leaves the server.
type Connector struct {
	ID          string
	HouseholdID string
	UserID      int64
	Name        string
	Slug        string
	URL         string
	Auth        string
	SecretEnc   string
	Tools       []Tool
	LastError   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ErrNotFound: no such connector of the member's.
var ErrNotFound = errors.New("connector not found")

// Store keeps members' connectors.
type Store struct {
	DB  *db.DB
	Now func() time.Time
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

const stamp = "2006-01-02T15:04:05.000Z"

// Create adds c for its member, with a fresh id and a slug unique among the member's
// connectors (Slug of its name, numbered when taken).
func (s *Store) Create(ctx context.Context, c Connector) (Connector, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return c, err
	}
	c.ID = "cn_" + hex.EncodeToString(b)
	c.CreatedAt, c.UpdatedAt = s.now(), s.now()
	tools, err := json.Marshal(nonNil(c.Tools))
	if err != nil {
		return c, err
	}
	base := c.Slug
	if base == "" {
		base = Slug(c.Name)
	}
	for i := 1; ; i++ {
		c.Slug = base
		if i > 1 {
			c.Slug = fmt.Sprintf("%s%d", base, i)
		}
		taken := false
		err := s.DB.Read.QueryRowContext(ctx, `SELECT 1 FROM cc_connectors WHERE household_id = ? AND user_id = ? AND slug = ?`,
			c.HouseholdID, c.UserID, c.Slug).Scan(new(int))
		switch {
		case err == nil:
			taken = true
		case !errors.Is(err, sql.ErrNoRows):
			return c, err
		}
		if !taken {
			break
		}
	}
	_, err = s.DB.Write.ExecContext(ctx, `INSERT INTO cc_connectors
		(id, household_id, user_id, name, slug, url, auth, secret_enc, tools, last_error, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.HouseholdID, c.UserID, c.Name, c.Slug, c.URL, c.Auth, c.SecretEnc, string(tools), c.LastError,
		c.CreatedAt.Format(stamp), c.UpdatedAt.Format(stamp))
	return c, err
}

// List returns the member's connectors in the household, oldest first.
func (s *Store) List(ctx context.Context, hh string, uid int64) ([]Connector, error) {
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT `+cols+` FROM cc_connectors
		WHERE household_id = ? AND user_id = ? ORDER BY created_at, id`, hh, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Connector
	for rows.Next() {
		c, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Get returns one of the member's connectors, or ErrNotFound.
func (s *Store) Get(ctx context.Context, hh string, uid int64, id string) (Connector, error) {
	c, err := scan(s.DB.Read.QueryRowContext(ctx, `SELECT `+cols+` FROM cc_connectors
		WHERE id = ? AND household_id = ? AND user_id = ?`, id, hh, uid))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// SetTools saves the tools (with their switches) and the last listing error ("" when it
// worked) of one of the member's connectors.
func (s *Store) SetTools(ctx context.Context, hh string, uid int64, id string, tools []Tool, lastErr string) error {
	b, err := json.Marshal(nonNil(tools))
	if err != nil {
		return err
	}
	res, err := s.DB.Write.ExecContext(ctx, `UPDATE cc_connectors SET tools = ?, last_error = ?, updated_at = ?
		WHERE id = ? AND household_id = ? AND user_id = ?`, string(b), lastErr, s.now().Format(stamp), id, hh, uid)
	return affected(res, err)
}

// SetSecret replaces one of the member's connectors' encrypted secret (a new or refreshed
// sign-in) and clears its last error.
func (s *Store) SetSecret(ctx context.Context, hh string, uid int64, id, enc string) error {
	res, err := s.DB.Write.ExecContext(ctx, `UPDATE cc_connectors SET secret_enc = ?, last_error = '', updated_at = ?
		WHERE id = ? AND household_id = ? AND user_id = ?`, enc, s.now().Format(stamp), id, hh, uid)
	return affected(res, err)
}

// SetAuth changes how one of the member's connectors signs in.
func (s *Store) SetAuth(ctx context.Context, hh string, uid int64, id, auth string) error {
	res, err := s.DB.Write.ExecContext(ctx, `UPDATE cc_connectors SET auth = ?, updated_at = ?
		WHERE id = ? AND household_id = ? AND user_id = ?`, auth, s.now().Format(stamp), id, hh, uid)
	return affected(res, err)
}

// Delete removes one of the member's connectors.
func (s *Store) Delete(ctx context.Context, hh string, uid int64, id string) error {
	res, err := s.DB.Write.ExecContext(ctx, `DELETE FROM cc_connectors WHERE id = ? AND household_id = ? AND user_id = ?`,
		id, hh, uid)
	return affected(res, err)
}

// PurgeUser deletes the member's connectors in every household (account deletion).
func PurgeUser(ctx context.Context, tx *sql.Tx, uid int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM cc_connectors WHERE user_id = ?`, uid)
	return err
}

const cols = `id, household_id, user_id, name, slug, url, auth, secret_enc, tools, last_error, created_at, updated_at`

func scan(r interface{ Scan(...any) error }) (Connector, error) {
	var (
		c            Connector
		tools        string
		created, upd string
	)
	if err := r.Scan(&c.ID, &c.HouseholdID, &c.UserID, &c.Name, &c.Slug, &c.URL, &c.Auth, &c.SecretEnc, &tools,
		&c.LastError, &created, &upd); err != nil {
		return c, err
	}
	if err := json.Unmarshal([]byte(tools), &c.Tools); err != nil {
		return c, fmt.Errorf("connector %s tools: %w", c.ID, err)
	}
	c.CreatedAt, _ = time.Parse(stamp, created)
	c.UpdatedAt, _ = time.Parse(stamp, upd)
	return c, nil
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrNotFound
	}
	return nil
}

func nonNil(t []Tool) []Tool {
	if t == nil {
		return []Tool{}
	}
	return t
}
