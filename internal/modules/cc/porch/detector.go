package porch

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"

	"github.com/alexberardi/jarvis-server/internal/voice/ort"
)

// The detector (docs/cc/porch-feed.md D3, assumption 6): YOLOX (Apache-2.0) on the onnxruntime
// jarvisd embeds. The model is the vendor's ONNX export (Megvii-BaseDetection/YOLOX release
// 0.1.1rc0): input "images" 1×3×S×S, BGR 0–255 letterboxed on grey 114; output "output"
// 1×N×85, raw per-anchor predictions over strides 8, 16 and 32 that Detect decodes.

// Box is one thing found in a frame, in the frame's pixels.
type Box struct {
	X0, Y0, X1, Y1 float32
	Class          string
	Score          float32
}

// classes are the COCO classes porch feed reports, by YOLOX's class index; the rest are ignored.
var classes = map[int]string{0: "person", 1: "bicycle", 2: "car", 3: "motorcycle", 5: "bus", 7: "truck", 15: "cat", 16: "dog"}

// MinScore is the lowest objectness × class score Detect reports by default. Tuned on the user's
// doorbell at night: a lit window across the street scored 0.30–0.38 as a person and a porch light
// 0.30–0.35 as a car, while a real person was over 0.45 in all but a few frames the tracker bridges.
const MinScore = 0.45

const (
	numCOCO = 80
	nmsIoU  = 0.45
)

// Detector runs one YOLOX model. It is not safe for concurrent use.
type Detector struct {
	s     *ort.Session
	size  int // the model's square input: 416 for yolox_tiny/nano, 640 for yolox_s and larger
	input []float32
	min   float32 // MinScore unless a test lowers it
}

// InputSize is the square input of the YOLOX model file at path, by the vendor's file names:
// 416 for yolox_tiny and yolox_nano, else 640.
func InputSize(path string) int {
	if b := filepath.Base(path); strings.Contains(b, "tiny") || strings.Contains(b, "nano") {
		return 416
	}
	return 640
}

// NewDetector loads the model at path, whose input is size×size, running on threads threads.
// More than one makes onnxruntime spin its pool between runs: 2 threads at 2 fps cost ~0.75 of a
// core, 1 thread ~0.1 (measured for porch watch, docs/cc/porch-watch.md).
func NewDetector(rt *ort.Runtime, path string, size, threads int) (*Detector, error) {
	s, err := rt.NewSession(path, []string{"images"}, []string{"output"}, ort.Options{Threads: threads})
	if err != nil {
		return nil, err
	}
	return &Detector{s: s, size: size, input: make([]float32, 3*size*size), min: MinScore}, nil
}

// Close releases the model.
func (d *Detector) Close() { d.s.Close() }

// Detect finds the reported classes in f, best first.
func (d *Detector) Detect(f Frame) ([]Box, error) {
	r := d.letterbox(f)
	out, err := d.s.Run(ort.Tensor{Shape: []int64{1, 3, int64(d.size), int64(d.size)}, F32: d.input})
	if err != nil {
		return nil, err
	}
	o := out[0]
	if len(o.Shape) != 3 || o.Shape[2] != 5+numCOCO {
		return nil, fmt.Errorf("porch: detector output shape %v, want 1×N×85", o.Shape)
	}
	var found []Box
	i := 0
	for _, stride := range []int{8, 16, 32} {
		g := d.size / stride
		for gy := 0; gy < g; gy++ {
			for gx := 0; gx < g; gx++ {
				p := o.Data[i*(5+numCOCO) : (i+1)*(5+numCOCO)]
				i++
				best, bestScore := -1, float32(0)
				for c := range classes {
					if s := p[4] * p[5+c]; s > bestScore {
						best, bestScore = c, s
					}
				}
				if bestScore < d.min {
					continue
				}
				cx, cy := (p[0]+float32(gx))*float32(stride), (p[1]+float32(gy))*float32(stride)
				w, h := float32(math.Exp(float64(p[2])))*float32(stride), float32(math.Exp(float64(p[3])))*float32(stride)
				found = append(found, Box{
					X0: clamp((cx-w/2)/r, f.W), Y0: clamp((cy-h/2)/r, f.H),
					X1: clamp((cx+w/2)/r, f.W), Y1: clamp((cy+h/2)/r, f.H),
					Class: classes[best], Score: bestScore,
				})
			}
		}
	}
	if i*(5+numCOCO) != len(o.Data) {
		return nil, fmt.Errorf("porch: detector output has %d anchors, want %d for a %d input", len(o.Data)/(5+numCOCO), i, d.size)
	}
	return nms(found), nil
}

// letterbox scales f into the input (bilinear, keeping its aspect, top-left, grey 114 around it)
// as BGR planes, and returns the scale.
func (d *Detector) letterbox(f Frame) float32 {
	r := min(float32(d.size)/float32(f.W), float32(d.size)/float32(f.H))
	w, h := int(float32(f.W)*r), int(float32(f.H)*r)
	plane := d.size * d.size
	for i := range d.input {
		d.input[i] = 114
	}
	for y := 0; y < h; y++ {
		sy := (float32(y)+0.5)/r - 0.5
		y0 := max(int(sy), 0)
		y1 := min(y0+1, f.H-1)
		fy := max(sy-float32(y0), 0)
		for x := 0; x < w; x++ {
			sx := (float32(x)+0.5)/r - 0.5
			x0 := max(int(sx), 0)
			x1 := min(x0+1, f.W-1)
			fx := max(sx-float32(x0), 0)
			for c := 0; c < 3; c++ { // RGB in, BGR planes out
				at := func(xx, yy int) float32 { return float32(f.RGB[(yy*f.W+xx)*3+c]) }
				top := at(x0, y0)*(1-fx) + at(x1, y0)*fx
				bot := at(x0, y1)*(1-fx) + at(x1, y1)*fx
				d.input[(2-c)*plane+y*d.size+x] = top*(1-fy) + bot*fy
			}
		}
	}
	return r
}

func clamp(v float32, hi int) float32 { return min(max(v, 0), float32(hi)) }

// nms keeps the best box of each class among those overlapping more than nmsIoU.
func nms(boxes []Box) []Box {
	sort.Slice(boxes, func(i, j int) bool { return boxes[i].Score > boxes[j].Score })
	var kept []Box
next:
	for _, b := range boxes {
		for _, k := range kept {
			if k.Class == b.Class && IoU(k, b) > nmsIoU {
				continue next
			}
		}
		kept = append(kept, b)
	}
	return kept
}

// IoU is the intersection over union of two boxes.
func IoU(a, b Box) float32 {
	iw := min(a.X1, b.X1) - max(a.X0, b.X0)
	ih := min(a.Y1, b.Y1) - max(a.Y0, b.Y0)
	if iw <= 0 || ih <= 0 {
		return 0
	}
	in := iw * ih
	return in / ((a.X1-a.X0)*(a.Y1-a.Y0) + (b.X1-b.X0)*(b.Y1-b.Y0) - in)
}
