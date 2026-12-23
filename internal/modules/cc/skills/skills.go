// Package skills stores members' skills (cc_skills; docs/autonomy/SKILLS-AND-MCP-SERVER.md S1,
// S2, S4, S5): plain-language instructions with a name and when to use them, which the cc
// module hands to the errand planner when a request matches. A skill is its member's own, or
// shared with the household (visibility "household", as boards); a shared one runs as whoever
// uses it. A row with Saved false is the generator's draft: never matched until Save.
package skills

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/alexberardi/jarvis-server/internal/platform/db"
)

const (
	Private   = "private"
	Household = "household"

	MaxName         = 60
	MaxWhen         = 500
	MaxInstructions = 4000
	MaxExamples     = 5
	MaxExample      = 200
	MaxAliases      = 5
)

// Skill is one row of cc_skills. Vector is the packed embedding of Text() (nil until embedded).
type Skill struct {
	ID, HouseholdID string
	UserID          int64
	Name            string
	Aliases         []string
	WhenToUse       string
	Examples        []string
	Instructions    string
	// Missing are tools a step needs that the member doesn't have (the generator names them):
	// a skill with any is never saved (S5).
	Missing     []Missing
	Visibility  string
	MaySend     bool // "may send to others" (S6)
	Saved       bool
	NodeID      string // where the generator's draft was asked for (its Try it runs there)
	InboxItemID string // the draft's preview card
	Vector      []byte
	VectorModel string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Missing is a tool a skill's step needs and the member lacks.
type Missing struct {
	What string `json:"what"`
	Why  string `json:"why"`
}

// Text is what a skill is matched by: its name, when to use it and its example phrasings.
func (s Skill) Text() string {
	return strings.TrimSpace(s.Name + ". " + s.WhenToUse + " " + strings.Join(s.Examples, " "))
}

// Validate checks what a member or the model can set.
func (s *Skill) Validate() error {
	s.Name, s.WhenToUse, s.Instructions = strings.TrimSpace(s.Name), strings.TrimSpace(s.WhenToUse), strings.TrimSpace(s.Instructions)
	s.Examples, s.Aliases = clean(s.Examples), clean(s.Aliases)
	if s.Visibility == "" {
		s.Visibility = Private
	}
	switch {
	case s.HouseholdID == "" || s.UserID == 0:
		return errors.New("a skill needs a household and its member")
	case s.Name == "" || len([]rune(s.Name)) > MaxName:
		return fmt.Errorf("name: 1 to %d characters", MaxName)
	case s.Instructions == "" || len([]rune(s.Instructions)) > MaxInstructions:
		return fmt.Errorf("instructions: 1 to %d characters", MaxInstructions)
	case len([]rune(s.WhenToUse)) > MaxWhen:
		return fmt.Errorf("when to use it: at most %d characters", MaxWhen)
	case len(s.Examples) > MaxExamples:
		return fmt.Errorf("at most %d example phrasings", MaxExamples)
	case len(s.Aliases) > MaxAliases:
		return fmt.Errorf("at most %d other names", MaxAliases)
	case s.Visibility != Private && s.Visibility != Household:
		return errors.New("visibility: private or household")
	}
	for _, e := range append(append([]string{}, s.Examples...), s.Aliases...) {
		if len([]rune(e)) > MaxExample {
			return fmt.Errorf("an example or other name is at most %d characters", MaxExample)
		}
	}
	return nil
}

func clean(in []string) []string {
	out := []string{}
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ErrNotFound: no such skill the member can see.
var ErrNotFound = errors.New("skill not found")

// Store keeps the household's skills.
type Store struct {
	DB  *db.DB
	Now func() time.Time
}

func (s *Store) now() time.Time {
	if s.Now == nil {
		return time.Now().UTC().Truncate(time.Millisecond)
	}
	return s.Now().UTC().Truncate(time.Millisecond)
}

const stamp = "2006-01-02T15:04:05.000Z"

const cols = `id, household_id, user_id, name, aliases, when_to_use, examples, instructions, missing, visibility,
	may_send, saved, node_id, inbox_item_id, embedding, COALESCE(embedding_model, ''), created_at, updated_at`

// Create validates and stores sk (a draft unless sk.Saved), with a fresh id.
func (s *Store) Create(ctx context.Context, sk Skill) (Skill, error) {
	if err := sk.Validate(); err != nil {
		return Skill{}, err
	}
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return Skill{}, err
	}
	sk.ID = "sk_" + hex.EncodeToString(b)
	sk.CreatedAt, sk.UpdatedAt = s.now(), s.now()
	_, err := s.DB.Write.ExecContext(ctx, `INSERT INTO cc_skills (id, household_id, user_id, name, aliases, when_to_use,
		examples, instructions, missing, visibility, may_send, saved, node_id, inbox_item_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sk.ID, sk.HouseholdID, sk.UserID, sk.Name, js(sk.Aliases), sk.WhenToUse, js(sk.Examples), sk.Instructions,
		js(nonNil(sk.Missing)), sk.Visibility, sk.MaySend, sk.Saved, sk.NodeID, sk.InboxItemID, sk.CreatedAt.Format(stamp), sk.UpdatedAt.Format(stamp))
	return sk, err
}

// Update saves sk's fields (by id, in its household). A change of what it is matched by clears
// its vector, so the next match embeds it again.
func (s *Store) Update(ctx context.Context, sk Skill) (Skill, error) {
	if err := sk.Validate(); err != nil {
		return Skill{}, err
	}
	old, err := s.get(ctx, sk.HouseholdID, sk.ID)
	if err != nil {
		return Skill{}, err
	}
	if old.Text() != sk.Text() {
		sk.Vector, sk.VectorModel = nil, ""
	}
	sk.UpdatedAt = s.now()
	var model any
	if sk.VectorModel != "" {
		model = sk.VectorModel
	}
	res, err := s.DB.Write.ExecContext(ctx, `UPDATE cc_skills SET name = ?, aliases = ?, when_to_use = ?, examples = ?,
		instructions = ?, missing = ?, visibility = ?, may_send = ?, saved = ?, inbox_item_id = ?, embedding = ?, embedding_model = ?,
		updated_at = ? WHERE id = ? AND household_id = ?`,
		sk.Name, js(sk.Aliases), sk.WhenToUse, js(sk.Examples), sk.Instructions, js(nonNil(sk.Missing)), sk.Visibility,
		sk.MaySend, sk.Saved, sk.InboxItemID, sk.Vector, model, sk.UpdatedAt.Format(stamp), sk.ID, sk.HouseholdID)
	return sk, affected(res, err)
}

// SetVector stores a skill's embedding, unless what it is matched by changed meanwhile.
func (s *Store) SetVector(ctx context.Context, sk Skill, vec []byte, model string) error {
	_, err := s.DB.Write.ExecContext(ctx, `UPDATE cc_skills SET embedding = ?, embedding_model = ?
		WHERE id = ? AND household_id = ? AND updated_at = ?`, vec, model, sk.ID, sk.HouseholdID, sk.UpdatedAt.Format(stamp))
	return err
}

// Get is a skill uid may see: their own (saved or a draft), or a saved one shared with the
// household.
func (s *Store) Get(ctx context.Context, hh string, uid int64, id string) (Skill, error) {
	sk, err := s.get(ctx, hh, id)
	if err != nil {
		return sk, err
	}
	if sk.UserID != uid && !(sk.Saved && sk.Visibility == Household) {
		return Skill{}, ErrNotFound
	}
	return sk, nil
}

func (s *Store) get(ctx context.Context, hh, id string) (Skill, error) {
	sk, err := scan(s.DB.Read.QueryRowContext(ctx, `SELECT `+cols+` FROM cc_skills WHERE id = ? AND household_id = ?`, id, hh))
	if errors.Is(err, sql.ErrNoRows) {
		return sk, ErrNotFound
	}
	return sk, err
}

// List is the saved skills uid may use in the household (their own and the shared ones), by
// name; with drafts, uid's own drafts too (newest first, after them).
func (s *Store) List(ctx context.Context, hh string, uid int64, drafts bool) ([]Skill, error) {
	q := `SELECT ` + cols + ` FROM cc_skills WHERE household_id = ? AND (
		(saved = 1 AND (user_id = ? OR visibility = 'household'))`
	if drafts {
		q += ` OR (saved = 0 AND user_id = ?)`
	}
	q += `) ORDER BY saved DESC, CASE WHEN saved = 1 THEN name END COLLATE NOCASE, created_at DESC`
	args := []any{hh, uid}
	if drafts {
		args = append(args, uid)
	}
	rows, err := s.DB.Read.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Skill{}
	for rows.Next() {
		sk, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sk)
	}
	return out, rows.Err()
}

// Delete removes a skill (by id, in its household).
func (s *Store) Delete(ctx context.Context, hh, id string) error {
	res, err := s.DB.Write.ExecContext(ctx, `DELETE FROM cc_skills WHERE id = ? AND household_id = ?`, id, hh)
	return affected(res, err)
}

// PurgeUser deletes the member's skills in every household (account deletion), shared ones too.
func PurgeUser(ctx context.Context, tx *sql.Tx, uid int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM cc_skills WHERE user_id = ?`, uid)
	return err
}

func scan(r interface{ Scan(...any) error }) (Skill, error) {
	var (
		sk                         Skill
		aliases, examples, missing string
		created, updated           string
	)
	if err := r.Scan(&sk.ID, &sk.HouseholdID, &sk.UserID, &sk.Name, &aliases, &sk.WhenToUse, &examples, &sk.Instructions,
		&missing, &sk.Visibility, &sk.MaySend, &sk.Saved, &sk.NodeID, &sk.InboxItemID, &sk.Vector, &sk.VectorModel, &created, &updated); err != nil {
		return sk, err
	}
	for _, p := range []struct {
		raw string
		to  any
	}{{aliases, &sk.Aliases}, {examples, &sk.Examples}, {missing, &sk.Missing}} {
		if err := json.Unmarshal([]byte(p.raw), p.to); err != nil {
			return sk, fmt.Errorf("skill %s: %w", sk.ID, err)
		}
	}
	sk.CreatedAt, _ = time.Parse(stamp, created)
	sk.UpdatedAt, _ = time.Parse(stamp, updated)
	return sk, nil
}

func js(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func nonNil(m []Missing) []Missing {
	if m == nil {
		return []Missing{}
	}
	return m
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

// --- matching in code (S4 (1)) ---

// Normalize lowercases s and keeps letters and digits, one space between words.
func Normalize(s string) string {
	var b strings.Builder
	space := true
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

// Named is the skill whose name or alias the request says, as whole words ("run my weekly
// groceries skill" names "Weekly groceries"); the longest name wins. ok false when none is said.
func Named(request string, list []Skill) (Skill, bool) {
	req := " " + Normalize(request) + " "
	best, bestLen := Skill{}, 0
	for _, sk := range list {
		for _, n := range append([]string{sk.Name}, sk.Aliases...) {
			n = Normalize(n)
			if len(n) > bestLen && strings.Contains(req, " "+n+" ") {
				best, bestLen = sk, len(n)
			}
		}
	}
	return best, bestLen > 0
}

// Find is the skill a tool call names: its id, or its name or an alias (case and punctuation
// aside), else the one Named finds in the words.
func Find(ref string, list []Skill) (Skill, bool) {
	n := Normalize(ref)
	if n == "" {
		return Skill{}, false
	}
	for _, sk := range list {
		if sk.ID == strings.TrimSpace(ref) || Normalize(sk.Name) == n {
			return sk, true
		}
		for _, a := range sk.Aliases {
			if Normalize(a) == n {
				return sk, true
			}
		}
	}
	return Named(ref, list)
}

// stop words don't count as overlap in Overlap.
var stop = map[string]bool{"a": true, "an": true, "the": true, "to": true, "and": true, "or": true, "of": true, "for": true,
	"my": true, "me": true, "i": true, "it": true, "in": true, "on": true, "at": true, "is": true, "with": true, "this": true,
	"that": true, "please": true, "can": true, "you": true, "do": true, "what": true, "when": true, "use": true, "skill": true}

// Overlap is the share of the request's words (stop words aside) found in the skill's text: the
// keyword match used when no embeddings engine is set up.
func Overlap(request string, sk Skill) float64 {
	text := map[string]bool{}
	for _, w := range strings.Fields(Normalize(sk.Text())) {
		text[stem(w)] = true
	}
	n, hit := 0, 0
	for _, w := range strings.Fields(Normalize(request)) {
		if stop[w] {
			continue
		}
		n++
		if text[stem(w)] {
			hit++
		}
	}
	if n == 0 {
		return 0
	}
	return float64(hit) / float64(n)
}

// stem drops a plural or -ing ending, enough for "groceries"/"grocery", "emails"/"email".
func stem(w string) string {
	for _, suf := range []string{"ies", "ing", "es", "s"} {
		if len(w) > len(suf)+2 && strings.HasSuffix(w, suf) {
			if suf == "ies" {
				return w[:len(w)-3] + "y"
			}
			return w[:len(w)-len(suf)]
		}
	}
	return w
}
