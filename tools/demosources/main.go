// demosources keeps a demo mailbox, calendar and connector busy for a staging Jarvis, so the
// check-in has new things to sort through the day (docs/dev/demo-sources.md):
//
//	demosources feed  — sends generated mail over SMTPS and puts events on a CalDAV calendar,
//	                    a few items every --every (from tools/pipeline/checkin/pools.json)
//	demosources serve — an MCP connector with one read-only tool, open_tasks, that the
//	                    check-in can use (bearer --key)
//
// The servers it talks to are throwaway test servers (scripts/demo-sources), never real ones.
package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/smtp"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/alexberardi/jarvis-server/tools/pipeline/checkin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: demosources feed|serve [flags]")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch os.Args[1] {
	case "feed":
		err = feed(ctx, os.Args[2:])
	case "serve":
		err = serve(ctx, os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		slog.Error("demosources", "err", err)
		os.Exit(1)
	}
}

type feeder struct {
	smtpAddr, user, pass, to string
	caldav, calUser, calPass string
	insecure                 bool
	pools                    checkin.Pools
}

func feed(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("feed", flag.ExitOnError)
	f := &feeder{}
	fs.StringVar(&f.smtpAddr, "smtp", "localhost:465", "the demo mail server's SMTPS address")
	fs.StringVar(&f.user, "user", "demo@demo.test", "the mailbox's login (mail is sent to it)")
	fs.StringVar(&f.pass, "pass", "demo", "the mailbox's password")
	fs.StringVar(&f.caldav, "caldav", "http://localhost:5232/demo/home/", "the demo calendar collection")
	fs.StringVar(&f.calUser, "cal-user", "demo", "the calendar's login")
	fs.StringVar(&f.calPass, "cal-pass", "demo", "the calendar's password")
	fs.BoolVar(&f.insecure, "insecure", true, "accept the test mail server's self-signed certificate")
	every := fs.Duration("every", 50*time.Minute, "how often a few new items arrive")
	backfill := fs.Bool("backfill", true, "start with a full mailbox and today's events")
	once := fs.Bool("once", false, "one batch, then exit")
	tz := fs.String("tz", "America/New_York", "where the demo household lives")
	_ = fs.Parse(args)
	f.to = f.user
	loc, err := time.LoadLocation(*tz)
	if err != nil {
		return err
	}
	if f.pools, err = checkin.Load(); err != nil {
		return err
	}
	if err := f.ready(ctx); err != nil {
		return err
	}
	rng := rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 7))
	batch := func(full bool) {
		now := time.Now().In(loc)
		items := checkin.Gen(f.pools, rng, now, fmt.Sprintf("demo-%d", now.Unix()))
		if !full && len(items) > 0 {
			items = items[:1+rng.IntN(min(3, len(items)))] // a few at a time, like a real inbox
		}
		for _, it := range items {
			if err := f.deliver(ctx, it); err != nil {
				slog.Warn("demosources: not delivered", "kind", it.Kind, "title", it.Title, "err", err)
				continue
			}
			slog.Info("demosources: delivered", "kind", it.Kind, "class", it.Class, "title", it.Title)
		}
	}
	batch(*backfill)
	if *once {
		return nil
	}
	t := time.NewTicker(*every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			batch(false)
		}
	}
}

// ready waits for the mail server (compose starts everything at once) and makes the calendar.
func (f *feeder) ready(ctx context.Context) error {
	for i := 0; ; i++ {
		c, err := net.DialTimeout("tcp", f.smtpAddr, 5*time.Second)
		if err == nil {
			c.Close()
			break
		}
		if i == 60 {
			return fmt.Errorf("mail server %s never came up: %w", f.smtpAddr, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	body := `<?xml version="1.0"?><C:mkcalendar xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:set><D:prop>` +
		`<D:displayname>Home</D:displayname></D:prop></D:set></C:mkcalendar>`
	for i := 0; ; i++ {
		req, err := http.NewRequestWithContext(ctx, "MKCALENDAR", f.caldav, strings.NewReader(body))
		if err != nil {
			return err
		}
		req.SetBasicAuth(f.calUser, f.calPass)
		req.Header.Set("Content-Type", "application/xml")
		resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
		if err == nil {
			resp.Body.Close()
			// 201 made it; 405/409 it is already there
			if resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusConflict {
				return nil
			}
			err = fmt.Errorf("MKCALENDAR: %s", resp.Status)
		}
		if i == 30 {
			return fmt.Errorf("calendar %s: %w", f.caldav, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func (f *feeder) deliver(ctx context.Context, it checkin.Mail) error {
	if it.Kind == "event" {
		return f.putEvent(ctx, it)
	}
	return f.sendMail(it)
}

// sendMail sends one generated email to the demo mailbox from its made-up sender.
func (f *feeder) sendMail(it checkin.Mail) error {
	from := senderAddress(it.Sender)
	var msg bytes.Buffer
	fmt.Fprintf(&msg, "From: %s <%s>\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@demo.test>\r\n"+
		"Content-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n",
		it.Sender, from, f.to, it.Title, time.Now().Format(time.RFC1123Z), it.ID, it.Snippet)
	host, _, err := net.SplitHostPort(f.smtpAddr)
	if err != nil {
		return err
	}
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 15 * time.Second}, "tcp", f.smtpAddr,
		&tls.Config{ServerName: host, InsecureSkipVerify: f.insecure}) // a throwaway test server's own certificate
	if err != nil {
		return err
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if err := c.Auth(smtp.PlainAuth("", f.user, f.pass, host)); err != nil {
		return err
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	if err := c.Rcpt(f.to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg.Bytes()); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// senderAddress makes "Oak Property Management" into oak.property.management@demo.test.
func senderAddress(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "."):
			b.WriteByte('.')
		}
	}
	local := strings.Trim(b.String(), ".")
	if local == "" {
		local = "someone"
	}
	return local + "@demo.test"
}

// putEvent puts one generated event on the demo calendar: an hour long, from its start.
func (f *feeder) putEvent(ctx context.Context, it checkin.Mail) error {
	start, err := time.Parse(time.RFC3339, it.When)
	if err != nil {
		return err
	}
	const stamp = "20060102T150405Z"
	ics := strings.Join([]string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Jarvis//demosources//EN",
		"BEGIN:VEVENT", "UID:" + it.ID, "DTSTAMP:" + time.Now().UTC().Format(stamp),
		"DTSTART:" + start.UTC().Format(stamp), "DTEND:" + start.Add(time.Hour).UTC().Format(stamp),
		"SUMMARY:" + icsText(it.Title), "DESCRIPTION:" + icsText(it.Snippet), "END:VEVENT", "END:VCALENDAR", ""}, "\r\n")
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, strings.TrimSuffix(f.caldav, "/")+"/"+it.ID+".ics",
		strings.NewReader(ics))
	if err != nil {
		return err
	}
	req.SetBasicAuth(f.calUser, f.calPass)
	req.Header.Set("Content-Type", "text/calendar; charset=utf-8")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("PUT event: %s", resp.Status)
	}
	return nil
}

// icsText escapes iCalendar TEXT (RFC 5545 3.3.11).
func icsText(s string) string {
	return strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\n", `\n`).Replace(s)
}

// demoTasks are open_tasks' answer, dated from today so they are always current.
func demoTasks(now time.Time) map[string]any {
	day := func(n int) string { return now.AddDate(0, 0, n).Format("Monday, January 2") }
	return map[string]any{"tasks": []map[string]string{
		{"title": "Send the Q1 budget draft to Dana", "due": day(1), "project": "Work"},
		{"title": "Book the car's annual inspection", "due": day(4), "project": "Home"},
		{"title": "Return the library books", "due": day(2), "project": "Errands"},
		{"title": "Renew the passport (photos first)", "due": day(9), "project": "Travel"},
		{"title": "Pick a gift for Sam's birthday party", "due": day(3), "project": "Family"},
	}}
}

// connector is the demo MCP server behind a bearer key.
func connector(key string) http.Handler {
	s := mcp.NewServer(&mcp.Implementation{Name: "demo-tasks", Version: "1"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "open_tasks", Description: "The open tasks on the demo project board, with due dates.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			b, err := json.Marshal(demoTasks(time.Now()))
			if err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
		})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func serve(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", ":8790", "where the demo connector listens")
	key := fs.String("key", "", "the bearer key Jarvis's connector sends (required)")
	_ = fs.Parse(args)
	if *key == "" {
		return fmt.Errorf("serve: --key is required")
	}
	srv := &http.Server{Addr: *addr, ReadHeaderTimeout: 10 * time.Second, Handler: connector(*key)}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	slog.Info("demosources: connector listening", "addr", *addr)
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		return err
	}
	return nil
}
