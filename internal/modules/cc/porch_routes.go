package cc

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// A camera's porch feed (docs/cc/porch-feed.md): on or off, and the areas drawn on its picture.
// Members of the household read it (the camera's details); household admins change it, the whole
// document at once (the area editor saves every area together).

// porchConfig is both routes' body.
type porchConfig struct {
	Enabled bool         `json:"enabled"`
	Areas   []porch.Area `json:"areas"`
	// Faces is "Recognise faces" for this camera (docs/cc/faces.md). Omitted in a PUT, it stays
	// as it was: a client that doesn't know it never turns it off.
	Faces *bool `json:"faces,omitempty"`
	// Watch is "Watch continuously" (docs/cc/porch-watch.md): the camera's sub stream watched
	// all day, off by default. Omitted in a PUT, it stays as it was.
	Watch *bool `json:"watch,omitempty"`
}

const porchConfigMax = 64 << 10

func (m *Module) registerPorchRoutes(mux *http.ServeMux) {
	base := "/api/v0/households/{household_id}/cameras/{device_id}/porch"
	mux.HandleFunc("GET "+base, m.user(m.handleGetPorch))
	mux.HandleFunc("PUT "+base, m.householdAdmin(m.handlePutPorch))
}

// porchCamera is the household's active camera {device_id}, or a 404 written.
func (m *Module) porchCamera(w http.ResponseWriter, r *http.Request, hh string) (string, bool) {
	dev := r.PathValue("device_id")
	var one int
	err := m.deps.DB.Read.QueryRowContext(r.Context(), `SELECT 1 FROM cc_devices
		WHERE id = ? AND household_id = ? AND domain = 'camera' AND is_active = 1`, dev, hh).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		detail(w, http.StatusNotFound, "Camera not found")
		return "", false
	}
	if err != nil {
		m.internalError(w, err)
		return "", false
	}
	return dev, true
}

func (m *Module) handleGetPorch(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh := r.PathValue("household_id")
	if err := m.requireRole(r.Context(), u.ID, hh, authn.RoleMember); err != nil {
		m.writeErr(w, err)
		return
	}
	dev, ok := m.porchCamera(w, r, hh)
	if !ok {
		return
	}
	cfg, err := m.porchConfig(r, dev)
	if err != nil {
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, cfg)
}

func (m *Module) handlePutPorch(w http.ResponseWriter, r *http.Request, hh string) {
	dev, ok := m.porchCamera(w, r, hh)
	if !ok {
		return
	}
	var cfg porchConfig
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, porchConfigMax))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		detail(w, http.StatusBadRequest, "The body must be {\"enabled\": bool, \"areas\": [...]}")
		return
	}
	if err := porch.ValidateAreas(cfg.Areas); err != nil {
		detail(w, http.StatusBadRequest, "Invalid areas: "+err.Error())
		return
	}
	if cfg.Areas == nil {
		cfg.Areas = []porch.Area{}
	}
	areas, _ := json.Marshal(cfg.Areas)
	if _, err := m.deps.DB.Write.ExecContext(r.Context(), `INSERT INTO cc_porch_cameras
		(device_id, household_id, enabled, areas, faces, watch, updated_at) VALUES (?, ?, ?, ?, COALESCE(?, 0), COALESCE(?, 0), ?)
		ON CONFLICT (device_id) DO UPDATE SET enabled = excluded.enabled, areas = excluded.areas,
		faces = COALESCE(?, cc_porch_cameras.faces), watch = COALESCE(?, cc_porch_cameras.watch),
		updated_at = excluded.updated_at`,
		dev, hh, cfg.Enabled, string(areas), cfg.Faces, cfg.Watch, time.Now().UTC().Format(time.RFC3339), cfg.Faces, cfg.Watch); err != nil {
		m.internalError(w, err)
		return
	}
	m.syncPorchWatch(r.Context(), hh, dev) // on, off, or new areas
	stored, err := m.porchConfig(r, dev)
	if err != nil {
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, stored)
}

// porchConfig is a camera's stored porch feed; off with no areas when it has none.
func (m *Module) porchConfig(r *http.Request, dev string) (porchConfig, error) {
	faces, watch := false, false
	cfg := porchConfig{Areas: []porch.Area{}, Faces: &faces, Watch: &watch}
	var areas string
	err := m.deps.DB.Read.QueryRowContext(r.Context(), `SELECT enabled, areas, faces, watch FROM cc_porch_cameras
		WHERE device_id = ?`, dev).Scan(&cfg.Enabled, &areas, &faces, &watch)
	if errors.Is(err, sql.ErrNoRows) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	return cfg, json.Unmarshal([]byte(areas), &cfg.Areas)
}
