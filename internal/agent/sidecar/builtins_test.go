package sidecar_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/agent/packages"
)

// nodeCommandsPython is an interpreter (JARVIS_SIDECAR_PYTHON, default python3) with
// jarvis-node-setup's commands installed (CI pins it to packages.NodeCommandsRequirement's
// commit); the test skips without one. An external test package: packages imports sidecar.
func nodeCommandsPython(t *testing.T) string {
	py := os.Getenv("JARVIS_SIDECAR_PYTHON")
	if py == "" {
		py = "python3"
	}
	if err := exec.Command(py, "-c", "import commands.timer_command, jarvis_command_sdk.timer").Run(); err != nil {
		t.Skipf("%s has no jarvis-node-setup commands (pip install %q): %v", py, packages.NodeCommandsRequirement, err)
	}
	return py
}

func asJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
