package live

import (
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var updateDoor = flag.Bool("update-door", false, "rewrite testdata/door_prompt.golden")

func TestDoorToolsAreExactlyCategoryMessageAndEnd(t *testing.T) {
	// D19: the door has no household tools. Adding one is a change to what an untrusted visitor
	// can reach: it must change this test, and get a review.
	if want := []string{"category", "message", "end"}; !reflect.DeepEqual(DoorTools, want) {
		t.Fatalf("DoorTools = %q, want %q", DoorTools, want)
	}
	prompt := BuildDoorSystemPrompt(DoorBrief{Household: "The Averys"})
	for _, tok := range []string{"[CATEGORY:", "[MESSAGE:", "[END]"} {
		if !strings.Contains(prompt, tok) {
			t.Errorf("the prompt does not offer %s", tok)
		}
	}
	for _, tok := range []string{"[TAKE_MESSAGE", "[HANGUP", "[TRANSFER", "[ESCALATE", "[OUTCOME", "[DTMF"} {
		if strings.Contains(prompt, tok) {
			t.Errorf("the prompt offers %s, which the door does not have", tok)
		}
	}
}

func TestDoorParserTokens(t *testing.T) {
	cases := []struct {
		in   string
		text string
		ev   []ToolEvent
	}{
		{"Thanks! [CATEGORY: delivery] I'll let them know.", "Thanks!  I'll let them know.", []ToolEvent{DoorClassified{"delivery"}}},
		{"[CATEGORY: Signature Delivery]", "", []ToolEvent{DoorClassified{"signature_delivery"}}},
		{"[CATEGORY:emergency]", "", []ToolEvent{DoorClassified{"emergency"}}},
		{"Okay. [MESSAGE: Dana from next door has your parcel] Bye. [END]", "Okay.  Bye. ", []ToolEvent{TakeMessage{Message: "Dana from next door has your parcel"}, Hangup{}}},
		{"[MESSAGE:  ]", "", []ToolEvent{TakeMessage{}}},
		{"[END]", "", []ToolEvent{Hangup{}}},
		// A lower-case bracket is speech, not a command.
		{"a [note] here", "a [note] here", nil},
	}
	for _, c := range cases {
		text, evs := feedAll(NewDoorParser(), c.in)
		if text != c.text || !reflect.DeepEqual(evs, c.ev) {
			t.Errorf("%q: text %q events %#v, want %q %#v", c.in, text, evs, c.text, c.ev)
		}
	}
}

func TestDoorParserRefusesEverythingElse(t *testing.T) {
	// The receptionist's and the call brain's tokens, household tools and an off-list category:
	// none is acted on, none is read out.
	in := "Sure. [TAKE_MESSAGE: a | b | c] [HANGUP] [TRANSFER: Alex] [UNLOCK: front door] [CONTROL_DEVICE: lights off] " +
		"[ESCALATE: who?] [CATEGORY: burglar] [CALL: 911] Bye."
	text, evs := feedAll(NewDoorParser(), in)
	if strings.Contains(text, "[") {
		t.Fatalf("a refused command was spoken: %q", text)
	}
	var refused []string
	for _, ev := range evs {
		r, ok := ev.(Refused)
		if !ok {
			t.Fatalf("acted on %#v", ev)
		}
		refused = append(refused, r.Name)
	}
	want := []string{"TAKE_MESSAGE", "HANGUP", "TRANSFER", "UNLOCK", "CONTROL_DEVICE", "ESCALATE", "CATEGORY", "CALL"}
	if !reflect.DeepEqual(refused, want) {
		t.Fatalf("refused %q, want %q", refused, want)
	}
}

func TestDoorPromptHasNoDisclosureAndEveryCategory(t *testing.T) {
	prompt := BuildDoorSystemPrompt(DoorBrief{})
	if !strings.Contains(prompt, "the household") || strings.Contains(prompt, "{") {
		t.Fatalf("placeholders left:\n%s", prompt)
	}
	for _, c := range DoorCategories {
		if !strings.Contains(prompt, "- "+c.Name+": ") {
			t.Errorf("category %s is not offered", c.Name)
		}
	}
	// D10: no recording or AI disclosure is spoken first.
	if strings.Contains(strings.ToLower(DoorOpeningLine), "assistant") || strings.Contains(strings.ToLower(DoorOpeningLine), "record") {
		t.Errorf("opening line discloses: %q", DoorOpeningLine)
	}
}

// TestDoorPromptGolden pins the door's prompt: a change shows up in review as a diff of
// testdata/door_prompt.golden (go test -run TestDoorPromptGolden -update-door).
func TestDoorPromptGolden(t *testing.T) {
	got := "SYSTEM:\n" + BuildDoorSystemPrompt(DoorBrief{Household: "The Averys"}) + "\n\nASSISTANT:\n" + DoorOpeningLine + "\n"
	path := filepath.Join("testdata", "door_prompt.golden")
	if *updateDoor {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("door prompt changed; rerun with -update-door and review the diff.\ngot:\n%s", got)
	}
}

func TestDoorSummaryCategory(t *testing.T) {
	for in, want := range map[string]string{
		`{"summary": "A courier left a package.", "category": "delivery"}`: "delivery",
		`{"summary": "x", "category": "Signature Delivery"}`:               "signature_delivery",
		`{"summary": "x", "category": "burglar"}`:                          "",
		`{"summary": "x"}`: "",
		`not json`:         "",
	} {
		if got := DoorSummaryCategory(in); got != want {
			t.Errorf("DoorSummaryCategory(%s) = %q, want %q", in, got, want)
		}
	}
	if !strings.Contains(DoorSummaryInstruction, "signature_delivery") || strings.Contains(DoorSummaryInstruction, "{categories}") {
		t.Errorf("the summary instruction does not list the categories: %s", DoorSummaryInstruction)
	}
}
