package llm

import (
	"context"
	"encoding/json"
	"testing"
)

func TestPayloadLoRA(t *testing.T) {
	s := &Service{}
	ep := Endpoint{Model: "m", AdapterNodes: []string{"n1", "n2"}}
	lora := func(node string) string {
		b, _ := json.Marshal(s.payload(context.Background(), ep, LabelLive, &ChatRequest{NodeID: node}, nil, false).LoRA)
		return string(b)
	}
	if got := lora("n2"); got != `[{"id":0,"scale":0},{"id":1,"scale":1}]` {
		t.Errorf("node n2: %s", got)
	}
	// Any other request turns every adapter off explicitly.
	for _, n := range []string{"", "n9"} {
		if got := lora(n); got != `[{"id":0,"scale":0},{"id":1,"scale":0}]` {
			t.Errorf("node %q: %s", n, got)
		}
	}
	// No adapters loaded: no field at all (a remote would refuse it).
	b, _ := json.Marshal(s.payload(context.Background(), Endpoint{Model: "m"}, LabelLive, &ChatRequest{NodeID: "n1"}, nil, false))
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if _, ok := m["lora"]; ok {
		t.Errorf("lora sent without adapters: %s", b)
	}
}
