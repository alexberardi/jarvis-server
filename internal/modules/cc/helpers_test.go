package cc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/blob"
	"github.com/alexberardi/jarvis-server/internal/platform/db"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/module"
	"github.com/alexberardi/jarvis-server/internal/platform/queue"
	"github.com/alexberardi/jarvis-server/internal/platform/scheduler"
	"github.com/mochi-mqtt/server/v2/packets"
)

// --- fake auth module (authn.Authority + UserVerifier + NodeRegistry) ---

type fakeNode struct {
	key, household string
	name           string
	active         bool
	services       []string
}

type fakeAuth struct {
	mu    sync.Mutex
	users map[string]authn.User           // token -> user
	roles map[string]map[int64]authn.Role // household -> user -> role
	nodes map[string]*fakeNode            // node id -> node
	keys  int
	// scopes are guests' scopes, by "household/user" (authn.GuestScoper).
	scopes map[string][]string
}

func newFakeAuth() *fakeAuth {
	return &fakeAuth{users: map[string]authn.User{}, roles: map[string]map[int64]authn.Role{}, nodes: map[string]*fakeNode{}}
}

// addUser registers a user with a role in a household; the token is "tok-<id>".
func (a *fakeAuth) addUser(id int64, household string, role authn.Role) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	tok := fmt.Sprintf("tok-%d", id)
	a.users[tok] = authn.User{ID: id, Email: fmt.Sprintf("user%d@example.com", id), HouseholdID: household}
	if household != "" {
		if a.roles[household] == nil {
			a.roles[household] = map[int64]authn.Role{}
		}
		a.roles[household][id] = role
	}
	return tok
}

func (a *fakeAuth) VerifyUser(_ context.Context, token string) (authn.User, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if token == "expired" {
		return authn.User{}, authn.ErrExpired
	}
	if token == "must-change" {
		return authn.User{}, authn.ErrPasswordChangeRequired
	}
	u, ok := a.users[token]
	if !ok {
		return authn.User{}, authn.ErrInvalid
	}
	return u, nil
}

func (a *fakeAuth) ValidateNode(_ context.Context, id, key, svc string) (authn.NodeValidation, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	n, ok := a.nodes[id]
	switch {
	case !ok:
		return authn.NodeValidation{Reason: "Node not found"}, nil
	case !n.active:
		return authn.NodeValidation{Reason: "Node is inactive"}, nil
	case n.key != key:
		return authn.NodeValidation{Reason: "Invalid node credentials"}, nil
	}
	for _, s := range n.services {
		if s == svc {
			var members []int64
			for uid := range a.roles[n.household] {
				members = append(members, uid)
			}
			sort.Slice(members, func(i, j int) bool { return members[i] < members[j] })
			return authn.NodeValidation{Valid: true, Node: authn.Node{ID: id, HouseholdID: n.household}, HouseholdMemberIDs: members}, nil
		}
	}
	return authn.NodeValidation{Reason: fmt.Sprintf("Node is not authorized to access service '%s'", svc)}, nil
}

func (a *fakeAuth) ValidateApp(context.Context, string, string) (authn.App, bool, error) {
	return authn.App{}, false, nil
}

func (a *fakeAuth) HouseholdRole(_ context.Context, uid int64, hh string) (authn.Role, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, ok := a.roles[hh][uid]
	return r, ok, nil
}

// GuestScopes is authn.GuestScoper: a guest's scopes as setGuestScopes left them.
func (a *fakeAuth) GuestScopes(_ context.Context, uid int64, hh string) ([]string, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.scopes[fmt.Sprintf("%s/%d", hh, uid)], a.roles[hh][uid] == authn.RoleGuest, nil
}

func (a *fakeAuth) setGuestScopes(uid int64, hh string, scopes ...string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.scopes == nil {
		a.scopes = map[string][]string{}
	}
	a.scopes[fmt.Sprintf("%s/%d", hh, uid)] = scopes
}

// Memberships is authn.MembershipLister: the user's households in id order, named after their id.
func (a *fakeAuth) Memberships(_ context.Context, uid int64) ([]authn.Membership, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []authn.Membership
	for hh, users := range a.roles {
		if r, ok := users[uid]; ok {
			out = append(out, authn.Membership{HouseholdID: hh, Name: "Household " + hh, Role: r})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].HouseholdID < out[j].HouseholdID })
	return out, nil
}

type statusError struct {
	status int
	msg    string
}

func (e *statusError) Error() string   { return e.msg }
func (e *statusError) StatusCode() int { return e.status }

func (a *fakeAuth) RegisterNode(_ context.Context, id, hh, name string, services []string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.nodes[id]; ok {
		return "", &statusError{400, "node_id already exists"}
	}
	if hh == "missing-household" {
		return "", &statusError{404, "Household not found"}
	}
	a.keys++
	key := fmt.Sprintf("key-%d", a.keys)
	a.nodes[id] = &fakeNode{key: key, household: hh, name: name, active: true, services: services}
	return key, nil
}

func (a *fakeAuth) NodeNames(_ context.Context, ids []string) (map[string]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string]string{}
	for _, id := range ids {
		if n, ok := a.nodes[id]; ok {
			out[id] = n.name
		}
	}
	return out, nil
}

func (a *fakeAuth) RenameNode(_ context.Context, id, name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if n, ok := a.nodes[id]; ok && n.active {
		n.name = name
	}
	return nil
}

func (a *fakeAuth) DeactivateNode(_ context.Context, id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if n, ok := a.nodes[id]; ok {
		n.active = false
	}
	return nil
}

func (a *fakeAuth) active(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	n, ok := a.nodes[id]
	return ok && n.active
}

// --- environment ---

const testAdminKey = "admin-secret"

type env struct {
	t    *testing.T
	m    *Module
	auth *fakeAuth
	srv  *httptest.Server
	d    *db.DB
	now  time.Time
	nmu  sync.Mutex
}

func (e *env) clock() time.Time {
	e.nmu.Lock()
	defer e.nmu.Unlock()
	return e.now
}

func (e *env) advance(d time.Duration) {
	e.nmu.Lock()
	defer e.nmu.Unlock()
	e.now = e.now.Add(d)
}

type envOpts struct {
	dbPath string
	auth   *fakeAuth
	noMQTT bool
	github string
	// configure runs on the module before Register (voice dependencies, fakes).
	configure func(m *Module)
}

// envExtra is what a test asks of the env it is about to build, through wrappers that don't
// take envOpts (newVoiceEnv, newChatEnv): register it before building.
type envExtra struct {
	log   io.Writer // the module's log (default: discarded)
	queue bool      // a started job queue in the module's deps
	// noBlobs leaves the module without a blob store (by default it has one in a temp dir).
	noBlobs bool
}

var envExtras sync.Map // *testing.T -> envExtra

func withEnvExtra(t *testing.T, x envExtra) {
	envExtras.Store(t, x)
	t.Cleanup(func() { envExtras.Delete(t) })
}

// migrateEnvDB runs the migrations of the tables a test env uses: cc's and the platform's,
// as in jarvisd (purges touch triggers and jobs).
func migrateEnvDB(ctx context.Context, d *db.DB) error {
	if err := db.Migrate(ctx, d, "cc", Migrations()); err != nil {
		return err
	}
	if err := db.Migrate(ctx, d, queue.MigrationModule, queue.Migrations()); err != nil {
		return err
	}
	return db.Migrate(ctx, d, scheduler.MigrationModule, scheduler.Migrations())
}

// migratedDB is a freshly migrated database file, built once per test binary: migrating is
// most of an env's setup under -race (about 0.5 s of 0.6 s), and the package's race run
// neared go test's 10-minute limit in CI, so each new env starts from a copy of it.
var migratedDB = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "cc-envdb-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(dir, "migrate.db"))
	if err != nil {
		return nil, err
	}
	defer d.Close()
	if err := migrateEnvDB(ctx, d); err != nil {
		return nil, err
	}
	out := filepath.Join(dir, "template.db")
	if _, err := d.Write.ExecContext(ctx, `VACUUM INTO ?`, out); err != nil {
		return nil, err
	}
	return os.ReadFile(out)
})

func newEnv(t *testing.T, o ...envOpts) *env {
	t.Helper()
	var opt envOpts
	if len(o) > 0 {
		opt = o[0]
	}
	if opt.dbPath == "" {
		opt.dbPath = filepath.Join(t.TempDir(), "jarvis.db")
	}
	if opt.auth == nil {
		opt.auth = newFakeAuth()
	}
	ctx := context.Background()
	if _, err := os.Stat(opt.dbPath); errors.Is(err, fs.ErrNotExist) {
		b, err := migratedDB()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(opt.dbPath, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d, err := db.Open(ctx, opt.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := migrateEnvDB(ctx, d); err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, auth: opt.auth, d: d, now: time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)}
	m := &Module{
		Auth: opt.auth, Users: opt.auth, Nodes: opt.auth, AdminKey: testAdminKey,
		MQTT:      MQTTOptions{TCPAddr: "127.0.0.1:0", Disabled: opt.noMQTT},
		GitHubAPI: opt.github,
	}
	m.now = e.clock
	if opt.configure != nil {
		opt.configure(m)
	}
	var extra envExtra
	if x, ok := envExtras.Load(t); ok {
		extra = x.(envExtra)
	}
	logW := io.Writer(io.Discard)
	if extra.log != nil {
		logW = extra.log
	}
	log := slog.New(slog.NewTextHandler(logW, nil))
	mux := http.NewServeMux()
	deps := module.Deps{DB: d, Log: log}
	if !extra.noBlobs {
		fs, err := blob.NewFS(t.TempDir(), log)
		if err != nil {
			t.Fatal(err)
		}
		deps.Blobs = fs
	}
	if extra.queue {
		deps.Queue = queue.New(d, log)
		deps.Queue.PollInterval = 20 * time.Millisecond
	}
	m.Register(mux, deps)
	sctx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	if err := m.Start(sctx); err != nil {
		t.Fatal(err)
	}
	if deps.Queue != nil {
		deps.Queue.Start(sctx)
		t.Cleanup(func() { cancel(); deps.Queue.Wait() })
	}
	if m.broker != nil {
		t.Cleanup(func() { _ = m.broker.Close() })
	}
	e.m = m
	e.srv = httptest.NewServer(httpx.Middleware(log, "command-center", mux))
	t.Cleanup(e.srv.Close)
	return e
}

type resp struct {
	t      *testing.T
	status int
	header http.Header
	body   []byte
}

func (r *resp) json() map[string]any {
	r.t.Helper()
	var v map[string]any
	if err := json.Unmarshal(r.body, &v); err != nil {
		r.t.Fatalf("not a JSON object (%d): %s", r.status, r.body)
	}
	return v
}

func (r *resp) list() []any {
	r.t.Helper()
	var v []any
	if err := json.Unmarshal(r.body, &v); err != nil {
		r.t.Fatalf("not a JSON array (%d): %s", r.status, r.body)
	}
	return v
}

func (r *resp) want(status int) *resp {
	r.t.Helper()
	if r.status != status {
		r.t.Fatalf("status %d, want %d: %s", r.status, status, r.body)
	}
	return r
}

func (r *resp) detail(status int, d string) {
	r.t.Helper()
	r.want(status)
	if got := r.json()["detail"]; got != d {
		r.t.Fatalf("detail %v, want %q", got, d)
	}
}

type hdr map[string]string

func bearer(tok string) hdr { return hdr{"Authorization": "Bearer " + tok} }
func adminH() hdr           { return hdr{"X-API-Key": testAdminKey} }

func (e *env) do(method, path string, body any, h hdr) *resp {
	e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		raw, _ := json.Marshal(b)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	for k, v := range h {
		req.Header.Set(k, v)
	}
	if v := h["Host"]; v != "" {
		req.Host = v // Header.Set("Host") alone is ignored by the client
	}
	res, err := testClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return &resp{t: e.t, status: res.StatusCode, header: res.Header, body: b}
}

// testClient is the tests' HTTP client: a hung handler fails in seconds under the test's name,
// not at the package timeout under none.
var testClient = &http.Client{Timeout: 30 * time.Second}

// testNode is a node created through the admin route.
type testNode struct{ id, key string }

func (n testNode) h() hdr { return hdr{"X-API-Key": n.id + ":" + n.key} }

func (e *env) createNode(id, household string) testNode {
	e.t.Helper()
	r := e.do("POST", "/api/v0/admin/nodes", map[string]any{"node_id": id, "household_id": household, "room": "kitchen"}, adminH()).want(200).json()
	return testNode{id: id, key: r["node_key"].(string)}
}

// --- MQTT test client (mochi's packet codec over a raw TCP connection) ---

type mqttClient struct {
	t      *testing.T
	conn   net.Conn
	in     chan packets.Packet
	wmu    sync.Mutex
	nextID uint16
}

// dialMQTT connects; it returns the CONNACK reason code.
func (e *env) dialMQTT(clientID, user, pass string) (*mqttClient, byte) {
	e.t.Helper()
	conn, err := net.Dial("tcp", e.m.broker.TCPAddr())
	if err != nil {
		e.t.Fatal(err)
	}
	c := &mqttClient{t: e.t, conn: conn, in: make(chan packets.Packet, 64)}
	e.t.Cleanup(func() { _ = conn.Close() })
	go c.readLoop()
	c.send(packets.Packet{FixedHeader: packets.FixedHeader{Type: packets.Connect}, Connect: packets.ConnectParams{
		ProtocolName: []byte("MQTT"), Clean: true, Keepalive: 60, ClientIdentifier: clientID,
		UsernameFlag: user != "", Username: []byte(user), PasswordFlag: pass != "", Password: []byte(pass),
	}})
	ack := c.expect(packets.Connack)
	return c, ack.ReasonCode
}

// dialNode connects as a node with the credential /node/mqtt-credentials hands out.
func (e *env) dialNode(n testNode) *mqttClient {
	e.t.Helper()
	cr := e.do("GET", "/api/v0/node/mqtt-credentials", nil, n.h()).want(200).json()
	c, code := e.dialMQTT("jarvis-node-"+n.id, cr["username"].(string), cr["password"].(string))
	if code != 0 {
		e.t.Fatalf("CONNACK %d", code)
	}
	return c
}

func (c *mqttClient) readLoop() {
	defer close(c.in)
	r := bufio.NewReader(c.conn)
	for {
		hb, err := r.ReadByte()
		if err != nil {
			return
		}
		var pk packets.Packet
		if pk.FixedHeader.Decode(hb) != nil {
			return
		}
		if pk.FixedHeader.Remaining, _, err = packets.DecodeLength(r); err != nil {
			return
		}
		buf := make([]byte, pk.FixedHeader.Remaining)
		if _, err := io.ReadFull(r, buf); err != nil {
			return
		}
		pk.ProtocolVersion = 4
		switch pk.FixedHeader.Type {
		case packets.Connack:
			err = pk.ConnackDecode(buf)
		case packets.Suback:
			err = pk.SubackDecode(buf)
		case packets.Puback:
			err = pk.PubackDecode(buf)
		case packets.Publish:
			if err = pk.PublishDecode(buf); err == nil && pk.FixedHeader.Qos == 1 {
				c.send(packets.Packet{FixedHeader: packets.FixedHeader{Type: packets.Puback}, PacketID: pk.PacketID})
			}
		}
		if err != nil {
			return
		}
		c.in <- pk
	}
}

func (c *mqttClient) send(pk packets.Packet) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	pk.ProtocolVersion = 4
	var buf bytes.Buffer
	var err error
	switch pk.FixedHeader.Type {
	case packets.Connect:
		err = pk.ConnectEncode(&buf)
	case packets.Subscribe:
		err = pk.SubscribeEncode(&buf)
	case packets.Publish:
		err = pk.PublishEncode(&buf)
	case packets.Puback:
		err = pk.PubackEncode(&buf)
	}
	if err != nil {
		c.t.Errorf("encode: %v", err)
		return
	}
	_, _ = c.conn.Write(buf.Bytes())
}

func (c *mqttClient) id() uint16 {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.nextID++
	return c.nextID
}

func (c *mqttClient) expect(typ byte) packets.Packet {
	c.t.Helper()
	select {
	case pk, ok := <-c.in:
		if !ok {
			c.t.Fatalf("connection closed waiting for packet type %d", typ)
		}
		if pk.FixedHeader.Type != typ {
			c.t.Fatalf("got packet type %d, want %d", pk.FixedHeader.Type, typ)
		}
		return pk
	case <-time.After(5 * time.Second):
		c.t.Fatalf("timed out waiting for packet type %d", typ)
	}
	return packets.Packet{}
}

// subscribe returns the SUBACK reason code (0x80 = refused).
func (c *mqttClient) subscribe(filter string) byte {
	c.t.Helper()
	id := c.id()
	c.send(packets.Packet{FixedHeader: packets.FixedHeader{Type: packets.Subscribe, Qos: 1}, PacketID: id,
		Filters: packets.Subscriptions{{Filter: filter, Qos: 1}}})
	ack := c.expect(packets.Suback)
	return ack.ReasonCodes[0]
}

func (c *mqttClient) publish(topic string, payload []byte) {
	c.send(packets.Packet{FixedHeader: packets.FixedHeader{Type: packets.Publish, Qos: 1}, TopicName: topic, Payload: payload, PacketID: c.id()})
}

// next returns the next PUBLISH (skipping PUBACKs).
func (c *mqttClient) next() packets.Packet {
	c.t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case pk, ok := <-c.in:
			if !ok {
				c.t.Fatal("connection closed")
			}
			if pk.FixedHeader.Type == packets.Publish {
				return pk
			}
		case <-deadline:
			c.t.Fatal("no PUBLISH within 5 s")
		}
	}
}

// expectClosed waits for the broker to drop c's connection.
func (c *mqttClient) expectClosed() {
	c.t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-c.in:
			if !ok {
				return
			}
		case <-deadline:
			c.t.Fatal("connection not closed within 5 s")
		}
	}
}

// quiet asserts node nodeID's client c has nothing queued: a marker the broker publishes now
// is the next PUBLISH it gets. Call it once whatever might have published has returned (the
// HTTP handlers publish before responding); one publisher's messages arrive in order.
func (e *env) quiet(c *mqttClient, nodeID string) {
	c.t.Helper()
	topic := "jarvis/nodes/" + nodeID + "/test-marker"
	if err := e.m.broker.Publish(topic, []byte("marker"), 1, false); err != nil {
		c.t.Fatal(err)
	}
	if pk := c.next(); pk.TopicName != topic {
		c.t.Fatalf("unexpected publish on %s: %s", pk.TopicName, pk.Payload)
	}
}

// command decodes a commands-topic payload's single entry.
func command(t *testing.T, pk packets.Packet) (string, map[string]any) {
	t.Helper()
	var arr []struct {
		Command string         `json:"command"`
		Details map[string]any `json:"details"`
	}
	if err := json.Unmarshal(pk.Payload, &arr); err != nil || len(arr) != 1 {
		t.Fatalf("commands payload %s: %v", pk.Payload, err)
	}
	return arr[0].Command, arr[0].Details
}

func payload(t *testing.T, pk packets.Packet) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(pk.Payload, &v); err != nil {
		t.Fatalf("payload %s: %v", pk.Payload, err)
	}
	return v
}
