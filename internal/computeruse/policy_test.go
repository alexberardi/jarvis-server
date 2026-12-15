package computeruse

import (
	"strings"
	"testing"
)

func TestCheckBrowserStep(t *testing.T) {
	tgt := Target{Kind: "browser", Site: "shop.example"}
	page := "https://shop.example/cart"
	order := &Element{Role: "button", Name: "Place your order"}
	for _, c := range []struct {
		name    string
		a       Action
		el      *Element
		blocked []string
		code    string
		verify  bool
	}{
		{"a plain press", Action{Kind: "press", Ref: "e1"}, &Element{Role: "button", Name: "Search"}, nil, "", false},
		{"a password", Action{Kind: "set_value", Ref: "e2", Text: "x"}, &Element{Role: "textbox", Secure: true}, nil, "password_field", false},
		{"a blocked site", Action{Kind: "press", Ref: "e1"}, &Element{Role: "button", Name: "Search"}, []string{"*.example"}, "blocked_site", false},
		{"paying, unapproved", Action{Kind: "press", Ref: "e3"}, order, nil, "needs_approval", false},
		{"paying, with a token", Action{Kind: "press", Ref: "e3", Approval: "t"}, order, nil, "", true},
	} {
		got := CheckBrowserStep(c.a, c.el, tgt, page, c.blocked)
		if got.Code != c.code || got.Verify != c.verify {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}

func TestCheckOpen(t *testing.T) {
	if code, _ := CheckOpen("https://shop.example/", nil); code != "" {
		t.Fatalf("a website: %s", code)
	}
	if code, _ := CheckOpen("not a url", nil); code != "invalid_argument" {
		t.Fatalf("no host: %s", code)
	}
	if code, why := CheckOpen("https://a.shop.example/", []string{"shop.example"}); code != "blocked_site" || !strings.Contains(why, "a.shop.example") {
		t.Fatalf("a blocked subdomain: %s %s", code, why)
	}
}

func TestCleanSnapshot(t *testing.T) {
	s := Snapshot{Elements: []SnapElement{
		{Ref: "e1", Name: strings.Repeat("n", 200), Position: "nowhere"},
		{Ref: "e2", Type: "password", Value: "secret"},
		{Ref: "e3", Autocomplete: "cc-number", Value: "4242"},
		{Ref: "e4"},
	}}
	CleanSnapshot(&s, 3)
	if len(s.Elements) != 3 || len([]rune(s.Elements[0].Name)) != SnapshotNameMax || s.Elements[0].Position != "" ||
		s.Elements[1].Value != "" || s.Elements[2].Value != "" {
		t.Fatalf("cleaned: %+v", s.Elements)
	}
	if Defang("<<<x>>>") != "‹‹‹x›››" {
		t.Fatal("defang")
	}
}
