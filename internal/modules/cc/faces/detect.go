// Package faces finds faces in camera frames and turns them into embeddings to recognise
// (docs/cc/faces.md): YuNet (MIT) finds a face and five landmarks, the face is aligned to
// SFace's 112×112 template, and SFace (Apache-2.0) makes a 128-number embedding. Both run on
// the embedded onnxruntime. No HTTP and no storage here; matching is a pure function.
package faces

import (
	"fmt"
	"math"
	"sort"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/voice/ort"
)

// Face is a face found in a frame, in the frame's pixels: its box and five landmarks, in
// YuNet's order: the person's right eye, left eye, nose tip, right and left mouth corners.
type Face struct {
	Box   porch.Box
	Marks [5][2]float32
	Score float32
}

const (
	yunetSize = 640 // the published 2023mar model's fixed input
	// MinFaceScore is the detector score a face counts from (OpenCV's sample uses 0.9 on
	// photos; camera frames are softer).
	MinFaceScore = 0.6
	faceNMS      = 0.3
)

// Detector is YuNet.
type Detector struct {
	s     *ort.Session
	input []float32
}

var yunetOut = []string{"cls_8", "cls_16", "cls_32", "obj_8", "obj_16", "obj_32",
	"bbox_8", "bbox_16", "bbox_32", "kps_8", "kps_16", "kps_32"}

// NewDetector loads YuNet (face_detection_yunet_2023mar.onnx).
func NewDetector(rt *ort.Runtime, path string) (*Detector, error) {
	s, err := rt.NewSession(path, []string{"input"}, yunetOut, ort.Options{Threads: 2})
	if err != nil {
		return nil, err
	}
	return &Detector{s: s, input: make([]float32, 3*yunetSize*yunetSize)}, nil
}

// Close releases the model.
func (d *Detector) Close() { d.s.Close() }

// Detect finds the faces in f, best first.
func (d *Detector) Detect(f porch.Frame) ([]Face, error) {
	r := letterbox(f, d.input, yunetSize, 0)
	out, err := d.s.Run(ort.Tensor{Shape: []int64{1, 3, yunetSize, yunetSize}, F32: d.input})
	if err != nil {
		return nil, err
	}
	if len(out) != len(yunetOut) {
		return nil, fmt.Errorf("faces: detector gave %d outputs, want %d", len(out), len(yunetOut))
	}
	var found []Face
	for si, stride := range []int{8, 16, 32} {
		cls, obj, box, kps := out[si].Data, out[3+si].Data, out[6+si].Data, out[9+si].Data
		cols := yunetSize / stride
		if len(cls) != cols*cols || len(box) != 4*len(cls) || len(kps) != 10*len(cls) {
			return nil, fmt.Errorf("faces: detector stride %d outputs don't match a %d input", stride, yunetSize)
		}
		s := float32(stride)
		for i := range cls {
			score := float32(math.Sqrt(float64(clamp01(cls[i]) * clamp01(obj[i]))))
			if score < MinFaceScore {
				continue
			}
			c, rr := float32(i%cols), float32(i/cols)
			b := box[4*i : 4*i+4]
			cx, cy := (c+b[0])*s, (rr+b[1])*s
			w, h := float32(math.Exp(float64(b[2])))*s, float32(math.Exp(float64(b[3])))*s
			fc := Face{Score: score, Box: porch.Box{
				X0: clampTo((cx-w/2)/r, f.W), Y0: clampTo((cy-h/2)/r, f.H),
				X1: clampTo((cx+w/2)/r, f.W), Y1: clampTo((cy+h/2)/r, f.H), Class: "face", Score: score,
			}}
			for j := 0; j < 5; j++ {
				fc.Marks[j] = [2]float32{(c + kps[10*i+2*j]) * s / r, (rr + kps[10*i+2*j+1]) * s / r}
			}
			found = append(found, fc)
		}
	}
	return nmsFaces(found), nil
}

// letterbox scales f into size×size planes (bilinear, keeping its aspect, top-left, pad around
// it), BGR order, 0..255, and returns the scale.
func letterbox(f porch.Frame, dst []float32, size int, pad float32) float32 {
	r := min(float32(size)/float32(f.W), float32(size)/float32(f.H))
	w, h := int(float32(f.W)*r), int(float32(f.H)*r)
	plane := size * size
	for i := range dst {
		dst[i] = pad
	}
	for y := 0; y < h; y++ {
		sy := (float32(y)+0.5)/r - 0.5
		for x := 0; x < w; x++ {
			sx := (float32(x)+0.5)/r - 0.5
			for c := 0; c < 3; c++ { // RGB in, BGR planes out
				dst[(2-c)*plane+y*size+x] = sample(f, sx, sy, c)
			}
		}
	}
	return r
}

// sample is channel c of f at (x, y), bilinear; 0 outside the frame.
func sample(f porch.Frame, x, y float32, c int) float32 {
	if x < -1 || y < -1 || x > float32(f.W) || y > float32(f.H) {
		return 0
	}
	x0, y0 := int(math.Floor(float64(x))), int(math.Floor(float64(y)))
	fx, fy := x-float32(x0), y-float32(y0)
	at := func(xx, yy int) float32 {
		xx, yy = min(max(xx, 0), f.W-1), min(max(yy, 0), f.H-1)
		return float32(f.RGB[(yy*f.W+xx)*3+c])
	}
	top := at(x0, y0)*(1-fx) + at(x0+1, y0)*fx
	bot := at(x0, y0+1)*(1-fx) + at(x0+1, y0+1)*fx
	return top*(1-fy) + bot*fy
}

func clamp01(v float32) float32         { return min(max(v, 0), 1) }
func clampTo(v float32, hi int) float32 { return min(max(v, 0), float32(hi)) }

func nmsFaces(fs []Face) []Face {
	sort.Slice(fs, func(i, j int) bool { return fs[i].Score > fs[j].Score })
	var kept []Face
next:
	for _, f := range fs {
		for _, k := range kept {
			if porch.IoU(k.Box, f.Box) > faceNMS {
				continue next
			}
		}
		kept = append(kept, f)
	}
	return kept
}
