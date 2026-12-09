package cc

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

const facesBase = "/api/v0/households/hh1/faces"

// Members read; only household admins change the switch, and turning it on needs the D4
// warning accepted with the household's region, once (D2, D4; criterion 5). Outsiders get
// nothing.
func TestFacesSwitchNeedsTheWarningAccepted(t *testing.T) {
	se := newSigEnv(t)
	member := bearer(se.auth.addUser(11, "hh1", authn.RoleMember))
	admin := bearer(se.auth.addUser(12, "hh1", authn.RoleAdmin))
	outsider := bearer(se.auth.addUser(13, "hh2", authn.RoleAdmin))

	st := se.do("GET", facesBase, nil, member).want(200).json()
	if st["enabled"] != false || st["accepted"] != nil || st["strangers"] != true || st["unreviewed_days"] != float64(30) {
		t.Fatalf("default %v", st)
	}
	se.do("GET", facesBase, nil, outsider).want(403)
	on := map[string]any{"enabled": true, "strangers": true, "unreviewed_days": 30}
	se.do("PUT", facesBase, on, member).want(403)
	se.do("PUT", facesBase, on, outsider).want(403)
	se.do("PUT", facesBase, on, admin).detail(409, "Turning facial recognition on needs the warning accepted")
	on["accept_warning"] = true
	se.do("PUT", facesBase, on, admin).want(400) // no region
	on["region"] = "  New Jersey, US "
	st = se.do("PUT", facesBase, on, admin).want(200).json()
	acc, _ := st["accepted"].(map[string]any)
	if st["enabled"] != true || acc == nil || acc["by"] != float64(12) || acc["region"] != "New Jersey, US" {
		t.Fatalf("accepted %v", st)
	}
	// Accepted once: off and on again needs no second acceptance, and keeps the first.
	se.do("PUT", facesBase, map[string]any{"enabled": false, "strangers": false, "unreviewed_days": 7}, admin).want(200)
	st = se.do("PUT", facesBase, map[string]any{"enabled": true, "strangers": false, "unreviewed_days": 7}, admin).want(200).json()
	if st["enabled"] != true || st["strangers"] != false || st["unreviewed_days"] != float64(7) || st["accepted"].(map[string]any)["by"] != float64(12) {
		t.Fatalf("again %v", st)
	}
	se.do("PUT", facesBase, map[string]any{"enabled": true, "strangers": true, "unreviewed_days": 0}, admin).want(400)
	se.do("PUT", facesBase, map[string]any{"enabled": true, "extra": 1, "strangers": true, "unreviewed_days": 3}, admin).want(400)
	// hh2 is untouched.
	if st := se.do("GET", "/api/v0/households/hh2/faces", nil, outsider).want(200).json(); st["enabled"] != false {
		t.Fatalf("hh2 %v", st)
	}
}

// People you may know over the routes: members list and look; only admins save, ignore and
// split; a member claims a group as themselves; pictures are the household's only, and
// members' faces have none.
func TestPeopleYouMayKnowRoutes(t *testing.T) {
	e := newStrangerEnv(t)
	member := bearer(e.auth.addUser(11, "hh1", authn.RoleMember))
	admin := bearer(e.auth.addUser(12, "hh1", authn.RoleAdmin))
	outsider := bearer(e.auth.addUser(13, "hh2", authn.RoleAdmin))

	list := e.do("GET", facesBase+"/strangers", nil, member).want(200).json()["strangers"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["id"] != e.group || list[0].(map[string]any)["visits"] != float64(2) {
		t.Fatalf("strangers %v", list)
	}
	faceID := int64(list[0].(map[string]any)["face_id"].(float64))
	pic := e.do("GET", fmt.Sprintf("%s/pictures/%d", facesBase, faceID), nil, member).want(200)
	if pic.header.Get("Content-Type") != "image/jpeg" || !bytes.HasPrefix(pic.body, []byte{0xFF, 0xD8}) {
		t.Fatalf("picture %v % x", pic.header, pic.body)
	}
	e.do("GET", fmt.Sprintf("%s/pictures/%d", facesBase, faceID), nil, outsider).want(403)
	e.do("GET", fmt.Sprintf("/api/v0/households/hh2/faces/pictures/%d", faceID), nil, outsider).want(404)
	e.do("GET", facesBase+"/pictures/nope", nil, member).want(404)
	if faces := e.do("GET", facesBase+"/strangers/"+e.group, nil, member).want(200).json()["faces"].([]any); len(faces) != 2 {
		t.Fatalf("group faces %v", faces)
	}
	e.do("GET", facesBase+"/strangers/nope", nil, member).want(404)

	// Admin-only changes.
	e.do("POST", facesBase+"/strangers/"+e.group+"/guest", map[string]any{"name": "Dana"}, member).want(403)
	e.do("DELETE", facesBase+"/strangers/"+e.group, nil, member).want(403)
	e.do("POST", fmt.Sprintf("%s/pictures/%d/split", facesBase, faceID), nil, member).want(403)
	split := e.do("POST", fmt.Sprintf("%s/pictures/%d/split", facesBase, faceID), nil, admin).want(201).json()["group"].(string)
	e.do("POST", fmt.Sprintf("/api/v0/households/hh2/faces/pictures/%d/split", faceID), nil, outsider).want(404)

	// The split-off face is ignored; the rest is saved as a guest, then removed.
	e.do("DELETE", facesBase+"/strangers/"+split, nil, admin).want(204)
	e.do("DELETE", facesBase+"/strangers/"+split, nil, admin).want(404)
	e.do("POST", facesBase+"/strangers/"+e.group+"/guest", map[string]any{"name": " "}, admin).want(400)
	guest := e.do("POST", facesBase+"/strangers/"+e.group+"/guest", map[string]any{"name": "Dana"}, admin).want(201).json()["guest_id"].(string)
	st := e.do("GET", facesBase, nil, member).want(200).json()
	if gs := st["guests"].([]any); len(gs) != 1 || gs[0].(map[string]any)["name"] != "Dana" || gs[0].(map[string]any)["faces"] != float64(1) {
		t.Fatalf("guests %v", gs)
	}
	e.do("DELETE", facesBase+"/guests/"+guest, nil, member).want(403)
	e.do("DELETE", "/api/v0/households/hh2/faces/guests/"+guest, nil, outsider).want(404)
	e.do("DELETE", facesBase+"/guests/"+guest, nil, admin).want(204)

	// A member claims a new stranger as themselves; their faces count, with no picture.
	group := e.see(t, 4).PersonID
	e.do("POST", "/api/v0/households/hh2/faces/strangers/"+group+"/claim", nil, outsider).want(404)
	e.do("POST", facesBase+"/strangers/"+group+"/claim", nil, member).want(204)
	if st := e.do("GET", facesBase, nil, member).want(200).json(); st["my_faces"] != float64(1) {
		t.Fatalf("my faces %v", st)
	}
	var mine int64
	_ = e.d.Read.QueryRow(`SELECT id FROM cc_face_embeddings WHERE kind = 'member'`).Scan(&mine)
	e.do("GET", fmt.Sprintf("%s/pictures/%d", facesBase, mine), nil, member).want(404)
	e.do("DELETE", facesBase+"/me", nil, member).want(204)
	if st := e.do("GET", facesBase, nil, member).want(200).json(); st["my_faces"] != float64(0) {
		t.Fatalf("after forgetting %v", st)
	}
}

// "This is [member]" (decision 2026-12-07-door-face-signal point 4): an admin saves a stranger
// to any member of the household; a member only to themselves. The member is told, sees who
// added it and when, and can remove those faces without losing their own enrolment.
func TestAdminSavesAStrangerToAMember(t *testing.T) {
	e := newStrangerEnv(t)
	member := bearer(e.auth.addUser(11, "hh1", authn.RoleMember))
	admin := bearer(e.auth.addUser(12, "hh1", authn.RoleAdmin))
	outsider := bearer(e.auth.addUser(13, "hh2", authn.RoleAdmin))
	other := bearer(e.auth.addUser(14, "hh1", authn.RoleMember))
	claim := facesBase + "/strangers/" + e.group + "/claim"

	e.do("POST", claim, map[string]any{"user_id": 14}, member).want(403)
	e.do("POST", claim, map[string]any{"user_id": 13}, admin).want(404) // not in hh1
	e.do("POST", claim, map[string]any{"user_id": 999}, admin).want(404)
	e.do("POST", claim, map[string]any{"user": 11}, admin).want(400)
	e.do("POST", "/api/v0/households/hh2/faces/strangers/"+e.group+"/claim", map[string]any{"user_id": 13}, outsider).want(404)
	if n := e.rows(t, "cc_face_embeddings", "unknown", e.group); n != 2 {
		t.Fatalf("refused saves changed the group: %d left", n)
	}

	// The member's own faces, claimed themselves, aren't "added by someone else".
	own := e.see(t, 5).PersonID
	e.do("POST", facesBase+"/strangers/"+own+"/claim", map[string]any{"user_id": 11}, member).want(204)
	if len(e.items()) != 0 {
		t.Fatalf("claiming yourself notified: %v", e.items())
	}

	e.do("POST", claim, map[string]any{"user_id": 11}, admin).want(204)
	items := e.items()
	if len(items) != 1 || items[0].UserID == nil || *items[0].UserID != 11 || items[0].HouseholdID != "hh1" ||
		!strings.Contains(items[0].Summary, "Not you?") {
		t.Fatalf("notice %+v", items)
	}
	if p := e.notify.pushes; len(p) != 1 || p[0].TargetType != "user" || p[0].TargetID != "11" {
		t.Fatalf("push %+v", p)
	}
	st := e.do("GET", facesBase, nil, member).want(200).json()
	added, _ := st["added_faces"].([]any)
	if st["my_faces"] != float64(3) || len(added) != 1 {
		t.Fatalf("member state %v", st)
	}
	a := added[0].(map[string]any)
	if a["id"] != e.group || a["by"] != float64(12) || a["faces"] != float64(2) || a["at"] == "" {
		t.Fatalf("added %v", a)
	}
	if st := e.do("GET", facesBase, nil, other).want(200).json(); len(st["added_faces"].([]any)) != 0 {
		t.Fatalf("another member sees the added faces: %v", st)
	}

	// Removing: only the caller's own added faces; their enrolment stays.
	e.do("DELETE", facesBase+"/me/added/"+e.group, nil, other).want(404)
	e.do("DELETE", "/api/v0/households/hh1/faces/me/added/"+e.group, nil, outsider).want(403)
	e.do("DELETE", facesBase+"/me/added/"+own, nil, member).want(404)
	e.do("DELETE", facesBase+"/me/added/"+e.group, nil, member).want(204)
	st = e.do("GET", facesBase, nil, member).want(200).json()
	if st["my_faces"] != float64(1) || len(st["added_faces"].([]any)) != 0 {
		t.Fatalf("after removing %v", st)
	}
	var sightings int
	_ = e.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_face_sightings WHERE kind = 'member' AND person_id = '11'`).Scan(&sightings)
	if sightings != 1 {
		t.Fatalf("%d member sightings left, want the own claim's 1", sightings)
	}
	// The removed face is a stranger again next time, not the member.
	if w := e.see(t, 2); w.Kind != "unknown" {
		t.Fatalf("next visit %+v", w)
	}
}

// A returning guest whose new faces didn't match is saved to the guest who already exists,
// not as a second guest: the group's faces and sightings become theirs. Only a guest of the
// same household (404 otherwise), and the body names a new guest or an existing one, not both.
func TestStrangerSavedToAnExistingGuest(t *testing.T) {
	e := newStrangerEnv(t)
	member := bearer(e.auth.addUser(11, "hh1", authn.RoleMember))
	admin := bearer(e.auth.addUser(12, "hh1", authn.RoleAdmin))
	guest := e.do("POST", facesBase+"/strangers/"+e.group+"/guest", map[string]any{"name": "Dana"}, admin).want(201).json()["guest_id"].(string)
	if _, err := e.d.Write.Exec(`INSERT INTO cc_faces_people (id, household_id, name, created_by, created_at)
		VALUES ('elsewhere', 'hh2', 'Not ours', 13, '2026-12-09 00:00:00')`); err != nil {
		t.Fatal(err)
	}

	group := e.see(t, 4).PersonID
	path := facesBase + "/strangers/" + group + "/guest"
	e.do("POST", path, map[string]any{"guest_id": guest}, member).want(403)
	e.do("POST", path, map[string]any{"guest_id": guest, "name": "Dana"}, admin).want(400)
	e.do("POST", path, map[string]any{"guest_id": " "}, admin).want(400)
	e.do("POST", path, map[string]any{}, admin).want(400)
	e.do("POST", path, map[string]any{"guest_id": "elsewhere"}, admin).detail(404, "Guest not found")
	e.do("POST", path, map[string]any{"guest_id": "nope"}, admin).detail(404, "Guest not found")
	e.do("POST", facesBase+"/strangers/nope/guest", map[string]any{"guest_id": guest}, admin).detail(404, "Face group not found")
	if n := e.rows(t, "cc_face_embeddings", "unknown", group); n != 1 {
		t.Fatalf("refused saves changed the group: %d left", n)
	}

	got := e.do("POST", path, map[string]any{"guest_id": guest}, admin).want(201).json()
	if got["guest_id"] != guest {
		t.Fatalf("saved to %v, want %s", got, guest)
	}
	st := e.do("GET", facesBase, nil, member).want(200).json()
	if gs := st["guests"].([]any); len(gs) != 1 || gs[0].(map[string]any)["faces"] != float64(3) {
		t.Fatalf("guests %v", gs)
	}
	if n := e.rows(t, "cc_face_sightings", "guest", guest); n != 3 {
		t.Fatalf("guest sightings %d", n)
	}
	if w := e.see(t, 4); w.Kind != "guest" || w.PersonID != guest {
		t.Fatalf("next visit %+v", w)
	}
}

func photoBody(t *testing.T, name string, photos ...[]byte) (io.Reader, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if name != "" {
		_ = mw.WriteField("name", name)
	}
	for i, p := range photos {
		fw, _ := mw.CreateFormFile("photo", fmt.Sprintf("p%d.jpg", i))
		_, _ = fw.Write(p)
	}
	_ = mw.Close()
	return &buf, mw.FormDataContentType()
}

func (e *env) upload(path string, body io.Reader, ctype string, h hdr) *resp {
	e.t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), "POST", e.srv.URL+path, body)
	req.Header.Set("Content-Type", ctype)
	for k, v := range h {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return &resp{t: e.t, status: res.StatusCode, header: res.Header, body: b}
}

// Enrolment checks the upload before the models: no photos, too many, or not an image are
// 400s; without the models installed it's a 409 and a guest isn't left behind nameless.
func TestFaceEnrolmentUploads(t *testing.T) {
	se := newSigEnv(t)
	member := bearer(se.auth.addUser(11, "hh1", authn.RoleMember))
	admin := bearer(se.auth.addUser(12, "hh1", authn.RoleAdmin))
	jpg := frameJPEG(fixtureFace(t, "harris.jpg"))

	b, ct := photoBody(t, "")
	se.upload(facesBase+"/me", b, ct, member).want(400)
	b, ct = photoBody(t, "", jpg, jpg, jpg, jpg, jpg, jpg)
	se.upload(facesBase+"/me", b, ct, member).want(400)
	b, ct = photoBody(t, "", []byte("not an image"))
	se.upload(facesBase+"/me", b, ct, member).detail(400, "Photo 1 isn't a JPEG or PNG image")
	b, ct = photoBody(t, "", jpg)
	se.upload(facesBase+"/me", b, ct, member).detail(409, "The facial recognition models aren't installed")

	b, ct = photoBody(t, "Sam", jpg)
	se.upload(facesBase+"/guests", b, ct, member).want(403)
	b, ct = photoBody(t, "", jpg)
	se.upload(facesBase+"/guests", b, ct, admin).want(400) // no name
	b, ct = photoBody(t, "Sam", jpg)
	se.upload(facesBase+"/guests", b, ct, admin).want(409)
	if gs := se.do("GET", facesBase, nil, member).want(200).json()["guests"].([]any); len(gs) != 0 {
		t.Fatalf("a guest without faces was kept: %v", gs)
	}
}

// A camera's "Recognise faces" is admin-set with the porch feed; a PUT without it (an older
// app) leaves it as it was.
func TestPorchConfigKeepsFacesWhenOmitted(t *testing.T) {
	se := newSigEnv(t)
	admin := bearer(se.auth.addUser(12, "hh1", authn.RoleAdmin))
	dev := porchCamera(t, se.env, "hh1")
	path := "/api/v0/households/hh1/cameras/" + dev + "/porch"
	if cfg := se.do("GET", path, nil, admin).want(200).json(); cfg["faces"] != false {
		t.Fatalf("default %v", cfg)
	}
	if cfg := se.do("PUT", path, map[string]any{"enabled": true, "areas": []any{}, "faces": true}, admin).want(200).json(); cfg["faces"] != true {
		t.Fatalf("on %v", cfg)
	}
	if cfg := se.do("PUT", path, map[string]any{"enabled": true, "areas": []any{}}, admin).want(200).json(); cfg["faces"] != true {
		t.Fatalf("omitted %v", cfg)
	}
	if cfg := se.do("PUT", path, map[string]any{"enabled": false, "areas": []any{}, "faces": false}, admin).want(200).json(); cfg["faces"] != false || cfg["enabled"] != false {
		t.Fatalf("off %v", cfg)
	}
}
