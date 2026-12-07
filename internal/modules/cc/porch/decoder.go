// Package porch is porch-feed (docs/cc/porch-feed.md): it decodes a camera's video while
// something is happening out front and finds what is there. This file is the decoder: H.264
// access units in, RGB frames out, through the cut-down ffmpeg (D1) as a child process. ffmpeg
// reads only its stdin, so it never sees a camera's address or password.
package porch

import (
	"bufio"
	"errors"
	"io"
	"log/slog"
	"os/exec"
	"strconv"
	"sync"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
)

// Width is the width frames are scaled to, keeping the camera's aspect: enough for the
// detector, a few hundred KB a frame.
const Width = 640

// MaxNative caps a native-size decode (Decoder.Native): 5 MP cameras are 2560 wide.
const MaxNative = 2560

// Frame is one decoded picture: W×H pixels, 3 bytes each (R, G, B), rows top to bottom.
type Frame struct {
	W, H int
	RGB  []byte
	N    int // 0 for the first frame of the session
}

// queueAUs is how many access units wait for ffmpeg's stdin before the decoder drops video: a
// session starts with the camera's latest GOP all at once (camera.MaxGOP, 120), plus room.
const queueAUs = 128

// Decoder runs ffmpeg for one camera session. Write is called from the camera's video sink and
// never blocks; Frames delivers what ffmpeg decodes until Close.
type Decoder struct {
	// Native keeps the camera's own picture size (up to MaxNative) instead of Width: faces
	// need it (docs/cc/faces.md). Set before the first Write.
	Native bool

	ffmpeg string
	fps    int
	log    *slog.Logger

	aus    chan [][]byte
	frames chan Frame
	done   chan struct{}

	mu       sync.Mutex
	started  bool
	dropping bool // the queue overflowed: drop until the next keyframe, which decodes on its own
	closed   bool
	cmd      *exec.Cmd
	wg       sync.WaitGroup
}

// NewDecoder returns a decoder that starts ffmpeg at the first keyframe carrying the stream's
// SPS (its picture size). fps > 0 samples that many frames a second by arrival time; 0 keeps
// every frame.
func NewDecoder(ffmpeg string, fps int, log *slog.Logger) *Decoder {
	return &Decoder{ffmpeg: ffmpeg, fps: fps, log: log,
		aus: make(chan [][]byte, queueAUs), frames: make(chan Frame, 2), done: make(chan struct{})}
}

// Frames is the decoded frames; it is closed when ffmpeg ends.
func (d *Decoder) Frames() <-chan Frame { return d.frames }

// Write queues one access unit (H.264 NAL units without start codes). It must not block: it runs
// under the camera's sink lock, beside live view.
func (d *Decoder) Write(au [][]byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	key := isKeyframe(au)
	if !d.started {
		w, h, ok := spsSize(au)
		if !key || !ok {
			return // nothing decodes before a keyframe with its parameters
		}
		if err := d.start(w, h); err != nil {
			d.log.Warn("porch: ffmpeg did not start", "err", err)
			d.closed = true
			close(d.frames)
			return
		}
		d.started = true
		// The first keyframe goes in twice: with the tiny probe (start), ffmpeg's prober uses up
		// the first copy, and the frames up to the next keyframe would not decode without the
		// second. (Measured with ffmpeg 8.0.1; the parameter sets alone twice are not enough.)
		d.aus <- withoutAUD(au)
	}
	if d.dropping && !key {
		return
	}
	select {
	case d.aus <- withoutAUD(au):
		d.dropping = false
	default:
		d.dropping = true // a frame missing its references would decode as garbage
	}
}

// start runs ffmpeg for a w×h stream; called with d.mu held.
func (d *Decoder) start(w, h int) error {
	ow := Width
	if d.Native {
		ow = min(w, MaxNative) &^ 1
	}
	oh := (h*ow/w + 1) &^ 1 // even, as the scaler wants
	vf := "scale=" + strconv.Itoa(ow) + ":" + strconv.Itoa(oh)
	if d.fps > 0 {
		vf = "fps=" + strconv.Itoa(d.fps) + "," + vf
	}
	// A tiny probe: the stream stays open, and the default (5 MB) would hold the first frames
	// back for seconds while ffmpeg waits to analyse more input.
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin",
		"-fflags", "nobuffer", "-flags", "low_delay", "-probesize", "32", "-analyzeduration", "0",
		// Frame threading holds back a frame per thread (a second on a big CPU); slices don't.
		"-thread_type", "slice"}
	if d.fps > 0 {
		args = append(args, "-use_wallclock_as_timestamps", "1")
	}
	args = append(args, "-f", "h264", "-i", "pipe:0", "-an", "-vf", vf,
		"-pix_fmt", "rgb24", "-f", "rawvideo", "pipe:1")
	cmd := exec.Command(d.ffmpeg, args...)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr := &tailBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	d.cmd = cmd
	d.wg.Add(2)
	go func() { // stdin: access units as Annex-B
		defer d.wg.Done()
		defer in.Close()
		bw := bufio.NewWriterSize(in, 1<<20)
		for {
			select {
			case au := <-d.aus:
				for _, n := range au {
					bw.Write([]byte{0, 0, 0, 1})
					bw.Write(n)
				}
				if bw.Flush() != nil {
					return
				}
			case <-d.done:
				return
			}
		}
	}()
	go func() { // stdout: fixed-size RGB frames
		defer d.wg.Done()
		defer close(d.frames)
		r := bufio.NewReaderSize(out, ow*oh*3)
		for n := 0; ; n++ {
			buf := make([]byte, ow*oh*3)
			if _, err := io.ReadFull(r, buf); err != nil {
				if err := cmd.Wait(); err != nil && !d.isClosed() {
					d.log.Warn("porch: ffmpeg ended", "err", err, "stderr", stderr.String())
				}
				return
			}
			select {
			case d.frames <- Frame{W: ow, H: oh, RGB: buf, N: n}:
			case <-d.done:
				// Close: keep reading so ffmpeg isn't stuck on a full pipe while it exits.
			}
		}
	}()
	return nil
}

func (d *Decoder) isClosed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.closed
}

// Close stops ffmpeg and waits for it.
func (d *Decoder) Close() {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.closed = true
	cmd := d.cmd
	close(d.done)
	d.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		cmd.Process.Kill()
	}
	d.wg.Wait()
	if cmd == nil {
		close(d.frames)
	}
}

// withoutAUD copies an access unit without its delimiter: with one in front, the tiny probe
// (start) loses the first group of pictures; ffmpeg's parser finds frame boundaries from the
// slices anyway.
func withoutAUD(au [][]byte) [][]byte {
	out := make([][]byte, 0, len(au))
	for _, n := range au {
		if len(n) > 0 && h264.NALUType(n[0]&0x1f) != h264.NALUTypeAccessUnitDelimiter {
			out = append(out, append([]byte(nil), n...))
		}
	}
	return out
}

// isKeyframe: the access unit holds an IDR slice.
func isKeyframe(au [][]byte) bool {
	for _, n := range au {
		if len(n) > 0 && h264.NALUType(n[0]&0x1f) == h264.NALUTypeIDR {
			return true
		}
	}
	return false
}

// spsSize is the picture size from the access unit's SPS.
func spsSize(au [][]byte) (w, h int, ok bool) {
	for _, n := range au {
		if len(n) == 0 || h264.NALUType(n[0]&0x1f) != h264.NALUTypeSPS {
			continue
		}
		var sps h264.SPS
		if err := sps.Unmarshal(n); err != nil || sps.Width() <= 0 || sps.Height() <= 0 {
			return 0, 0, false
		}
		return sps.Width(), sps.Height(), true
	}
	return 0, 0, false
}

// tailBuffer keeps the last 2 KB ffmpeg wrote to stderr, for the log when it dies.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 2048 {
		t.buf = t.buf[len(t.buf)-2048:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// ErrNoFFmpeg is returned when porch-feed should run but no ffmpeg is installed.
var ErrNoFFmpeg = errors.New("porch: no ffmpeg: set cameras.ffmpeg_path or install camera monitoring")
