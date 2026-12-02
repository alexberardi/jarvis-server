package finetune

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Agent is a job pod's HTTP face (scripts/finetune/image/agent.py), reached through RunPod's
// proxy with the job's own token.
type Agent struct {
	URL   string // https://<pod>-8000.proxy.runpod.net
	Token string
	HTTP  *http.Client // a 5 min client when nil (the adapter download)
}

// AgentURL is where RunPod's proxy serves a pod's port 8000.
func AgentURL(podID string) string { return "https://" + podID + "-8000.proxy.runpod.net" }

// MaxDownload caps a file read from the pod (an adapter for the proven students is under 200 MB).
const MaxDownload = 1 << 30

func (a Agent) do(ctx context.Context, method, path string, body []byte) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, a.URL+path, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	hc := a.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Minute}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("job pod: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxDownload+1))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("job pod: %w", err)
	}
	if len(b) > MaxDownload {
		return nil, resp.StatusCode, fmt.Errorf("job pod: %s is over %d bytes", path, MaxDownload)
	}
	return b, resp.StatusCode, nil
}

// Put writes one of the job's inputs (job.json, tools.json).
func (a Agent) Put(ctx context.Context, name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, code, err := a.do(ctx, http.MethodPut, "/in/"+name, b)
	if err == nil && code != http.StatusNoContent {
		err = fmt.Errorf("job pod: PUT %s: HTTP %d", name, code)
	}
	return err
}

// Start runs the job. A pod that already started it answers 409, which counts as started.
func (a Agent) Start(ctx context.Context) error {
	_, code, err := a.do(ctx, http.MethodPost, "/start", nil)
	if err == nil && code != http.StatusAccepted && code != http.StatusConflict {
		err = fmt.Errorf("job pod: start: HTTP %d", code)
	}
	return err
}

// Status is the job's status line ("waiting", "starting", "running <step>", "done",
// "failed <step>") and the last lines of its log.
type Status struct {
	Status string   `json:"status"`
	Log    []string `json:"log"`
}

// Status reads the job's state. An error while the pod is still starting is expected.
func (a Agent) Status(ctx context.Context) (Status, error) {
	b, code, err := a.do(ctx, http.MethodGet, "/status", nil)
	if err != nil {
		return Status{}, err
	}
	if code != http.StatusOK {
		return Status{}, fmt.Errorf("job pod: status: HTTP %d", code)
	}
	var s Status
	if err := json.Unmarshal(b, &s); err != nil {
		return Status{}, fmt.Errorf("job pod: status: %w", err)
	}
	return s, nil
}

// File downloads one of the job's outputs (report.json, adapter.gguf).
func (a Agent) File(ctx context.Context, name string) ([]byte, error) {
	b, code, err := a.do(ctx, http.MethodGet, "/out/"+name, nil)
	if err == nil && code != http.StatusOK {
		err = fmt.Errorf("job pod: %s: HTTP %d", name, code)
	}
	return b, err
}
