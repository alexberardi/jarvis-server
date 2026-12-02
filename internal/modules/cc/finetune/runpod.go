// Package finetune runs a household's node adapter jobs on RunPod (docs/llm/SPEC-tuned-models.md
// §5 B): the RunPod API (this file), the job pod's agent (agent.go) and what a job may train
// and what it costs (plan.go). cc owns the jobs table, the routes and the runner.
package finetune

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// RunPodAPI is RunPod's GraphQL endpoint.
const RunPodAPI = "https://api.runpod.io/graphql"

// RunPod is a household's RunPod account: its API token (the finetune.runpod_token setting).
type RunPod struct {
	Token string
	URL   string       // RunPodAPI when empty (tests point it at a fake)
	HTTP  *http.Client // a 60 s client when nil
}

// PodSpec is what a job's pod runs.
type PodSpec struct {
	Name, Image, GPU string
	DiskGB           int
	Env              map[string]string
}

// Pod is a pod's state. Gone: RunPod no longer has it (terminated or removed itself).
type Pod struct {
	ID            string
	CostPerHr     float64
	DesiredStatus string
	Uptime        int // seconds the container has run; 0 while the image is still pulling
	Gone          bool
}

// ErrNoGPU: no machine with the GPU type is free right now.
var ErrNoGPU = errors.New("runpod: no GPU of that type is available")

func (c RunPod) gql(ctx context.Context, query string, vars map[string]any, out any) error {
	body, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	url := c.URL
	if url == "" {
		url = RunPodAPI
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("runpod: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return errors.New("runpod: the token was refused")
	}
	var r struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return fmt.Errorf("runpod: HTTP %d: %w", resp.StatusCode, err)
	}
	if len(r.Errors) > 0 {
		return fmt.Errorf("runpod: %s", r.Errors[0].Message)
	}
	return json.Unmarshal(r.Data, out)
}

// GPUPrice is the on-demand secure-cloud price of a GPU type, in USD per hour.
func (c RunPod) GPUPrice(ctx context.Context, gpu string) (float64, error) {
	var d struct {
		GPUTypes []struct {
			SecurePrice float64 `json:"securePrice"`
		} `json:"gpuTypes"`
	}
	err := c.gql(ctx, `query($id:String){ gpuTypes(input:{id:$id}){ securePrice } }`, map[string]any{"id": gpu}, &d)
	if err != nil {
		return 0, err
	}
	if len(d.GPUTypes) == 0 || d.GPUTypes[0].SecurePrice <= 0 {
		return 0, fmt.Errorf("runpod: no price for %s", gpu)
	}
	return d.GPUTypes[0].SecurePrice, nil
}

// Create starts a pod with the spec's image, one GPU, and port 8000 behind RunPod's HTTPS proxy.
func (c RunPod) Create(ctx context.Context, s PodSpec) (Pod, error) {
	env := make([]map[string]string, 0, len(s.Env))
	for k, v := range s.Env {
		env = append(env, map[string]string{"key": k, "value": v})
	}
	in := map[string]any{"name": s.Name, "imageName": s.Image, "gpuTypeId": s.GPU, "gpuCount": 1,
		"cloudType": "SECURE", "containerDiskInGb": s.DiskGB, "volumeInGb": 0, "minVcpuCount": 8,
		"minMemoryInGb": 30, "ports": "8000/http", "env": env}
	var d struct {
		Pod *struct {
			ID        string  `json:"id"`
			CostPerHr float64 `json:"costPerHr"`
		} `json:"podFindAndDeployOnDemand"`
	}
	err := c.gql(ctx, `mutation($in: PodFindAndDeployOnDemandInput){ podFindAndDeployOnDemand(input:$in){ id costPerHr } }`,
		map[string]any{"in": in}, &d)
	if err != nil {
		return Pod{}, err
	}
	if d.Pod == nil || d.Pod.ID == "" {
		return Pod{}, ErrNoGPU
	}
	return Pod{ID: d.Pod.ID, CostPerHr: d.Pod.CostPerHr}, nil
}

// Status reads a pod; Gone when RunPod no longer has it.
func (c RunPod) Status(ctx context.Context, id string) (Pod, error) {
	var d struct {
		Pod *struct {
			ID            string  `json:"id"`
			CostPerHr     float64 `json:"costPerHr"`
			DesiredStatus string  `json:"desiredStatus"`
			Runtime       *struct {
				Uptime int `json:"uptimeInSeconds"`
			} `json:"runtime"`
		} `json:"pod"`
	}
	err := c.gql(ctx, `query($id:String!){ pod(input:{podId:$id}){ id costPerHr desiredStatus runtime { uptimeInSeconds } } }`,
		map[string]any{"id": id}, &d)
	if err != nil {
		return Pod{}, err
	}
	if d.Pod == nil || d.Pod.DesiredStatus == "TERMINATED" {
		return Pod{ID: id, Gone: true}, nil
	}
	p := Pod{ID: id, CostPerHr: d.Pod.CostPerHr, DesiredStatus: d.Pod.DesiredStatus}
	if d.Pod.Runtime != nil {
		p.Uptime = d.Pod.Runtime.Uptime
	}
	return p, nil
}

// Terminate stops a pod and deletes it, which ends its billing.
func (c RunPod) Terminate(ctx context.Context, id string) error {
	var d json.RawMessage
	return c.gql(ctx, `mutation($id:String!){ podTerminate(input:{podId:$id}) }`, map[string]any{"id": id}, &d)
}
