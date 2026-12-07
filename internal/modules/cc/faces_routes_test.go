package cc

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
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
