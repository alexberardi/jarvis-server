package admin

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/alexberardi/jarvis-server/internal/modules/llm/brainpresets"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// The brain cards (docs/SIMPLE-SETUP.md S3, N6): the cloud presets, the "Key works" check, and
// the monthly cost estimate. The cards save through the settings routes (llm.<label>.remote_*);
// these routes only describe and check. Superuser, like every BFF route.

// handleBrainProviders is GET /api/brain/providers: the cloud cards and the default day.
func (m *Module) handleBrainProviders(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"providers":    brainpresets.Cloud,
		"day":          brainpresets.DefaultDay,
		"prices_as_of": brainpresets.PricesAsOf,
	})
}

// handleBrainCheck is POST /api/brain/check: list the models a key (or Other's address) can
// use. A provider's refusal is a 200 with ok false and the reason in plain words; the key is
// never logged or sent back.
func (m *Module) handleBrainCheck(w http.ResponseWriter, r *http.Request) {
	var req brainpresets.CheckRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	res, err := brainpresets.Check(r.Context(), http.DefaultClient, req)
	if errors.Is(err, brainpresets.ErrBadRequest) {
		httpx.Error(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

// handleBrainEstimate is GET /api/brain/estimate?model=&background_model=&questions=&errands=&skills=:
// the monthly bill for a day of use (counts default to the card's day). known is false, and
// monthly_usd null, for a model the shipped price list doesn't have.
func (m *Module) handleBrainEstimate(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	day := brainpresets.DefaultDay
	for name, n := range map[string]*int{"questions": &day.Questions, "errands": &day.Errands, "skills": &day.Skills} {
		v := q.Get(name)
		if v == "" {
			continue
		}
		i, err := strconv.Atoi(v)
		if err != nil || i < 0 || i > 10_000 {
			httpx.Error(w, http.StatusUnprocessableEntity, name+" must be a whole number from 0 to 10000")
			return
		}
		*n = i
	}
	model, background := q.Get("model"), q.Get("background_model")
	if background == "" {
		background = model
	}
	out := map[string]any{"day": day, "prices_as_of": brainpresets.PricesAsOf, "known": false, "monthly_usd": nil}
	if usd, ok := brainpresets.Monthly(model, background, day); ok {
		out["known"], out["monthly_usd"] = true, usd
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
