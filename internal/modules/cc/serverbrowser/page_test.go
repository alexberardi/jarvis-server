package serverbrowser

import (
	"os"
	"strings"
	"testing"
)

// funcSource is function name's text in js: from "function name(" to the first "}" line.
func funcSource(js, name string) string {
	i := strings.Index(js, "\nfunction "+name+"(")
	if i < 0 {
		return ""
	}
	end := strings.Index(js[i:], "\n}\n")
	if end < 0 {
		return ""
	}
	return js[i : i+end+3]
}

// The server browser runs the extension's own page functions: one element layer, so snapshots
// and acts behave the same on the server as on a member's computer.
func TestPageScriptMatchesTheExtension(t *testing.T) {
	ext, err := os.ReadFile("../../../agent/browser/extension/background.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range pageFuncs {
		want := funcSource(string(ext), name)
		if want == "" {
			t.Fatalf("background.js has no function %s", name)
		}
		if got := funcSource(pageJS, name); got != want {
			t.Errorf("page.js's %s differs from background.js's: copy it over", name)
		}
	}
}
