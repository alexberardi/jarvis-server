package cc

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/faces"
)

// People you may know and the known people (docs/cc/faces.md step 3; door D7–D9, faces D1, D3).
// Strangers are listed by group; an admin saves a group as a guest or ignores it (a hard delete
// of its faces, crops and sightings, criterion 3); a member may claim a group as themselves; a
// wrongly merged face can be split into a group of its own. Unreviewed strangers' faces are
// deleted after the household's window by the daily porch sweep. The routes come in step 4.

var (
	errNoFaceGroup = errors.New("no such face group")
	errNoGuest     = errors.New("no such guest")
)

// strangerGroup is one entry of People you may know.
type strangerGroup struct {
	ID        string `json:"id"`
	Faces     int    `json:"faces"`
	Visits    int    `json:"visits"`
	FirstSeen string `json:"first_seen"`
	LastSeen  string `json:"last_seen"`
	FaceID    int64  `json:"face_id"` // the newest face, for its picture
	// Guesses is set when the face was an unsure match (decision 2026-12-07-light-aware-faces):
	// the members and guests it was closest to, best first, for "Who was this?".
	Guesses []faceGuessName `json:"guesses"`
}

// faceGuessName is one of an unsure face's guesses: kind member (id: the user's id) or guest.
type faceGuessName struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// listStrangers is the household's stranger groups, most recently seen first.
func (m *Module) listStrangers(ctx context.Context, hh string) ([]strangerGroup, error) {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT e.person_id, COUNT(*),
		(SELECT COUNT(*) FROM cc_face_sightings s WHERE s.household_id = e.household_id AND s.kind = 'unknown' AND s.person_id = e.person_id),
		MIN(e.created_at), MAX(e.created_at),
		(SELECT id FROM cc_face_embeddings c WHERE c.household_id = e.household_id AND c.kind = 'unknown'
			AND c.person_id = e.person_id ORDER BY c.created_at DESC, c.id DESC LIMIT 1),
		COALESCE((SELECT s.candidates FROM cc_face_sightings s WHERE s.household_id = e.household_id AND s.kind = 'unknown'
			AND s.person_id = e.person_id AND s.candidates != '' ORDER BY s.seen_at DESC, s.id DESC LIMIT 1), '')
		FROM cc_face_embeddings e WHERE e.household_id = ? AND e.kind = 'unknown'
		GROUP BY e.person_id ORDER BY MAX(e.created_at) DESC`, hh)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []strangerGroup
	var guesses []string
	for rows.Next() {
		var g strangerGroup
		var c string
		if err := rows.Scan(&g.ID, &g.Faces, &g.Visits, &g.FirstSeen, &g.LastSeen, &g.FaceID, &c); err != nil {
			return nil, err
		}
		out, guesses = append(out, g), append(guesses, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i, c := range guesses {
		out[i].Guesses = []faceGuessName{}
		for _, kp := range strings.Split(c, ",") {
			kind, id, _ := strings.Cut(kp, ":")
			// A guess since forgotten or no longer in the household has no name: it's left out.
			if name := m.faceName(ctx, hh, faces.Enrolled{Kind: kind, PersonID: id}); name != "" && kind != "unknown" {
				out[i].Guesses = append(out[i].Guesses, faceGuessName{Kind: kind, ID: id, Name: name})
			}
		}
	}
	return out, nil
}

// saveStranger names a stranger's group as a guest: their faces and sightings become the
// guest's, so their next visit is named (criterion 2). It returns the guest's id.
func (m *Module) saveStranger(ctx context.Context, hh, group, name string, by int64) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("a guest needs a name")
	}
	id := uuid4()
	err := m.deps.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := moveStrangerToGuest(ctx, tx, hh, group, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO cc_faces_people (id, household_id, name, created_by, created_at)
			VALUES (?, ?, ?, ?, ?)`, id, hh, name, by, dbTime(m.now()))
		return err
	})
	return id, err
}

// addStrangerToGuest saves a stranger's group to a guest of the household who already exists:
// a returning guest whose new faces didn't match, without making a second guest.
func (m *Module) addStrangerToGuest(ctx context.Context, hh, group, guestID string) error {
	return m.deps.DB.Tx(ctx, func(tx *sql.Tx) error {
		var one int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM cc_faces_people WHERE household_id = ? AND id = ?`, hh, guestID).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return errNoGuest
		}
		if err != nil {
			return err
		}
		return moveStrangerToGuest(ctx, tx, hh, group, guestID)
	})
}

// moveStrangerToGuest makes a stranger's group's faces and sightings the guest's.
func moveStrangerToGuest(ctx context.Context, tx *sql.Tx, hh, group, guestID string) error {
	res, err := tx.ExecContext(ctx, `UPDATE cc_face_embeddings SET kind = 'guest', person_id = ?
		WHERE household_id = ? AND kind = 'unknown' AND person_id = ?`, guestID, hh, group)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNoFaceGroup
	}
	_, err = tx.ExecContext(ctx, `UPDATE cc_face_sightings SET kind = 'guest', person_id = ?, embedding_id = 0
		WHERE household_id = ? AND kind = 'unknown' AND person_id = ?`, guestID, hh, group)
	return err
}

// claimStranger saves a stranger's group to a member: "that's me" (D1, by == userID) or an
// admin's "This is [member]" (decision 2026-12-07-door-face-signal point 4). The group's faces
// become the member's enrolment and their pictures are deleted, as members' faces are never
// kept as pictures. Saved by someone else, the faces and sightings keep the group they came
// from, so the member can remove them (removeAddedFaces).
func (m *Module) claimStranger(ctx context.Context, hh, group string, userID, by int64) error {
	added, addedBy, addedAt := "", int64(0), sql.NullString{}
	if by != userID {
		added, addedBy, addedAt = group, by, sql.NullString{String: dbTime(m.now()), Valid: true}
	}
	var keys []string
	err := m.deps.DB.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		if keys, err = faceCrops(ctx, tx, hh, "unknown", group); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE cc_face_embeddings SET kind = 'member', person_id = ?, crop = '',
			added_group = ?, added_by = ?, added_at = ?
			WHERE household_id = ? AND kind = 'unknown' AND person_id = ?`, memberFaceID(userID), added, addedBy, addedAt, hh, group)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errNoFaceGroup
		}
		_, err = tx.ExecContext(ctx, `UPDATE cc_face_sightings SET kind = 'member', person_id = ?, crop = '', embedding_id = 0,
			added_group = ? WHERE household_id = ? AND kind = 'unknown' AND person_id = ?`, memberFaceID(userID), added, hh, group)
		return err
	})
	if err != nil {
		return err
	}
	return m.deleteBlobs(ctx, keys)
}

// addedFaces is one group of faces someone else saved to a member.
type addedFaces struct {
	ID     string `json:"id"` // the stranger's group they came from
	By     int64  `json:"by"`
	ByName string `json:"by_name"`
	At     string `json:"at"`
	Faces  int    `json:"faces"`
}

// listAddedFaces is the faces others saved to the member, newest first.
func (m *Module) listAddedFaces(ctx context.Context, hh string, userID int64) ([]addedFaces, error) {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT added_group, MAX(added_by), MAX(COALESCE(added_at, '')), COUNT(*)
		FROM cc_face_embeddings WHERE household_id = ? AND kind = 'member' AND person_id = ? AND added_group != ''
		GROUP BY added_group ORDER BY MAX(added_at) DESC`, hh, memberFaceID(userID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []addedFaces{}
	for rows.Next() {
		var a addedFaces
		if err := rows.Scan(&a.ID, &a.By, &a.At, &a.Faces); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].ByName = m.userName(ctx, out[i].By)
	}
	return out, nil
}

// removeAddedFaces hard-deletes faces someone else saved to the member, and their sightings;
// the member's own enrolment stays.
func (m *Module) removeAddedFaces(ctx context.Context, hh string, userID int64, group string) error {
	return m.deps.DB.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM cc_face_embeddings WHERE household_id = ? AND kind = 'member'
			AND person_id = ? AND added_group = ? AND added_group != ''`, hh, memberFaceID(userID), group)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errNoFaceGroup
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM cc_face_sightings WHERE household_id = ? AND kind = 'member'
			AND person_id = ? AND added_group = ?`, hh, memberFaceID(userID), group)
		return err
	})
}

// forgetFaces hard-deletes a person's faces, crops and sightings: ignoring a stranger's group
// (D8), removing a guest (with their name), or a member deleting their enrolment (with their
// sightings).
func (m *Module) forgetFaces(ctx context.Context, hh, kind, person string) error {
	var keys []string
	err := m.deps.DB.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		if keys, err = faceCrops(ctx, tx, hh, kind, person); err != nil {
			return err
		}
		for _, q := range []string{
			`DELETE FROM cc_face_embeddings WHERE household_id = ? AND kind = ? AND person_id = ?`,
			`DELETE FROM cc_face_sightings WHERE household_id = ? AND kind = ? AND person_id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, hh, kind, person); err != nil {
				return err
			}
		}
		if kind == "guest" {
			_, err = tx.ExecContext(ctx, `DELETE FROM cc_faces_people WHERE household_id = ? AND id = ?`, hh, person)
		}
		return err
	})
	if err != nil {
		return err
	}
	return m.deleteBlobs(ctx, keys)
}

// splitFace moves one stranger's face, and the sightings that added it, out of its group into
// a new one: a wrong merge undone (D8). It returns the new group's id.
func (m *Module) splitFace(ctx context.Context, hh string, faceID int64) (string, error) {
	group := uuid4()
	err := m.deps.DB.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE cc_face_embeddings SET person_id = ?
			WHERE household_id = ? AND kind = 'unknown' AND id = ?`, group, hh, faceID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errNoFaceGroup
		}
		_, err = tx.ExecContext(ctx, `UPDATE cc_face_sightings SET person_id = ?
			WHERE household_id = ? AND kind = 'unknown' AND embedding_id = ?`, group, hh, faceID)
		return err
	})
	return group, err
}

// sweepStrangers deletes strangers' faces and sightings older than each household's
// unreviewed window (door D9; criterion 3's hard delete). Saved or claimed faces aren't
// strangers' any more, so they stay.
func (m *Module) sweepStrangers(ctx context.Context) error {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT DISTINCT e.household_id, COALESCE(h.unreviewed_days, 30)
		FROM cc_face_embeddings e LEFT JOIN cc_faces_households h ON h.household_id = e.household_id
		WHERE e.kind = 'unknown'`)
	if err != nil {
		return err
	}
	type window struct {
		hh   string
		days int
	}
	var ws []window
	for rows.Next() {
		var w window
		if err := rows.Scan(&w.hh, &w.days); err != nil {
			rows.Close()
			return err
		}
		ws = append(ws, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, w := range ws {
		cutoff := dbTime(m.now().Add(-time.Duration(max(w.days, 1)) * 24 * time.Hour))
		var keys []string
		err := m.deps.DB.Tx(ctx, func(tx *sql.Tx) error {
			q, err := tx.QueryContext(ctx, `SELECT crop FROM cc_face_embeddings WHERE household_id = ? AND kind = 'unknown' AND created_at < ? AND crop != ''
				UNION ALL SELECT crop FROM cc_face_sightings WHERE household_id = ? AND kind = 'unknown' AND seen_at < ? AND crop != ''`,
				w.hh, cutoff, w.hh, cutoff)
			if err != nil {
				return err
			}
			if keys, err = scanStrings(q); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM cc_face_embeddings WHERE household_id = ? AND kind = 'unknown' AND created_at < ?`, w.hh, cutoff); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `DELETE FROM cc_face_sightings WHERE household_id = ? AND kind = 'unknown' AND seen_at < ?`, w.hh, cutoff)
			return err
		})
		if err != nil {
			return err
		}
		if err := m.deleteBlobs(ctx, keys); err != nil {
			return err
		}
	}
	return nil
}

// faceCrops is every crop key of a person's faces and sightings.
func faceCrops(ctx context.Context, tx *sql.Tx, hh, kind, person string) ([]string, error) {
	q, err := tx.QueryContext(ctx, `SELECT crop FROM cc_face_embeddings WHERE household_id = ? AND kind = ? AND person_id = ? AND crop != ''
		UNION ALL SELECT crop FROM cc_face_sightings WHERE household_id = ? AND kind = ? AND person_id = ? AND crop != ''`,
		hh, kind, person, hh, kind, person)
	if err != nil {
		return nil, err
	}
	return scanStrings(q)
}

func scanStrings(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// deleteBlobs deletes the pictures after their rows: a failure leaves an orphan file, never a
// row pointing at nothing.
func (m *Module) deleteBlobs(ctx context.Context, keys []string) error {
	if m.deps.Blobs == nil {
		return nil
	}
	for _, k := range keys {
		if err := m.deps.Blobs.Delete(ctx, k); err != nil {
			return err
		}
	}
	return nil
}
