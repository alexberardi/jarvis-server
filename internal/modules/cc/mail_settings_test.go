package cc

import (
	"context"
	"errors"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/mailsettings"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// Any member looks an address up in their household; the answer is the resolver's, and a bad
// address is a 400 that names the field.
func TestMailSettingsRoute(t *testing.T) {
	e := newEnv(t)
	e.m.MailSettings = &mailsettings.Resolver{
		Get:      func(context.Context, string) (int, []byte, error) { return 404, nil, nil },
		LookupMX: func(context.Context, string) ([]string, error) { return nil, errors.New("none") },
	}
	member := e.auth.addUser(6, "hh1", authn.RoleMember)
	path := "/api/v0/mobile/household/hh1/mail-settings?address="

	got := e.do("GET", path+"me%40yahoo.com", nil, bearer(member)).want(200).json()
	if got["found"] != true || got["provider_name"] != "Yahoo Mail" || got["imap_host"] != "imap.mail.yahoo.com" || got["needs_app_password"] != true {
		t.Fatalf("yahoo = %v", got)
	}
	if got := e.do("GET", path+"me%40nowhere.example", nil, bearer(member)).want(200).json(); got["found"] != false || got["domain"] != "nowhere.example" {
		t.Fatalf("unknown = %v", got)
	}
	e.do("GET", path+"nope", nil, bearer(member)).detail(400, "address: "+mailsettings.ErrBadAddress.Error())
	e.do("GET", "/api/v0/mobile/household/hh-other/mail-settings?address=me%40yahoo.com", nil, bearer(member)).detail(403, "Not a member of this household")
}
