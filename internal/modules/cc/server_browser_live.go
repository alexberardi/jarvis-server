package cc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/computer"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/errands"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/policy"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/serverbrowser"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// The live view of an errand running in Jarvis's own browser (ALWAYS-ON.md G5 slice 2,
// decision 3): its member and household admins watch it, take it over and hand it back. An
// admin's view is written to the activity log, and the member sees who is watching (here and
// on the Tasks list).

const liveKeepalive = 20 * time.Second

func (m *Module) registerServerBrowserLive(mux *http.ServeMux) {
	const path = "/api/v0/mobile/household/{household_id}/tasks/errand/{task_id}/live"
	mux.HandleFunc("GET "+path, m.user(m.handleLiveStream))
	mux.HandleFunc("POST "+path, m.user(m.handleLiveControl))
}

// liveRun is the errand's computer task running in Jarvis's browser, and the caller as its
// viewer: the errand's member, or a household admin (Admin). It writes the refusal itself.
func (m *Module) liveRun(w http.ResponseWriter, r *http.Request, u authn.User) (string, *computer.Run, serverbrowser.Viewer, bool) {
	hh, id := r.PathValue("household_id"), r.PathValue("task_id")
	ctx := r.Context()
	if _, member, err := m.Auth.HouseholdRole(ctx, u.ID, hh); err != nil || !member {
		detail(w, http.StatusForbidden, "Not a member of this household")
		return "", nil, serverbrowser.Viewer{}, false
	}
	owner, found, err := m.taskOwner(ctx, hh, taskErrand, id)
	if err != nil {
		m.internalError(w, err)
		return "", nil, serverbrowser.Viewer{}, false
	}
	if !found {
		detail(w, http.StatusNotFound, "Errand not found")
		return "", nil, serverbrowser.Viewer{}, false
	}
	if !m.canManageTask(ctx, u.ID, hh, owner) {
		detail(w, http.StatusForbidden, "Only the errand's owner or a household admin can watch it")
		return "", nil, serverbrowser.Viewer{}, false
	}
	run, err := (&computer.Store{DB: m.deps.DB, Now: m.now}).Active(ctx, id)
	if err != nil && !errors.Is(err, computer.ErrNoRun) {
		m.internalError(w, err)
		return "", nil, serverbrowser.Viewer{}, false
	}
	if m.browserExec == nil || run == nil || run.NodeID != computer.ServerBrowserNode {
		detail(w, http.StatusNotFound, "This errand isn't running in Jarvis's browser")
		return "", nil, serverbrowser.Viewer{}, false
	}
	v := serverbrowser.Viewer{UserID: u.ID, Name: firstNonEmptyStr(m.userName(ctx, u.ID), "Someone"), Admin: owner == nil || *owner != u.ID}
	return hh, run, v, true
}

// GET …/tasks/errand/{task_id}/live: a text/event-stream of the run's tab. "frame" events carry a
// JPEG (base64) and the page's size, which input is in; "state" events who watches and who has
// taken it over; "end" that the tab closed.
func (m *Module) handleLiveStream(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, run, v, ok := m.liveRun(w, r, u)
	if !ok {
		return
	}
	watch, err := m.browserExec.Watch(r.Context(), run.ID, v)
	if errors.Is(err, serverbrowser.ErrNotLive) {
		detail(w, http.StatusConflict, "Jarvis's browser hasn't opened this errand's page yet")
		return
	}
	if err != nil {
		m.internalError(w, err)
		return
	}
	if v.Admin && m.autonomy != nil {
		// Decision 3: every admin view is in the activity log, under the errand's member.
		_ = m.autonomy.Record(r.Context(), policy.Event{HouseholdID: hh, UserID: run.UserID, Source: computer.SourceComputer,
			SourceID: run.ID, Tool: policy.ToolComputerTask, Effect: policy.Allow, Outcome: "watched",
			Reason: v.Name + " watched it in Jarvis's browser", Detail: map[string]any{"viewer_id": v.UserID, "viewer": v.Name}})
	}
	fl, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func(event string, data any) bool {
		b, _ := json.Marshal(data)
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
			return false
		}
		if fl != nil {
			fl.Flush()
		}
		return true
	}
	tick := time.NewTicker(liveKeepalive)
	defer tick.Stop()
	for {
		select {
		case f := <-watch.Frames:
			if !send("frame", map[string]any{"jpeg": base64.StdEncoding.EncodeToString(f.JPEG), "width": f.Width, "height": f.Height}) {
				return
			}
		case s := <-watch.States:
			if !send("state", s) {
				return
			}
		case <-tick.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			if fl != nil {
				fl.Flush()
			}
		case <-watch.Done:
			send("end", map[string]any{})
			return
		case <-r.Context().Done():
			return
		}
	}
}

// POST …/tasks/errand/{task_id}/live {"op": …}: take_over, hand_back (which carries the errand
// on when it paused for the take-over), or an input event from whoever has taken it over
// (serverbrowser.Input).
func (m *Module) handleLiveControl(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, run, v, ok := m.liveRun(w, r, u)
	if !ok {
		return
	}
	var in serverbrowser.Input
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&in); err != nil || in.Op == "" {
		detail(w, http.StatusBadRequest, "op: required")
		return
	}
	ctx := r.Context()
	switch in.Op {
	case "take_over":
		if err := m.browserExec.TakeOver(run.ID, v); err != nil {
			detail(w, http.StatusConflict, liveRefusal(err))
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true})
	case "hand_back":
		m.browserExec.HandBack(run.ID)
		resumed := false
		if m.errands != nil {
			var err error
			if resumed, err = m.errands.ContinuePaused(ctx, hh, run.WorkflowID); err != nil {
				m.internalError(w, err)
				return
			}
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true, "resumed": resumed})
	default:
		err := m.browserExec.Input(ctx, run.ID, u.ID, in)
		switch {
		case err == nil:
			httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true})
		case errors.Is(err, serverbrowser.ErrNotLive), errors.Is(err, serverbrowser.ErrNotHeld):
			detail(w, http.StatusConflict, liveRefusal(err))
		default:
			detail(w, http.StatusBadRequest, err.Error())
		}
	}
}

func liveRefusal(err error) string {
	switch {
	case errors.Is(err, serverbrowser.ErrNotLive):
		return "Jarvis's browser hasn't opened this errand's page yet"
	case errors.Is(err, serverbrowser.ErrNotHeld):
		return "Take it over first"
	}
	return err.Error()
}

// liveErrand is whether errand id runs in Jarvis's browser with its tab open, the household
// admins watching it (the member's banner), and what it waits on the member for (a hand-off,
// errands.HandOffAsk).
func (m *Module) liveErrand(ctx context.Context, id string) (bool, []string, string) {
	if m.browserExec == nil {
		return false, nil, ""
	}
	run, err := (&computer.Store{DB: m.deps.DB, Now: m.now}).Active(ctx, id)
	if err != nil || run.NodeID != computer.ServerBrowserNode {
		return false, nil, ""
	}
	open, st := m.browserExec.Live(run.ID)
	var admins []string
	for _, v := range st.Watchers {
		if v.Admin {
			admins = append(admins, v.Name)
		}
	}
	return open, admins, errands.HandOffAsk(run)
}
