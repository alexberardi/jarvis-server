package cc

import (
	"context"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/computer"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
)

// Computer control's switch (docs/agent/COMPUTER-CONTROL.md C11): each computer opts in with
// "Computer control" in its agent's menu, off by default. The agent reports it in the heartbeat
// as the computer_control capability ("on" / "off"; an older agent reports nothing, which is
// off) and enforces it itself (C8). Here, computer tools and computer-task errands only target
// computers with it on; with none on, a request that needs one gets "computer control is off"
// and where to turn it on, never a fallback.

// capComputerControl is the heartbeat capability; capOn its value when on.
const (
	capComputerControl = "computer_control"
	capOn              = "on"
)

// computerNode is one of the household's computers (a desktop agent).
type computerNode struct {
	id, name  string
	reachable bool // connected now (targets puts these first)
}

// computerControl is a household's computers by their switch.
type computerControl struct{ on, off []computerNode }

// computerOn reports whether the node is a computer whose switch is on.
func (n *nodeRow) computerOn() bool {
	return n != nil && n.desktop() && n.caps()[capComputerControl] == capOn
}

// computerControl lists the household's active computers by their switch.
func (m *Module) computerControl(ctx context.Context, hh string) (computerControl, error) {
	var out computerControl
	all, err := m.householdComputers(ctx, hh)
	if err != nil {
		return out, err
	}
	for _, c := range all {
		n := computerNode{id: c.row.nodeID, name: c.name}
		if c.row.computerOn() {
			n.reachable = m.nodeReachable(c.row)
			out.on = append(out.on, n)
		} else {
			out.off = append(out.off, n)
		}
	}
	// A task goes to the first: a computer that is on and connected comes before one that is
	// asleep or shut down with its switch still on (found live: the errand went to an offline
	// computer while another was waiting).
	reachableFirst(out.on)
	return out, nil
}

// reachableFirst puts the connected computers first, each group in its own order.
func reachableFirst(on []computerNode) {
	sort.SliceStable(on, func(i, j int) bool { return on[i].reachable && !on[j].reachable })
}

// targets are the node ids a computer task may run on: the computers with the switch on.
func (c computerControl) targets() []string {
	ids := make([]string, len(c.on))
	for i, n := range c.on {
		ids[i] = n.id
	}
	return ids
}

// targetsWith is targets with Jarvis's own browser when serverBrowser (G5): after the connected
// computers, before the ones asleep or off, so a browser task runs there when no computer can.
// The errand step never gives it a desktop task.
func (c computerControl) targetsWith(serverBrowser bool) []string {
	ids := c.targets()
	if !serverBrowser {
		return ids
	}
	n := 0
	for _, x := range c.on {
		if x.reachable {
			n++
		}
	}
	return slices.Insert(ids, n, computer.ServerBrowserNode)
}

// offMessage says computer control is off and where to turn it on.
func (c computerControl) offMessage() string {
	if len(c.off) == 0 {
		return `Computer control needs the Jarvis Automation agent on a computer: set it up there, then turn on "Computer control" in its menu.`
	}
	var names []string
	for _, n := range c.off {
		if n.name != "" {
			names = append(names, n.name)
		}
	}
	where := "your computer"
	if len(names) > 0 {
		where = strings.Join(names, " or ")
	}
	return `Computer control is off. Turn it on with "Computer control" in the Jarvis Automation menu on ` + where + "."
}

// withoutComputerTools drops a node's tools and commands whose name drop reports: its
// computer-control tools (computeruse.IsInternalTool), offered only for a computer whose switch is
// on, or the switch and recorder tools (computeruse.IsServerOnlyTool), never offered.
func withoutComputerTools(tools, commands []*pyjson.Object, drop func(string) bool) ([]*pyjson.Object, []*pyjson.Object) {
	var keptTools, keptCmds []*pyjson.Object
	for _, t := range tools {
		if !drop(toolName(t)) {
			keptTools = append(keptTools, t)
		}
	}
	for _, c := range commands {
		if !drop(toolName2(c)) {
			keptCmds = append(keptCmds, c)
		}
	}
	return keptTools, keptCmds
}

// computerControlOff is offMessage when a request for goal needs a computer and no computer in
// the household has the switch on (nor Jarvis's own browser, for member uid), else "". With phone calls on, the errand planner may do it by
// phone instead (make_phone_call: "order a pie from Tony's"), so it is let through to the planner.
// A failed lookup is logged and lets it through: the agent refuses on its own (C8).
func (m *Module) computerControlOff(ctx context.Context, hh string, uid *int64, goal string) string {
	if !needsComputer(goal) || m.phoneCallsEnabled(ctx, hh) {
		return ""
	}
	cc, err := m.computerControl(ctx, hh)
	if err != nil {
		m.deps.Log.Warn("cc: computer control lookup", "household", hh, "err", err)
		return ""
	}
	if len(cc.on) > 0 || m.serverBrowserFor(ctx, hh, uid) {
		return ""
	}
	return m.offMessage(ctx, cc, hh)
}

// offMessage is cc.offMessage, telling a member who switched Jarvis's own browser off for their
// errands that it would otherwise do.
func (m *Module) offMessage(ctx context.Context, cc computerControl, hh string) string {
	if m.serverBrowserOn(ctx, hh) {
		return cc.offMessage() + " Or turn Jarvis's own browser back on for your errands, in Account."
	}
	return cc.offMessage()
}

// phoneCallsEnabled is the errand planner's own check for make_phone_call (errands.PhoneCalls).
func (m *Module) phoneCallsEnabled(ctx context.Context, hh string) bool {
	if m.ErrandPhone != nil {
		return m.ErrandPhone.Enabled(ctx, hh)
	}
	return errandPhone{m}.Enabled(ctx, hh)
}

// computerControlHint is the turn's line when it needs a computer: with none switched on, that
// it's off; with one on, that it's an errand (run_errand), whose computer task drives the
// browser or app with the household's rules and the checkout confirmation, never the turn's own
// browser or desktop tools.
func (m *Module) computerControlHint(ctx context.Context, conv *conversation, utterance string) string {
	if !needsComputer(utterance) {
		return ""
	}
	var uid *int64 // an unknown speaker's errand belongs to nobody
	if conv.speakerID != 0 {
		uid = &conv.speakerID
	}
	msg := m.computerControlOff(ctx, conv.householdID, uid, utterance)
	if msg == "" {
		if !conv.serverNames["run_errand"] {
			return ""
		}
		if cc, err := m.computerControl(ctx, conv.householdID); err != nil || (len(cc.on) == 0 && !m.serverBrowserFor(ctx, conv.householdID, uid)) {
			return ""
		}
		return computerOnHint
	}
	return "[computer control: off on every computer. If doing this needs Jarvis to use a computer (buying or ordering " +
		"online, filling in a website's forms, working in an app), don't start an errand or use any other tool for it; " +
		"tell the user: " + msg + "]"
}

// computerOnHint is the turn's line for a request that needs a computer with the switch on.
// "every web address" alone made Gemma 4 12B write "the wiki page at [URL]" for "this wiki page",
// and the planner made a 404 address up for it (2026-11-28): a page the user has open stays theirs.
const computerOnHint = "[computer control: on. Do this with run_errand, with the user's whole request (every " +
	"detail, and any web address they gave) as the goal; \"this page\" means the page open in their browser, so say that, " +
	"never a made-up address or a placeholder: it runs on the computer and asks the user on their phone before " +
	"paying or sending. Don't use the browser or desktop tools for it yourself.]"

// needsComputer is whether a request (an utterance, an errand's goal) asks Jarvis to act on a
// website or app: buy, order, check out, fill in a form (or a web page), download (a statement).
// "Use the computer to …" asks for it outright (#575). A phone call ("call Joe's and order …"), a reminder ("remind me to buy milk"), a list item and
// research don't, nor do the words after "type" or "write" ("type buy more coffee filters into
// omawrite"): they are the text to type. "Type of" is the noun ("the right type of phone case").
func needsComputer(s string) bool {
	web := strings.Contains(s, "://")
	ws := strings.Fields(strings.ToLower(s))
	for i := range ws {
		ws[i] = compactName(ws[i])
	}
	has := func(w string) bool {
		for _, x := range ws {
			if x == w {
				return true
			}
		}
		return false
	}
	// A search on a website the user names ("on cars.com, find used CR-Vs under $20,000 …") is
	// work on that site: a web search answered it with "I couldn't pull a specific list"
	// (Gemma 26B, 2026-11-17). Before the list rule: "list the five cheapest" is no shopping list.
	if onSiteRE.MatchString(s) && (has("find") || has("list") || has("search") || has("compare")) && !has("type") && !has("write") && !has("dictate") && !has("call") && !has("remind") {
		return true
	}
	if has("call") || has("ring") || has("dial") || has("remind") || has("reminder") || has("list") {
		return false // a phone call, a reminder or a list item about buying something
	}
	// A document or spreadsheet to write, change or read (write_document, C27): before "write",
	// which otherwise means dictation. 21:16, 2026-10-29: "deep research … and put a summary in a
	// Word document called hoax-2.docx" went to deep_research alone.
	for _, w := range strings.Fields(strings.ToLower(s)) {
		if has("type") || has("dictate") {
			break // typing into the open window: dictation's
		}
		w = strings.TrimRight(w, ".,!?;:'\")\"")
		if documentWords[compactName(w)] || documentExts[path.Ext(w)] {
			return true
		}
	}
	// Work in an app the user names, then saved ("in the notes app, make a new note … and save
	// it"): a task in that app, not a memory or a typed line. Suite on Qwen3.5-9B, 2026-11-13:
	// it called remember and said the note was saved.
	if (has("save") || has("saved")) && !has("type") && !has("dictate") && appWorkRE.MatchString(s) {
		return true
	}
	for i, w := range ws {
		next := ""
		if i+1 < len(ws) {
			next = ws[i+1]
		}
		switch w {
		case "type", "write", "dictate":
			if next != "of" { // the noun: "the right type of phone case"
				return false // what follows is the text, typed by the desktop tools
			}
		case "buy", "purchase", "checkout", "reorder", "cart", "download":
			return true
		case "order":
			// The verb: "order me a …", "order a …"; not "in order", "my order", "did I order".
			if orderObjects[next] && (i == 0 || !orderNotVerb[ws[i-1]]) {
				return true
			}
		case "use":
			// "use the computer to find …" (#575): the user asks for the computer itself.
			obj := next
			if (next == "the" || next == "my" || next == "your") && i+2 < len(ws) {
				obj = ws[i+2]
			}
			if computerWords[obj] {
				return true
			}
		case "check":
			if next == "out" {
				return true
			}
		case "fill":
			if (next == "out" || next == "in") && (has("form") || web) {
				return true
			}
		}
	}
	return false
}

// onSiteRE finds a website named as where to look ("on cars.com", "go to rei.com").
var onSiteRE = regexp.MustCompile(`(?i)\b(on|to|at)\s+([a-z0-9-]+\.)+(com|org|net|io|co|gov|edu|us|uk|ca)\b`)

// appWorkRE finds an app named as where the work happens ("in the Jarvis Test Notes app").
var appWorkRE = regexp.MustCompile(`(?i)\b(in|into|inside|using|open)\s+(the\s+|my\s+)?([\w'&.-]+\s+){1,5}app\b`)

// documentWords and documentExts mark a request about a document or spreadsheet file.
var (
	documentWords = map[string]bool{"document": true, "spreadsheet": true, "spreadsheets": true, "workbook": true,
		"libreoffice": true, "docx": true, "xlsx": true, "odt": true, "ods": true}
	documentExts = map[string]bool{".odt": true, ".docx": true, ".ods": true, ".xlsx": true, ".doc": true, ".xls": true}
)

// computerWords name the computer after "use (the|my|your)".
var computerWords = map[string]bool{"computer": true, "pc": true, "laptop": true, "desktop": true, "mac": true}

// orderObjects follow "order" used as a verb; orderNotVerb precede "order" when it isn't one.
var (
	orderObjects = map[string]bool{"me": true, "us": true, "a": true, "an": true, "some": true, "the": true, "it": true,
		"one": true, "two": true, "new": true, "more": true, "another": true, "them": true, "my": true}
	orderNotVerb = map[string]bool{"in": true, "my": true, "the": true, "an": true, "your": true, "this": true, "that": true,
		"i": true, "we": true, "you": true, "did": true}
)
