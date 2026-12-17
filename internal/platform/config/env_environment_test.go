package config

import "testing"

func TestParseEnvironment(t *testing.T) {
	for in, want := range map[string]string{"": "prod", "prod": "prod", "Staging": "staging", " dev ": "dev", "production": "prod", "stagin": "prod"} {
		if got := ParseEnvironment(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
