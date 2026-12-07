package faces

import (
	"errors"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/voice/ort"
	"github.com/alexberardi/jarvis-server/internal/voice/sherpa"
)

// models loads YuNet and SFace from JARVIS_FACE_MODELS (a folder with
// face_detection_yunet_2023mar.onnx and face_recognition_sface_2021dec.onnx), or skips.
func models(t *testing.T) (*Detector, *Embedder) {
	t.Helper()
	dir := os.Getenv("JARVIS_FACE_MODELS")
	if dir == "" {
		t.Skip("no face models (set JARVIS_FACE_MODELS)")
	}
	// Not t.TempDir(): Windows keeps loaded DLLs locked (as in the ort tests).
	rt, err := ort.LoadEmbedded(filepath.Join(os.TempDir(), "jarvis-sherpa-test"))
	if errors.Is(err, sherpa.ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	d, err := NewDetector(rt, filepath.Join(dir, "face_detection_yunet_2023mar.onnx"))
	if err != nil {
		t.Fatal(err)
	}
	e, err := NewEmbedder(rt, filepath.Join(dir, "face_recognition_sface_2021dec.onnx"))
	if err != nil {
		d.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close(); e.Close() })
	return d, e
}

func photo(t *testing.T, name string) porch.Frame {
	t.Helper()
	in, err := os.Open(filepath.Join("..", "..", "..", "..", "fixtures", "faces", name))
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	img, err := jpeg.Decode(in)
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	f := porch.Frame{W: b.Dx(), H: b.Dy(), RGB: make([]byte, 0, b.Dx()*b.Dy()*3)}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			f.RGB = append(f.RGB, byte(r>>8), byte(g>>8), byte(bl>>8))
		}
	}
	return f
}

// Each portrait has one face, with its eyes above its nose above its mouth; two portraits of
// the same person years apart are the same face, and a different person is not.
func TestFacesFindAndCompare(t *testing.T) {
	d, e := models(t)
	emb := map[string]Embedding{}
	for _, name := range []string{"biden-a.jpg", "biden-b.jpg", "harris.jpg"} {
		f := photo(t, name)
		found, err := d.Detect(f)
		if err != nil {
			t.Fatal(err)
		}
		if len(found) != 1 {
			t.Fatalf("%s: %d faces %+v", name, len(found), found)
		}
		fc := found[0]
		m := fc.Marks
		if !(m[0][1] < m[2][1] && m[1][1] < m[2][1] && m[2][1] < m[3][1] && m[0][0] < m[1][0] && m[3][0] < m[4][0]) {
			t.Fatalf("%s: landmarks out of place %+v", name, m)
		}
		if w := fc.Box.X1 - fc.Box.X0; w < float32(f.W)/8 {
			t.Fatalf("%s: face box %+v too small", name, fc.Box)
		}
		if emb[name], err = e.Embed(f, fc); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: score %.2f box %.0f,%.0f-%.0f,%.0f", name, fc.Score, fc.Box.X0, fc.Box.Y0, fc.Box.X1, fc.Box.Y1)
	}
	same := Similarity(emb["biden-a.jpg"], emb["biden-b.jpg"])
	diff := max(Similarity(emb["biden-a.jpg"], emb["harris.jpg"]), Similarity(emb["biden-b.jpg"], emb["harris.jpg"]))
	t.Logf("same person %.3f, different %.3f", same, diff)
	if same < SameFace || diff >= SameFace {
		t.Fatalf("same %.3f, different %.3f; threshold %.3f", same, diff, SameFace)
	}
}

// A frame with no face finds none.
func TestFacesNoneInABlankFrame(t *testing.T) {
	d, _ := models(t)
	f := porch.Frame{W: 640, H: 360, RGB: make([]byte, 640*360*3)}
	if found, err := d.Detect(f); err != nil || len(found) != 0 {
		t.Fatalf("%v %+v", err, found)
	}
}
