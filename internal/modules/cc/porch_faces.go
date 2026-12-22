package cc

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/faces"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/voice/ort"
)

// Facial recognition on porch-feed's person tracks (docs/cc/faces.md step 2). Only on a camera
// with "Recognise faces" on, only while the household's switch is on (checked again when a
// visit is recorded, so turning it off stops recognition at once: success criterion 4). Faces
// are found inside each person's box on frames decoded at the camera's own size, gated,
// described, and at the visit's end matched against the household's members, guests and (with
// People you may know on) strangers' groups. Members' faces are never kept as pictures (door
// D4); guests' and strangers' are, as crops.

const (
	faceSamples = 3   // a visit's best faces kept to match with
	faceCropMax = 160 // a kept face crop's longest side, px
	// unsureWait holds an unsure track's nameless greeting this long after its first face (or
	// until it has faceSamples faces): its later faces often name the person.
	unsureWait = 2 * time.Second
)

// facePipeline is a session's face models.
type facePipeline struct {
	det   *faces.Detector
	emb   *faces.Embedder
	model string // the embedder's id, stored with each embedding (a model change re-enrols)
}

func (p *facePipeline) Close() { p.det.Close(); p.emb.Close() }

// faceModelID tags embeddings: the embedder file's name, stable across installs.
func faceModelID(path string) string { return filepath.Base(path) }

// loadFaces loads the face models, or nil when they aren't installed or don't load.
func (m *Module) loadFaces(ctx context.Context) *facePipeline {
	if m.FaceModels == nil || m.deps.Config.Home == "" {
		return nil
	}
	detPath, embPath, ok := m.FaceModels(ctx)
	if !ok {
		return nil
	}
	rt, err := ort.LoadEmbedded(filepath.Join(m.deps.Config.Home, "lib"))
	if err == nil {
		var d *faces.Detector
		if d, err = faces.NewDetector(rt, detPath); err == nil {
			var e *faces.Embedder
			if e, err = faces.NewEmbedder(rt, embPath); err == nil {
				return &facePipeline{det: d, emb: e, model: faceModelID(embPath)}
			}
			d.Close()
		}
	}
	m.deps.Log.Warn("porch: face models don't load; no recognition", "err", err)
	return nil
}

// faceSample is one good face of a track.
type faceSample struct {
	emb   faces.Embedding
	q     float32 // score × eye gap: bigger and surer is better
	crop  []byte  // JPEG
	light string  // faces.Day or faces.Night; "" is day
}

// keepFaces finds the face of each confirmed person track seen in f and keeps the track's best.
func (p *facePipeline) keepFaces(samples map[int][]faceSample, seen []porch.Track, f porch.Frame) {
	for _, k := range seen {
		if porch.Family(k.Class) != "person" {
			continue
		}
		fc, ok := p.faceIn(f, k.Box)
		if !ok || faces.Quality(f, fc, faces.MaxTurn) != "" {
			continue
		}
		s := faceSample{q: fc.Score * eyeGap(fc)}
		have := samples[k.ID]
		if len(have) == faceSamples && s.q <= have[len(have)-1].q {
			continue
		}
		var err error
		if s.emb, err = p.emb.Embed(f, fc); err != nil {
			continue
		}
		s.crop = faceCrop(f, fc.Box)
		s.light = faces.Light(f, fc.Box)
		have = append(have, s)
		sort.Slice(have, func(i, j int) bool { return have[i].q > have[j].q })
		samples[k.ID] = have[:min(len(have), faceSamples)]
	}
}

// faceIn finds the face in the top of a person's box: the region is cut out (a person at the
// door is a small part of a 5 MP frame) and the best face whose middle is inside the box wins.
func (p *facePipeline) faceIn(f porch.Frame, b porch.Box) (faces.Face, bool) {
	w := b.X1 - b.X0
	x0 := int(max(b.X0-w/4, 0))
	x1 := int(min(b.X1+w/4, float32(f.W)))
	y0 := int(max(b.Y0-w/4, 0))
	y1 := int(min(b.Y0+(b.Y1-b.Y0)/2, float32(f.H)))
	if x1-x0 < 16 || y1-y0 < 16 {
		return faces.Face{}, false
	}
	crop := porch.Frame{W: x1 - x0, H: y1 - y0, RGB: make([]byte, 0, (x1-x0)*(y1-y0)*3)}
	for y := y0; y < y1; y++ {
		crop.RGB = append(crop.RGB, f.RGB[(y*f.W+x0)*3:(y*f.W+x1)*3]...)
	}
	found, err := p.det.Detect(crop)
	if err != nil {
		return faces.Face{}, false
	}
	for _, fc := range found { // best first
		dx, dy := float32(x0), float32(y0)
		fc.Box.X0, fc.Box.X1, fc.Box.Y0, fc.Box.Y1 = fc.Box.X0+dx, fc.Box.X1+dx, fc.Box.Y0+dy, fc.Box.Y1+dy
		for i := range fc.Marks {
			fc.Marks[i][0] += dx
			fc.Marks[i][1] += dy
		}
		if cx := (fc.Box.X0 + fc.Box.X1) / 2; cx >= b.X0 && cx <= b.X1 {
			return fc, true
		}
	}
	return faces.Face{}, false
}

func eyeGap(fc faces.Face) float32 {
	return float32(math.Hypot(float64(fc.Marks[1][0]-fc.Marks[0][0]), float64(fc.Marks[1][1]-fc.Marks[0][1])))
}

// faceCrop is the face with some margin, at most faceCropMax px, as a JPEG.
func faceCrop(f porch.Frame, b porch.Box) []byte {
	m := (b.X1 - b.X0) * 0.3
	r := image.Rect(int(max(b.X0-m, 0)), int(max(b.Y0-m, 0)), int(min(b.X1+m, float32(f.W))), int(min(b.Y1+m, float32(f.H))))
	src := frameImage(f).SubImage(r)
	w, h := r.Dx(), r.Dy()
	if s := max(w, h); s > faceCropMax {
		w, h = w*faceCropMax/s, h*faceCropMax/s
	}
	out := image.NewRGBA(image.Rect(0, 0, max(w, 1), max(h, 1)))
	draw.ApproxBiLinear.Scale(out, out.Bounds(), src, r, draw.Src, nil)
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, out, &jpeg.Options{Quality: 85})
	return buf.Bytes()
}

// facesHousehold is a household's facial recognition settings.
type facesHousehold struct {
	Enabled, Strangers bool
	UnreviewedDays     int
}

func (m *Module) facesSettings(ctx context.Context, hh string) (facesHousehold, error) {
	s := facesHousehold{Strangers: true, UnreviewedDays: 30}
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT enabled, strangers, unreviewed_days FROM cc_faces_households
		WHERE household_id = ?`, hh).Scan(&s.Enabled, &s.Strangers, &s.UnreviewedDays)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil // off by default
	}
	return s, err
}

func embeddingBytes(e faces.Embedding) []byte {
	b := make([]byte, 4*len(e))
	for i, v := range e {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(v))
	}
	return b
}

func embeddingOf(b []byte) (faces.Embedding, bool) {
	var e faces.Embedding
	if len(b) != 4*len(e) {
		return e, false
	}
	for i := range e {
		e[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return e, true
}

// knownFaces is every embedding of the household from model; strangers' groups only when asked.
func (m *Module) knownFaces(ctx context.Context, hh, model string, strangers bool) ([]faces.Enrolled, error) {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT kind, person_id, embedding, COALESCE(light, 'day') FROM cc_face_embeddings
		WHERE household_id = ? AND model = ? AND (kind != 'unknown' OR ?)`, hh, model, strangers)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []faces.Enrolled
	for rows.Next() {
		var k faces.Enrolled
		var raw []byte
		if err := rows.Scan(&k.Kind, &k.PersonID, &raw, &k.Light); err != nil {
			return nil, err
		}
		if k.Embedding, _ = embeddingOf(raw); k.Embedding != (faces.Embedding{}) {
			out = append(out, k)
		}
	}
	return out, rows.Err()
}

// addFace stores one embedding, with its crop in the blob store (none for members), and
// returns its id.
func (m *Module) addFace(ctx context.Context, hh, kind, person, model string, s faceSample) (int64, error) {
	res, err := m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_face_embeddings
		(household_id, kind, person_id, model, embedding, created_at, light) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		hh, kind, person, model, embeddingBytes(s.emb), dbTime(m.now()), cmp.Or(s.light, faces.Day))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil || kind == "member" || len(s.crop) == 0 || m.deps.Blobs == nil {
		return id, err
	}
	key := fmt.Sprintf("faces/%s/%d.jpg", hh, id)
	if _, err := m.deps.Blobs.Put(ctx, key, bytes.NewReader(s.crop), "image/jpeg"); err != nil {
		return id, err
	}
	_, err = m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_face_embeddings SET crop = ? WHERE id = ?`, key, id)
	return id, err
}

// faceSighting is who a visit's face was.
type faceSighting struct {
	Kind, PersonID string
	Similarity     float32
}

// recordFaces matches a person visit's faces and writes its sighting: a member or guest when
// they are named (faceMatch.named); otherwise, with People you may know on, a stranger's group
// (an existing one the face matches, or a new one), with the guesses of an unsure match. It
// returns the sighting, or ok=false when nothing was recorded.
func (m *Module) recordFaces(ctx context.Context, hh string, event int64, model string, samples []faceSample) (faceSighting, bool, error) {
	if len(samples) == 0 {
		return faceSighting{}, false, nil
	}
	set, err := m.facesSettings(ctx, hh)
	if err != nil || !set.Enabled {
		return faceSighting{}, false, err // turned off since the session opened
	}
	known, err := m.knownFaces(ctx, hh, model, set.Strangers)
	if err != nil {
		return faceSighting{}, false, err
	}
	match := matchFaces(known, samples)
	m.logFaceMatch("visit", strconv.FormatInt(event, 10), match)
	b, _ := match.best()
	best, bestSim := b.Enrolled, b.Sim
	top := samples[0]
	var added int64      // a stranger's face this visit adds to their group
	var guesses []string // an unsure visit's closest members and guests, for "Who was this?"
	switch {
	case match.named():
		// A member or guest: no new embedding (enrolment decides what they look like), except
		// that a member matched well clear of the cutoff teaches Jarvis this visit's face.
		if best.Kind == "member" && bestSim >= learnFaceFrom {
			if err := m.learnVisit(ctx, hh, best, model, known, samples); err != nil {
				m.deps.Log.Warn("porch: a member's face wasn't learned", "household", hh, "err", err)
			}
		}
	case !set.Strangers:
		return faceSighting{}, false, nil // strangers (and unsure faces) aren't kept
	default:
		// A stranger, or an unsure face (decision 2026-12-07-light-aware-faces): it joins the
		// stranger's group it matches, or a new one, and an unsure one is offered as "Who was
		// this?" with its guesses. Its tag of light goes with it when someone resolves it.
		for _, g := range match.guesses() {
			guesses = append(guesses, g.Kind+":"+g.PersonID)
		}
		if g, ok := match.stranger(); ok {
			best, bestSim = g.Enrolled, g.Sim
		} else {
			best, bestSim = faces.Enrolled{Kind: "unknown", PersonID: uuid4()}, 1
		}
		if added, err = m.addFace(ctx, hh, "unknown", best.PersonID, model, top); err != nil {
			return faceSighting{}, false, err
		}
	}
	crop := ""
	if best.Kind != "member" && len(top.crop) > 0 && m.deps.Blobs != nil {
		key := fmt.Sprintf("faces/%s/sighting-%d.jpg", hh, event)
		if _, err := m.deps.Blobs.Put(ctx, key, bytes.NewReader(top.crop), "image/jpeg"); err != nil {
			return faceSighting{}, false, err
		}
		crop = key
	}
	if _, err := m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_face_sightings
		(household_id, event_id, kind, person_id, similarity, crop, seen_at, embedding_id, candidates) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		hh, event, best.Kind, best.PersonID, bestSim, crop, dbTime(m.now()), added, strings.Join(guesses, ",")); err != nil {
		return faceSighting{}, false, err
	}
	return faceSighting{Kind: best.Kind, PersonID: best.PersonID, Similarity: bestSim}, true, nil
}

// Faces learned at the door (decision 2026-12-07-learn-faces-at-door): phone photos don't cover
// the doorbell's angle and light, so a member's good matches there join their faces, as
// embeddings only (members' faces are never kept as pictures).
const (
	learnFaceFrom   = 0.55 // well clear of nameFloor, so a look-alike's face isn't learned as the member's
	learnedFacesMax = 12   // per member and model; the oldest learned face makes room
)

// learnVisit adds the visit's face that matched the member best to their learned faces, unless
// they turned learning off.
func (m *Module) learnVisit(ctx context.Context, hh string, who faces.Enrolled, model string, known []faces.Enrolled, samples []faceSample) error {
	uid, err := strconv.ParseInt(who.PersonID, 10, 64)
	if err != nil {
		return err
	}
	if on, err := m.faceLearning(ctx, hh, uid); err != nil || !on {
		return err
	}
	best, bestSim := samples[0], float32(-2)
	for _, s := range samples {
		for _, k := range known {
			if k.Kind == who.Kind && k.PersonID == who.PersonID {
				if sim := faces.Similarity(s.emb, k.Embedding); sim > bestSim {
					best, bestSim = s, sim
				}
			}
		}
	}
	return m.learnFace(ctx, hh, who.PersonID, model, best.emb, cmp.Or(best.light, faces.Day))
}

// learnFace stores a member's learned face, seen in light, replacing their oldest learned ones
// beyond the cap. Enrolled, claimed and admin-added faces (learned = 0) are never replaced.
func (m *Module) learnFace(ctx context.Context, hh, person, model string, emb faces.Embedding, light string) error {
	return m.deps.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO cc_face_embeddings
			(household_id, kind, person_id, model, embedding, created_at, learned, light) VALUES (?, 'member', ?, ?, ?, ?, 1, ?)`,
			hh, person, model, embeddingBytes(emb), dbTime(m.now()), light); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM cc_face_embeddings WHERE id IN (SELECT id FROM cc_face_embeddings
			WHERE household_id = ? AND kind = 'member' AND person_id = ? AND model = ? AND learned = 1
			ORDER BY created_at DESC, id DESC LIMIT -1 OFFSET ?)`, hh, person, model, learnedFacesMax)
		return err
	})
}

// faceLearning is a member's learning switch in a household: on unless they turned it off.
func (m *Module) faceLearning(ctx context.Context, hh string, userID int64) (bool, error) {
	on := true
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT learn FROM cc_faces_members WHERE household_id = ? AND user_id = ?`,
		hh, userID).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	return on, err
}

func (m *Module) setFaceLearning(ctx context.Context, hh string, userID int64, on bool) error {
	_, err := m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_faces_members (household_id, user_id, learn, updated_at)
		VALUES (?, ?, ?, ?) ON CONFLICT (household_id, user_id) DO UPDATE SET learn = excluded.learn, updated_at = excluded.updated_at`,
		hh, userID, on, dbTime(m.now()))
	return err
}

// forgetLearnedFaces hard-deletes a member's learned faces; everything else of theirs stays.
func (m *Module) forgetLearnedFaces(ctx context.Context, hh string, userID int64) error {
	_, err := m.deps.DB.Write.ExecContext(ctx, `DELETE FROM cc_face_embeddings WHERE household_id = ? AND kind = 'member'
		AND person_id = ? AND learned = 1`, hh, memberFaceID(userID))
	return err
}

// enrolFaces describes a member's or guest's photos and stores their embeddings; the photos
// themselves are not kept (door D4). Each photo must hold one good face; problems name the
// photos that didn't (by index) and why. Guests' face crops are kept, members' are not.
func (m *Module) enrolFaces(ctx context.Context, p *facePipeline, hh, kind, person string, photos []porch.Frame) (added int, problems map[int]string, err error) {
	problems = map[int]string{}
	for i, f := range photos {
		found, err := p.det.Detect(f)
		if err != nil {
			return added, problems, err
		}
		if len(found) == 0 {
			problems[i] = "no face"
			continue
		}
		if len(found) > 1 && found[1].Score > faces.MinFaceScore && eyeGap(found[1]) > eyeGap(found[0])/2 {
			problems[i] = "more than one face"
			continue
		}
		fc := found[0]
		if q := faces.Quality(f, fc, faces.MaxEnrolTurn); q != "" {
			problems[i] = q
			continue
		}
		s := faceSample{q: fc.Score * eyeGap(fc)}
		if s.emb, err = p.emb.Embed(f, fc); err != nil {
			return added, problems, err
		}
		if kind != "member" {
			s.crop = faceCrop(f, fc.Box)
		}
		if _, err := m.addFace(ctx, hh, kind, person, p.model, s); err != nil {
			return added, problems, err
		}
		added++
	}
	return added, problems, nil
}

func memberFaceID(userID int64) string { return strconv.FormatInt(userID, 10) }

// backfillFaceLight tags the faces the light migration (20261208021443) left untagged: guests'
// and strangers' faces with a crop get the crop's light; a crop that is gone or unreadable is day.
func (m *Module) backfillFaceLight(ctx context.Context) error {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT id, crop FROM cc_face_embeddings WHERE light IS NULL`)
	if err != nil {
		return err
	}
	type face struct {
		id   int64
		crop string
	}
	var todo []face
	for rows.Next() {
		var f face
		if err := rows.Scan(&f.id, &f.crop); err != nil {
			rows.Close()
			return err
		}
		todo = append(todo, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, f := range todo {
		light := faces.Day
		if img, ok := m.faceCropFrame(ctx, f.crop); ok {
			light = faces.Light(img, porch.Box{X1: float32(img.W), Y1: float32(img.H)})
		}
		if _, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_face_embeddings SET light = ? WHERE id = ? AND light IS NULL`,
			light, f.id); err != nil {
			return err
		}
	}
	if len(todo) > 0 {
		m.deps.Log.Info("porch: faces tagged with their light", "faces", len(todo))
	}
	return nil
}

// faceCropFrame reads a stored face crop as a frame.
func (m *Module) faceCropFrame(ctx context.Context, key string) (porch.Frame, bool) {
	if key == "" || m.deps.Blobs == nil {
		return porch.Frame{}, false
	}
	r, _, err := m.deps.Blobs.Get(ctx, key)
	if err != nil {
		return porch.Frame{}, false
	}
	defer r.Close()
	img, err := jpeg.Decode(r)
	if err != nil {
		return porch.Frame{}, false
	}
	return framePhoto(img), true
}
