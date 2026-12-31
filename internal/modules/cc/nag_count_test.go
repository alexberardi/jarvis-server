package cc

import (
	"testing"

	tf "github.com/alexberardi/jarvis-server/internal/modules/cc/textfilter"
)

// The invalid-parameter nag reads "[INVALID_PARAM_RETRY 1/2] …": counting it by the bare tag
// found none, so a bad argument was nagged until the tool loop's limit (24 s of "On it.").
func TestInvalidParamNagsAreCounted(t *testing.T) {
	msgs := []chatMsg{sysMsg(invalidParamRetry(1, 2, []string{"add_event.start expected datetime"}))}
	if n := countNags(msgs, nagInvalid); n != 1 {
		t.Fatalf("countNags = %d, want 1", n)
	}
	if n := countNags([]chatMsg{sysMsg(tf.InvalidParamRetryNag(2, 2, nil))}, nagInvalid); n != 1 {
		t.Fatalf("countNags = %d, want 1", n)
	}
}
