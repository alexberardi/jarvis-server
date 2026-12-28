package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/eclipse/paho.mqtt.golang/packets"
)

// Runner is a node's lifetime: discover jarvisd, fetch the broker credential, connect to MQTT as
// jarvis-node-{id} with a persistent session, heartbeat, and dispatch commands until ctx ends.
type Runner struct {
	Creds       Creds
	Tools       Toolset
	Version     string
	InstallMode string // reported in heartbeats, e.g. "desktop-agent"
	NodeKind    string // reported in heartbeats: "desktop" for the desktop agent
	DeviceID    string // reported in heartbeats: this computer's identity (internal/agent/deviceid)
	// Capabilities, if set, is asked for the heartbeat's capabilities on every beat.
	Capabilities func() map[string]any
	// Protocols, if set, is asked for the heartbeat's protocols (the device families) on every
	// beat.
	Protocols func() []string
	// Managers, if set, is asked for the heartbeat's managers (the device managers) on every beat.
	Managers func() []string
	// Changed, if set, returns a channel that is closed when a capability changes: the next
	// heartbeat goes out at once instead of at the next tick (the admin's ticks turn green
	// within seconds of the browser extension connecting).
	Changed   func() <-chan struct{}
	Log       *slog.Logger
	Heartbeat time.Duration
	// OnConnected, if set, runs in its own goroutine once jarvisd is discovered and the
	// node is connecting (the voice pipeline starts here). It must return when ctx ends; Run
	// waits for it.
	OnConnected func(ctx context.Context, cc *CC)
	// Topics are extra sub-topics of jarvis/nodes/{id}/ to subscribe to (e.g. "k2/provision"),
	// each with its handler. Handlers run on their own goroutine.
	Topics map[string]func(ctx context.Context, cc *CC, payload []byte)
	// Absolute are topic filters outside jarvis/nodes/{id}/ (OAuth's jarvis/auth/+/ready, which
	// the broker lets every node read), each with its handler, given the message's topic.
	// Handlers run on their own goroutine.
	Absolute map[string]func(ctx context.Context, cc *CC, topic string, payload []byte)
	// Requests are request/response sub-topic filters (e.g. "command-data/+"): each message's
	// full topic and payload go to the handler on its own goroutine, and the answer is
	// published at QoS 1 on the topic it returns ("" for no answer).
	Requests map[string]func(ctx context.Context, topic string, payload []byte) (string, []byte)
	// OnMQTTConnect, if set, runs on its own goroutine after every MQTT (re)connect: the
	// backstop for nudges sent while the node had no session.
	OnMQTTConnect func(ctx context.Context, cc *CC)
	// Packages, if set, is report_tools' installed_packages.
	Packages func() []map[string]any
	// AgentContext, if set, is report_tools' agents (Dispatcher.AgentContext).
	AgentContext func(ctx context.Context) map[string]json.RawMessage
	// Verbs are extra command verbs (Dispatcher.Verbs), given the connected command-center.
	Verbs map[string]func(ctx context.Context, cc *CC, details map[string]any)
	// PublicKey, if set, is the node's X25519 public key (nodekey): Run registers it with
	// jarvisd once reached, and again after each MQTT connect until jarvisd has answered.
	PublicKey []byte
	// NeedsK2, if set, is asked for each heartbeat's needs_k2.
	NeedsK2 func() bool
	// OnBeat, if set, gets jarvisd's answer to every heartbeat that went through (a pending
	// update, the server's version). It runs on Run's goroutine: it must not block.
	OnBeat func(cc *CC, reply BeatReply)
	// OnWaiting, if set, is called every time jarvisd can't be reached yet (it may be started
	// after the node), with the config URL, the error and the wait before the next try;
	// OnReached, if set, is called once it answers, before OnConnected. Both run on Run's
	// goroutine and must not block. The desktop agent's status icon uses them to say what it
	// is waiting for instead of looking like it runs (#585).
	OnWaiting func(configURL string, err error, next time.Duration)
	OnReached func(configURL string)

	// backoffFor is the wait before the nth try at reaching jarvisd (n counts from 1); nil is
	// backoffAt's schedule. Tests set it to show that RetryNow doesn't wait for it.
	backoffFor func(n int) time.Duration

	mqttUp  atomic.Bool
	reached atomic.Bool
	keySent atomic.Bool // jarvisd answered PublicKey's registration (pinKey)

	kickOnce sync.Once
	kick     chan struct{}

	retryOnce sync.Once
	retry     chan struct{} // RetryNow asks a waiting Run to try jarvisd again now

	reqOnce   sync.Once
	signOut   chan struct{} // SignOut asks Run to sign this node out
	recheckCh chan struct{} // a "signed-out" message asks Run to check the key at once
}

func (r *Runner) kicks() chan struct{} {
	r.kickOnce.Do(func() { r.kick = make(chan struct{}, 1) })
	return r.kick
}

// BeatNow sends the next heartbeat at once rather than at the next tick (e.g. needs_k2 just
// changed). Safe to call from any goroutine, before or during Run.
func (r *Runner) BeatNow() {
	select {
	case r.kicks() <- struct{}{}:
	default: // one is already due
	}
}

func (r *Runner) retries() chan struct{} {
	r.retryOnce.Do(func() { r.retry = make(chan struct{}, 1) })
	return r.retry
}

// RetryNow asks a Run still waiting for jarvisd to try it again at once instead of after its
// backoff (the status icon's "Retry now", for a server started after the node). Safe to call
// from any goroutine, before or during Run; once jarvisd has been reached it does nothing.
func (r *Runner) RetryNow() {
	select {
	case r.retries() <- struct{}{}:
	default: // one is already due
	}
}

// SignedOutTopic is where jarvisd tells a desktop agent it was signed out (cc signout.go). The
// message is only a nudge: Run checks its key with a heartbeat and signs out only if jarvisd
// refuses it, so a spoofed message can't sign a working node out.
func SignedOutTopic(nodeID string) string { return "jarvis/nodes/" + nodeID + "/signed-out" }

func (r *Runner) chans() {
	r.reqOnce.Do(func() {
		r.signOut = make(chan struct{}, 1)
		r.recheckCh = make(chan struct{}, 1)
	})
}

// SignOut asks a running Run to sign this node out of jarvisd (the status icon's "Sign out of
// Jarvis Automation"): it removes the node with its own key and returns ErrSignedOut. Before
// jarvisd is reached, Run returns ErrSignedOut without the server call.
func (r *Runner) SignOut() {
	r.chans()
	select {
	case r.signOut <- struct{}{}:
	default:
	}
}

// recheck asks Run for a heartbeat now (the "signed-out" nudge).
func (r *Runner) recheck() {
	r.chans()
	select {
	case r.recheckCh <- struct{}{}:
	default:
	}
}

// brokerURL maps jarvisd's mqtt[s]/ws[s] URL to paho's scheme.
func brokerURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("bad MQTT broker URL %q", raw)
	}
	port := u.Port()
	scheme := map[string]string{"mqtt": "tcp", "tcp": "tcp", "mqtts": "ssl", "ssl": "ssl", "ws": "ws", "wss": "wss"}[u.Scheme]
	if scheme == "" {
		return "", fmt.Errorf("unsupported MQTT scheme %q", u.Scheme)
	}
	if port == "" {
		port = map[string]string{"tcp": "1883", "ssl": "8883", "ws": "80", "wss": "443"}[scheme]
	}
	return fmt.Sprintf("%s://%s:%s%s", scheme, u.Hostname(), port, u.Path), nil
}

// Run blocks until ctx is cancelled. Transient failures (jarvisd restarting, network) retry
// with backoff rather than exiting, so a supervisor isn't needed for blips.
//
// jarvisd may not be up yet (a computer's agent starts at login, its server afterwards): until
// discovery answers, the waits double from a second up to this server's cap (backoffAt),
// OnWaiting says what is being waited for, and RetryNow tries again at once.
//
// Run returns ErrSignedOut when jarvisd refuses this node's key (the node was signed out or
// removed) or after SignOut; the caller drops the credentials and shows the setup page.
func (r *Runner) Run(ctx context.Context) error {
	r.chans()
	hc := &http.Client{Timeout: 15 * time.Second}
	var svcs Services
	tries := 0
	for {
		var err error
		svcs, err = Discover(ctx, hc, r.Creds.ConfigURL)
		if err == nil {
			_, e1 := svcs.Need(SvcCommandCenter)
			_, e2 := svcs.Need(SvcMQTT)
			if err = e1; err == nil {
				err = e2
			}
		}
		if err == nil {
			break
		}
		tries++
		wait := r.backoffAt(tries)
		r.Log.Warn("jarvisd not reachable yet; retrying", "err", err, "in", wait)
		if r.OnWaiting != nil {
			r.OnWaiting(r.Creds.ConfigURL, err, wait)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-r.signOut:
			r.Log.Warn("signing out without reaching jarvisd: the computer stays listed until it is removed in Add-ons")
			return ErrSignedOut
		case <-r.retries():
			r.Log.Info("asked to try jarvisd again now", "url", r.Creds.ConfigURL)
			tries = 0 // the next wait, if this try fails too, starts the schedule again
		case <-time.After(wait):
		}
	}
	r.reached.Store(true)
	defer r.reached.Store(false)
	if r.OnReached != nil {
		r.OnReached(r.Creds.ConfigURL)
	}
	ccURL, _ := svcs.Need(SvcCommandCenter)
	mqURL, _ := svcs.Need(SvcMQTT)
	cc := NewCC(ccURL, r.Creds)
	cc.Services = svcs

	// The channel is taken before each beat is built, so a change during a beat wakes the next.
	watch := func() <-chan struct{} {
		if r.Changed == nil {
			return nil // blocks forever
		}
		return r.Changed()
	}
	changed := watch()

	// An early heartbeat proves the key works (and marks the node contacted) before MQTT.
	if err := r.heartbeat(ctx, cc); err != nil {
		if Revoked(err) {
			r.Log.Warn("jarvisd refuses this node's key: signed out", "err", err)
			return ErrSignedOut
		}
		r.Log.Warn("first heartbeat failed", "err", err)
	}
	go r.pinKey(ctx, cc)
	mc, err := cc.MQTTCredentials(ctx)
	if Revoked(err) {
		r.Log.Warn("jarvisd refuses this node's key: signed out", "err", err)
		return ErrSignedOut
	}
	if err != nil {
		return fmt.Errorf("mqtt credentials: %w", err)
	}
	broker, err := brokerURL(mqURL)
	if err != nil {
		return err
	}

	d := &Dispatcher{CC: cc, Tools: r.Tools, Log: r.Log, Packages: r.Packages, AgentContext: r.AgentContext, Verbs: map[string]func(context.Context, map[string]any){}}
	for verb, h := range r.Verbs {
		d.Verbs[verb] = func(ctx context.Context, det map[string]any) { h(ctx, cc, det) }
	}
	topic := "jarvis/nodes/" + r.Creds.NodeID + "/commands"
	opts := mqtt.NewClientOptions().
		AddBroker(broker).
		SetClientID("jarvis-node-" + r.Creds.NodeID). // the broker requires exactly this id
		SetCleanSession(false).                       // QoS-1 commands queue while we're away
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetConnectRetryInterval(5 * time.Second).
		SetMaxReconnectInterval(time.Minute).
		SetKeepAlive(30 * time.Second).
		SetOrderMatters(false). // handlers run concurrently; a slow tool can't stall the client
		SetStore(&copyStore{mqtt.NewMemoryStore()})
	if mc.Username != "" {
		opts.SetUsername(mc.Username).SetPassword(mc.Password)
	}
	opts.SetOnConnectHandler(func(c mqtt.Client) {
		r.Log.Info("mqtt connected", "broker", broker, "topic", topic)
		r.mqttUp.Store(true)
		tok := c.Subscribe(topic, 1, func(_ mqtt.Client, m mqtt.Message) {
			d.Handle(ctx, m.Payload())
		})
		if tok.WaitTimeout(10*time.Second) && tok.Error() != nil {
			r.Log.Error("mqtt subscribe failed", "err", tok.Error())
		}
		for sub, h := range r.Topics {
			tok := c.Subscribe("jarvis/nodes/"+r.Creds.NodeID+"/"+sub, 1, func(_ mqtt.Client, m mqtt.Message) {
				go h(ctx, cc, m.Payload())
			})
			if tok.WaitTimeout(10*time.Second) && tok.Error() != nil {
				r.Log.Error("mqtt subscribe failed", "topic", sub, "err", tok.Error())
			}
		}
		for filter, h := range r.Absolute {
			tok := c.Subscribe(filter, 1, func(_ mqtt.Client, m mqtt.Message) {
				go h(ctx, cc, m.Topic(), m.Payload())
			})
			if tok.WaitTimeout(10*time.Second) && tok.Error() != nil {
				r.Log.Error("mqtt subscribe failed", "topic", filter, "err", tok.Error())
			}
		}
		for sub, h := range r.Requests {
			tok := c.Subscribe("jarvis/nodes/"+r.Creds.NodeID+"/"+sub, 1, func(c mqtt.Client, m mqtt.Message) {
				go func() {
					reply, body := h(ctx, m.Topic(), m.Payload())
					if reply == "" {
						return
					}
					if tok := c.Publish(reply, 1, false, body); tok.WaitTimeout(10*time.Second) && tok.Error() != nil {
						r.Log.Warn("mqtt reply failed", "topic", reply, "err", tok.Error())
					}
				}()
			})
			if tok.WaitTimeout(10*time.Second) && tok.Error() != nil {
				r.Log.Error("mqtt subscribe failed", "topic", sub, "err", tok.Error())
			}
		}
		if r.OnMQTTConnect != nil {
			go r.OnMQTTConnect(ctx, cc)
		}
		go r.pinKey(ctx, cc)
		so := c.Subscribe(SignedOutTopic(r.Creds.NodeID), 1, func(mqtt.Client, mqtt.Message) {
			r.Log.Info("jarvisd says this computer was signed out; checking the key")
			r.recheck()
		})
		if so.WaitTimeout(10*time.Second) && so.Error() != nil {
			r.Log.Error("mqtt subscribe failed", "topic", "signed-out", "err", so.Error())
		}
	})
	opts.SetConnectionLostHandler(func(_ mqtt.Client, err error) {
		r.mqttUp.Store(false)
		r.Log.Warn("mqtt connection lost; reconnecting", "err", err)
	})
	client := mqtt.NewClient(opts)
	client.Connect() // with ConnectRetry it keeps trying in the background
	defer client.Disconnect(250)
	defer r.mqttUp.Store(false)

	if r.OnConnected != nil {
		// OnConnected returns when its ctx ends, so Run ending on its own (a sign-out) must end
		// that ctx before waiting for it.
		octx, stop := context.WithCancel(ctx)
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.OnConnected(octx, cc)
		}()
		defer func() {
			stop()
			wg.Wait()
		}()
	}

	every := r.Heartbeat
	if every <= 0 {
		every = time.Minute
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-r.signOut:
			sctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := cc.SignOut(sctx)
			cancel()
			if err != nil {
				r.Log.Warn("couldn't tell jarvisd; signing out here anyway (the computer stays listed until it is removed in Add-ons)", "err", err)
			} else {
				r.Log.Info("signed out of jarvisd")
			}
			return ErrSignedOut
		case <-t.C:
		case <-changed:
		case <-r.kicks():
		case <-r.recheckCh:
		}
		changed = watch()
		if err := r.heartbeat(ctx, cc); err != nil && ctx.Err() == nil {
			if Revoked(err) {
				r.Log.Warn("jarvisd refuses this node's key: signed out", "err", err)
				return ErrSignedOut
			}
			r.Log.Warn("heartbeat failed", "err", err)
		}
	}
}

// The caps on the wait between discovery tries (it doubles from a second up to one of them).
// A server on this computer — the bundled server app, 127.0.0.1 — is often started after the
// agent, and a minute of waiting looked like a hung agent to the user (#585), so its cap is a
// few seconds; a server on the network keeps the long one.
const (
	localRetryCap  = 5 * time.Second
	remoteRetryCap = time.Minute
)

// maxBackoff is the longest Run waits between discovery tries for a server at configURL.
func maxBackoff(configURL string) time.Duration {
	if u, err := url.Parse(configURL); err == nil && u.Host != "" && isLoopbackHost(u.Host) {
		return localRetryCap
	}
	return remoteRetryCap
}

// backoffAt is the wait before the nth try at reaching jarvisd (n counts from 1): a second,
// doubling, up to this server's cap.
func (r *Runner) backoffAt(n int) time.Duration {
	if r.backoffFor != nil {
		return r.backoffFor(n)
	}
	if n < 1 {
		n = 1
	}
	return min(time.Second<<uint(min(n-1, 20)), maxBackoff(r.Creds.ConfigURL))
}

// Reached reports whether Run has reached jarvisd (discovery answered). While it is false the
// node is still waiting for its server: nothing that needs the server works yet, voice
// included, and the desktop agent's status icon says so.
func (r *Runner) Reached() bool { return r.reached.Load() }

// MQTTConnected reports whether the node holds a session with jarvisd's broker right now (the
// self-update's health check: a new version must get this far).
func (r *Runner) MQTTConnected() bool { return r.mqttUp.Load() }

// heartbeat sends one beat and hands the answer to OnBeat.
func (r *Runner) heartbeat(ctx context.Context, cc *CC) error {
	reply, err := cc.Beat(ctx, r.beat())
	if err == nil && r.OnBeat != nil {
		r.OnBeat(cc, reply)
	}
	return err
}

func (r *Runner) beat() Beat {
	b := Beat{Version: r.Version, InstallMode: r.InstallMode, NodeKind: r.NodeKind, DeviceID: r.DeviceID, Name: r.Creds.Name}
	if r.NeedsK2 != nil {
		b.NeedsK2 = r.NeedsK2()
	}
	if r.Capabilities != nil {
		b.Capabilities = r.Capabilities()
	}
	if r.Protocols != nil {
		b.Protocols = r.Protocols()
	}
	if r.Managers != nil {
		b.Managers = r.Managers()
	}
	return b
}

// copyStore hands paho a copy of each stored PUBLISH. On a reconnect paho's resume sets Dup on
// the stored packet while its outgoing worker may still be writing the same one (a publish
// made as the connection came up): a data race (CI, 2026-12-12). The copy is resume's own.
type copyStore struct{ *mqtt.MemoryStore }

func (s *copyStore) Get(key string) packets.ControlPacket {
	p := s.MemoryStore.Get(key)
	if pub, ok := p.(*packets.PublishPacket); ok {
		c := *pub
		return &c
	}
	return p
}

// pinKey registers PublicKey with jarvisd until it has answered: pinned (or the same key again),
// a different key already pinned (409: only a new enrolment changes it), or a jarvisd without
// the route (404). Anything else (offline, a 5xx) is tried again at the next connect.
func (r *Runner) pinKey(ctx context.Context, cc *CC) {
	if len(r.PublicKey) == 0 || r.keySent.Load() {
		return
	}
	err := cc.PutPublicKey(ctx, r.PublicKey)
	var he *HTTPError
	switch {
	case err == nil:
		r.Log.Info("node key registered with jarvisd")
	case errors.As(err, &he) && he.Status == http.StatusConflict:
		r.Log.Error("jarvisd has another key pinned for this node; sign this computer out and in again to replace it", "err", err)
	case errors.As(err, &he) && he.Status == http.StatusNotFound:
		r.Log.Info("this jarvisd doesn't take node keys yet", "err", err)
	default:
		r.Log.Warn("couldn't register the node key; trying again at the next connect", "err", err)
		return
	}
	r.keySent.Store(true)
}
