package llm

import (
	"context"
	"testing"
)

// A remote that is another jarvisd takes app credentials (X-Jarvis-App-Id/Key), not a bearer
// token: with an app id set, the key goes in the app headers.
func TestRemoteJarvisdGetsAppCredentials(t *testing.T) {
	rec := newRecorder(t, canned{body: `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`})
	ep := Endpoint{BaseURL: rec.srv.URL, AppID: "staging", APIKey: "app-secret", Model: "live", Remote: true}
	s := NewService(ServiceConfig{Resolver: &fakeResolver{eps: map[string]Endpoint{LabelLive: ep}, err: map[string]error{}}, Log: quietLog()})
	if _, err := s.Chat(context.Background(), ChatRequest{Messages: []Message{msg("user", "hi")}}); err != nil {
		t.Fatal(err)
	}
	_, h, _ := rec.last()
	if h.Get("X-Jarvis-App-Id") != "staging" || h.Get("X-Jarvis-App-Key") != "app-secret" || h.Get("Authorization") != "" {
		t.Fatalf("headers %v", h)
	}
}
