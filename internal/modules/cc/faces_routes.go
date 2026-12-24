package cc

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg" // enrolment photos
	_ "image/png"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// Facial recognition's routes (docs/cc/faces.md step 4). Members read the settings, the guests
// and People you may know (D3), see face pictures, manage their own enrolment and claim a
// stranger as themselves (D1). Household admins turn recognition on or off, only with the D4
// warning accepted (D2), and save, ignore, split and remove guests (door D5). Members' faces
// have no pictures to serve.

const (
	maxFacePhotos      = 5
	maxFacePhotoUpload = 40 << 20 // five phone photos
	maxFaceRegion      = 100
)

func (m *Module) registerFacesRoutes(mux *http.ServeMux) {
	base := "/api/v0/households/{household_id}/faces"
	mux.HandleFunc("GET "+base, m.facesMember(m.handleGetFaces))
	mux.HandleFunc("PUT "+base, m.facesAdmin(m.handlePutFaces))
	mux.HandleFunc("GET "+base+"/strangers", m.facesMember(m.handleListStrangers))
	mux.HandleFunc("GET "+base+"/strangers/{group}", m.facesMember(m.handleStrangerFaces))
	mux.HandleFunc("DELETE "+base+"/strangers/{group}", m.facesAdmin(m.handleIgnoreStranger))
	mux.HandleFunc("POST "+base+"/strangers/{group}/guest", m.facesAdmin(m.handleSaveStranger))
	mux.HandleFunc("POST "+base+"/strangers/{group}/claim", m.facesMember(m.handleClaimStranger))
	mux.HandleFunc("GET "+base+"/pictures/{face_id}", m.facesMember(m.handleFacePicture))
	mux.HandleFunc("POST "+base+"/pictures/{face_id}/split", m.facesAdmin(m.handleSplitFace))
	mux.HandleFunc("POST "+base+"/guests", m.facesAdmin(m.handleAddGuest))
	mux.HandleFunc("DELETE "+base+"/guests/{guest_id}", m.facesAdmin(m.handleRemoveGuest))
	mux.HandleFunc("POST "+base+"/me", m.facesMember(m.handleEnrolMe))
	mux.HandleFunc("DELETE "+base+"/me", m.facesMember(m.handleForgetMe))
	mux.HandleFunc("DELETE "+base+"/me/added/{group}", m.facesMember(m.handleRemoveAddedFaces))
	mux.HandleFunc("PUT "+base+"/me", m.facesMember(m.handlePutMyFaces))
	mux.HandleFunc("DELETE "+base+"/me/learned", m.facesMember(m.handleForgetLearned))
}

// facesHandler gets the household and the caller once their role is checked.
type facesHandler func(w http.ResponseWriter, r *http.Request, hh string, u authn.User)

func (m *Module) facesRole(role authn.Role, h facesHandler) http.HandlerFunc {
	return m.user(func(w http.ResponseWriter, r *http.Request, u authn.User) {
		hh := r.PathValue("household_id")
		if err := m.requireRole(r.Context(), u.ID, hh, role); err != nil {
			m.writeErr(w, err)
			return
		}
		h(w, r, hh, u)
	})
}

func (m *Module) facesMember(h facesHandler) http.HandlerFunc {
	return m.facesRole(authn.RoleMember, h)
}
func (m *Module) facesAdmin(h facesHandler) http.HandlerFunc { return m.facesRole(authn.RoleAdmin, h) }

// facesState is GET and PUT /faces's body.
type facesState struct {
	Enabled         bool           `json:"enabled"`
	Strangers       bool           `json:"strangers"`
	UnreviewedDays  int            `json:"unreviewed_days"`
	Accepted        *facesAccepted `json:"accepted"` // the D4 warning's acceptance; null before
	ModelsInstalled bool           `json:"models_installed"`
	Guests          []faceGuest    `json:"guests"`
	MyFaces         int            `json:"my_faces"`      // the caller's enrolled faces, learned ones apart
	AddedFaces      []addedFaces   `json:"added_faces"`   // of those, the ones others saved to the caller
	LearnedFaces    int            `json:"learned_faces"` // the caller's faces learned at the door
	Learn           bool           `json:"learn"`         // the caller's learning switch
}

type facesAccepted struct {
	By     int64  `json:"by"`
	At     string `json:"at"`
	Region string `json:"region"`
}

type faceGuest struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Faces  int    `json:"faces"`
	FaceID int64  `json:"face_id"` // their newest face, for its picture; 0 with none
}

func (m *Module) facesState(ctx context.Context, hh string, u authn.User) (facesState, error) {
	set, err := m.facesSettings(ctx, hh)
	if err != nil {
		return facesState{}, err
	}
	st := facesState{Enabled: set.Enabled, Strangers: set.Strangers, UnreviewedDays: set.UnreviewedDays, Guests: []faceGuest{}}
	var by sql.NullInt64
	var at sql.NullString
	var region string
	err = m.deps.DB.Read.QueryRowContext(ctx, `SELECT accepted_by, accepted_at, accepted_region FROM cc_faces_households
		WHERE household_id = ?`, hh).Scan(&by, &at, &region)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return st, err
	}
	if at.Valid {
		st.Accepted = &facesAccepted{By: by.Int64, At: at.String, Region: region}
	}
	if m.FaceModels != nil {
		_, _, st.ModelsInstalled = m.FaceModels(ctx)
	}
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT p.id, p.name, COUNT(e.id), COALESCE(MAX(e.id), 0)
		FROM cc_faces_people p LEFT JOIN cc_face_embeddings e
		ON e.household_id = p.household_id AND e.kind = 'guest' AND e.person_id = p.id
		WHERE p.household_id = ? GROUP BY p.id ORDER BY p.name COLLATE NOCASE`, hh)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var g faceGuest
		if err := rows.Scan(&g.ID, &g.Name, &g.Faces, &g.FaceID); err != nil {
			return st, err
		}
		st.Guests = append(st.Guests, g)
	}
	if err := rows.Err(); err != nil {
		return st, err
	}
	err = m.deps.DB.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM cc_face_embeddings
		WHERE household_id = ? AND kind = 'member' AND person_id = ? AND learned = 0`, hh, memberFaceID(u.ID)).Scan(&st.MyFaces)
	if err != nil {
		return st, err
	}
	err = m.deps.DB.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM cc_face_embeddings
		WHERE household_id = ? AND kind = 'member' AND person_id = ? AND learned = 1`, hh, memberFaceID(u.ID)).Scan(&st.LearnedFaces)
	if err != nil {
		return st, err
	}
	if st.Learn, err = m.faceLearning(ctx, hh, u.ID); err != nil {
		return st, err
	}
	st.AddedFaces, err = m.listAddedFaces(ctx, hh, u.ID)
	return st, err
}

func (m *Module) handleGetFaces(w http.ResponseWriter, r *http.Request, hh string, u authn.User) {
	st, err := m.facesState(r.Context(), hh, u)
	if err != nil {
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

// handlePutFaces changes the household's settings. Turning recognition on needs the D4 warning
// accepted, now or before: accept_warning with the household's region (state or country, as
// the admin gives it) records who accepted it and when.
func (m *Module) handlePutFaces(w http.ResponseWriter, r *http.Request, hh string, u authn.User) {
	var in struct {
		Enabled        bool   `json:"enabled"`
		Strangers      bool   `json:"strangers"`
		UnreviewedDays int    `json:"unreviewed_days"`
		AcceptWarning  bool   `json:"accept_warning"`
		Region         string `json:"region"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		detail(w, http.StatusBadRequest, `The body must be {"enabled": bool, "strangers": bool, "unreviewed_days": int, "accept_warning": bool, "region": string}`)
		return
	}
	if in.UnreviewedDays < 1 || in.UnreviewedDays > 3650 {
		detail(w, http.StatusBadRequest, "unreviewed_days must be 1 to 3650")
		return
	}
	in.Region = strings.TrimSpace(in.Region)
	if in.AcceptWarning && (in.Region == "" || len(in.Region) > maxFaceRegion) {
		detail(w, http.StatusBadRequest, "Accepting the warning needs the household's state or country (region)")
		return
	}
	ctx := r.Context()
	st, err := m.facesState(ctx, hh, u)
	if err != nil {
		m.internalError(w, err)
		return
	}
	if in.Enabled && st.Accepted == nil && !in.AcceptWarning {
		detailCode(w, http.StatusConflict, "Turning facial recognition on needs the warning accepted", "faces_warning_not_accepted")
		return
	}
	now := dbTime(m.now())
	err = m.deps.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO cc_faces_households (household_id, enabled, strangers, unreviewed_days, updated_at)
			VALUES (?, ?, ?, ?, ?) ON CONFLICT (household_id) DO UPDATE SET enabled = excluded.enabled,
			strangers = excluded.strangers, unreviewed_days = excluded.unreviewed_days, updated_at = excluded.updated_at`,
			hh, in.Enabled, in.Strangers, in.UnreviewedDays, now); err != nil {
			return err
		}
		if !in.AcceptWarning {
			return nil
		}
		_, err := tx.ExecContext(ctx, `UPDATE cc_faces_households SET accepted_by = ?, accepted_at = ?, accepted_region = ?
			WHERE household_id = ?`, u.ID, now, in.Region, hh)
		return err
	})
	if err != nil {
		m.internalError(w, err)
		return
	}
	m.handleGetFaces(w, r, hh, u)
}

func (m *Module) handleListStrangers(w http.ResponseWriter, r *http.Request, hh string, _ authn.User) {
	list, err := m.listStrangers(r.Context(), hh)
	if err != nil {
		m.internalError(w, err)
		return
	}
	if list == nil {
		list = []strangerGroup{}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"strangers": list})
}

// handleStrangerFaces lists a group's faces, newest first, for checking or splitting it.
func (m *Module) handleStrangerFaces(w http.ResponseWriter, r *http.Request, hh string, _ authn.User) {
	rows, err := m.deps.DB.Read.QueryContext(r.Context(), `SELECT id, created_at FROM cc_face_embeddings
		WHERE household_id = ? AND kind = 'unknown' AND person_id = ? ORDER BY created_at DESC, id DESC`, hh, r.PathValue("group"))
	if err != nil {
		m.internalError(w, err)
		return
	}
	defer rows.Close()
	type face struct {
		ID     int64  `json:"id"`
		SeenAt string `json:"seen_at"`
	}
	out := []face{}
	for rows.Next() {
		var f face
		if err := rows.Scan(&f.ID, &f.SeenAt); err != nil {
			m.internalError(w, err)
			return
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		m.internalError(w, err)
		return
	}
	if len(out) == 0 {
		detail(w, http.StatusNotFound, "Face group not found")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"faces": out})
}

// faceErr writes errNoFaceGroup and errNoGuest as a 404 and anything else as a 500.
func (m *Module) faceErr(w http.ResponseWriter, err error) {
	if errors.Is(err, errNoFaceGroup) {
		detail(w, http.StatusNotFound, "Face group not found")
		return
	}
	if errors.Is(err, errNoGuest) {
		detail(w, http.StatusNotFound, "Guest not found")
		return
	}
	m.internalError(w, err)
}

func (m *Module) handleIgnoreStranger(w http.ResponseWriter, r *http.Request, hh string, _ authn.User) {
	group := r.PathValue("group")
	var n int
	if err := m.deps.DB.Read.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM cc_face_embeddings
		WHERE household_id = ? AND kind = 'unknown' AND person_id = ?`, hh, group).Scan(&n); err != nil {
		m.internalError(w, err)
		return
	}
	if n == 0 {
		m.faceErr(w, errNoFaceGroup)
		return
	}
	if err := m.forgetFaces(r.Context(), hh, "unknown", group); err != nil {
		m.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSaveStranger saves a stranger's group as a new guest ({"name"}) or to a guest of the
// household who already exists ({"guest_id"}): exactly one of the two.
func (m *Module) handleSaveStranger(w http.ResponseWriter, r *http.Request, hh string, u authn.User) {
	var in struct {
		Name    string `json:"name"`
		GuestID string `json:"guest_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	err := dec.Decode(&in)
	name, guest := strings.TrimSpace(in.Name), strings.TrimSpace(in.GuestID)
	if err != nil || (name == "") == (guest == "") || len(in.Name) > 100 {
		detail(w, http.StatusBadRequest, `The body must be {"name": string} (1-100 characters) or {"guest_id": string}`)
		return
	}
	group := r.PathValue("group")
	if guest != "" {
		err = m.addStrangerToGuest(r.Context(), hh, group, guest)
	} else {
		guest, err = m.saveStranger(r.Context(), hh, group, name, u.ID)
	}
	if err != nil {
		m.faceErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"guest_id": guest})
}

// handleClaimStranger saves a stranger's group to a member: the caller ("that's me", D1), or
// with {"user_id": N} another member of the household, which only a household admin may do
// (decision 2026-12-07-door-face-signal point 4). That member is told, and can remove it.
func (m *Module) handleClaimStranger(w http.ResponseWriter, r *http.Request, hh string, u authn.User) {
	var in struct {
		UserID int64 `json:"user_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		detail(w, http.StatusBadRequest, `The body must be empty or {"user_id": int}`)
		return
	}
	ctx := r.Context()
	target := cmp.Or(in.UserID, u.ID)
	if target != u.ID {
		if err := m.requireRole(ctx, u.ID, hh, authn.RoleAdmin); err != nil {
			m.writeErr(w, err)
			return
		}
		// Raw on purpose (N10): the caller is an admin naming whose face this is, and a child's counts.
		_, member, err := m.Auth.HouseholdRole(ctx, target, hh)
		if err != nil {
			m.internalError(w, err)
			return
		}
		if !member {
			detail(w, http.StatusNotFound, "Member not found")
			return
		}
	}
	if err := m.claimStranger(ctx, hh, r.PathValue("group"), target, u.ID); err != nil {
		m.faceErr(w, err)
		return
	}
	if target != u.ID {
		// Straight to the inbox and a push, not through the attention budget: a wrong save
		// makes this face the member from then on, so they must hear about it.
		by := cmp.Or(m.userName(ctx, u.ID), "A household admin")
		m.postInboxItem(ctx, hh, &target, "A face was added to you",
			by+" saved a face seen at the door as you. Not you? Remove it in Facial recognition.", "",
			"faces_added", map[string]any{"group": r.PathValue("group"), "by": u.ID}, true, "user")
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleRemoveAddedFaces deletes faces someone else saved to the caller, keeping their own.
func (m *Module) handleRemoveAddedFaces(w http.ResponseWriter, r *http.Request, hh string, u authn.User) {
	if err := m.removeAddedFaces(r.Context(), hh, u.ID, r.PathValue("group")); err != nil {
		m.faceErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePutMyFaces sets the caller's own learning switch; turning it off keeps what was learned.
func (m *Module) handlePutMyFaces(w http.ResponseWriter, r *http.Request, hh string, u authn.User) {
	var in struct {
		Learn *bool `json:"learn"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || in.Learn == nil {
		detail(w, http.StatusBadRequest, `The body must be {"learn": bool}`)
		return
	}
	if err := m.setFaceLearning(r.Context(), hh, u.ID, *in.Learn); err != nil {
		m.internalError(w, err)
		return
	}
	m.handleGetFaces(w, r, hh, u)
}

// handleForgetLearned deletes the caller's faces learned at the door, and nothing else of theirs.
func (m *Module) handleForgetLearned(w http.ResponseWriter, r *http.Request, hh string, u authn.User) {
	if err := m.forgetLearnedFaces(r.Context(), hh, u.ID); err != nil {
		m.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleFacePicture serves a guest's or stranger's face crop. Members' faces have none.
func (m *Module) handleFacePicture(w http.ResponseWriter, r *http.Request, hh string, _ authn.User) {
	id, err := strconv.ParseInt(r.PathValue("face_id"), 10, 64)
	var key string
	if err == nil {
		err = m.deps.DB.Read.QueryRowContext(r.Context(), `SELECT crop FROM cc_face_embeddings
			WHERE household_id = ? AND id = ? AND crop != ''`, hh, id).Scan(&key)
	}
	if err != nil || m.deps.Blobs == nil {
		if err != nil && !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, strconv.ErrSyntax) && !errors.Is(err, strconv.ErrRange) {
			m.internalError(w, err)
			return
		}
		detail(w, http.StatusNotFound, "Picture not found")
		return
	}
	rc, _, err := m.deps.Blobs.Get(r.Context(), key)
	if err != nil {
		detail(w, http.StatusNotFound, "Picture not found")
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = io.Copy(w, rc)
}

func (m *Module) handleSplitFace(w http.ResponseWriter, r *http.Request, hh string, _ authn.User) {
	id, err := strconv.ParseInt(r.PathValue("face_id"), 10, 64)
	if err != nil {
		m.faceErr(w, errNoFaceGroup)
		return
	}
	group, err := m.splitFace(r.Context(), hh, id)
	if err != nil {
		m.faceErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"group": group})
}

// facePhotos reads up to maxFacePhotos images from a multipart body's "photo" fields; ok=false
// means an error was written.
func facePhotos(w http.ResponseWriter, r *http.Request) ([]porch.Frame, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFacePhotoUpload)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			detail(w, http.StatusRequestEntityTooLarge, "Photos too large")
			return nil, false
		}
		detail(w, http.StatusBadRequest, `A multipart body with 1-5 "photo" images is needed`)
		return nil, false
	}
	fhs := r.MultipartForm.File["photo"]
	if len(fhs) == 0 || len(fhs) > maxFacePhotos {
		detail(w, http.StatusBadRequest, `A multipart body with 1-5 "photo" images is needed`)
		return nil, false
	}
	var out []porch.Frame
	for i, fh := range fhs {
		f, err := fh.Open()
		if err != nil {
			detail(w, http.StatusBadRequest, "Photo "+strconv.Itoa(i+1)+" can't be read")
			return nil, false
		}
		img, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			detail(w, http.StatusBadRequest, "Photo "+strconv.Itoa(i+1)+" isn't a JPEG or PNG image")
			return nil, false
		}
		out = append(out, framePhoto(img))
	}
	return out, true
}

// framePhoto turns a photo into a frame, at most 1600 px on its longer side (a phone photo's
// face is big; 12 MP of it is only memory).
func framePhoto(img image.Image) porch.Frame {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if s := max(w, h); s > 1600 {
		w, h = w*1600/s, h*1600/s
	}
	f := porch.Frame{W: w, H: h, RGB: make([]byte, 0, w*h*3)}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, bl, _ := img.At(b.Min.X+x*b.Dx()/w, b.Min.Y+y*b.Dy()/h).RGBA()
			f.RGB = append(f.RGB, byte(r>>8), byte(g>>8), byte(bl>>8))
		}
	}
	return f
}

// enrol describes the photos for a person and answers with what was added and each photo's
// problem; nothing good enough is a 422 (the person keeps what they had).
func (m *Module) enrol(w http.ResponseWriter, r *http.Request, hh, kind, person string, photos []porch.Frame) (int, bool) {
	p := m.loadFaces(r.Context())
	if p == nil {
		detailCode(w, http.StatusConflict, "The facial recognition models aren't installed", "faces_models_missing")
		return 0, false
	}
	defer p.Close()
	added, problems, err := m.enrolFaces(r.Context(), p, hh, kind, person, photos)
	if err != nil {
		m.internalError(w, err)
		return 0, false
	}
	byPhoto := map[string]string{}
	for i, why := range problems {
		byPhoto[strconv.Itoa(i+1)] = why
	}
	if added == 0 {
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": "No photo had a clear face", "problems": byPhoto})
		return 0, false
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"added": added, "problems": byPhoto, "id": person})
	return added, true
}

// handleAddGuest names a guest from photos (door D5: admins only).
func (m *Module) handleAddGuest(w http.ResponseWriter, r *http.Request, hh string, u authn.User) {
	photos, ok := facePhotos(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" || len(name) > 100 {
		detail(w, http.StatusBadRequest, `A guest needs a "name", 1-100 characters`)
		return
	}
	id := uuid4()
	if _, err := m.deps.DB.Write.ExecContext(r.Context(), `INSERT INTO cc_faces_people (id, household_id, name, created_by, created_at)
		VALUES (?, ?, ?, ?, ?)`, id, hh, name, u.ID, dbTime(m.now())); err != nil {
		m.internalError(w, err)
		return
	}
	if _, ok := m.enrol(w, r, hh, "guest", id, photos); !ok {
		// No face, no guest: the name alone would recognise nobody.
		_, _ = m.deps.DB.Write.ExecContext(context.WithoutCancel(r.Context()), `DELETE FROM cc_faces_people WHERE id = ?`, id)
	}
}

func (m *Module) handleRemoveGuest(w http.ResponseWriter, r *http.Request, hh string, _ authn.User) {
	id := r.PathValue("guest_id")
	var one int
	err := m.deps.DB.Read.QueryRowContext(r.Context(), `SELECT 1 FROM cc_faces_people WHERE household_id = ? AND id = ?`, hh, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		detail(w, http.StatusNotFound, "Guest not found")
		return
	}
	if err != nil {
		m.internalError(w, err)
		return
	}
	if err := m.forgetFaces(r.Context(), hh, "guest", id); err != nil {
		m.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleEnrolMe adds the caller's own faces (D1); allowed whatever the household's switch (D2).
func (m *Module) handleEnrolMe(w http.ResponseWriter, r *http.Request, hh string, u authn.User) {
	photos, ok := facePhotos(w, r)
	if !ok {
		return
	}
	m.enrol(w, r, hh, "member", memberFaceID(u.ID), photos)
}

// handleForgetMe deletes the caller's faces and their sightings.
func (m *Module) handleForgetMe(w http.ResponseWriter, r *http.Request, hh string, u authn.User) {
	if err := m.forgetFaces(r.Context(), hh, "member", memberFaceID(u.ID)); err != nil {
		m.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
