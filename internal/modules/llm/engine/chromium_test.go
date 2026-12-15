package engine

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// Every server platform has a pinned chrome-headless-shell; Intel Macs don't (Chrome for Testing
// has mac-x64, but jarvisd ships no Intel Mac server).
func TestChromiumPins(t *testing.T) {
	for _, p := range []Platform{{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "arm64"}, {"windows", "amd64"}} {
		as, err := AssetsFor(KindChromium, p, FlavourCPU)
		if err != nil || len(as) != 1 || len(as[0].SHA256) != 64 || as[0].Size < 50<<20 {
			t.Fatalf("%v: %+v %v", p, as, err)
		}
		if !strings.HasSuffix(as[0].Name, ".zip") || !strings.Contains(as[0].Name, "/chrome-headless-shell-") {
			t.Fatalf("%v: asset %q isn't <platform>/chrome-headless-shell-<platform>.zip", p, as[0].Name)
		}
	}
	if BaseURLKey(KindChromium) != KeyChromiumBaseURL || PathKey(KindChromium) != KeyChromiumPath {
		t.Fatal("chromium's setting keys")
	}
}

// The store fetches Chrome for Testing's layout: <base>/<version>/<platform>/<zip>, a zip whose
// one top directory holds chrome-headless-shell, which lands where Path finds it.
func TestChromiumFetchLayout(t *testing.T) {
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	for name, body := range map[string]string{
		"chrome-headless-shell-linux64/chrome-headless-shell": "#!/bin/sh\necho fake\n",
		"chrome-headless-shell-linux64/headless_lib_data.pak": "pak",
	} {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	sum := sha256.Sum256(zb.Bytes())

	saved := Releases[KindChromium]
	t.Cleanup(func() { Releases[KindChromium] = saved })
	r := saved
	r.Assets = map[Platform]map[Flavour][]Asset{{"linux", "amd64"}: {FlavourCPU: {{"linux64/chrome-headless-shell-linux64.zip", int64(zb.Len()), hex.EncodeToString(sum[:])}}}}
	Releases[KindChromium] = r

	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		asked = req.URL.Path
		w.Write(zb.Bytes())
	}))
	defer srv.Close()

	b := NewBinaries(t.TempDir(), nil)
	b.Platform = Platform{"linux", "amd64"}
	b.BaseURL = func(Kind) string { return srv.URL }
	if _, err := b.Fetch(context.Background(), KindChromium, FlavourCPU, nil); err != nil {
		t.Fatal(err)
	}
	if asked != "/"+saved.Build+"/linux64/chrome-headless-shell-linux64.zip" {
		t.Fatalf("fetched %s", asked)
	}
	p, ok := b.Path(KindChromium, FlavourCPU)
	if !ok || !strings.HasSuffix(p, "/chrome-headless-shell") {
		t.Fatalf("path %q %v", p, ok)
	}
	if st, err := os.Stat(p); err != nil || st.Mode().Perm()&0o100 == 0 {
		t.Fatalf("binary not executable: %v %v", st, err)
	}
}
