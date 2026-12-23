// Package connectors is a member's MCP connectors (ALWAYS-ON.md G7, decision 2026-12-15): remote
// MCP servers jarvisd calls over HTTP on the member's behalf, whose tools the model is offered.
// This file is the MCP client; store.go keeps the connectors; names.go names their tools.
package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Tool is one tool a connector's server offers, as listed when it was added or refreshed.
type Tool struct {
	Name        string          `json:"name"`  // the server's name for it
	Alias       string          `json:"alias"` // the model's name for it (Alias)
	Description string          `json:"description,omitempty"`
	Schema      json.RawMessage `json:"schema,omitempty"` // its input JSON schema
	ReadOnly    bool            `json:"read_only,omitempty"`
	Off         bool            `json:"off,omitempty"`     // the member switched it off (Q4)
	Checkin     bool            `json:"checkin,omitempty"` // the member's check-in calls it every hour
}

// CheckinOK reports whether the check-in may call t: it only reads, and needs no arguments,
// since no model fills them in.
func (t Tool) CheckinOK() bool {
	var s struct {
		Required []string `json:"required"`
	}
	return t.ReadOnly && (len(t.Schema) == 0 || json.Unmarshal(t.Schema, &s) == nil && len(s.Required) == 0)
}

// maxResultRunes caps what one call returns to the model.
const maxResultRunes = 16000

// Client calls connectors' servers. HTTP carries jarvisd's outbound guard (cc decides which
// addresses it may reach); a key is sent as a bearer token.
type Client struct {
	HTTP *http.Client
}

// session connects to the server at url: the MCP handshake, then the caller's requests.
// shortcut: a new session (one extra round trip) per list or call; keep sessions open if
// latency shows.
func (c Client) session(ctx context.Context, url, key string) (*mcp.ClientSession, error) {
	hc := http.DefaultClient
	if c.HTTP != nil {
		hc = c.HTTP
	}
	if key != "" {
		cp := *hc
		base := cp.Transport
		if base == nil {
			base = http.DefaultTransport
		}
		cp.Transport = bearer{key: key, base: base}
		hc = &cp
	}
	cl := mcp.NewClient(&mcp.Implementation{Name: "jarvis", Title: "Jarvis Automation", Version: "1"}, nil)
	return cl.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: url, HTTPClient: hc, MaxRetries: -1}, nil)
}

type bearer struct {
	key  string
	base http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.key)
	return b.base.RoundTrip(r)
}

// SelfServerName is the name Jarvis's own MCP server gives itself (cc's mcp_server.go): a
// connector to it, this Jarvis or another, is refused (ErrSelf), so no call can loop.
const SelfServerName = "jarvis-automation"

// ErrSelf: the server is a Jarvis (SKILLS-AND-MCP-SERVER.md M2's guard).
var ErrSelf = errors.New("that's Jarvis's own MCP address: a connector can't point back at Jarvis")

// Tools lists the server's tools, named for the model under slug (Alias). A Jarvis is ErrSelf.
func (c Client) Tools(ctx context.Context, url, key, slug string) ([]Tool, error) {
	s, err := c.session(ctx, url, key)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	if r := s.InitializeResult(); r != nil && r.ServerInfo != nil && r.ServerInfo.Name == SelfServerName {
		return nil, ErrSelf
	}
	var out []Tool
	taken := map[string]bool{}
	for t, err := range s.Tools(ctx, nil) {
		if err != nil {
			return nil, err
		}
		schema, err := json.Marshal(t.InputSchema)
		if err != nil {
			return nil, fmt.Errorf("tool %s: %w", t.Name, err)
		}
		desc := t.Description
		if desc == "" && t.Annotations != nil {
			desc = t.Annotations.Title
		}
		out = append(out, Tool{Name: t.Name, Alias: uniqueAlias(slug, t.Name, taken), Description: desc,
			Schema: schema, ReadOnly: t.Annotations != nil && t.Annotations.ReadOnlyHint})
	}
	return out, nil
}

// ErrTool is a call the server answered with an error (its text is the message).
var ErrTool = errors.New("the connector's tool failed")

// Call runs the server's tool name with args and returns its text (capped at maxResultRunes).
// An error the tool itself reports is ErrTool, wrapped with its text.
func (c Client) Call(ctx context.Context, url, key, name string, args map[string]any) (string, error) {
	s, err := c.session(ctx, url, key)
	if err != nil {
		return "", err
	}
	defer s.Close()
	res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return "", err
	}
	text := resultText(res)
	if res.IsError {
		return "", fmt.Errorf("%w: %s", ErrTool, text)
	}
	return text, nil
}

// resultText is a call's content as text: text parts as they are, other kinds named, and the
// structured result when there is no text.
func resultText(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		switch v := c.(type) {
		case *mcp.TextContent:
			parts = append(parts, v.Text)
		case *mcp.ImageContent:
			parts = append(parts, "[an image]")
		case *mcp.AudioContent:
			parts = append(parts, "[audio]")
		case *mcp.ResourceLink:
			parts = append(parts, "[a link: "+v.URI+"]")
		case *mcp.EmbeddedResource:
			if v.Resource != nil && v.Resource.Text != "" {
				parts = append(parts, v.Resource.Text)
			} else if v.Resource != nil {
				parts = append(parts, "[a file: "+v.Resource.URI+"]")
			}
		}
	}
	if len(parts) == 0 && res.StructuredContent != nil {
		if b, err := json.Marshal(res.StructuredContent); err == nil {
			parts = append(parts, string(b))
		}
	}
	text := strings.Join(parts, "\n")
	if r := []rune(text); len(r) > maxResultRunes {
		text = string(r[:maxResultRunes]) + "…"
	}
	return text
}
