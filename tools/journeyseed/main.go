// Command journeyseed is the Google side of the E2E journey lane (scripts/e2e journey,
// docs/dev/e2e.md). It reads the test account's sign-in from the env file `loop google-consent`
// writes (GOOGLE_REFRESH_TOKEN, GOOGLE_CLIENT_ID, GOOGLE_CLIENT_SECRET; GOOGLE_EMAIL optional)
// and never prints, logs or passes on a token:
//
//	journeyseed signin --env FILE --home DIR --household HH --user UID
//	    stores it as the member's (and the home's) Google sign-in in a sandbox's database
//	journeyseed google --env FILE --tz ZONE
//	    makes sure the account has its loop-journey-<date> events today and tomorrow and today's
//	    loop-journey-mail-<date> in the inbox (looks each up first: a rerun adds nothing), and
//	    prints {"today", "tomorrow", "mail"}: the titles the chat must name
//	journeyseed scan --env FILE DIR
//	    fails, naming the files, when any file under DIR holds the token, the client secret or
//	    an access token
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/alexberardi/jarvis-server/internal/modules/cc"
	"github.com/alexberardi/jarvis-server/internal/platform/db"
)

const defaultEmail = "jarvisautomationtest@gmail.com"

var (
	calendarURL = "https://www.googleapis.com/calendar/v3/calendars/primary/events"
	gmailURL    = "https://gmail.googleapis.com/gmail/v1/users/me/messages"
)

var googleEndpoint = oauth2.Endpoint{AuthURL: "https://accounts.google.com/o/oauth2/v2/auth", TokenURL: "https://oauth2.googleapis.com/token"}

func main() {
	if len(os.Args) < 2 {
		fail(errors.New("usage: journeyseed signin|google|scan ..."))
	}
	var err error
	switch os.Args[1] {
	case "signin":
		err = signin(os.Args[2:])
	case "google":
		err = google(os.Args[2:])
	case "scan":
		err = scan(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "journeyseed:", err)
	os.Exit(1)
}

// account is the env file's test account.
type account struct{ refresh, clientID, secret, email string }

func readEnv(path string) (account, error) {
	f, err := os.Open(path)
	if err != nil {
		return account{}, err
	}
	defer f.Close()
	v := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(sc.Text()), "export "))
		k, val, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		v[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(val), `"'`)
	}
	a := account{v["GOOGLE_REFRESH_TOKEN"], v["GOOGLE_CLIENT_ID"], v["GOOGLE_CLIENT_SECRET"], v["GOOGLE_EMAIL"]}
	if a.email == "" {
		a.email = defaultEmail
	}
	if a.refresh == "" || a.clientID == "" || a.secret == "" {
		return a, fmt.Errorf("%s: needs GOOGLE_REFRESH_TOKEN, GOOGLE_CLIENT_ID and GOOGLE_CLIENT_SECRET", path)
	}
	return a, sc.Err()
}

func (a account) config() *oauth2.Config {
	return &oauth2.Config{ClientID: a.clientID, ClientSecret: a.secret, Endpoint: googleEndpoint}
}

// token is a fresh access token and the scopes the account granted.
func (a account) token(ctx context.Context) (*oauth2.Token, error) {
	tok, err := a.config().TokenSource(ctx, &oauth2.Token{RefreshToken: a.refresh}).Token()
	if err != nil {
		return nil, fmt.Errorf("refreshing the test account's Google token: %w", redactErr(err, a))
	}
	return tok, nil
}

func signin(args []string) error {
	fl := flag.NewFlagSet("signin", flag.ExitOnError)
	envFile, home, hh := fl.String("env", "", "the google-journey.env"), fl.String("home", "", "the sandbox's JARVIS_HOME"), fl.String("household", "", "household id")
	uid := fl.Int64("user", 0, "the member's user id")
	_ = fl.Parse(args)
	a, err := readEnv(*envFile)
	if err != nil {
		return err
	}
	ctx := context.Background()
	tok, err := a.token(ctx) // the refresh token works before jarvisd gets it
	if err != nil {
		return err
	}
	scopes, _ := tok.Extra("scope").(string)
	d, err := db.Open(ctx, filepath.Join(*home, "jarvis.db"))
	if err != nil {
		return err
	}
	defer d.Close()
	if err := cc.SeedAccountSignIn(ctx, d, *home, cc.SeededSignIn{Household: *hh, UserID: *uid, Provider: "google", Email: a.email,
		Scopes: scopes, ClientID: a.clientID, ClientSecret: a.secret, RefreshToken: a.refresh}); err != nil {
		return err
	}
	fmt.Printf("signed in %s for user %d (scopes: %s)\n", a.email, *uid, scopes)
	return nil
}

// Titles is what google seeds and the chat must name.
type Titles struct {
	Today    string `json:"today"`
	Tomorrow string `json:"tomorrow"`
	Mail     string `json:"mail"`
}

func titlesFor(day time.Time) Titles {
	d := day.Format("2006-01-02")
	return Titles{Today: "loop-journey-" + d, Tomorrow: "loop-journey-" + day.AddDate(0, 0, 1).Format("2006-01-02"), Mail: "loop-journey-mail-" + d}
}

func google(args []string) error {
	fl := flag.NewFlagSet("google", flag.ExitOnError)
	envFile, tz := fl.String("env", "", "the google-journey.env"), fl.String("tz", "UTC", "the household's time zone")
	_ = fl.Parse(args)
	a, err := readEnv(*envFile)
	if err != nil {
		return err
	}
	loc, err := time.LoadLocation(*tz)
	if err != nil {
		return err
	}
	ctx := context.Background()
	tok, err := a.token(ctx)
	if err != nil {
		return err
	}
	g := &api{c: oauth2.NewClient(ctx, oauth2.StaticTokenSource(tok)), a: a}
	now := time.Now().In(loc)
	t := titlesFor(now)
	for i, title := range []string{t.Today, t.Tomorrow} {
		y, m, d := now.AddDate(0, 0, i).Date()
		if err := g.ensureEvent(title, time.Date(y, m, d, 12, 0, 0, 0, loc), *tz); err != nil {
			return err
		}
	}
	if err := g.ensureMail(t.Mail); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(t)
}

type api struct {
	c *http.Client
	a account
}

// do sends a JSON request and decodes the reply into out; an error carries Google's own words.
func (g *api) do(method, u string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, u, r)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := g.c.Do(req)
	if err != nil {
		return redactErr(err, g.a)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode/100 != 2 {
		return redactErr(fmt.Errorf("%s %s: %d %s", method, strings.SplitN(u, "?", 2)[0], res.StatusCode, bytes.TrimSpace(b)), g.a)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

// ensureEvent adds a one-hour event called title at start on the primary calendar, unless that
// day has one already.
func (g *api) ensureEvent(title string, start time.Time, tz string) error {
	base := calendarURL
	day := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location())
	q := url.Values{"q": {title}, "singleEvents": {"true"}, "timeMin": {day.Format(time.RFC3339)}, "timeMax": {day.AddDate(0, 0, 1).Format(time.RFC3339)}}
	var list struct {
		Items []struct {
			Summary string `json:"summary"`
		} `json:"items"`
	}
	if err := g.do("GET", base+"?"+q.Encode(), nil, &list); err != nil {
		return err
	}
	for _, e := range list.Items {
		if e.Summary == title {
			return nil
		}
	}
	at := func(t time.Time) map[string]string {
		return map[string]string{"dateTime": t.Format(time.RFC3339), "timeZone": tz}
	}
	return g.do("POST", base, map[string]any{"summary": title, "start": at(start), "end": at(start.Add(time.Hour))}, nil)
}

// ensureMail puts a mail called subject in the inbox, unread, unless there is one.
func (g *api) ensureMail(subject string) error {
	base := gmailURL
	var list struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	if err := g.do("GET", base+"?"+url.Values{"q": {`subject:"` + subject + `"`}}.Encode(), nil, &list); err != nil {
		return err
	}
	if len(list.Messages) > 0 {
		return nil
	}
	raw := "From: Jarvis journey <" + g.a.email + ">\r\nTo: " + g.a.email + "\r\nSubject: " + subject +
		"\r\nDate: " + time.Now().Format(time.RFC1123Z) + "\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n" +
		"The E2E journey lane's mail for " + subject + ".\r\n"
	return g.do("POST", base, map[string]any{"raw": base64.RawURLEncoding.EncodeToString([]byte(raw)), "labelIds": []string{"INBOX", "UNREAD"}}, nil)
}

// accessToken is a Google access token's shape (they are never written anywhere by the lane).
var accessToken = regexp.MustCompile(`ya29\.[0-9A-Za-z_\-]{20,}`)

// redactErr is err with the account's secrets taken out, should a library ever quote them.
func redactErr(err error, a account) error {
	s := err.Error()
	for _, v := range []string{a.refresh, a.secret} {
		s = strings.ReplaceAll(s, v, "[redacted]")
	}
	return errors.New(accessToken.ReplaceAllString(s, "ya29.[redacted]"))
}

// leaks is the files under dir that hold one of a's secrets or an access token.
func leaks(dir string, a account) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if bytes.Contains(b, []byte(a.refresh)) || bytes.Contains(b, []byte(a.secret)) || accessToken.Match(b) {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, rel)
		}
		return nil
	})
	return out, err
}

func scan(args []string) error {
	fl := flag.NewFlagSet("scan", flag.ExitOnError)
	envFile := fl.String("env", "", "the google-journey.env")
	_ = fl.Parse(args)
	if fl.NArg() != 1 {
		return errors.New("scan: one directory")
	}
	a, err := readEnv(*envFile)
	if err != nil {
		return err
	}
	bad, err := leaks(fl.Arg(0), a)
	if err != nil {
		return err
	}
	if len(bad) > 0 {
		return fmt.Errorf("a Google secret is in the run's files (delete them): %s", strings.Join(bad, ", "))
	}
	fmt.Println("no Google secret in", fl.Arg(0))
	return nil
}
