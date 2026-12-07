package faces

import (
	"fmt"
	"math"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/voice/ort"
)

// Embedding is SFace's description of a face, unit length.
type Embedding [128]float32

const sfaceSize = 112

// template is where SFace expects the five landmarks in its 112×112 input (OpenCV's
// FaceRecognizerSF.alignCrop, the ArcFace template).
var template = [5][2]float32{
	{38.2946, 51.6963}, {73.5318, 51.5014}, {56.0252, 71.7366}, {41.5493, 92.3655}, {70.7299, 92.2041},
}

// Embedder is SFace.
type Embedder struct {
	s     *ort.Session
	input []float32
}

// NewEmbedder loads SFace (face_recognition_sface_2021dec.onnx).
func NewEmbedder(rt *ort.Runtime, path string) (*Embedder, error) {
	s, err := rt.NewSession(path, []string{"data"}, []string{"fc1"}, ort.Options{Threads: 2})
	if err != nil {
		return nil, err
	}
	return &Embedder{s: s, input: make([]float32, 3*sfaceSize*sfaceSize)}, nil
}

// Close releases the model.
func (e *Embedder) Close() { e.s.Close() }

// Embed aligns face fc of frame f to the template and describes it.
func (e *Embedder) Embed(f porch.Frame, fc Face) (Embedding, error) {
	align(f, fc.Marks, e.input)
	out, err := e.s.Run(ort.Tensor{Shape: []int64{1, 3, sfaceSize, sfaceSize}, F32: e.input})
	if err != nil {
		return Embedding{}, err
	}
	if len(out) != 1 || len(out[0].Data) != len(Embedding{}) {
		return Embedding{}, fmt.Errorf("faces: embedder output %v, want 1×128", out[0].Shape)
	}
	var v Embedding
	var n float64
	for i, x := range out[0].Data {
		v[i] = x
		n += float64(x) * float64(x)
	}
	if n == 0 {
		return Embedding{}, fmt.Errorf("faces: empty embedding")
	}
	inv := float32(1 / math.Sqrt(n))
	for i := range v {
		v[i] *= inv
	}
	return v, nil
}

// Similarity is the cosine similarity of two embeddings (-1..1).
func Similarity(a, b Embedding) float32 {
	var s float32
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}

// SameFace is the similarity from which two faces are the same person: OpenCV's published
// cosine threshold for SFace (0.363, tuned on LFW photos; camera frames are checked against
// it in docs/cc/faces.md's tests before it is trusted alone).
const SameFace = 0.363

// align warps f so the landmarks land on the template, into dst as RGB planes, 0..255 (what
// OpenCV's recogniser feeds SFace: blobFromImage with swapRB on a BGR crop).
func align(f porch.Frame, marks [5][2]float32, dst []float32) {
	// The similarity transform (scale, rotation, shift) taking the landmarks to the template,
	// least squares: dst = [a -b; b a]·src + t.
	var sx, sy, dx, dy float32
	for i := range marks {
		sx, sy = sx+marks[i][0], sy+marks[i][1]
		dx, dy = dx+template[i][0], dy+template[i][1]
	}
	sx, sy, dx, dy = sx/5, sy/5, dx/5, dy/5
	var num1, num2, den float32
	for i := range marks {
		px, py := marks[i][0]-sx, marks[i][1]-sy
		qx, qy := template[i][0]-dx, template[i][1]-dy
		num1 += px*qx + py*qy
		num2 += px*qy - py*qx
		den += px*px + py*py
	}
	if den == 0 {
		den = 1
	}
	a, b := num1/den, num2/den
	// Inverse, to sample the source for each output pixel.
	k := a*a + b*b
	if k == 0 {
		k = 1
	}
	ia, ib := a/k, b/k
	plane := sfaceSize * sfaceSize
	for v := 0; v < sfaceSize; v++ {
		for u := 0; u < sfaceSize; u++ {
			ox, oy := float32(u)-dx, float32(v)-dy
			x := ia*ox + ib*oy + sx
			y := -ib*ox + ia*oy + sy
			for c := 0; c < 3; c++ {
				dst[c*plane+v*sfaceSize+u] = sample(f, x, y, c)
			}
		}
	}
}
