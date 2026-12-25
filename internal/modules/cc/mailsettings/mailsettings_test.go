package mailsettings

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

// fake answers fixed URLs and MX records; anything else is "not found", and every URL asked for
// is recorded.
type fake struct {
	pages map[string]string
	mx    map[string][]string
	asked []string
}

func (f *fake) resolver() *Resolver {
	return &Resolver{
		Get: func(_ context.Context, url string) (int, []byte, error) {
			f.asked = append(f.asked, url)
			if p, ok := f.pages[url]; ok {
				b, err := os.ReadFile(p)
				return 200, b, err
			}
			return 404, nil, nil
		},
		LookupMX: func(_ context.Context, d string) ([]string, error) {
			if h, ok := f.mx[d]; ok {
				return h, nil
			}
			return nil, errors.New("no such host")
		},
	}
}

func TestLookupTable(t *testing.T) {
	f := &fake{}
	for addr, want := range map[string]Settings{
		"Someone@Yahoo.com": {ProviderName: "Yahoo Mail", IMAPHost: "imap.mail.yahoo.com", IMAPPort: 993, IMAPSecurity: "ssl", SMTPHost: "smtp.mail.yahoo.com", SMTPPort: 465, SMTPSecurity: "ssl", NeedsAppPassword: true},
		"a@gmail.com":       {Provider: "google", ProviderName: "Google"},
		"a@hotmail.com":     {Provider: "microsoft", ProviderName: "Microsoft"},
		"a@me.com":          {Provider: "apple", ProviderName: "Apple iCloud", IMAPHost: "imap.mail.me.com", SMTPPort: 587, SMTPSecurity: "starttls", NeedsAppPassword: true},
	} {
		got, err := f.resolver().Lookup(context.Background(), addr)
		if err != nil || !got.Found || got.Source != "table" {
			t.Fatalf("%s: %+v, %v", addr, got, err)
		}
		if got.Provider != want.Provider || got.ProviderName != want.ProviderName ||
			(want.IMAPHost != "" && got.IMAPHost != want.IMAPHost) || (want.SMTPPort != 0 && got.SMTPPort != want.SMTPPort) ||
			(want.SMTPSecurity != "" && got.SMTPSecurity != want.SMTPSecurity) || got.NeedsAppPassword != want.NeedsAppPassword {
			t.Errorf("%s: got %+v, want %+v", addr, got, want)
		}
	}
	if len(f.asked) != 0 {
		t.Errorf("the table answers without the network, asked %v", f.asked)
	}
}

func TestLookupISPDB(t *testing.T) {
	f := &fake{pages: map[string]string{"https://autoconfig.thunderbird.net/v1.1/posteo.de": "testdata/ispdb-posteo.xml"}}
	got, err := f.resolver().Lookup(context.Background(), "me@posteo.de")
	if err != nil {
		t.Fatal(err)
	}
	want := Settings{Domain: "posteo.de", Found: true, ProviderName: "Posteo", IMAPHost: "posteo.de", IMAPPort: 143, IMAPSecurity: "starttls",
		SMTPHost: "smtp.posteo.de", SMTPPort: 465, SMTPSecurity: "ssl", Source: "ispdb"}
	if got != want {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestLookupAutoconfigOnTheDomain(t *testing.T) {
	f := &fake{pages: map[string]string{"https://autoconfig.example.org/mail/config-v1.1.xml?emailaddress=example.org": "testdata/ispdb-posteo.xml"}}
	got, _ := f.resolver().Lookup(context.Background(), "me@example.org")
	if !got.Found || got.Source != "autoconfig" || got.SMTPHost != "smtp.example.org" {
		t.Errorf("got %+v", got)
	}
}

func TestLookupHostedByGoogleGoesToItsCard(t *testing.T) {
	f := &fake{pages: map[string]string{"https://autoconfig.thunderbird.net/v1.1/school.edu": "testdata/ispdb-workspace.xml"}}
	got, _ := f.resolver().Lookup(context.Background(), "me@school.edu")
	if got.Provider != "google" || got.Source != "ispdb" {
		t.Errorf("got %+v", got)
	}
}

func TestLookupMX(t *testing.T) {
	f := &fake{mx: map[string][]string{"family.net": {"Family-net.mail.protection.outlook.com."}}}
	got, _ := f.resolver().Lookup(context.Background(), "me@family.net")
	if !got.Found || got.Provider != "microsoft" || got.Source != "mx" {
		t.Errorf("got %+v", got)
	}
}

func TestLookupUnknown(t *testing.T) {
	f := &fake{mx: map[string][]string{"tiny.example": {"mx.tiny.example."}}}
	got, err := f.resolver().Lookup(context.Background(), "me@tiny.example")
	if err != nil || got.Found || got.Domain != "tiny.example" || got.IMAPHost != "" {
		t.Errorf("got %+v, %v", got, err)
	}
	if len(f.asked) != 2 || !strings.HasPrefix(f.asked[0], "https://autoconfig.thunderbird.net/") || !strings.HasPrefix(f.asked[1], "https://autoconfig.tiny.example/") {
		t.Errorf("asked %v", f.asked)
	}
}

func TestLookupBadAddress(t *testing.T) {
	f := &fake{}
	for _, addr := range []string{"", "me", "me@", "@x.com", "Me <me@x.com>", "me@localhost", "me@127.0.0.1", "me@[10.0.0.1]",
		"me@x.com/evil", "me@x.com?a", "me@-x.com", "me@x..com", "a@b@c.com", "me@x.com, b@y.com"} {
		if _, err := f.resolver().Lookup(context.Background(), addr); !errors.Is(err, ErrBadAddress) {
			t.Errorf("%q: err %v, want ErrBadAddress", addr, err)
		}
	}
	if len(f.asked) != 0 {
		t.Errorf("a bad address must not reach the network, asked %v", f.asked)
	}
}

func TestParseAutoconfigRejects(t *testing.T) {
	for _, body := range []string{
		"not xml",
		`<clientConfig><emailProvider><incomingServer type="pop3"><hostname>a.com</hostname><port>995</port></incomingServer><outgoingServer type="smtp"><hostname>s.com</hostname><port>465</port></outgoingServer></emailProvider></clientConfig>`,
		`<clientConfig><emailProvider><incomingServer type="imap"><hostname>a.com</hostname><port>993</port></incomingServer></emailProvider></clientConfig>`,
		`<clientConfig><emailProvider><incomingServer type="imap"><hostname>evil host</hostname><port>993</port></incomingServer><outgoingServer type="smtp"><hostname>s.com</hostname><port>465</port></outgoingServer></emailProvider></clientConfig>`,
	} {
		if s, ok := ParseAutoconfig([]byte(body), "x.com"); ok {
			t.Errorf("%q: accepted %+v", body, s)
		}
	}
}

// A domain found through the ISPDB or its own autoconfig file, served by a provider in our
// table, keeps that provider's app-password advice (yahoo.fr is not in the domains table).
func TestLookupXMLKeepsAppPasswordAdvice(t *testing.T) {
	yahoo := providers["yahoo"]
	for url, addr := range map[string]string{
		"https://autoconfig.thunderbird.net/v1.1/yahoo.fr":                             "me@yahoo.fr",
		"https://autoconfig.yahoo.fr/mail/config-v1.1.xml?emailaddress=yahoo.fr":       "me@yahoo.fr",
		"https://autoconfig.example.net/mail/config-v1.1.xml?emailaddress=example.net": "me@example.net",
	} {
		f := &fake{pages: map[string]string{url: "testdata/ispdb-yahoo.xml"}}
		got, _ := f.resolver().Lookup(context.Background(), addr)
		if !got.Found || got.Provider != "" || !got.NeedsAppPassword || got.HelpURL != yahoo.HelpURL || got.IMAPHost != "imap.mail.yahoo.com" {
			t.Errorf("%s via %s: got %+v", addr, url, got)
		}
	}
	f := &fake{pages: map[string]string{"https://autoconfig.thunderbird.net/v1.1/posteo.de": "testdata/ispdb-posteo.xml"}}
	if got, _ := f.resolver().Lookup(context.Background(), "me@posteo.de"); got.NeedsAppPassword || got.HelpURL != "" {
		t.Errorf("posteo.de: got %+v", got)
	}
}
