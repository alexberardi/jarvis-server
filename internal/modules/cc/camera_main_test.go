package cc

import (
	"os"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera"
)

func TestMain(m *testing.M) {
	camera.LoopbackCandidates = true
	os.Exit(m.Run())
}
