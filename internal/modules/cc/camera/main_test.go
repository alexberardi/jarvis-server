package camera

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	LoopbackCandidates = true
	os.Exit(m.Run())
}
