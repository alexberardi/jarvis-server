package desktop

import (
	"os"
	"testing"
)

// TestMain gives the package's tests an empty home: desktop_open falls back to looking for a file
// in ~/Documents, ~/Downloads and ~/Desktop, and walking a real macOS home blocks on TCC/iCloud.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "desktop-test-home")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)        // linux, darwin
	os.Setenv("USERPROFILE", home) // windows
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
