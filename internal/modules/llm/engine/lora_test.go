package engine

import (
	"slices"
	"testing"
)

func TestAdapterArgsAndEndpoint(t *testing.T) {
	c := LabelConfig{Label: LabelLive, Kind: KindLlama, ModelPath: "/m.gguf", Context: 4096, Parallel: 1,
		Adapters: []Adapter{{NodeID: "n1", Path: "/a/n1.gguf"}, {NodeID: "bad", Path: "/a/x,y.gguf"}, {NodeID: "n2", Path: "/a/n2.gguf"}}}
	k := keyFor(c, FlavourCPU, "/bin/llama-server")
	args, err := k.args(9000, "live")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.Index(args, "--lora")
	if i < 0 || args[i+1] != "/a/n1.gguf,/a/n2.gguf" || args[i+2] != "--lora-init-without-apply" {
		t.Fatal(args)
	}
	// Another adapter set is another engine (a restart); none adds no flags.
	none := keyFor(LabelConfig{Label: LabelLive, Kind: KindLlama, ModelPath: "/m.gguf", Context: 4096, Parallel: 1}, FlavourCPU, "/bin/llama-server")
	if none.hash() == k.hash() {
		t.Fatal("adapter set not part of the engine identity")
	}
	if a, _ := none.args(9000, "live"); slices.Contains(a, "--lora") {
		t.Fatal(a)
	}

	// The endpoint names each loaded adapter's node, by the running instance's files.
	r := &Resolver{}
	ep := r.fill(Endpoint{}, LabelConfig{Kind: KindLlama, Adapters: []Adapter{{NodeID: "n2", Path: "/a/n2.gguf"}}},
		&instance{key: k, port: 9000})
	if !slices.Equal(ep.AdapterNodes, []string{"", "n2"}) {
		t.Fatal(ep.AdapterNodes)
	}
}
