// Package mailsettings finds an email address's IMAP and SMTP servers (docs/SIMPLE-SETUP.md N9),
// the way mail apps do: a built-in table for the big providers, then Mozilla's ISP database,
// then the domain's own autoconfig file, then a guess from its MX records.
//
// The domain comes from the person, so every fetch goes through the SSRF guard (public
// addresses only, redirects re-checked, a size cap) to two fixed URL shapes, and the domain
// must be a plain host name before it is put in either.
package mailsettings

import (
	"context"
	"encoding/xml"
	"errors"
	"net"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/ssrf"
)

// Settings is what the lookup found. Provider is set for the three providers that have their
// own Connect card (google, microsoft, apple): the screens send the person there instead.
type Settings struct {
	Domain           string `json:"domain"`
	Found            bool   `json:"found"`
	Provider         string `json:"provider"`
	ProviderName     string `json:"provider_name"`
	IMAPHost         string `json:"imap_host"`
	IMAPPort         int    `json:"imap_port"`
	IMAPSecurity     string `json:"imap_security"` // "ssl" or "starttls"
	SMTPHost         string `json:"smtp_host"`
	SMTPPort         int    `json:"smtp_port"`
	SMTPSecurity     string `json:"smtp_security"`
	NeedsAppPassword bool   `json:"needs_app_password"`
	HelpURL          string `json:"help_url"`
	// Source is where the servers came from: table, ispdb, autoconfig or mx.
	Source string `json:"source"`
}

// ErrBadAddress is an address that is not one plain email address with a host-name domain.
var ErrBadAddress = errors.New("enter an email address, like name@example.com")

// Resolver looks addresses up. Zero values use the network; the hooks exist for tests.
type Resolver struct {
	// Get fetches a URL (default: the SSRF-guarded fetcher, 5 s, 256 KiB).
	Get func(ctx context.Context, url string) (int, []byte, error)
	// LookupMX resolves a domain's MX hosts (default net.DefaultResolver).
	LookupMX func(ctx context.Context, domain string) ([]string, error)
}

var fetcher = &ssrf.Fetcher{Timeout: 5 * time.Second, MaxRedirects: 2, MaxBytes: 256 << 10}

func (r *Resolver) get(ctx context.Context, url string) (int, []byte, error) {
	if r.Get != nil {
		return r.Get(ctx, url)
	}
	return fetcher.Get(ctx, url, http.Header{"Accept": {"application/xml, text/xml"}})
}

func (r *Resolver) mx(ctx context.Context, domain string) ([]string, error) {
	if r.LookupMX != nil {
		return r.LookupMX(ctx, domain)
	}
	recs, err := net.DefaultResolver.LookupMX(ctx, domain)
	hosts := make([]string, 0, len(recs))
	for _, rec := range recs {
		hosts = append(hosts, rec.Host)
	}
	return hosts, err
}

var hostname = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

// Domain returns address's domain, lower case, or ErrBadAddress.
func Domain(address string) (string, error) {
	a, err := mail.ParseAddress(strings.TrimSpace(address))
	if err != nil || a.Name != "" {
		return "", ErrBadAddress
	}
	at := strings.LastIndexByte(a.Address, '@')
	d := strings.TrimSuffix(strings.ToLower(a.Address[at+1:]), ".")
	if at < 1 || len(d) > 253 || !hostname.MatchString(d) {
		return "", ErrBadAddress
	}
	return d, nil
}

// Lookup finds address's settings. Found is false when nothing knew the domain; err is only
// ErrBadAddress or the context ending (a provider that doesn't answer is just not found).
func (r *Resolver) Lookup(ctx context.Context, address string) (Settings, error) {
	d, err := Domain(address)
	if err != nil {
		return Settings{}, err
	}
	s, ok := fromTable(d)
	if !ok {
		s, ok = r.fromXML(ctx, "https://autoconfig.thunderbird.net/v1.1/"+d, d, "ispdb")
	}
	if !ok {
		s, ok = r.fromXML(ctx, "https://autoconfig."+d+"/mail/config-v1.1.xml?emailaddress="+d, d, "autoconfig")
	}
	if !ok {
		s, ok = r.fromMX(ctx, d)
	}
	if err := ctx.Err(); err != nil {
		return Settings{}, err
	}
	s.Domain, s.Found = d, ok
	return s, nil
}

func (r *Resolver) fromXML(ctx context.Context, url, domain, source string) (Settings, bool) {
	status, body, err := r.get(ctx, url)
	if err != nil || status != http.StatusOK {
		return Settings{}, false
	}
	s, ok := ParseAutoconfig(body, domain)
	s.Source = source
	for _, p := range providers {
		if p.IMAPHost != s.IMAPHost {
			continue
		}
		if p.Provider != "" {
			// A domain hosted by Google, Microsoft or Apple goes to that provider's card.
			s = p
		} else {
			// Another provider we know: keep the file's servers, add our password advice.
			s.NeedsAppPassword, s.HelpURL = p.NeedsAppPassword, p.HelpURL
		}
		s.Source = source
		break
	}
	return s, ok
}

// fromMX guesses from the domain's mail servers: a custom domain on Google Workspace,
// Microsoft 365, iCloud or another big provider uses that provider's settings.
func (r *Resolver) fromMX(ctx context.Context, domain string) (Settings, bool) {
	hosts, err := r.mx(ctx, domain)
	if err != nil {
		return Settings{}, false
	}
	for _, h := range hosts {
		h = strings.TrimSuffix(strings.ToLower(h), ".")
		for suffix, key := range mxProviders {
			if h == suffix || strings.HasSuffix(h, "."+suffix) {
				s := providers[key]
				s.Source = "mx"
				return s, true
			}
		}
	}
	return Settings{}, false
}

type server struct {
	Type       string `xml:"type,attr"`
	Hostname   string `xml:"hostname"`
	Port       int    `xml:"port"`
	SocketType string `xml:"socketType"`
}

// ParseAutoconfig reads a Thunderbird autoconfig file (the ISPDB's format): the first IMAP
// incoming server and the first SMTP outgoing one, with %EMAILDOMAIN% filled in.
func ParseAutoconfig(body []byte, domain string) (Settings, bool) {
	var doc struct {
		Provider struct {
			DisplayName string   `xml:"displayName"`
			Incoming    []server `xml:"incomingServer"`
			Outgoing    []server `xml:"outgoingServer"`
		} `xml:"emailProvider"`
	}
	if xml.Unmarshal(body, &doc) != nil {
		return Settings{}, false
	}
	pick := func(list []server, kind string) (server, bool) {
		for _, s := range list {
			s.Hostname = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s.Hostname), "%EMAILDOMAIN%", domain))
			if s.Type == kind && hostname.MatchString(s.Hostname) && s.Port > 0 && s.Port < 65536 {
				return s, true
			}
		}
		return server{}, false
	}
	in, okIn := pick(doc.Provider.Incoming, "imap")
	out, okOut := pick(doc.Provider.Outgoing, "smtp")
	if !okIn || !okOut {
		return Settings{}, false
	}
	return Settings{
		ProviderName: strings.TrimSpace(doc.Provider.DisplayName),
		IMAPHost:     in.Hostname, IMAPPort: in.Port, IMAPSecurity: security(in.SocketType, in.Port),
		SMTPHost: out.Hostname, SMTPPort: out.Port, SMTPSecurity: security(out.SocketType, out.Port),
	}, true
}

func security(socketType string, port int) string {
	switch strings.ToUpper(socketType) {
	case "SSL":
		return "ssl"
	case "STARTTLS":
		return "starttls"
	}
	if port == 993 || port == 465 {
		return "ssl"
	}
	return "starttls"
}

func entry(name, imap string, imapPort int, smtp string, smtpPort int, appPassword bool, help string) Settings {
	return Settings{
		ProviderName: name,
		IMAPHost:     imap, IMAPPort: imapPort, IMAPSecurity: security("", imapPort),
		SMTPHost: smtp, SMTPPort: smtpPort, SMTPSecurity: security("", smtpPort),
		NeedsAppPassword: appPassword, HelpURL: help, Source: "table",
	}
}

// providers are the big ones, by key. google, microsoft and apple have their own cards.
var providers = func() map[string]Settings {
	p := map[string]Settings{
		"google":    entry("Google", "imap.gmail.com", 993, "smtp.gmail.com", 465, false, ""),
		"microsoft": entry("Microsoft", "outlook.office365.com", 993, "smtp.office365.com", 587, false, ""),
		"apple":     entry("Apple iCloud", "imap.mail.me.com", 993, "smtp.mail.me.com", 587, true, "https://account.apple.com/account/manage"),
		"yahoo":     entry("Yahoo Mail", "imap.mail.yahoo.com", 993, "smtp.mail.yahoo.com", 465, true, "https://help.yahoo.com/kb/SLN15241.html"),
		"aol":       entry("AOL Mail", "imap.aol.com", 993, "smtp.aol.com", 465, true, "https://help.aol.com/articles/Create-and-manage-app-password"),
		"fastmail":  entry("Fastmail", "imap.fastmail.com", 993, "smtp.fastmail.com", 465, true, "https://www.fastmail.help/hc/en-us/articles/360058752854"),
		"gmx":       entry("GMX", "imap.gmx.com", 993, "mail.gmx.com", 587, false, ""),
		"zoho":      entry("Zoho Mail", "imap.zoho.com", 993, "smtp.zoho.com", 465, true, "https://www.zoho.com/mail/help/adminconsole/two-factor-authentication.html#alink5"),
		"mailcom":   entry("Mail.com", "imap.mail.com", 993, "smtp.mail.com", 587, false, ""),
		"yandex":    entry("Yandex Mail", "imap.yandex.com", 993, "smtp.yandex.com", 465, true, "https://yandex.com/support/id/authorization/app-passwords.html"),
	}
	for _, k := range []string{"google", "microsoft", "apple"} {
		s := p[k]
		s.Provider = k
		p[k] = s
	}
	return p
}()

// domains maps well-known mail domains to providers.
var domains = map[string]string{
	"gmail.com": "google", "googlemail.com": "google",
	"outlook.com": "microsoft", "hotmail.com": "microsoft", "live.com": "microsoft", "msn.com": "microsoft",
	"hotmail.co.uk": "microsoft", "outlook.co.uk": "microsoft", "live.co.uk": "microsoft", "passport.com": "microsoft",
	"icloud.com": "apple", "me.com": "apple", "mac.com": "apple",
	"yahoo.com": "yahoo", "ymail.com": "yahoo", "rocketmail.com": "yahoo", "yahoo.co.uk": "yahoo", "yahoo.ca": "yahoo",
	"aol.com": "aol", "aim.com": "aol",
	"fastmail.com": "fastmail", "fastmail.fm": "fastmail",
	"gmx.com": "gmx", "gmx.net": "gmx", "gmx.de": "gmx", "gmx.us": "gmx",
	"zoho.com": "zoho", "zohomail.com": "zoho",
	"mail.com":   "mailcom",
	"yandex.com": "yandex", "yandex.ru": "yandex",
}

// mxProviders maps MX host suffixes to providers, for custom domains.
var mxProviders = map[string]string{
	"google.com": "google", "googlemail.com": "google",
	"outlook.com":         "microsoft",
	"icloud.com":          "apple",
	"yahoodns.net":        "yahoo",
	"messagingengine.com": "fastmail",
	"zoho.com":            "zoho", "zoho.eu": "zoho",
}

func fromTable(domain string) (Settings, bool) {
	key, ok := domains[domain]
	if !ok {
		return Settings{}, false
	}
	return providers[key], true
}
