package auth

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// N10: a child and a guest rank below member; a guest's access ends on a date and covers the
// capability tags the admin picks; an ended guest is refused at sign-in and on every token.
func TestChildAndGuestRoles(t *testing.T) {
	clock := withClock(t, time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC))
	e := newEnv(t)
	owner := e.register()
	oh := bearerH(owner.access)
	hh := "/households/" + owner.household
	ctx := context.Background()

	// A child joins with an invite; an invite can't make a guest (no end date).
	e.expect(400, "Invite codes cannot assign guest role", "POST", hh+"/invites", map[string]any{"default_role": "guest"}, oh)
	inv := e.expect(201, "", "POST", hh+"/invites", map[string]any{"default_role": "child", "max_uses": 2}, oh)
	join := func(email string) (int64, string) {
		m := e.expect(201, "", "POST", "/auth/register", map[string]any{"email": email, "password": "password1", "invite_code": inv["code"]}, nil)
		return int64(m["user"].(map[string]any)["id"].(float64)), m["access_token"].(string)
	}
	kid, kidTok := join("kid@example.com")
	if r, ok, _ := e.m.HouseholdRole(ctx, kid, owner.household); !ok || r != authn.RoleChild {
		t.Fatal(r, ok)
	}
	households := func(id int64) string {
		hhs, err := e.m.UserHouseholds(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(hhs)
	}
	if got := households(kid); got != fmt.Sprint([]string{owner.household}) {
		t.Fatal("a child keeps the household's recipes:", got)
	}
	m := e.expect(200, "", "POST", "/internal/validate-household-access", map[string]any{"user_id": kid, "household_id": owner.household, "required_role": "member"}, e.appH())
	if m["valid"] != false || m["reason"] != "User has child role, requires member or higher" {
		t.Fatal(m)
	}
	// Below member: no invites, no household changes. Own name stays theirs.
	e.expect(403, "Requires power_user role or higher", "POST", hh+"/invites", map[string]any{}, bearerH(kidTok))
	e.expect(403, "Requires admin role or higher", "PATCH", hh, map[string]any{"name": "Kid's"}, bearerH(kidTok))
	e.expect(200, "", "PATCH", "/auth/me", map[string]any{"display_name": "Sam"}, bearerH(kidTok))

	// A guest: an end date in the future is required; scopes are capability tags.
	guest, _ := join("guest@example.com")
	gp := fmt.Sprintf("%s/members/%d", hh, guest)
	for _, body := range []map[string]any{
		{"role": "guest"},
		{"role": "guest", "expires_at": "2026-12-24T11:00:00Z"},
		{"role": "guest", "expires_at": "soon"},
		{"role": "guest", "expires_at": "2026-12-31T00:00:00Z", "scopes": []any{"Lights!"}},
		{"role": "member", "expires_at": "2026-12-31T00:00:00Z"},
	} {
		if c, b := e.do("PATCH", gp, body, oh); c != 422 {
			t.Fatalf("%v: %d %v", body, c, b)
		}
	}
	g := e.expect(200, "", "PATCH", gp, map[string]any{"role": "guest", "expires_at": "2026-12-24T14:00:00Z", "scopes": []any{"lights", "music"}}, oh)
	if g["role"] != "guest" || g["expires_at"] != "2026-12-24T14:00:00Z" || fmt.Sprint(g["scopes"]) != "[lights music]" {
		t.Fatal(g)
	}
	for _, row := range e.list("GET", hh+"/members", oh) {
		_, has := row["expires_at"]
		if has != (row["role"] == "guest") {
			t.Fatalf("only a guest's row carries expires_at: %v", row)
		}
	}
	*clock = clock.Add(time.Hour + 59*time.Minute) // 13:59: a fresh token, a minute before the end
	gTok := e.expect(200, "", "POST", "/auth/login", map[string]any{"email": "guest@example.com", "password": "password1"}, nil)["access_token"].(string)
	if r, ok, _ := e.m.HouseholdRole(ctx, guest, owner.household); !ok || r != authn.RoleGuest {
		t.Fatal(r, ok)
	}
	e.expect(200, "", "GET", "/auth/me", nil, bearerH(gTok))
	// cc's turn tool gate reads the scopes (authn.GuestScoper).
	if sc, g, err := e.m.GuestScopes(ctx, guest, owner.household); err != nil || !g || fmt.Sprint(sc) != "[lights music]" {
		t.Fatal(sc, g, err)
	}

	// The date passes: not a member any more, and refused at sign-in and on the token (401).
	*clock = clock.Add(2 * time.Minute)
	if _, ok, _ := e.m.HouseholdRole(ctx, guest, owner.household); ok {
		t.Fatal("an ended guest is still a member")
	}
	if sc, g, err := e.m.GuestScopes(ctx, guest, owner.household); err != nil || !g || len(sc) != 0 {
		t.Fatal("an ended guest keeps scopes, or stops counting as a guest:", sc, g, err)
	}
	e.expect(401, guestEndedDetail, "GET", "/auth/me", nil, bearerH(gTok))
	if _, err := e.m.VerifyUser(ctx, gTok); err != authn.ErrInvalid {
		t.Fatal(err)
	}
	e.expect(401, guestEndedDetail, "POST", "/auth/login", map[string]any{"email": "guest@example.com", "password": "password1"}, nil)
	// The admin still sees the row and extends it; access comes back.
	oh = bearerH(e.relogin(owner))
	e.expect(400, "User is already a member of this household", "POST", hh+"/members", map[string]any{"user_id": guest}, oh)
	e.expect(200, "", "PATCH", gp, map[string]any{"role": "guest", "expires_at": "2026-12-25T14:00:00Z"}, oh)
	if r, ok, _ := e.m.HouseholdRole(ctx, guest, owner.household); !ok || r != authn.RoleGuest {
		t.Fatal(r, ok)
	}
	// Made a member, the end date goes.
	if m := e.expect(200, "", "PATCH", gp, map[string]any{"role": "member"}, oh); m["expires_at"] != nil || m["role"] != "member" {
		t.Fatal(m)
	}
	*clock = clock.Add(48 * time.Hour)
	if r, ok, _ := e.m.HouseholdRole(ctx, guest, owner.household); !ok || r != authn.RoleMember {
		t.Fatal(r, ok)
	}
	if _, g, _ := e.m.GuestScopes(ctx, guest, owner.household); g {
		t.Fatal("a member counts as a guest")
	}
	// A guest added directly needs the end date too.
	other := e.register()
	oh = bearerH(e.relogin(owner))
	if c, b := e.do("POST", hh+"/members", map[string]any{"user_id": other.id, "role": "guest"}, oh); c != 422 {
		t.Fatal(c, b)
	}
	m = e.expect(201, "", "POST", hh+"/members", map[string]any{"user_id": other.id, "role": "guest", "expires_at": clock.Add(time.Hour).Format(time.RFC3339)}, oh)
	if m["role"] != "guest" || fmt.Sprint(m["scopes"]) != "[]" {
		t.Fatal(m)
	}
	// The kid, a guest here, also joins other's household (a later membership).
	e.expect(200, "", "PATCH", fmt.Sprintf("%s/members/%d", hh, kid), map[string]any{"role": "guest", "expires_at": clock.Add(time.Hour).Format(time.RFC3339)}, oh)
	e.expect(201, "", "POST", "/households/"+other.household+"/members", map[string]any{"user_id": kid}, bearerH(other.access))
	node, key := createNode(e, owner.household, "jarvis-logs")
	nodeMembers := func() string {
		v, err := e.m.ValidateNode(ctx, node, key, "jarvis-logs")
		if err != nil || !v.Valid {
			t.Fatal(v, err)
		}
		return fmt.Sprint(v.HouseholdMemberIDs)
	}
	if got := nodeMembers(); got != fmt.Sprint([]int64{owner.id, kid, guest, other.id}) {
		t.Fatal("a live guest is one of the node's members:", got)
	}
	// Recipes (UserHouseholds) leaves out a guest's household, live or ended.
	if got := households(kid); got != fmt.Sprint([]string{other.household}) {
		t.Fatal("a live guest reaches the household's recipes:", got)
	}
	// A guest who is also a member elsewhere keeps signing in when the guest access ends.
	*clock = clock.Add(2 * time.Hour)
	e.relogin(other)
	if _, ok, _ := e.m.HouseholdRole(ctx, other.id, owner.household); ok {
		t.Fatal("ended guest access still counts")
	}
	// An ended guest isn't a member at the node (speaker ID, presence, memory inject), and a
	// new token names the household that still lets them in.
	if got := nodeMembers(); got != fmt.Sprint([]int64{owner.id, guest}) {
		t.Fatal("an ended guest is still one of the node's members:", got)
	}
	if hh, err := firstHouseholdID(ctx, e.m.deps.DB.Read, kid); err != nil || hh != other.household {
		t.Fatalf("token household %q (%v), want %q", hh, err, other.household)
	}
	for _, id := range []int64{kid, other.id} {
		if got := households(id); got != fmt.Sprint([]string{other.household}) {
			t.Fatal("an ended guest reaches the household's recipes:", got)
		}
	}
}

func TestRoleRank(t *testing.T) {
	order := []role{roleGuest, roleChild, roleMember, rolePowerUser, roleAdmin}
	for i, r := range order {
		if !r.valid() {
			t.Fatal(r)
		}
		for j, req := range order {
			if r.atLeast(req) != (i >= j) {
				t.Fatalf("%s atLeast %s", r, req)
			}
		}
	}
	if role("owner").atLeast(roleChild) {
		t.Fatal("an unknown role ranks lowest")
	}
}
