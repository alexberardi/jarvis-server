package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"sync/atomic"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/alarms"
	"github.com/alexberardi/jarvis-server/internal/agent/builtins"
	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/sdkhost"
	"github.com/alexberardi/jarvis-server/internal/agent/voice"
)

// alarmFloor is the volume an alarm rings at least at (docs/ALARMS.md D12): a node turned
// down for music still wakes you.
const alarmFloor = 40

// zoneCache is the household's zone, kept on the node so alarms ring in it with no server
// (ALARMS.md D3): refreshed from jarvisd's date context on every connection, saved to disk.
// Until it is first known, the machine's own zone.
type zoneCache struct {
	path string
	loc  atomic.Pointer[time.Location]
	log  *slog.Logger
}

func loadZone(path string, log *slog.Logger) *zoneCache {
	z := &zoneCache{path: path, log: log}
	var saved struct {
		Timezone string `json:"timezone"`
	}
	if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &saved) == nil {
		if loc, err := time.LoadLocation(saved.Timezone); err == nil && saved.Timezone != "" {
			z.loc.Store(loc)
		}
	}
	return z
}

func (z *zoneCache) Loc() *time.Location {
	if l := z.loc.Load(); l != nil {
		return l
	}
	return time.Local
}

// refresh asks jarvisd for the household's zone (its setting, else the zone this node
// reports) and keeps it.
func (z *zoneCache) refresh(ctx context.Context, cc *node.CC) {
	var dc struct {
		Timezone struct {
			UserTimezone string `json:"user_timezone"`
		} `json:"timezone"`
	}
	path := "/api/v0/generate/date-context?timezone=" + url.QueryEscape(voice.LocalTimezone())
	if err := cc.WithTimeout(10*time.Second).Do(ctx, http.MethodGet, path, nil, &dc); err != nil {
		z.log.Warn("alarms: household zone not refreshed", "err", err)
		return
	}
	name := dc.Timezone.UserTimezone
	loc, err := time.LoadLocation(name)
	if err != nil || name == "" || name == "Local" {
		z.log.Warn("alarms: household zone unusable", "zone", name, "err", err)
		return
	}
	if old := z.loc.Load(); old == nil || old.String() != loc.String() {
		z.log.Info("alarms: household zone", "zone", name)
	}
	z.loc.Store(loc)
	b, _ := json.Marshal(map[string]string{"timezone": name})
	if err := os.WriteFile(z.path, b, 0o600); err != nil {
		z.log.Warn("alarms: household zone not saved", "err", err)
	}
}

// loudEnough raises audio to alarmFloor (and unmutes it) for a ring; restore puts it back.
// A computer (no audio service) rings at its own volume.
func loudEnough(ctx context.Context, audio *sdkhost.Audio) (restore func()) {
	if audio == nil {
		return func() {}
	}
	muted := audio.Muted()
	if muted {
		audio.SetMuted(ctx, false)
	}
	v, err := audio.Volume(ctx)
	raised := err == nil && v < alarmFloor
	if raised {
		audio.SetVolume(ctx, alarmFloor)
	}
	return func() {
		ctx := context.WithoutCancel(ctx)
		if raised {
			audio.SetVolume(ctx, v)
		}
		if muted {
			audio.SetMuted(ctx, true)
		}
	}
}

// startAlarms runs al's alarms on mic until ctx ends. connected is for every connection: it
// refreshes the household's zone. changed hears the alarm command after a ring is recorded (its
// tile's next alarm moved). banner, if any, shows the ring in the app and web with Stop and
// Snooze (D14). tools runs the morning briefing after a stop of an alarm set to (D15).
func startAlarms(ctx context.Context, al *builtins.Alarm, mic *voice.Mic, audio *sdkhost.Audio, zonePath string,
	cc func() *node.CC, changed func(string), banner *alarmSource, tools node.Toolset, log *slog.Logger) (connected func(context.Context, *node.CC)) {
	zone := loadZone(zonePath, log)
	al.Loc = zone.Loc
	save := func(a alarms.Alarm) bool {
		ok := al.Save(a)
		if ok && changed != nil {
			changed("alarm")
		}
		return ok
	}
	var runner *alarms.Runner // the Ring below reports a snooze length said aloud to it
	r := &alarms.Runner{List: al.List, Save: save, Loc: zone.Loc, Snooze: al.Snooze, Log: log,
		Ring: func(ctx context.Context, a alarms.Alarm, ctl <-chan alarms.Outcome) (alarms.Outcome, error) {
			defer loudEnough(ctx, audio)()
			if banner != nil {
				banner.rang(&a)
				defer banner.rang(nil)
			}
			if card := al.RingCard(a); card != nil {
				go ringPush(context.WithoutCancel(ctx), cc, card, a.ID, log)
			}
			vc := make(chan voice.RingAction, 1)
			done := make(chan struct{})
			defer close(done)
			go func() {
				select {
				case o := <-ctl:
					vc <- map[alarms.Outcome]voice.RingAction{alarms.Stopped: voice.RingStop, alarms.Snoozed: voice.RingSnooze}[o]
				case <-done:
				}
			}()
			var snooze time.Duration
			ring := voice.Ring{Limit: voice.DefaultRingLimit, Control: vc, Listen: true, SnoozeFor: &snooze}
			act, err := mic.Ring(ctx, ring)
			// At boot the voice loop may not have the microphone yet: wait for it, as long as
			// a late alarm still rings (alarms.Grace).
			for wait := time.Now().Add(alarms.Grace); errors.Is(err, voice.ErrMicUnavailable) && time.Now().Before(wait); {
				select {
				case <-ctx.Done():
					return 0, ctx.Err()
				case <-time.After(time.Second):
				}
				act, err = mic.Ring(ctx, ring)
			}
			if err != nil {
				return 0, err
			}
			if act == voice.RingSnooze && snooze > 0 {
				runner.SnoozeFor(snooze) // "ten more minutes" (D6)
			}
			return map[voice.RingAction]alarms.Outcome{voice.RingStop: alarms.Stopped, voice.RingSnooze: alarms.Snoozed,
				voice.RingTimeout: alarms.TimedOut}[act], nil
		},
		Briefing: func(ctx context.Context, a alarms.Alarm) {
			go briefAfter(context.WithoutCancel(ctx), tools, mic.Say, a.ID, log)
		},
		Missed: func(ctx context.Context, a alarms.Alarm) {
			c := cc()
			if c == nil {
				log.Warn("alarms: unanswered, and no connection for the inbox note", "id", a.ID)
				return
			}
			body := map[string]any{"title": "Alarm not answered", "category": "alarm", "target_type": "household",
				"body": "The " + builtins.SpokenTime(a.Time) + " alarm rang for 4 minutes and nobody stopped it."}
			if err := c.WithTimeout(10*time.Second).Do(ctx, http.MethodPost, "/api/v0/node/inbox-item", body, nil); err != nil {
				log.Warn("alarms: inbox note not sent", "id", a.ID, "err", err)
			}
		}}
	al.Runner = r
	runner = r
	if banner != nil {
		banner.setAct(r.Act)
	}
	go r.Run(ctx)
	return func(ctx context.Context, c *node.CC) { zone.refresh(ctx, c) }
}

// briefAfter runs the morning briefing on tools and says it (D15). The household having
// turned the routine command off (tools is the gated toolset) means no briefing.
func briefAfter(ctx context.Context, tools node.Toolset, say func(context.Context, string) error, id string, log *slog.Logger) {
	cctx, cancel := context.WithTimeout(ctx, builtins.RoutineTimeout)
	out, handled := tools.Call(cctx, "routine", map[string]any{"routine_name": "morning_briefing"}, node.Request{})
	cancel()
	if !handled {
		log.Info("alarms: the routine command is off, no briefing", "id", id)
		return
	}
	sig := node.TakeSignals(out)
	msg, _ := out["message"].(string)
	log.Info("alarms: briefing after the stop", "id", id, "success", out["success"])
	if msg != "" {
		if err := say(ctx, msg); err != nil {
			log.Warn("alarms: briefing not said", "id", id, "err", err)
		}
	}
	if sig.OnResponseComplete != nil {
		if err := sig.OnResponseComplete(); err != nil {
			log.Warn("alarms: briefing's on_response_complete failed", "id", id, "err", err)
		}
	}
}

// ringPush posts a ring's inbox card with its push (D13). With no connection there is no push:
// the button and the ring itself still work (D1).
func ringPush(ctx context.Context, cc func() *node.CC, card map[string]any, id string, log *slog.Logger) {
	c := cc()
	if c == nil {
		log.Warn("alarms: no connection for the ring's push", "id", id)
		return
	}
	if err := c.WithTimeout(10*time.Second).Do(ctx, http.MethodPost, "/api/v0/node/inbox-item", card, nil); err != nil {
		log.Warn("alarms: ring push not sent", "id", id, "err", err)
	}
}

// connectAlarms refreshes the zone on every connection (connected nil: no alarms).
func connectAlarms(r *node.Runner, connected func(context.Context, *node.CC)) {
	if connected == nil {
		return
	}
	serve := r.OnConnected
	r.OnConnected = func(ctx context.Context, cc *node.CC) {
		go connected(ctx, cc)
		if serve != nil {
			serve(ctx, cc)
		} else {
			<-ctx.Done()
		}
	}
}
