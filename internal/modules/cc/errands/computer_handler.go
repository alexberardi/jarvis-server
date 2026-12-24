package errands

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/computeruse"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/computer"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/dates"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/parse"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/policy"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Computer tasks in errands (docs/agent/COMPUTER_CONTROL.md, plan P3 piece 11): the planner may
// emit a computer_task step when the household has a computer with computer control on; its
// handler drives computer.Loop on that computer. A risky moment (a checkout) parks the errand on
// one confirmation card, a question parks it on a question card, and the run's card shows the
// last few things the task did. Stop sets the task's durable stop flag, whatever kind of errand
// it is in. Each action is decided against the household's rules inside the loop, however the
// errand was started (a live run_errand too), so the step itself is never skipped past them.

const (
	cmdComputer = policy.ToolComputerTask

	// SettingAutoApproveCents is the computer tasks' spend limit (0 = off).
	SettingAutoApproveCents = computer.SettingAutoApproveCents

	// CallbackAnswerStep is a computer task's question card's Continue, with the typed answer.
	CallbackAnswerStep  = "answer_errand_step"
	questionTitlePrefix = "❓ Errand question: "
	progressTitlePrefix = "🖥️ Errand: "

	pausedTitlePrefix  = "⏸️ Paused: "
	pausedText         = "Paused because you used the computer."
	pausedBrowserText  = "Paused while you use Jarvis's browser."
	handOffTitlePrefix = "🔑 Needs you: "

	// attendedTurn is how recent a turn on a computer must be for a desktop task started from it
	// to run on its own (C9).
	attendedTurn = 5 * time.Minute

	// progressIntents is how many of the task's last actions its card lists.
	progressIntents = 5
	// heldResult is a history entry's result for an action held for the user (computer.Loop).
	heldResult = "waiting for the user"
)

// ComputerTasks runs computer_task steps.
type ComputerTasks struct {
	Loop *computer.Loop
	// Targets are the household's computers a computer task may run on (computer control on,
	// the agent's computer tools) for userID's errands, in preference order; off says why there are none, for the user.
	Targets func(ctx context.Context, hh string, userID *int64) (nodeIDs []string, off string)
	// Taught are the saved workflows a step may replay (replay.go; nil: none).
	Taught TaughtWorkflows
	// Source reads the page a step works from: its address, or words to search for (nil: a
	// step's source is ignored).
	Source func(ctx context.Context, householdID, ref string) (computer.Source, error)
	// OpenPage reads the page open in the browser on nodeID when one of refs (the step's
	// source, its goal, the errand's goal) means it ("this page", "the open page"); ok false
	// when none does (nil: never). A desktop task can't look at the browser itself.
	OpenPage func(ctx context.Context, householdID, nodeID string, userID *int64, refs ...string) (src computer.Source, ok bool, err error)
	// KeepDownloads attaches the files a run in Jarvis's own browser downloaded (names in its
	// Downloads) to the errand's result in the inbox: their attachment ids, and a note for the
	// result on any it left out (G5 decision 5; nil: they stay where they are).
	KeepDownloads func(ctx context.Context, householdID string, userID int64, names []string) (ids []string, note string)
}

// computerEntry is computer_task in the planner's menu.
func computerEntry() MenuEntry {
	return MenuEntry{Command: cmdComputer, IsRisky: false,
		Description: "Do a multi-step task on the user's computer: in their browser (shopping, bank sites, forms) " +
			"or in a desktop app. Args: goal, target browser|desktop, site?, app?, success?, source?",
		Args: servertools.Obj(
			"goal", "what to get done, in the user's words with every detail they gave",
			"target", "browser or desktop",
			"site", "the website to start on, e.g. amazon.com (browser)",
			"app", "the app to use (desktop)",
			"success", "how to tell it worked, e.g. an order confirmation page",
			"source", "a web page the task writes from, e.g. an article to summarize into a document: its address, "+
				"or what to search for. A desktop task can't open the browser, so it gets this page's text",
		)}
}

// computerOffered reports whether the household has a computer a computer task can run on.
func (s *Service) computerOffered(ctx context.Context, hh string, userID *int64) bool {
	if s.Computer == nil || s.Computer.Loop == nil || s.Computer.Targets == nil {
		return false
	}
	ids, _ := s.Computer.Targets(ctx, hh, userID)
	return len(ids) > 0
}

type computerHandler struct{}

func (computerHandler) Match(_ *Service, cmd string) bool { return isComputerStep(cmd) }

func (computerHandler) Run(ctx context.Context, s *Service, rc *runCtx, cmd string, args *pyjson.Object, label string, i int) (Result, *Suspend) {
	failed := func(msg string) (Result, *Suspend) { return Result{Command: cmd, Label: label, Error: msg}, nil }
	if s.Computer == nil || s.Computer.Loop == nil {
		return failed("computer tasks are unavailable")
	}
	if rc.workflowID == "" {
		return failed("computer step has no workflow link")
	}
	t := computer.Task{HouseholdID: rc.householdID, UserID: rc.userID, WorkflowID: rc.workflowID, Step: i, NoPurchases: s.childRun(ctx, rc),
		Today: s.now().In(zoneOf(rc.timezone)).Format("Monday, January 2, 2006")}
	// A saved workflow replays (its own goal, targets and success check); anything else is the
	// loop on the step's goal.
	run := func(t computer.Task) computer.Outcome { return s.Computer.Loop.Run(ctx, t) }
	replay := cmd == cmdRunWorkflow || truthyStr(args, ArgTaughtWorkflow) != ""
	if replay {
		wf, params, msg := s.taughtStep(ctx, rc, args)
		if msg != "" {
			return failed(msg)
		}
		run = func(t computer.Task) computer.Outcome { return s.Computer.Loop.Replay(ctx, t, wf, params) }
	} else {
		t.Goal = parse.PyStrip(firstNonEmpty(truthyStr(args, "goal"), rc.goal))
		if req := parse.PyStrip(rc.goal); req != t.Goal {
			t.Request = req
		}
		if rc.wf != nil {
			t.Plan = planLines(rc.wf.Steps, i)
		}
		// The step's goal and the user's own words: the planner may have dropped "last month".
		t.Dates = dates.New(s.now(), rc.timezone).Explain(t.Goal + " . " + rc.goal)
		t.Target = computeruse.Target{Kind: "browser", Site: siteOf(truthyStr(args, "site")), App: parse.PyStrip(truthyStr(args, "app"))}
		if truthyStr(args, "target") == "desktop" {
			t.Target.Kind = "desktop"
		} else {
			t.StartURL = startURL(truthyStr(args, "site"), truthyStr(args, "goal"), rc.goal)
			if t.Target.Site == "" {
				t.Target.Site = siteOf(t.StartURL)
			}
			if t.StartURL == "" && t.Target.Site == "" {
				// "Find the cheapest listing and add it to my cart" names no website: the task
				// starts on a web search and goes where that leads.
				t.StartURL = searchStart
			}
			t.Found = PriorResults(*rc.results)
		}
		if ok := parse.PyStrip(truthyStr(args, "success")); ok != "" {
			t.Success = &computer.SuccessCheck{Screen: ok}
		}
	}
	// A run of this step that hasn't ended is resumed (after its confirmation or question).
	prev, err := s.Computer.Loop.Store.ForStep(ctx, rc.workflowID, i)
	switch {
	case err == nil && (prev.State == computer.RunWaiting || prev.State == computer.RunPaused):
		t.RunID, t.NodeID = prev.ID, prev.NodeID
		if sig := rc.signal; sig != nil {
			t.Approved, t.Answer = sig.Approved, sig.Answer
		}
	case err != nil && !errors.Is(err, computer.ErrNoRun):
		return failed("I couldn't load the computer task: " + err.Error())
	default:
		ids, off := s.Computer.Targets(ctx, rc.householdID, rc.userID)
		if replay || t.Target.Kind == "desktop" {
			// Jarvis's own browser does browser tasks only; a taught workflow was taught on a computer.
			ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == computer.ServerBrowserNode })
			if len(ids) == 0 && off == "" {
				off = "That needs one of your computers with computer control on; Jarvis's own browser only browses websites."
			}
		}
		if len(ids) == 0 {
			return failed(firstNonEmpty(off, "There's no computer with computer control on."))
		}
		t.NodeID = ids[0]
		if t.Target.Kind == "desktop" && rc.wf != nil && rc.wf.Kind == KindAutorun {
			// Nobody tapped Run: it runs on its own only on the computer it was asked for at
			// (CreatePlan checked the turn was recent), never on another one (attended, C9).
			if !slices.Contains(ids, rc.nodeID) {
				return failed("A desktop task runs only on the computer you ask for it at.")
			}
			t.NodeID = rc.nodeID
		}
	}
	if !replay {
		// The page the task writes from, read once the computer is known: the one open in its
		// browser when the step or the request means that page, else the address or search.
		ref := parse.PyStrip(truthyStr(args, "source"))
		var src computer.Source
		var ok bool
		var err error
		if s.Computer.OpenPage != nil && t.Target.Kind == "desktop" && !strings.HasPrefix(ref, "http") {
			src, ok, err = s.Computer.OpenPage(ctx, rc.householdID, t.NodeID, rc.userID, ref, t.Goal, rc.goal)
		}
		if !ok && err == nil && ref != "" && s.Computer.Source != nil {
			src, err = s.Computer.Source(ctx, rc.householdID, ref)
			ok = err == nil
		}
		if err != nil {
			return failed("I couldn't read the source page: " + err.Error())
		}
		if ok {
			t.Source = &src
		}
	}
	w := rc.wf
	if w != nil {
		s.ensureProgressCard(ctx, w, *rc.results)
		t.Progress = func(*computer.Run) { s.updateRanCard(ctx, w, *rc.results, "running", "") }
	}

	out := run(t)
	var note string // a checkout approved within the spend limit, said on the card
	for out.State == computer.StateNeedsApproval {
		limit, ok := s.withinSpendLimit(ctx, rc.householdID, out)
		if !ok {
			break
		}
		note = strings.TrimSpace(note + " " + fmt.Sprintf("Approved on its own: %s is within your %s spend limit.",
			out.Checkout.Price, dollars(limit)))
		if w != nil {
			s.updateRanCard(ctx, w, *rc.results, "running", note)
		}
		t.RunID, t.Answer, t.Approved = out.RunID, "", digests(out.Pending)
		t.ApprovedReason = "within your " + dollars(limit) + " spend limit"
		out = run(t)
	}
	s.log().Info("errands: step (computer)", "run", out.RunID, "state", out.State, "rounds", out.Rounds)
	switch out.State {
	case computer.StateDone:
		msg := strings.TrimSpace(firstNonEmpty(out.Summary, "Done.") + " " + note)
		if out.Checked != "" {
			// What Jarvis checked before reporting it (C4) leads the card.
			did := strings.TrimSpace(strings.TrimSuffix(out.Summary, "Checked: "+out.Checked+"."))
			msg = strings.TrimSpace("Done, checked: " + out.Checked + ". " + did + " " + note)
		}
		res := Result{Command: cmd, Label: label, Success: true, Message: msg, Summary: out.Summary}
		if len(out.Downloads) > 0 {
			files := make([]any, len(out.Downloads))
			for i, f := range out.Downloads {
				files[i] = f
			}
			res.Data = servertools.Obj("downloads", files)
			if t.NodeID == computer.ServerBrowserNode && t.UserID != nil && s.Computer.KeepDownloads != nil {
				ids, left := s.Computer.KeepDownloads(ctx, t.HouseholdID, *t.UserID, out.Downloads)
				if len(ids) > 0 {
					l := make([]any, len(ids))
					for i, id := range ids {
						l[i] = id
					}
					res.Data.Set("attachment_ids", l)
				}
				// The run's "Downloads" is Jarvis's browser's; a model reporting "in ~/Downloads"
				// tells the member to look in their own folder. The note on the card leads.
				res.Message = strings.TrimSpace(left + " " + serverDownloads.ReplaceAllString(res.Message, serverDownloadsIs))
				res.Summary = serverDownloads.ReplaceAllString(res.Summary, serverDownloadsIs)
			}
		}
		return res, nil
	case computer.StateNeedsApproval:
		return Result{}, &Suspend{Cursor: i, Kind: signalApproval, Confirm: true,
			Computer: &computerWait{Checkout: out.Checkout, Pending: out.Pending}}
	case computer.StateAsk:
		return Result{}, &Suspend{Cursor: i, Kind: signalApproval, Confirm: true, Computer: &computerWait{Ask: out.Ask}}
	case computer.StatePaused:
		return Result{}, &Suspend{Cursor: i, Kind: signalApproval, Confirm: true, Computer: &computerWait{Paused: true,
			ServerBrowser: t.NodeID == computer.ServerBrowserNode, HandOff: out.HandOff, Site: out.Site}}
	case computer.StateStopped:
		return Result{Command: cmd, Label: label, Error: firstNonEmpty(out.Summary, "Stopped."), stopped: true}, nil
	}
	return failed(strings.TrimSpace(firstNonEmpty(out.Summary, "the computer task failed") + " " + out.ModelNote))
}

// serverDownloads finds a server-browser run's mentions of its Downloads folder (serverDownloadsIs
// names it).
var serverDownloads = regexp.MustCompile(`(?i)(?:\byour |\bthe )?(?:~/)?\bDownloads\b(?: folder)?`)

const serverDownloadsIs = "Jarvis's browser's downloads"

// computerWait is what a computer step parked on: a confirmation of its held actions (with the
// checkout they complete, when they buy something), a question, or the user taking over the
// computer (Paused).
type computerWait struct {
	Checkout *computer.Checkout
	Pending  []computer.PendingAction
	Ask      string
	Paused   bool
	// ServerBrowser: paused in Jarvis's own browser, taken over in its live view.
	ServerBrowser bool
	// HandOff: paused for the member to sign in or do a robot check on Site there
	// (computer.HandOffSignIn); it stops after HandOffDeadline.
	HandOff, Site string
}

// handOffAsks are what a hand-off's card says the site wants.
var handOffAsks = map[string]string{computer.HandOffSignIn: "wants you to sign in",
	computer.HandOffCaptcha: "wants to check you're not a robot"}

// hasDesktopStep reports whether a plan has a computer task in a desktop app.
func hasDesktopStep(steps []Step) bool {
	for _, st := range steps {
		if parse.PyStrip(st.Command) == cmdComputer && st.Args != nil && truthyStr(st.Args, "target") == "desktop" {
			return true
		}
	}
	return false
}

// hasDesktopReplay is hasDesktopStep counting a taught workflow's replay (run_workflow) whose
// workflow works in a desktop app, or which doesn't name exactly one of uid's workflows (it can't
// be told, so it isn't run unasked).
func (s *Service) hasDesktopReplay(ctx context.Context, hh string, uid *int64, steps []Step) bool {
	if hasDesktopStep(steps) {
		return true
	}
	for _, st := range steps {
		if parse.PyStrip(st.Command) != cmdRunWorkflow {
			continue
		}
		if s.Computer == nil || s.Computer.Taught == nil {
			return true
		}
		ws, err := s.Computer.Taught.Visible(ctx, hh, uid)
		if err != nil {
			return true
		}
		m := computer.MatchWorkflows(ws, parse.PyStrip(truthyStr(st.Args, "name")))
		if len(m) != 1 {
			return true
		}
		for _, ws := range m[0].Steps {
			if ws.Target == "desktop" {
				return true
			}
		}
	}
	return false
}

// attended reports whether the user asked for r a moment ago on a computer a computer task can
// run on: then its desktop tasks may run without a tap (C9).
func (s *Service) attended(ctx context.Context, r DraftRequest) bool {
	if r.TurnAt.IsZero() || s.now().Sub(r.TurnAt) > attendedTurn || s.Computer == nil || s.Computer.Targets == nil {
		return false
	}
	ids, _ := s.Computer.Targets(ctx, r.HouseholdID, r.UserID)
	return slices.Contains(ids, r.NodeID)
}

func digests(pending []computer.PendingAction) []string {
	var out []string
	for _, p := range pending {
		if p.Digest != "" {
			out = append(out, p.Digest)
		}
	}
	return out
}

// withinSpendLimit reports whether a held checkout is approved without asking: the household set
// a spend limit, its price is at most the limit, and everything held is a payment.
func (s *Service) withinSpendLimit(ctx context.Context, hh string, out computer.Outcome) (int64, bool) {
	if s.Settings == nil || out.Checkout == nil || len(out.Pending) == 0 {
		return 0, false
	}
	limit := s.Settings.Int(ctx, SettingAutoApproveCents, settings.Scope{HouseholdID: hh})
	if limit <= 0 {
		return 0, false
	}
	price, ok := priceCents(out.Checkout.Price)
	if !ok || price > limit || out.Checkout.Warning != "" {
		return 0, false // an order that may not be the one asked for is never approved unasked
	}
	for _, p := range out.Pending {
		if p.Category != computeruse.CatPay {
			return 0, false
		}
	}
	return limit, true
}

// priceCents reads a price as the model reports it ("$12.99", "12,99 €", "1,299.00") in cents.
// It is on the auto-pay path, so anything it could under-read fails: more than one number
// ("$12.99 + $5.00 shipping"), or letters other than one currency code ("$1.2k", "Free").
func priceCents(s string) (int64, bool) {
	m := priceRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, false
	}
	n := m[1]
	if i := strings.LastIndexAny(n, ".,"); i >= 0 && len(n)-i-1 == 2 {
		n = strings.NewReplacer(",", "", ".", "").Replace(n[:i]) + "." + n[i+1:]
	} else {
		n = strings.NewReplacer(",", "", ".", "").Replace(n)
	}
	f, err := strconv.ParseFloat(n, 64)
	if err != nil || f < 0 {
		return 0, false
	}
	return int64(math.Round(f * 100)), true
}

// priceRe is one number, with a currency sign or a three-letter code (USD) on either side.
var priceRe = regexp.MustCompile(`^(?:[A-Z]{3}\s*)?[$€£¥₹]?\s*([0-9][0-9.,]*)\s*[$€£¥₹]?(?:\s*[A-Z]{3})?$`)

func dollars(cents int64) string { return fmt.Sprintf("$%d.%02d", cents/100, cents%100) }

// siteOf is a site argument as a host ("https://www.shop.example/x" → "www.shop.example").
func siteOf(site string) string {
	site = strings.TrimSpace(site)
	site = strings.TrimPrefix(strings.TrimPrefix(site, "https://"), "http://")
	if i := strings.IndexAny(site, "/?#"); i >= 0 {
		site = site[:i]
	}
	return strings.ToLower(site)
}

// searchStart is where a browser task that names no website starts.
const searchStart = "https://duckduckgo.com/"

// startURL is where a browser task starts: site when it is a web address, else the first web
// address on site (any site when it is "") in the goals, the step's then the errand's; "" when
// there is none (the executor opens https://<site>). The house model shortens the user's
// http://127.0.0.1:8080/store/ to a host in site, and the store isn't at https://<host>.
func startURL(site string, goals ...string) string {
	site = strings.TrimSpace(site)
	if isWebURL(site) {
		return site
	}
	host := siteOf(site)
	for _, g := range goals {
		for _, w := range strings.Fields(g) {
			w = strings.TrimLeft(strings.TrimRight(w, `.,;:!?)"'`), `("'`)
			if isWebURL(w) && (host == "" || siteOf(w) == host) {
				return w
			}
		}
	}
	return ""
}

func isWebURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// --- cards ---

// ComputerConfirmCard is a computer task's confirmation: its body (what will be bought, or the
// held actions) and metadata.checkout.
func ComputerConfirmCard(co *computer.Checkout, pending []computer.PendingAction) (body string, checkout map[string]any) {
	var lines []string
	if co != nil {
		price := co.Price
		if co.Currency != "" && !strings.Contains(price, co.Currency) && strings.IndexFunc(price, isCurrencySign) < 0 {
			price += " " + co.Currency
		}
		for _, l := range [][2]string{{"Product", co.Product}, {"Price", price}, {"Seller", co.Seller},
			{"Ship to", co.ShipTo}, {"Card", cardLast4(co.Card)}} {
			if l[1] != "" {
				lines = append(lines, l[0]+": "+l[1])
			}
		}
		if co.Warning != "" {
			lines = append(lines, "", "⚠️ This may not be what you asked for: "+co.Warning+".")
		}
		checkout = map[string]any{"product": co.Product, "price": co.Price, "currency": co.Currency,
			"seller": co.Seller, "ship_to": co.ShipTo, "card": co.Card}
	}
	if len(lines) == 0 || len(pending) > 1 {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, "I'll:")
		for _, p := range pending {
			lines = append(lines, "- "+firstNonEmpty(p.Action.Intent, p.Action.Kind))
		}
	}
	return strings.Join(lines, "\n"), checkout
}

func isCurrencySign(r rune) bool { return strings.ContainsRune("$€£¥₹", r) }

func cardLast4(c string) string {
	if c = strings.TrimSpace(c); c == "" {
		return ""
	}
	return "•••• " + c
}

// postComputerCard posts the card a computer step parked on: the confirmation (Approve /
// Cancel) or the question (Continue with an answer / Stop).
func (s *Service) postComputerCard(ctx context.Context, w *workflowRow, i int, cw *computerWait) {
	if s.Cards == nil || i < 0 || i >= len(w.Steps) {
		return
	}
	st := w.Steps[i]
	label := firstNonEmpty(st.Label, parse.PyStrip(st.Command))
	ident := func() map[string]any { return map[string]any{"workflow_id": w.ID, "step": i, "revision": w.Revision} }
	md := map[string]any{"household_id": w.HouseholdID, "workflow_id": w.ID, "revision": w.Revision, "step": i,
		"steps": []Step{st}}
	var title, summary, body string
	switch {
	case cw.Paused:
		title, summary = pausedTitlePrefix+label, pausedText
		body = pausedText + " Tap **Continue** when it's free and Jarvis carries on, or **Stop** to end the errand here."
		if cw.HandOff != "" {
			what := handOffAsks[cw.HandOff]
			title = handOffTitlePrefix + label
			md["hand_off"] = firstNonEmpty(cw.Site, "The site") + " " + what // the live view's Paused line
			summary = md["hand_off"].(string) + "."
			body = summary + " Tap **Watch** to open the errand's live view, **Take over** and do it there, then " +
				"**Hand back** and Jarvis carries on. Jarvis doesn't keep what you type; the site may keep you " +
				"signed in to Jarvis's browser, as any browser would. If nobody does it within an hour, the errand stops."
		} else if cw.ServerBrowser {
			summary = pausedBrowserText
			body = pausedBrowserText + " Hand it back in its live view (**Watch**), or tap **Continue**, and Jarvis carries on; " +
				"**Stop** ends the errand here."
		}
		if cw.ServerBrowser {
			md["live_view"] = true // the apps offer Watch: the errand's page in Jarvis's browser
		}
		md["interactive_elements"] = []any{
			element("continue-step", "Continue", CallbackAnswerStep, ident()),
			element("stop-errand", "Stop", CallbackStop, map[string]any{"workflow_id": w.ID, "revision": w.Revision}),
		}
	case cw.Ask != "":
		answer := ident()
		answer["instruction"] = ""
		title, summary = questionTitlePrefix+label, cw.Ask
		body = cw.Ask + "\n\nType your answer above and tap **Continue**, or tap **Stop** to end the errand here."
		md["editable_fields"] = []any{map[string]any{"label": "Your answer", "initial": "", "data_key": "instruction",
			"input_type": "text", "required": false}}
		md["interactive_elements"] = []any{
			element("continue-step", "Continue", CallbackAnswerStep, answer),
			element("stop-errand", "Stop", CallbackStop, map[string]any{"workflow_id": w.ID, "revision": w.Revision}),
		}
	default:
		lines, co := ComputerConfirmCard(cw.Checkout, cw.Pending)
		title = stepTitlePrefix + label
		summary = "“" + w.DisplayTitle() + "” is ready to go ahead; tap Approve to let it."
		if cw.Checkout != nil && cw.Checkout.Product != "" {
			summary = "Buy " + cw.Checkout.Product + "?"
			if cw.Checkout.Price != "" {
				summary = "Buy " + cw.Checkout.Product + " for " + cw.Checkout.Price + "?"
			}
		}
		body = lines + "\n\nTap **Approve** to go ahead, or **Cancel**: nothing is bought or sent."
		if co != nil {
			md["checkout"] = co
		}
		md["interactive_elements"] = []any{
			element("approve-step", "Approve", CallbackApproveStep, ident()),
			element("stop-errand", "Cancel", CallbackStop, map[string]any{"workflow_id": w.ID, "revision": w.Revision}),
		}
	}
	s.Cards.Post(ctx, Card{HouseholdID: w.HouseholdID, UserID: w.UserID, Title: title, Summary: summary, Body: body,
		Category: planCategory, Metadata: md, Push: true, TargetType: targetType(w.UserID)})
}

// --- progress ---

// hasComputerStep reports whether the run's plan has a computer task.
func (w *workflowRow) hasComputerStep() bool {
	for _, st := range w.Steps {
		if isComputerStep(st.Command) {
			return true
		}
	}
	return false
}

// tracksProgress reports whether the run keeps a card that is updated in place as it goes: an
// autorun run's "Ran on its own" card, or the progress card of an errand with a computer task.
func (w *workflowRow) tracksProgress() bool { return w.Kind == KindAutorun || w.hasComputerStep() }

// ensureProgressCard posts the progress card of an errand the user started, when its computer
// step begins (an autorun run has its "Ran on its own" card already).
func (s *Service) ensureProgressCard(ctx context.Context, w *workflowRow, results []Result) {
	if s.Cards == nil || w.InboxItemID != "" || w.Kind == KindAutorun {
		return
	}
	c := s.ranCardOf(w, s.ranCard(ctx, w, results, "running"), "")
	c.Push = false // the user just tapped Run; the confirmation and the completion push
	id := s.Cards.Post(ctx, c)
	if id == "" {
		return
	}
	w.InboxItemID = id
	if _, err := s.DB.Write.ExecContext(ctx, `UPDATE cc_workflows SET inbox_item_id = ?, updated_at = ? WHERE id = ?`,
		id, dbTime(s.now()), w.ID); err != nil {
		s.log().Warn("errands: store progress card id", "workflow", w.ID, "err", err)
	}
}

// computerProgress is a computer step's line on the card: its last few intents, and while it
// hasn't ended, "Working in <site|app>: <last intent>".
func (s *Service) computerProgress(ctx context.Context, w *workflowRow, i int, st Step) (line string, intents []string, ok bool) {
	if s.Computer == nil || s.Computer.Loop == nil || s.Computer.Loop.Store == nil {
		return "", nil, false
	}
	run, err := s.Computer.Loop.Store.ForStep(ctx, w.ID, i)
	if err != nil {
		return "", nil, false
	}
	for _, h := range run.History {
		// What the task did: not the actions it held for the user, nor the ones that never ran,
		// nor its questions (the question card says those).
		if h.Intent != "" && h.Kind != "ask" && h.Kind != "wait" && h.Result != heldResult && h.Result != "not run" {
			intents = append(intents, h.Intent)
		}
	}
	if len(intents) > progressIntents {
		intents = intents[len(intents)-progressIntents:]
	}
	where := firstNonEmpty(siteOf(truthyStr(st.Args, "site")), parse.PyStrip(truthyStr(st.Args, "app")),
		map[string]string{"desktop": "the app"}[run.Target], "the browser")
	switch run.State {
	case computer.RunRunning:
		line = "Working in " + where
		if len(intents) > 0 {
			line += ": " + intents[len(intents)-1]
		}
	case computer.RunWaiting:
		// Held for a confirmation or a question: the card for it is the next one down.
		line = "Needs your OK to go on in " + where + ": see the card that asks"
		if run.Pending == nil {
			line = "Has a question for you about " + where + ": see the card that asks"
		}
	case computer.RunPaused:
		line = "Paused in " + where + " while you use the computer"
		if run.NodeID == computer.ServerBrowserNode {
			line = "Paused in " + where + " while you use Jarvis's browser"
		}
		if l := HandOffLine(run); l != "" {
			line = l
		}
	}
	return line, intents, true
}

// --- taps ---

// approveComputer is the confirmation's Approve: the run resumes with exactly the held actions'
// digests approved (the loop mints their tokens). ok=false: the step isn't a computer task
// waiting on a confirmation.
func (s *Service) approveComputer(ctx context.Context, w *workflowRow, step int) (resumeJob, bool) {
	if s.Computer == nil || s.Computer.Loop == nil || !isComputerStep(w.Steps[step].Command) {
		return resumeJob{}, false
	}
	run, err := s.Computer.Loop.Store.ForStep(ctx, w.ID, step)
	if err != nil || run.State != computer.RunWaiting || run.Pending == nil {
		return resumeJob{}, false
	}
	j := resumeJob{WorkflowID: w.ID, Step: step - 1, Kind: signalConfirm}
	for _, h := range run.Pending.Actions {
		if h.Digest != "" {
			j.Approved = append(j.Approved, h.Digest)
		}
	}
	return j, true
}

// handleAnswerStep is a computer task's question card's Continue: the run resumes with the typed
// answer (or just carries on without one).
func (s *Service) handleAnswerStep(ctx context.Context, c CallbackContext) CallbackResult {
	if !s.Available() {
		return fail("Errands are unavailable right now.")
	}
	id := dataStr(c.Data, "workflow_id")
	if id == "" {
		return fail("Missing workflow_id")
	}
	step, ok := dataInt(c.Data, "step")
	if !ok {
		return fail("Missing step")
	}
	w, err := s.workflowIn(ctx, id, c.HouseholdID)
	if err != nil {
		return fail("Couldn't load the errand.")
	}
	if w == nil {
		return fail("Errand not found")
	}
	if w.State != "waiting" || w.WaitingOn != signalApproval || w.Cursor != step || step < 0 || step >= len(w.Steps) ||
		!isComputerStep(w.Steps[step].Command) {
		return handled(c.HouseholdID, "That question was already answered.")
	}
	if !revisionsMatch(c.Data["revision"], w.Revision) {
		return fail("This errand was updated — open the latest card.")
	}
	// Continue with nothing typed: yes to what the question proposed (a purchase still asks
	// for its own approval).
	answer := firstNonEmpty(strings.TrimSpace(dataStr(c.Data, "instruction")), "Yes, go ahead as you suggested.")
	if s.Computer == nil || s.Computer.Loop == nil || s.Computer.Loop.Store == nil {
		return fail("Computer tasks are unavailable right now.")
	}
	if run, err := s.Computer.Loop.Store.ForStep(ctx, w.ID, step); err == nil && run.State == computer.RunPaused {
		answer = "" // the Paused card's Continue: there was no question
	}
	if err := s.enqueueResume(ctx, resumeJob{WorkflowID: w.ID, Step: step - 1, Kind: signalConfirm,
		Answer: answer}); err != nil {
		return fail("Couldn't continue the errand.")
	}
	s.log().Info("errands: computer question answered", "workflow", w.ID, "step", step)
	return CallbackResult{Success: true, ContextData: inbox(c.HouseholdID, "👍 Carrying on", "I'll continue “"+w.DisplayTitle()+"”.")}
}

// stopComputer sets the durable stop of the errand's computer task that hasn't ended and tells
// its computer; ended reports that it also lands it stopped (the errand was waiting on it, so
// nothing else will). ok=false: no such task.
func (s *Service) stopComputer(ctx context.Context, workflowID string, ended bool) bool {
	if s.Computer == nil || s.Computer.Loop == nil || s.Computer.Loop.Store == nil {
		return false
	}
	store := s.Computer.Loop.Store
	run, err := store.Active(ctx, workflowID)
	if err != nil {
		return false
	}
	if err := store.RequestStop(ctx, run.ID); err != nil {
		s.log().Warn("errands: computer stop", "run", run.ID, "err", err)
	}
	if ended {
		run.State, run.Pending, run.StopRequested = computer.RunStopped, nil, true
		if err := store.Save(ctx, run); err != nil {
			s.log().Warn("errands: computer stop", "run", run.ID, "err", err)
		}
	}
	if s.Computer.Loop.Exec != nil {
		s.Computer.Loop.Exec.Stop(ctx, run.ID)
	}
	return true
}

// planLines is an errand's steps for the task doing step at: one a line, the done ones said so
// and the task's own marked "->". "" for an errand of one step.
func planLines(steps []Step, at int) string {
	if len(steps) < 2 {
		return ""
	}
	var b strings.Builder
	for j, st := range steps {
		name := strings.Join(strings.Fields(firstNonEmpty(st.Label, st.Command)), " ")
		switch {
		case j < at:
			fmt.Fprintf(&b, "   %d. %s (done)\n", j+1, name)
		case j == at:
			fmt.Fprintf(&b, "-> %d. %s\n", j+1, name)
		default:
			fmt.Fprintf(&b, "   %d. %s\n", j+1, name)
		}
	}
	return b.String()
}

// HandOffAsk is what a run paused on a hand-off waits for ("example.com wants you to sign in");
// "" when it isn't one.
func HandOffAsk(run *computer.Run) string {
	reason, site := computer.HandOffOf(run)
	if reason == "" {
		return ""
	}
	return firstNonEmpty(site, "the site") + " " + handOffAsks[reason]
}

// HandOffLine is HandOffAsk as a progress line; "" when the run isn't on a hand-off.
func HandOffLine(run *computer.Run) string {
	if ask := HandOffAsk(run); ask != "" {
		return "Paused: " + ask + ". Take it over in its live view"
	}
	return ""
}

// handOffAt is the hand-off (computer.HandOffOf) errand id's computer step i is paused on.
func (s *Service) handOffAt(ctx context.Context, id string, i int) (reason, site string) {
	if s.Computer == nil || s.Computer.Loop == nil || s.Computer.Loop.Store == nil {
		return "", ""
	}
	run, err := s.Computer.Loop.Store.ForStep(ctx, id, i)
	if err != nil {
		return "", ""
	}
	return computer.HandOffOf(run)
}

// ContinuePaused carries on errand id's computer step paused for the user (the live view's Hand
// back, as its Paused card's Continue); false when it isn't paused there.
func (s *Service) ContinuePaused(ctx context.Context, hh, id string) (bool, error) {
	if !s.Available() || s.Computer == nil || s.Computer.Loop == nil || s.Computer.Loop.Store == nil {
		return false, nil
	}
	w, err := s.workflowIn(ctx, id, hh)
	if err != nil || w == nil {
		return false, err
	}
	step := w.Cursor
	if w.State != "waiting" || w.WaitingOn != signalApproval || step < 0 || step >= len(w.Steps) || !isComputerStep(w.Steps[step].Command) {
		return false, nil
	}
	if run, err := s.Computer.Loop.Store.ForStep(ctx, w.ID, step); err != nil || run.State != computer.RunPaused {
		return false, nil
	}
	if err := s.enqueueResume(ctx, resumeJob{WorkflowID: w.ID, Step: step - 1, Kind: signalConfirm}); err != nil {
		return false, err
	}
	s.log().Info("errands: computer task handed back", "workflow", w.ID, "step", step)
	return true, nil
}
