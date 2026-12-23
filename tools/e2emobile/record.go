package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// startRecording films the harness emulator's screen while a flow plays: screenrecord stops by
// itself after recordLimit seconds (Android caps it at 180), so it runs chunk after chunk
// until the returned stop is called. stop ends the chunk on the device with SIGINT (killing the
// host's adb would leave an MP4 without its index), pulls the chunks, joins them with ffmpeg
// when there are several and keeps <record>/<slug>.mp4; an earlier try's file becomes
// <slug>.tryN.mp4. A recording that fails never fails the flow: stop returns the error to log.
func (c *config) startRecording(ctx context.Context, slug string) (stop func() (string, error)) {
	limit := c.recordLimit
	if limit == 0 {
		limit = 170
	}
	rctx, cancel := context.WithCancel(ctx)
	stopped, done := make(chan struct{}), make(chan struct{})
	var chunks []string
	var recErr error
	go func() {
		defer close(done)
		for n := 0; ; n++ {
			select {
			case <-stopped:
				return
			default:
			}
			remote := fmt.Sprintf("/sdcard/e2emobile-%s-%d.mp4", slug, n)
			cmd := exec.CommandContext(rctx, c.adb, "-s", c.serial, "shell", "screenrecord", "--time-limit", strconv.Itoa(limit), remote)
			out, err := cmd.CombinedOutput()
			chunks = append(chunks, remote)
			if err != nil {
				recErr = fmt.Errorf("screenrecord: %w: %s", err, strings.TrimSpace(string(out)))
				return
			}
		}
	}()
	return func() (string, error) {
		close(stopped)
		defer cancel()
		// A chunk may start just after a SIGINT: send it again until the loop is out.
	wait:
		for i := 0; i < 10; i++ {
			_, _ = c.adbCmd(ctx, "shell", "pkill -INT screenrecord")
			select {
			case <-done:
				break wait
			case <-time.After(2 * time.Second):
			}
		}
		cancel()
		<-done
		var parts []string
		var errs []string
		if recErr != nil {
			errs = append(errs, recErr.Error())
		}
		for i, remote := range chunks {
			local := filepath.Join(c.record, fmt.Sprintf("%s.part%d.mp4", slug, i))
			if _, err := c.adbCmd(ctx, "pull", remote, local); err == nil {
				parts = append(parts, local)
			} else {
				errs = append(errs, err.Error())
			}
			_, _ = c.adbCmd(ctx, "shell", "rm -f "+remote)
		}
		defer func() {
			for _, p := range parts {
				_ = os.Remove(p)
			}
		}()
		if len(parts) == 0 {
			return "", fmt.Errorf("no recording: %s", strings.Join(errs, "; "))
		}
		final := filepath.Join(c.record, slug+".mp4")
		if exists(final) { // a retry: keep the earlier try's film next to it
			for n := 1; ; n++ {
				if old := filepath.Join(c.record, fmt.Sprintf("%s.try%d.mp4", slug, n)); !exists(old) {
					_ = os.Rename(final, old)
					break
				}
			}
		}
		if len(parts) == 1 {
			return final, os.Rename(parts[0], final)
		}
		list := filepath.Join(c.record, slug+".parts.txt")
		var b strings.Builder
		for _, p := range parts {
			fmt.Fprintf(&b, "file '%s'\n", filepath.Base(p))
		}
		if err := os.WriteFile(list, []byte(b.String()), 0o644); err != nil {
			return "", err
		}
		defer os.Remove(list)
		ff := c.ffmpeg
		if ff == "" {
			ff = "ffmpeg"
		}
		if out, err := exec.CommandContext(ctx, ff, "-nostdin", "-loglevel", "error", "-y", "-f", "concat", "-safe", "0",
			"-i", list, "-c", "copy", final).CombinedOutput(); err != nil {
			return "", fmt.Errorf("ffmpeg concat: %w: %s", err, strings.TrimSpace(string(out)))
		}
		return final, nil
	}
}
