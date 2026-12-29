package cc

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Packages and command data (docs/cc/12-packages-and-command-data.md). CC is a broker and
// record-keeper here, never the executor: the node installs, uninstalls, reverts and stores
// command data; CC keeps request rows and relays round trips.
//
// Package install / uninstall / revert share cc_package_install_requests (no action column,
// D48) and the one verify route (the frozen node verifies all three through
// /package-install/{rid}/verify). Forge test install (testinstall.go) reuses the same state
// machine over its own table.

// Request lifetimes (D39): a 5-minute pickup deadline until the node verifies, then
// verify + 15 min; each `restarting` result adds 120 s to the current expiry.
const (
	pkgPickupTTL       = 5 * time.Minute
	pkgVerifiedTTL     = 15 * time.Minute
	pkgRestartExtend   = 120 * time.Second
	pkgRequestRetained = 30 * 24 * time.Hour // D40 12.Q7: request rows are swept after 30 days
)

const (
	// settingPantryStores is the household's Pantry stores, in preference order (decision
	// 2026-11-11-several-pantries): a JSON list of {id, url, name}; the first is the default.
	settingPantryStores = "pantry.stores"
	// legacyPantryBaseURL is the single-URL setting pantry.stores replaced; convertPantryBaseURL
	// moves its rows at start.
	legacyPantryBaseURL  = "pantry.base_url"
	defaultPantryBaseURL = "https://pantry-api.jarvisautomation.io"
	// defaultPantryStoreID is the public Pantry's id in the default list: fixed, so an install
	// recorded against the default keeps resolving after the list is first saved.
	defaultPantryStoreID   = "6f1d3c2a-8b4e-4f7a-9c5d-2e8a1b0f4d6c"
	defaultPantryStoreName = "Public Pantry"
	pantryStoreNameMax     = 64
	pantryStoresMax        = 16
	// settingPantryEnabled is the household's privacy switch for the Pantry (default off).
	settingPantryEnabled = "pantry.enabled"
	// settingPantryDefaultBundle is the household's default bundle: the packages the admin Store
	// offers to install together on a node (decision 2026-10-30-admin-store-page).
	settingPantryDefaultBundle = "pantry.default_bundle"
)

// pantryBundle is the default bundle's value: Pantry package names, comma-separated, or "";
// at most pantryBundleMax bytes.
var pantryBundle = regexp.MustCompile(`^([a-z0-9][a-z0-9_-]*(,[a-z0-9][a-z0-9_-]*)*)?$`)

const pantryBundleMax = 4 << 10

// pantryDisabledDetail is the 403 a household with the Pantry off gets from the routes that
// would cause Pantry traffic (package install, Forge test install).
const pantryDisabledDetail = "The Pantry package store is turned off for this household. " +
	"A household admin can turn it on in the household's privacy settings."

// packageDefinitions: D39 (12.Q8). The Pantry a household installs from; it must be reachable
// from the node, not just from jarvisd.
func packageDefinitions() []settings.Definition {
	return []settings.Definition{
		{Key: settingPantryStores, Category: "pantry", Screen: settings.ScreenPrivacy, Type: settings.JSON,
			Default:   []any{map[string]any{"id": defaultPantryStoreID, "url": defaultPantryBaseURL, "name": defaultPantryStoreName}},
			Normalize: newPantryStoreIDs,
			Validate:  validatePantryStores,
			// The superuser Settings page edits each household's list; household admins can't
			// (several pantries, slice 3: the household settings route serves it read-only).
			Household: true,
			Description: "The Pantry package stores, in preference order: a list of {id, url, name}; leave id out " +
				"of a new store and jarvisd makes one, which installs then keep across URL or name edits. The first is " +
				"the default for anything that doesn't pick one. Every node must be able to reach every URL, " +
				"because nodes download from the store directly. Pantry on with an empty list is a config error."},
		{Key: settingPantryEnabled, Category: "pantry", Screen: settings.ScreenPrivacy, Type: settings.Bool, Default: false,
			Description: "The household may use the Pantry package store. When on, the app, nodes and jarvisd " +
				"contact the Pantry (pantry.stores) to browse, download and verify packages. Default OFF: " +
				"package installs and Forge test installs are refused (403, code pantry_disabled) until a " +
				"household admin turns it on; uninstalling what's already installed keeps working."},
		{Key: settingPantryDefaultBundle, Category: "pantry", Screen: settings.ScreenPrivacy, Type: settings.String, Default: "",
			Description: "The household's default bundle of Pantry packages, comma-separated package names. The " +
				"admin Store offers them together for a node; nothing is installed automatically.",
			Validate: func(v any) error {
				if s, _ := v.(string); len(s) > pantryBundleMax || !pantryBundle.MatchString(s) {
					return errors.New("use Pantry package names separated by commas, such as get_weather_meteo,get_news")
				}
				return nil
			}},
	}
}

// pantryEnabled reports whether the household has the Pantry on (pantry.enabled).
func (m *Module) pantryEnabled(ctx context.Context, householdID string) bool {
	return m.settings != nil && m.settings.Bool(ctx, settingPantryEnabled, settings.Scope{HouseholdID: householdID})
}

// requirePantry writes the pantry_disabled 403 and returns false when the household has the
// Pantry off. Callers run it after the auth and household checks, so only a member learns it.
func (m *Module) requirePantry(w http.ResponseWriter, r *http.Request, householdID string) bool {
	if m.pantryEnabled(r.Context(), householdID) {
		return true
	}
	detailCode(w, http.StatusForbidden, pantryDisabledDetail, "pantry_disabled")
	return false
}

// PantryStore is one entry of pantry.stores. ID is the store's identity: installs record it,
// and editing the entry's URL or name keeps it.
type PantryStore struct {
	ID   string `json:"id"`
	URL  string `json:"url"`
	Name string `json:"name"`
}

// Codes for the Pantry store refusals a client tells apart.
const (
	// noPantryStoreCode marks a household with the Pantry on and no store configured.
	noPantryStoreCode = "pantry_no_store"
	// pantryStoreUnknownCode: a picked store id that isn't in the household's list (decision 14).
	pantryStoreUnknownCode = "pantry_store_unknown"
	// pantryStoreConflictCode: the package is already installed from another store (decision 8).
	pantryStoreConflictCode = "pantry_store_conflict"
	// pantryStoreRemovedCode: the package's store was removed from the list, so it has no
	// updates (decisions 5, 11).
	pantryStoreRemovedCode = "pantry_store_removed"
	// daemonHostConflictCode: the package has a daemon that already runs on another node of
	// the household (docs/CHANNELS.md, D3).
	daemonHostConflictCode = "daemon_host_conflict"
)

// pantryErr is a Pantry store refusal: writeErr answers it with its code.
type pantryErr struct {
	status       int
	detail, code string
}

func (e *pantryErr) Error() string { return e.detail }

// errNoPantryStore: the Pantry is on but pantry.stores is empty, an invalid config that every
// Pantry action reports rather than falling back to the public Pantry.
var errNoPantryStore = &pantryErr{http.StatusServiceUnavailable, noPantryStoreDetail, noPantryStoreCode}

var errPantryStoreUnknown = &pantryErr{http.StatusUnprocessableEntity,
	"That Pantry store isn't in this household's list", pantryStoreUnknownCode}

const noPantryStoreDetail = "No Pantry store is configured. An admin can add one in Settings, under pantry.stores."

var pantryStoreID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// newPantryStoreIDs gives each entry with no id a fresh one: the server makes a store's id
// (decision 1), so a client adding a store leaves it out. Anything else is left to validation.
func newPantryStoreIDs(v any) any {
	list, ok := v.([]any)
	if !ok {
		return v
	}
	out := make([]any, len(list))
	for i, e := range list {
		m, ok := e.(map[string]any)
		if id, has := m["id"]; ok && (!has || id == nil || id == "") {
			c := make(map[string]any, len(m)+1)
			for k, x := range m {
				c[k] = x
			}
			c["id"] = uuid4()
			e = c
		}
		out[i] = e
	}
	return out
}

// parsePantryStores decodes a pantry.stores value (as settings coerces JSON).
func parsePantryStores(v any) ([]PantryStore, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out []PantryStore
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, errors.New("use a list of stores, each {id, url, name}")
	}
	return out, nil
}

func validatePantryStores(v any) error {
	stores, err := parsePantryStores(v)
	if err != nil {
		return err
	}
	if len(stores) > pantryStoresMax {
		return fmt.Errorf("at most %d stores", pantryStoresMax)
	}
	seen := map[string]bool{}
	for _, st := range stores {
		if !pantryStoreID.MatchString(st.ID) || seen[st.ID] {
			return fmt.Errorf("store %q needs its own id", st.Name)
		}
		seen[st.ID] = true
		if n := strings.TrimSpace(st.Name); n == "" || len([]rune(n)) > pantryStoreNameMax {
			return fmt.Errorf("each store needs a name of at most %d characters", pantryStoreNameMax)
		}
		if u, err := url.Parse(st.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
			u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("store %q needs an http or https URL, such as http://10.0.0.5:7721", st.Name)
		}
	}
	return nil
}

// PantryStores is the household's stores in preference order; empty when none are configured.
func (m *Module) PantryStores(ctx context.Context, householdID string) []PantryStore {
	if m.settings == nil {
		return nil
	}
	v, err := m.settings.Get(ctx, settingPantryStores, settings.Scope{HouseholdID: householdID})
	if err != nil {
		m.deps.Log.Error("cc: pantry.stores read failed", "err", err)
		return nil
	}
	stores, err := parsePantryStores(v.Value)
	if err != nil {
		m.deps.Log.Error("cc: pantry.stores is malformed", "household_id", householdID, "err", err)
		return nil
	}
	return stores
}

// pantryRefused writes a *pantryErr with its code and reports whether err was one.
func pantryRefused(w http.ResponseWriter, err error) bool {
	var pe *pantryErr
	if !errors.As(err, &pe) {
		return false
	}
	detailCode(w, pe.status, pe.detail, pe.code)
	return true
}

// base is the store's URL without a trailing slash, for appending paths.
func (s PantryStore) base() string { return strings.TrimRight(s.URL, "/") }

// pantryStore is the household's store with this id, or its default, the first, when id is ""
// (decision 2). The server only ever talks to a store in the household's list (decision 14):
// another id is errPantryStoreUnknown, and an empty list errNoPantryStore.
func (m *Module) pantryStore(ctx context.Context, householdID, id string) (PantryStore, error) {
	stores := m.PantryStores(ctx, householdID)
	if len(stores) == 0 {
		return PantryStore{}, errNoPantryStore
	}
	if id == "" {
		return stores[0], nil
	}
	for _, s := range stores {
		if s.ID == id {
			return s, nil
		}
	}
	return PantryStore{}, errPantryStoreUnknown
}

// pantryURL is the household's default store's base URL (D39, D48), or errNoPantryStore.
func (m *Module) pantryURL(ctx context.Context, householdID string) (string, error) {
	s, err := m.pantryStore(ctx, householdID, "")
	return s.base(), err
}

// installStore is the store an install of name on the node comes from (decisions 5, 8, 11): the
// one it is installed from, so an update goes back there; else the picked one; else the default.
// A pick that differs from where it is installed is refused naming that store, and a package
// whose store was removed has no updates until it is uninstalled.
func (m *Module) installStore(ctx context.Context, householdID, nodeID, name, picked string) (PantryStore, error) {
	if picked != "" {
		if _, err := m.pantryStore(ctx, householdID, picked); err != nil {
			return PantryStore{}, err
		}
	}
	var recorded string
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT pantry_store_id FROM cc_node_package_stores
		WHERE node_id = ? AND command_name = ?`, nodeID, name).Scan(&recorded)
	switch {
	case errors.Is(err, sql.ErrNoRows): // not installed, or installed before stores were recorded
		return m.pantryStore(ctx, householdID, picked)
	case err != nil:
		return PantryStore{}, err
	}
	from, err := m.pantryStore(ctx, householdID, recorded)
	switch {
	case errors.Is(err, errPantryStoreUnknown):
		return PantryStore{}, &pantryErr{http.StatusConflict, name + " came from a Pantry store that is no longer in " +
			"this household's list, so it has no updates. Uninstall it, then install it from another store.", pantryStoreRemovedCode}
	case err != nil:
		return PantryStore{}, err
	case picked != "" && picked != recorded:
		return PantryStore{}, &pantryErr{http.StatusConflict, name + " is already installed from " + from.Name +
			". Uninstall it first to install it from another store.", pantryStoreConflictCode}
	}
	return from, nil
}

// daemonElsewhere refuses an install of a package whose daemon already runs on another active
// node of the household: a daemon holds one connection (a chat bot's), and two would both
// answer. jarvisd learns that a package has a daemon from the first install's result, so two
// first installs started together are not caught.
func (m *Module) daemonElsewhere(ctx context.Context, householdID, nodeID, name string) error {
	var host string
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(n.room, ''), n.node_id)
		FROM cc_node_package_stores s JOIN cc_nodes n ON n.node_id = s.node_id
		WHERE s.command_name = ? AND s.has_daemon = 1 AND s.node_id != ? AND n.household_id = ? AND n.is_active = 1
		ORDER BY s.installed_at LIMIT 1`, name, nodeID, householdID).Scan(&host)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return err
	}
	return &pantryErr{http.StatusConflict, name + " keeps a connection open, so it runs on one node, and it is already on " +
		host + ". Uninstall it there to move it here.", daemonHostConflictCode}
}

// hasDaemon reports whether a node's install result names daemons (its details' "daemons").
func hasDaemon(results sql.NullString) bool {
	var d struct {
		Daemons []string `json:"daemons"`
	}
	return results.Valid && json.Unmarshal([]byte(results.String), &d) == nil && len(d.Daemons) > 0
}

// recordPackageStore keeps where a node's package came from when its install or uninstall
// completes, in the transaction that completes it.
func recordPackageStore(ctx context.Context, tx *sql.Tx, op pkgOp, p *pkgRequest) error {
	if p.status != pkgCompleted {
		return nil
	}
	switch {
	case op == opInstall && p.storeID.Valid:
		_, err := tx.ExecContext(ctx, `INSERT INTO cc_node_package_stores (node_id, command_name, pantry_store_id,
			installed_at, has_daemon) VALUES (?, ?, ?, ?, ?) ON CONFLICT (node_id, command_name) DO UPDATE SET
			pantry_store_id = excluded.pantry_store_id, installed_at = excluded.installed_at,
			has_daemon = excluded.has_daemon`,
			p.nodeID, p.commandName, p.storeID.String, p.completedAt.String, hasDaemon(p.resultsJSON))
		return err
	case op == opUninstall:
		// Its settings go with it (item 244): the node's sealed snapshots are whole-node copies
		// that can't be trimmed to one package, so they all go; the apps ask the agent for a fresh one.
		if _, err := tx.ExecContext(ctx, `DELETE FROM cc_settings_snapshots WHERE node_id = ?`, p.nodeID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM cc_settings_requests WHERE node_id = ? AND status = 'fulfilled'`, p.nodeID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM cc_addon_checks WHERE node_id = ? AND package = ?`, p.nodeID, p.commandName); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM cc_node_package_stores WHERE node_id = ? AND command_name = ?`,
			p.nodeID, p.commandName)
		return err
	}
	return nil
}

// convertPantryBaseURL moves the retired pantry.base_url, at every scope, to a one-entry
// pantry.stores named after its host, with a fresh id.
func (m *Module) convertPantryBaseURL(ctx context.Context) error {
	return m.settings.Convert(ctx, legacyPantryBaseURL, settingPantryStores, func(raw string) (any, error) {
		raw = strings.TrimSpace(raw)
		if validatePantryStores([]any{map[string]any{"id": defaultPantryStoreID, "url": raw, "name": "x"}}) != nil {
			// Never silently swap in the public Pantry: no store makes the household's Pantry
			// actions say so until an admin fixes the list.
			m.deps.Log.Warn("cc: pantry.base_url is not a usable URL; pantry.stores starts empty", "was", raw)
			return []any{}, nil
		}
		id := uuid4()
		if raw == defaultPantryBaseURL {
			id = defaultPantryStoreID
		}
		name := defaultPantryStoreName
		if u, err := url.Parse(raw); err == nil && u.Host != "" && raw != defaultPantryBaseURL {
			name = u.Host
		}
		return []any{map[string]any{"id": id, "url": raw, "name": name}}, nil
	})
}

// notForComputersCode marks an install a computer can't run; the app leaves computers out of
// the Store's node picker for such a package, so it sees this only from an old app.
const notForComputersCode = "not_for_computers"

// Codes of a refused install on a computer (loop item #101).
const (
	pantryUnavailableCode = "pantry_unavailable" // 503: Pantry can't be reached or answers nonsense
	packageNotFoundCode   = "package_not_found"  // Pantry doesn't know the package or has no repo for it
	repoMismatchCode      = "repo_mismatch"      // the caller's repo isn't the one Pantry lists
	versionNotFoundCode   = "version_not_found"  // the git_tag isn't one Pantry lists, nor a commit
)

// errPantryNoPackage is Pantry's 404 for a package.
var errPantryNoPackage = errors.New("pantry: no such package")

// pantryCommand is the part of Pantry's GET /v1/commands/{name} that cc reads. It is
// side-effect-free, unlike /download, which counts an install and is rate-limited
// (decision 2026-10-15-store-hides-pi-only-packages).
type pantryCommand struct {
	CommandName   string   `json:"command_name"`
	DisplayName   string   `json:"display_name"`
	GithubRepoURL string   `json:"github_repo_url"`
	Targets       []string `json:"targets"`
	AptPackages   []any    `json:"apt_packages"`
}

// pantryGet decodes the store at base (PantryStore.base) at path into v: errPantryNoPackage on a
// 404, any other failure (unreachable, another status, not JSON) as an error.
func (m *Module) pantryGet(ctx context.Context, base, path string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, pantryDraftTimeout)
	defer cancel()
	u := base + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := m.pantryHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return errPantryNoPackage
	default:
		return fmt.Errorf("pantry: %s: status %d", u, resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(v); err != nil {
		return fmt.Errorf("pantry: %s: %w", u, err)
	}
	return nil
}

// piOnlyReason says why a desktop agent can't run the package, or "": targets that leave out
// "desktop", or apt packages, which only a Pi installs (decision
// 2026-10-15-store-hides-pi-only-packages). A package without targets is allowed (decision
// 2026-10-15-pantry-packages-on-desktop-agents). The detail is the latest version's, so an
// install pinned to an older git_tag is judged by the latest one: Pantry has no
// side-effect-free per-version manifest (see the decision's Limitation). The agent checks the
// manifest it downloads too (packages.Manifest.CheckDesktop).
func (d *pantryCommand) piOnlyReason(name string) string {
	label := cmp.Or(d.DisplayName, d.CommandName, name)
	switch {
	case len(d.Targets) > 0 && !slices.Contains(d.Targets, "desktop"):
		return label + " is made for Pi nodes, not computers"
	case len(d.AptPackages) > 0:
		return label + " needs system packages that only a Pi node installs"
	}
	return ""
}

// sameRepo compares repository URLs as spelt by people: case, spaces, a trailing slash and
// ".git" don't matter.
func sameRepo(a, b string) bool {
	norm := func(s string) string {
		s = strings.TrimRight(strings.ToLower(strings.TrimSpace(s)), "/")
		return strings.TrimRight(strings.TrimSuffix(s, ".git"), "/")
	}
	return norm(a) == norm(b)
}

// isCommitSHA: a full 40-hex git commit id.
func isCommitSHA(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range strings.ToLower(s) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// pinDesktopInstall is the Pantry check for an install on a computer, which runs the package
// as its signed-in member (loop item #101, decision 2026-10-17-desktop-installs-pinned-to-pantry).
// It fails closed: the repository is Pantry's (the caller's must name the same one), the
// version is a git_tag Pantry lists for the package, a full commit id (what the app sends,
// from Pantry's /download), or else Pantry's newest. It writes the refusal and returns false
// when the install can't go ahead.
func (m *Module) pinDesktopInstall(ctx context.Context, w http.ResponseWriter, store PantryStore, name, repo string, tag *string) (string, *string, bool) {
	unavailable := func(err error) (string, *string, bool) {
		m.deps.Log.Warn("cc: Pantry can't vouch for a desktop install; refused", "command", name, "store", store.ID, "err", err)
		detailCode(w, http.StatusServiceUnavailable, "The Pantry store "+store.Name+" can't be reached to check "+name+
			", so it can't be installed on a computer right now. Try again later.", pantryUnavailableCode)
		return "", nil, false
	}
	notFound := func() (string, *string, bool) {
		detailCode(w, http.StatusUnprocessableEntity, "The Pantry store "+store.Name+" has no package "+name+" to install on a computer", packageNotFoundCode)
		return "", nil, false
	}
	var d pantryCommand
	switch err := m.pantryGet(ctx, store.base(), "/v1/commands/"+url.PathEscape(name), &d); {
	case errors.Is(err, errPantryNoPackage):
		return notFound()
	case err != nil:
		return unavailable(err)
	}
	if reason := d.piOnlyReason(name); reason != "" {
		detailCode(w, http.StatusUnprocessableEntity, reason, notForComputersCode)
		return "", nil, false
	}
	pinned := strings.TrimSpace(d.GithubRepoURL)
	if pinned == "" {
		return notFound()
	}
	if !sameRepo(repo, pinned) {
		detailCode(w, http.StatusUnprocessableEntity, "That repository isn't the one the Pantry lists for "+name, repoMismatchCode)
		return "", nil, false
	}
	want := ""
	if tag != nil {
		want = strings.TrimSpace(*tag)
	}
	if isCommitSHA(want) {
		return pinned, &want, true
	}
	var vs struct {
		Versions []struct {
			GitTag *string `json:"git_tag"`
		} `json:"versions"`
	}
	switch err := m.pantryGet(ctx, store.base(), "/v1/commands/"+url.PathEscape(name)+"/versions", &vs); {
	case errors.Is(err, errPantryNoPackage):
		return notFound()
	case err != nil:
		return unavailable(err)
	}
	for _, v := range vs.Versions { // newest first
		if v.GitTag != nil && *v.GitTag != "" && (want == "" || *v.GitTag == want) {
			return pinned, v.GitTag, true
		}
	}
	msg := "The Pantry lists no version of " + name + " to install"
	if want != "" {
		msg = "The Pantry lists no version " + want + " of " + name
	}
	detailCode(w, http.StatusUnprocessableEntity, msg, versionNotFoundCode)
	return "", nil, false
}

func (m *Module) registerPackages(mux *http.ServeMux) {
	m.cmdData = newSchemaCache(m.now)

	const v0 = "/api/v0"
	// Package install / uninstall / revert (package_install.py).
	mux.HandleFunc("POST "+v0+"/nodes/{node_id}/package-install", m.handleRequestInstall)
	mux.HandleFunc("GET "+v0+"/nodes/{node_id}/package-install/{request_id}/verify", m.node(m.handleVerifyPackage))
	mux.HandleFunc("GET "+v0+"/nodes/{node_id}/package-install/{request_id}", m.handlePollPackage(opInstall))
	mux.HandleFunc("POST "+v0+"/nodes/{node_id}/package-uninstall", m.handleRequestUninstall)
	mux.HandleFunc("GET "+v0+"/nodes/{node_id}/package-uninstall/{request_id}", m.handlePollPackage(opUninstall))
	mux.HandleFunc("POST "+v0+"/nodes/{node_id}/package-revert", m.handleRequestRevert)
	mux.HandleFunc("GET "+v0+"/nodes/{node_id}/package-revert/{request_id}", m.handlePollPackage(opRevert))
	for _, op := range []pkgOp{opInstall, opUninstall, opRevert} {
		mux.HandleFunc("POST "+v0+"/nodes/{node_id}/package-"+op.name+"/{request_id}/results", m.node(m.handlePackageResults(op)))
	}

	// Mobile command-data browser (mobile_command_data.py).
	const cd = v0 + "/mobile/command-data/nodes"
	mux.HandleFunc("GET "+cd, m.user(m.handleCDListNodes))
	mux.HandleFunc("GET "+cd+"/{node_id}/commands", m.user(m.handleCDCommands))
	mux.HandleFunc("GET "+cd+"/{node_id}/commands/{command_name}/schema", m.user(m.handleCDSchema))
	mux.HandleFunc("GET "+cd+"/{node_id}/commands/{command_name}/records", m.user(m.handleCDList))
	mux.HandleFunc("GET "+cd+"/{node_id}/commands/{command_name}/records/{key}", m.user(m.handleCDGet))
	mux.HandleFunc("POST "+cd+"/{node_id}/commands/{command_name}/records", m.user(m.handleCDCreate))
	mux.HandleFunc("PATCH "+cd+"/{node_id}/commands/{command_name}/records/{key}", m.user(m.handleCDUpdate))
	mux.HandleFunc("DELETE "+cd+"/{node_id}/commands/{command_name}/records/{key}", m.user(m.handleCDDelete))

	// Node tools view (node_tools.py). The node's report lands on the shared result sink,
	// POST /mobile/node-tool-reports/{rid} (node auth, rid bound to the node, D4).
	mux.HandleFunc("GET "+v0+"/mobile/nodes/{node_id}/tools", m.user(m.handleNodeTools))
}

// pkgOp names an operation for its routes, topics and legacy detail strings.
type pkgOp struct {
	name  string // URL and topic segment: install | uninstall | revert
	label string // "Install" | "Uninstall" | "Revert" (404/410 details)
}

var (
	opInstall   = pkgOp{"install", "Install"}
	opUninstall = pkgOp{"uninstall", "Uninstall"}
	opRevert    = pkgOp{"revert", "Revert"}
)

// --- the request row and its state machine (§3.2) ---

const (
	pkgPending    = "pending"
	pkgRestarting = "restarting"
	pkgCompleted  = "completed"
	pkgFailed     = "failed"
	pkgExpired    = "expired"
)

type pkgRequest struct {
	id, nodeID, householdID, commandName, repoURL string
	gitTag, resultsJSON, errorMessage             sql.NullString
	storeID                                       sql.NullString // pantry.stores id; installs only
	status                                        string
	createdAt, expiresAt                          time.Time
	verifiedAt, completedAt                       sql.NullString
}

const pkgCols = `id, node_id, household_id, command_name, github_repo_url, git_tag, status, results_json,
	error_message, created_at, verified_at, expires_at, completed_at, pantry_store_id`

func scanPkg(s scanner) (*pkgRequest, error) {
	var p pkgRequest
	var created, expires string
	if err := s.Scan(&p.id, &p.nodeID, &p.householdID, &p.commandName, &p.repoURL, &p.gitTag, &p.status, &p.resultsJSON,
		&p.errorMessage, &created, &p.verifiedAt, &expires, &p.completedAt, &p.storeID); err != nil {
		return nil, err
	}
	p.createdAt, p.expiresAt = parseTS(created), parseTS(expires)
	return &p, nil
}

func (p *pkgRequest) live() bool { return p.status == pkgPending || p.status == pkgRestarting }

// sticky: a completed or failed row never changes again (D8, 12.Q6).
func (p *pkgRequest) sticky() bool { return p.status == pkgCompleted || p.status == pkgFailed }

func (p *pkgRequest) pastExpiry(now time.Time) bool { return p.expiresAt.Before(now) }

// pkgResult is a node's PackageInstallResultUpload.
type pkgResult struct {
	success, restarting bool
	err                 *string
	details             map[string]any
}

// pkgEvent outcomes: the HTTP status and detail the node sees, and whether the row changed.
type pkgOutcome struct {
	status  int
	detail  string
	changed bool
}

// verifyTransition is the verify handshake (§3.2, D39, D8). Verify never changes the status:
// the row stays pending until a result arrives. The first verify of a pending row turns the
// pickup deadline into verify + 15 min; repeats are idempotent (a duplicate QoS-1 nudge gets
// the same answer and no further extension). A completed/failed row is never rewritten.
func verifyTransition(p *pkgRequest, now time.Time) pkgOutcome {
	if p.sticky() {
		return pkgOutcome{status: http.StatusConflict, detail: "Request already " + p.status}
	}
	if p.status == pkgExpired || p.pastExpiry(now) {
		changed := p.status != pkgExpired
		p.status = pkgExpired
		return pkgOutcome{status: http.StatusGone, detail: "Package install request expired", changed: changed}
	}
	if p.status != pkgPending {
		return pkgOutcome{status: http.StatusConflict, detail: "Request already " + p.status}
	}
	if !p.verifiedAt.Valid {
		p.verifiedAt = sql.NullString{String: dbTime(now), Valid: true}
		p.expiresAt = now.Add(pkgVerifiedTTL)
		return pkgOutcome{status: http.StatusOK, changed: true}
	}
	return pkgOutcome{status: http.StatusOK}
}

// resultTransition applies a node's result (§3.2). Legacy behaviour kept: a result past the
// expiry expires the row with 410; `restarting` is non-terminal, repeatable, and extends the
// expiry by 120 s from the old expiry. D8: a completed/failed row is sticky, so a late or
// duplicate post is acknowledged (200 {"status":"ok"}) and ignored.
func resultTransition(p *pkgRequest, res pkgResult, op pkgOp, now time.Time) pkgOutcome {
	if p.sticky() {
		return pkgOutcome{status: http.StatusOK}
	}
	if p.status == pkgExpired || p.pastExpiry(now) {
		changed := p.status != pkgExpired
		p.status = pkgExpired
		return pkgOutcome{status: http.StatusGone, detail: op.label + " request expired", changed: changed}
	}
	switch {
	case res.restarting:
		p.status = pkgRestarting
		p.expiresAt = p.expiresAt.Add(pkgRestartExtend)
		if len(res.details) > 0 {
			p.resultsJSON = jsonNull(res.details)
		}
	case res.success:
		p.status = pkgCompleted
		if len(res.details) > 0 {
			p.resultsJSON = jsonNull(res.details)
		}
		p.completedAt = sql.NullString{String: dbTime(now), Valid: true}
	default:
		p.status = pkgFailed
		msg := "Unknown error"
		if res.err != nil && *res.err != "" {
			msg = *res.err
		}
		p.errorMessage = sql.NullString{String: msg, Valid: true}
		p.completedAt = sql.NullString{String: dbTime(now), Valid: true}
	}
	return pkgOutcome{status: http.StatusOK, changed: true}
}

// pollTransition is the poll's lazy expiry: only a live row past its expiry flips.
func pollTransition(p *pkgRequest, now time.Time) bool {
	if p.live() && p.pastExpiry(now) {
		p.status = pkgExpired
		return true
	}
	return false
}

func jsonNull(v any) sql.NullString {
	b, err := json.Marshal(v)
	if err != nil {
		return sql.NullString{}
	}
	return sql.NullString{String: string(b), Valid: true}
}

// --- store ---

func (m *Module) loadPkg(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, rid, nodeID string) (*pkgRequest, error) {
	return scanPkg(q.QueryRowContext(ctx, `SELECT `+pkgCols+` FROM cc_package_install_requests WHERE id = ? AND node_id = ?`, rid, nodeID))
}

func savePkg(ctx context.Context, tx *sql.Tx, p *pkgRequest) error {
	_, err := tx.ExecContext(ctx, `UPDATE cc_package_install_requests SET status = ?, results_json = ?, error_message = ?,
		verified_at = ?, expires_at = ?, completed_at = ? WHERE id = ?`,
		p.status, p.resultsJSON, p.errorMessage, p.verifiedAt, dbTime(p.expiresAt), p.completedAt, p.id)
	return err
}

// transitionPkg loads a row and applies fn in one write transaction, so concurrent poll,
// verify and results calls can't each commit a different status (§8 lazy-expiry race). then,
// if set, runs in the same transaction after a change is saved.
func (m *Module) transitionPkg(ctx context.Context, rid, nodeID string, fn func(*pkgRequest) bool,
	then func(*sql.Tx, *pkgRequest) error) (*pkgRequest, error) {
	var out *pkgRequest
	err := m.deps.DB.Tx(ctx, func(tx *sql.Tx) error {
		p, err := m.loadPkg(ctx, tx, rid, nodeID)
		if err != nil {
			return err
		}
		out = p
		if !fn(p) {
			return nil
		}
		if err := savePkg(ctx, tx, p); err != nil || then == nil {
			return err
		}
		return then(tx, p)
	})
	return out, err
}

// --- auth (verify_provisioning_auth + require_household_access) ---

// requirePkgHousehold is require_household_access: the admin key bypasses; a JWT caller must
// be a member of the household among all of their memberships (D5). A node with no household
// fails closed for members (D40 12.Q5); a superuser, the install's operator, may still manage
// it, as on every other node route (requireNodeAccess).
func (m *Module) requirePkgHousehold(ctx context.Context, auth provAuth, householdID string) error {
	if auth.admin {
		return nil
	}
	if householdID == "" {
		if auth.user.IsSuperuser {
			return nil
		}
		return fail(http.StatusForbidden, "Not authorized")
	}
	return m.requireRole(ctx, auth.user.ID, householdID, authn.RoleMember)
}

// errDesktopPkgRole is the 403 for a member changing what runs on someone else's computer.
const errDesktopPkgRole = "Only the member who added this computer, or a household admin, can change its packages"

// requireDesktopPkgRole: a desktop agent runs what's installed on it as its signed-in member,
// so on a computer (after requirePkgHousehold) only the member who added it or a household
// admin may install, uninstall, revert or test-install (loop item #101; a Pi keeps the
// member rule, D5 and docs/cc/12 Q2). The admin key and, on a node without a household, a
// superuser pass as requirePkgHousehold lets them. A computer with no owner is admins' only.
func (m *Module) requireDesktopPkgRole(ctx context.Context, auth provAuth, node *nodeRow, householdID string) error {
	if auth.admin || !node.desktop() {
		return nil
	}
	if householdID == "" {
		return nil // requirePkgHousehold let only a superuser through
	}
	if node.ownerUserID.Valid && node.ownerUserID.Int64 == auth.user.ID {
		return nil
	}
	if err := m.requireRole(ctx, auth.user.ID, householdID, authn.RoleAdmin); err != nil {
		var se *statusErr
		if errors.As(err, &se) && se.status == http.StatusForbidden {
			return fail(http.StatusForbidden, errDesktopPkgRole)
		}
		return err
	}
	return nil
}

// --- create ---

func (m *Module) handleRequestInstall(w http.ResponseWriter, r *http.Request) {
	auth, ok := m.authProvisioning(w, r)
	if !ok {
		return
	}
	b, _, ok := readBody(w, r, false)
	if !ok {
		return
	}
	name, _ := b.str("command_name", true)
	repo, _ := b.str("github_repo_url", true)
	tag, _ := b.optStrPtr("git_tag")
	picked, _ := b.str("pantry_store_id", false) // jarvisd-only: the store picked; else the default
	if !b.done(w) {
		return
	}
	p, store, ok := m.createPkg(w, r, auth, name, repo, tag, true, picked)
	if !ok {
		return
	}
	// The node ignores the repo info here and installs only what verify returns; it is kept
	// for wire parity (D40 12.Q12). On a computer both are Pantry's (pinDesktopInstall).
	m.publishPkg(p.nodeID, opInstall, map[string]any{
		"request_id": p.id, "command_name": p.commandName, "github_repo_url": p.repoURL, "git_tag": nullable(p.gitTag),
		"pantry_url": store.base(),
	})
	writeCreated(w, p)
}

func (m *Module) handleRequestUninstall(w http.ResponseWriter, r *http.Request) {
	auth, ok := m.authProvisioning(w, r)
	if !ok {
		return
	}
	b, _, ok := readBody(w, r, false)
	if !ok {
		return
	}
	name, _ := b.str("command_name", true)
	ctype, _ := b.str("component_type", true)
	if !b.done(w) {
		return
	}
	p, _, ok := m.createPkg(w, r, auth, name, "", nil, false, "")
	if !ok {
		return
	}
	payload := map[string]any{"request_id": p.id, "command_name": p.commandName}
	if ctype != "" {
		payload["component_type"] = ctype // the node treats it as a narrowing hint only
	}
	m.publishPkg(p.nodeID, opUninstall, payload)
	writeCreated(w, p)
}

func (m *Module) handleRequestRevert(w http.ResponseWriter, r *http.Request) {
	auth, ok := m.authProvisioning(w, r)
	if !ok {
		return
	}
	b, _, ok := readBody(w, r, false)
	if !ok {
		return
	}
	cmd, _ := b.optStrPtr("command_name")
	pkg, _ := b.optStrPtr("package_name")
	if !b.done(w) {
		return
	}
	var name string
	switch {
	case cmd != nil && *cmd != "":
		name = *cmd
	case pkg != nil && *pkg != "":
		name = *pkg
	default:
		detail(w, http.StatusUnprocessableEntity, "command_name or package_name is required")
		return
	}
	p, _, ok := m.createPkg(w, r, auth, name, "", nil, false, "")
	if !ok {
		return
	}
	m.publishPkg(p.nodeID, opRevert, map[string]any{"request_id": p.id, "command_name": name, "package_name": name})
	writeCreated(w, p)
}

// createPkg checks the node and household (from the node row, never the caller), the owner or
// an admin on a computer, and for an install (needsPantry) that the household has the Pantry
// on, the store it comes from (installStore, from the picked id) and, on a computer, that
// store's repository and version (pinDesktopInstall), then inserts a pending row with the
// 5-minute pickup deadline.
func (m *Module) createPkg(w http.ResponseWriter, r *http.Request, auth provAuth, name, repo string, tag *string,
	needsPantry bool, picked string) (p *pkgRequest, store PantryStore, ok bool) {
	ctx := r.Context()
	nodeID := r.PathValue("node_id")
	node, err := m.nodeByID(ctx, nodeID)
	if errors.Is(err, sql.ErrNoRows) {
		detail(w, http.StatusNotFound, "Node not found")
		return nil, PantryStore{}, false
	}
	if err != nil {
		m.internalError(w, err)
		return nil, PantryStore{}, false
	}
	hh := ""
	if node.householdID.Valid {
		hh = node.householdID.String
	}
	if err := m.requirePkgHousehold(ctx, auth, hh); err != nil {
		m.writeErr(w, err)
		return nil, PantryStore{}, false
	}
	if err := m.requireDesktopPkgRole(ctx, auth, node, hh); err != nil {
		m.writeErr(w, err)
		return nil, PantryStore{}, false
	}
	if needsPantry && !m.requirePantry(w, r, hh) {
		return nil, PantryStore{}, false
	}
	if needsPantry {
		if store, err = m.installStore(ctx, hh, nodeID, name, picked); err != nil {
			m.writeErr(w, err)
			return nil, PantryStore{}, false
		}
		if err := m.daemonElsewhere(ctx, hh, nodeID, name); err != nil {
			m.writeErr(w, err)
			return nil, PantryStore{}, false
		}
	}
	if needsPantry && node.desktop() {
		if repo, tag, ok = m.pinDesktopInstall(ctx, w, store, name, repo, tag); !ok {
			return nil, PantryStore{}, false
		}
	}
	now := m.now()
	p = &pkgRequest{id: uuid4(), nodeID: nodeID, householdID: hh, commandName: name, repoURL: repo,
		status: pkgPending, createdAt: now, expiresAt: now.Add(pkgPickupTTL)}
	if tag != nil {
		p.gitTag = sql.NullString{String: *tag, Valid: true}
	}
	if needsPantry {
		p.storeID = sql.NullString{String: store.ID, Valid: true}
	}
	if _, err := m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_package_install_requests (id, node_id, household_id,
		command_name, github_repo_url, git_tag, status, created_at, expires_at, pantry_store_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.id, p.nodeID, p.householdID, p.commandName, p.repoURL, p.gitTag, p.status, dbTime(now), dbTime(p.expiresAt), p.storeID); err != nil {
		m.internalError(w, err)
		return nil, PantryStore{}, false
	}
	m.deps.Log.Info("cc: package request created", "op", "package", "node", nodeID, "command", name, "store", p.storeID.String, "request_id", p.id)
	return p, store, true
}

// publishPkg nudges the node on jarvis/nodes/{id}/package-{op}. Like legacy, a missing broker
// or failed publish is logged and the request still returns 201 (it then expires).
func (m *Module) publishPkg(nodeID string, op pkgOp, payload map[string]any) {
	if err := m.bus.Publish(nodeID, "package-"+op.name, payload); err != nil {
		m.deps.Log.Warn("cc: package request not delivered", "op", op.name, "node", nodeID, "err", err)
	}
}

func writeCreated(w http.ResponseWriter, p *pkgRequest) {
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"id": p.id, "status": p.status, "created_at": pyNaive(p.createdAt)})
}

// --- node callbacks (D4: node auth bound to {node_id}) ---

// handleVerifyPackage is the zero-trust gate for all three operations: the node installs
// only what this returns, for a row CC created for this node.
func (m *Module) handleVerifyPackage(w http.ResponseWriter, r *http.Request, n *nodeCtx) {
	nodeID := r.PathValue("node_id")
	if n.ID != nodeID {
		detail(w, http.StatusForbidden, "Node mismatch")
		return
	}
	var out pkgOutcome
	p, err := m.transitionPkg(r.Context(), r.PathValue("request_id"), nodeID, func(p *pkgRequest) bool {
		out = verifyTransition(p, m.now())
		return out.changed
	}, nil)
	if errors.Is(err, sql.ErrNoRows) {
		detail(w, http.StatusNotFound, "Package install request not found")
		return
	}
	if err != nil {
		m.internalError(w, err)
		return
	}
	if out.status != http.StatusOK {
		detail(w, out.status, out.detail)
		return
	}
	// The request's store, by id, so an edited URL reaches it (decision 11); the default for an
	// uninstall, a revert, or a row from before stores were recorded.
	store, err := m.pantryStore(r.Context(), p.householdID, p.storeID.String)
	if err != nil {
		m.writeErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"confirmed": true, "command_name": p.commandName, "github_repo_url": p.repoURL, "git_tag": nullable(p.gitTag),
		"pantry_url": store.base(), // additive (D48): the Pantry store it installs from
	})
}

func (m *Module) handlePackageResults(op pkgOp) nodeHandler {
	return func(w http.ResponseWriter, r *http.Request, n *nodeCtx) {
		nodeID := r.PathValue("node_id")
		if n.ID != nodeID {
			detail(w, http.StatusForbidden, "Node mismatch")
			return
		}
		b, _, ok := readBody(w, r, false)
		if !ok {
			return
		}
		var res pkgResult
		if !b.has("success") {
			b.fail("success", "Field required")
		} else if v, ok := laxBool(b.m["success"]); ok {
			res.success = v
		} else {
			b.fail("success", "Input should be a valid boolean")
		}
		res.err, _ = b.optStrPtr("error")
		res.details, _ = b.object("details", false)
		res.restarting, _ = b.boolean("restarting")
		if !b.done(w) {
			return
		}
		var out pkgOutcome
		p, err := m.transitionPkg(r.Context(), r.PathValue("request_id"), nodeID, func(p *pkgRequest) bool {
			out = resultTransition(p, res, op, m.now())
			return out.changed
		}, func(tx *sql.Tx, p *pkgRequest) error { return recordPackageStore(r.Context(), tx, op, p) })
		if errors.Is(err, sql.ErrNoRows) {
			detail(w, http.StatusNotFound, op.label+" request not found")
			return
		}
		if err != nil {
			m.internalError(w, err)
			return
		}
		if out.status != http.StatusOK {
			detail(w, out.status, out.detail)
			return
		}
		if out.changed {
			m.deps.Log.Info("cc: package result", "op", op.name, "request_id", p.id, "status", p.status, "command", p.commandName)
			if p.sticky() {
				// D40 12.Q10: the node's commands and FieldSpecs may have changed.
				m.cmdData.invalidateNode(nodeID)
			}
			if p.status == "completed" {
				// Its board tiles may have changed too: the builder offers new ones at once,
				// not when the last report goes stale.
				m.refreshTileReport(nodeID)
			}
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	}
}

// --- mobile poll ---

func (m *Module) handlePollPackage(op pkgOp) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		auth, ok := m.authProvisioning(w, r)
		if !ok {
			return
		}
		ctx := r.Context()
		rid, nodeID := r.PathValue("request_id"), r.PathValue("node_id")
		p, err := m.loadPkg(ctx, m.deps.DB.Read, rid, nodeID)
		if errors.Is(err, sql.ErrNoRows) {
			detail(w, http.StatusNotFound, op.label+" request not found")
			return
		}
		if err != nil {
			m.internalError(w, err)
			return
		}
		if err := m.requirePkgHousehold(ctx, auth, p.householdID); err != nil {
			m.writeErr(w, err)
			return
		}
		if p.live() && p.pastExpiry(m.now()) {
			// The poll persists the flip, as legacy did; re-read under the write lock so a
			// result that landed meanwhile wins.
			p, err = m.transitionPkg(ctx, rid, nodeID, func(p *pkgRequest) bool { return pollTransition(p, m.now()) }, nil)
			if err != nil {
				m.internalError(w, err)
				return
			}
		}
		httpx.WriteJSON(w, http.StatusOK, pollBody(p, op))
	}
}

// pollBody is PackageInstallPollResponse; every key is present (invariant 6). The install
// poll branches by status (details only when completed, a fixed message on expiry); the
// uninstall and revert polls return the row as is.
func pollBody(p *pkgRequest, op pkgOp) map[string]any {
	out := map[string]any{"status": p.status, "request_id": p.id, "command_name": p.commandName,
		"error_message": nil, "details": nil}
	details := func() any {
		if !p.resultsJSON.Valid || p.resultsJSON.String == "" {
			return nil
		}
		var v any
		if json.Unmarshal([]byte(p.resultsJSON.String), &v) != nil {
			return nil
		}
		return v
	}
	if op == opInstall {
		switch p.status {
		case pkgExpired:
			out["error_message"] = "Install request expired — node may be offline"
		case pkgFailed:
			out["error_message"] = nullable(p.errorMessage)
		case pkgCompleted:
			out["details"] = details()
		}
		return out
	}
	if p.status == pkgFailed || p.status == pkgExpired {
		out["error_message"] = nullable(p.errorMessage)
	}
	out["details"] = details()
	return out
}

// cleanupPackages is the 30-day request-row sweep (D40 12.Q7), run by the hourly cleanup.
func (m *Module) cleanupPackages(ctx context.Context, now time.Time) error {
	_, err := m.deps.DB.Write.ExecContext(ctx, `DELETE FROM cc_package_install_requests WHERE created_at < ?`,
		dbTime(now.Add(-pkgRequestRetained)))
	if err != nil {
		return fmt.Errorf("package request sweep: %w", err)
	}
	return nil
}
