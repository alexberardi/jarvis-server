package music

import (
	"bufio"
	"context"
	"os/exec"
	"strings"
	"time"
)

// Music that the node did not start itself (AirPlay or Spotify from a phone) was only noticed
// at a duck, after a wake had already fired, and the wake cannot fire over the music without
// the canceller. Watch closes that loop: it follows Pulse's stream events and sets the "self
// playing" flag (the gain profile and the echo canceller with it) as the music starts and stops.

const (
	// watchSettle lets a burst of stream events (a player starting, the canceller moving
	// streams) end before the streams are listed.
	watchSettle = 500 * time.Millisecond
	// watchOffHold is how long the music must stay stopped before the canceller is unloaded:
	// a player corks its stream between tracks.
	watchOffHold = 8 * time.Second
)

// Watch runs until ctx ends, restarting pactl subscribe when it exits.
func (d *Ducker) Watch(ctx context.Context) {
	for ctx.Err() == nil {
		events := make(chan struct{}, 1)
		events <- struct{}{} // the music may already be playing
		go func() {
			defer close(events)
			if err := subscribe(ctx, events); err != nil && ctx.Err() == nil {
				d.log().Warn("music: watching Pulse's streams failed; retrying", "err", err)
			}
		}()
		d.follow(ctx, events, watchSettle, watchOffHold)
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}

// subscribe sends on events for every sink-input event pactl subscribe prints, until it exits.
func subscribe(ctx context.Context, events chan<- struct{}) error {
	cmd := exec.CommandContext(ctx, "pactl", "subscribe")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		if strings.Contains(sc.Text(), "sink-input") {
			select {
			case events <- struct{}{}:
			default: // one is already pending
			}
		}
	}
	return cmd.Wait()
}

// follow syncs the flag after each burst of events until events closes or ctx ends. Starting
// music is followed after settle; stopped music only once it has stayed stopped for offHold.
func (d *Ducker) follow(ctx context.Context, events <-chan struct{}, settle, offHold time.Duration) {
	var off <-chan time.Time
	var stopped time.Time // when the music was first seen stopped; zero while it plays
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-events:
			if !ok {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(settle):
			}
			select { // the burst's other events
			case <-events:
			default:
			}
		case <-off:
		}
		off = nil
		if d.inTurn() {
			continue // the turn's restore syncs the canceller
		}
		items, failed := d.sinkInputs(ctx)
		if failed != "" {
			continue
		}
		playing := anyUncorked(items)
		switch {
		case playing:
			stopped = time.Time{}
			if !d.SelfPlaying() {
				d.SetSelfPlaying(ctx, true, "watch")
			}
		case !d.SelfPlaying():
		case stopped.IsZero():
			stopped = time.Now()
			off = time.After(offHold)
		case time.Since(stopped) >= offHold:
			d.SetSelfPlaying(ctx, false, "watch")
		default:
			off = time.After(offHold - time.Since(stopped))
		}
	}
}
