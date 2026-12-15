package errands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/computeruse"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/computer"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/parse"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// The planner (legacy services/errand_planner.py, docs/cc/09 §3.2): one LLM call maps a goal
// and a menu of building blocks (node commands ∪ gated server tools) to a reviewable step
// list. The planner never executes, and a step naming a command outside the menu is dropped,
// not run. Prompts are byte-exact (D22, 09.Q11).

// MenuEntry is one building block the planner may choose: a node command or a server tool.
// Args maps each argument name to its description, in the source order (prompt bytes).
type MenuEntry struct {
	Command     string
	Description string
	Args        *pyjson.Object
	IsRisky     bool
	// RunWithoutConfirmation: the tool declares it may run in the background without a tap (A7).
	RunWithoutConfirmation bool
}

// commandMenu is the FALLBACK menu (COMMAND_MENU), used only when no real menu can be sourced.
// Its set_reminder arg names are legacy inventions (§8.11), kept as-is.
func commandMenu() []MenuEntry {
	e := func(cmd, desc string, kv ...any) MenuEntry {
		return MenuEntry{Command: cmd, Description: desc, Args: servertools.Obj(kv...)}
	}
	return []MenuEntry{
		e("get_weather", "Weather for the user's location on a given day.",
			"resolved_datetimes", `list of day keywords, e.g. ["today"]`),
		e("get_news", "Top news headlines by category.",
			"category", "one of general/business/technology/sports/entertainment/health"),
		e("get_calendar_events", "The user's calendar events for a day.",
			"resolved_datetimes", `list of day keywords, e.g. ["today"]`),
		e("set_reminder", "Create a reminder for the user.",
			"text", "what to remind about", "when", "natural-language time, e.g. 'tomorrow at 9am'"),
		e("get_device_status", "Read the state of a smart-home device.",
			"device_name", "the device's name"),
		e("control_device", "Act on a smart-home device.",
			"device_name", "the device's name", "action", "turn_on / turn_off / lock / unlock"),
	}
}

// menuDeny are commands (node or server) that make no sense as a headless background step
// (ERRAND_MENU_DENY). run_errand is load-bearing: without it an errand could plan an errand.
var menuDeny = map[string]bool{
	"routine": true, "chat": true, "answer_question": true, "tell_joke": true, "act_on_items": true,
	"send_link": true, "control_node": true,
	"run_errand": true, "request_validation": true, "identify_speaker": true,
	"resolve_relative_date": true, "get_command_examples": true,
}

// menuNotes are added to a server tool's description in the errand menu, where it behaves
// unlike in a conversation. deep_research returns as soon as it has started; its report arrives
// later as a card of its own, so the errand can report nothing it found (#232).
var menuNotes = map[string]string{
	"deep_research": "In an errand this only STARTS a long report that arrives later on its own; " +
		"the errand cannot report what it finds. To look something up that the errand should " +
		"report back (answer, list, comparison, summary), use quick_search. To write a document from a web page " +
		"(summarize an article into a document), use write_document with the page as its source, never this.",
}

// controlCommands are control-flow commands the planner may emit that are not capabilities;
// they always pass validation and are never risky.
var controlCommands = map[string]bool{cmdReplan: true}

const (
	cmdReplan = "request_replan"
	// cmdSearch and cmdRemember are the server tools answerRule is about.
	cmdSearch   = "quick_search"
	cmdRemember = "remember"
	cmdPhone    = "make_phone_call"
	cmdWaitFor  = "wait_for"
	// The cc module's file tools (spreadsheet_tools.go), offered with computer_task.
	cmdReadFile   = "read_computer_file"
	cmdWriteSheet = "write_spreadsheet"
	cmdWriteDoc   = "write_document"
	// browserPrefix and desktopPrefix name the agent's own browser and desktop commands
	// (browser_open, browser_fill, desktop_open, …).
	browserPrefix = "browser_"
	desktopPrefix = "desktop_"
)

// NodeMenu is build_errand_menu: a node's available commands (CommandDefinition dicts, as the
// conversation cached them or report_tools returned them) in the menu shape, minus the deny
// list and the computer-control tools (only a computer_task step's loop calls them).
func NodeMenu(available []*pyjson.Object) []MenuEntry {
	var menu []MenuEntry
	for _, c := range available {
		if c == nil {
			continue
		}
		name := parse.PyStrip(objStr(c, "command_name"))
		if name == "" || menuDeny[name] || computeruse.IsInternalTool(name) {
			continue
		}
		args := pyjson.NewObject()
		if pv, ok := c.Get("parameters"); ok {
			list, _ := pv.([]any)
			for _, p := range list {
				po, ok := p.(*pyjson.Object)
				if !ok {
					continue
				}
				pname := objStr(po, "name")
				if pname == "" {
					continue
				}
				desc := orStr(po, "description", "type")
				// The allowed values, or the planner never learns an action the description doesn't
				// name (email's save_attachments/draft_reply: it planned "read" instead, C29).
				if ev, ok := po.Get("enum_values"); ok {
					if list, _ := ev.([]any); len(list) > 0 {
						vals := make([]string, 0, len(list))
						for _, v := range list {
							vals = append(vals, pyjson.Str(v))
						}
						desc = pyjson.Str(desc) + " (one of: " + strings.Join(vals, ", ") + ")"
					}
				}
				args.Set(pname, desc)
			}
		}
		menu = append(menu, MenuEntry{
			Command: name, Description: objStr(c, "description"), Args: args, IsRisky: objTruthy(c, "is_risky"),
			RunWithoutConfirmation: objTruthy(c, "run_without_confirmation"),
		})
	}
	return menu
}

// Setting keys the menu reads (the voice path's gates).
const (
	settingWebSearch     = "web_search.enabled"
	settingMemoryEnabled = "memory.enabled"
	settingRecallEnabled = "memory.recall_enabled"
)

// enabledServerTools is enabled_errand_server_tools: the voice path's gates, except that
// make_phone_call needs phone calls actually enabled and run_errand is excluded.
func (s *Service) enabledServerTools(ctx context.Context, hh string, speaker *int64) []string {
	var names []string
	if s.Phone != nil && s.Phone.Enabled(ctx, hh) {
		names = append(names, cmdPhone)
	}
	sc := settings.Scope{HouseholdID: hh}
	if s.Settings != nil && s.Settings.Bool(ctx, settingWebSearch, sc) {
		names = append(names, "deep_research", "quick_search")
	}
	memOn := s.Settings == nil || s.Settings.Bool(ctx, settingMemoryEnabled, sc)
	if speaker != nil && memOn {
		names = append(names, "remember", "forget")
		if s.Settings == nil || s.Settings.Bool(ctx, settingRecallEnabled, sc) {
			names = append(names, "recall")
		}
	}
	if s.computerOffered(ctx, hh, speaker) {
		names = append(names, cmdReadFile, cmdWriteSheet, cmdWriteDoc)
	}
	out := names[:0]
	for _, n := range names {
		if !menuDeny[n] {
			out = append(out, n)
		}
	}
	return out
}

// serverMenu is build_server_tool_menu: the gated server tools as menu entries, from each
// registered tool's definition. An unregistered name is skipped.
func (s *Service) serverMenu(ctx context.Context, hh string, speaker *int64) []MenuEntry {
	var menu []MenuEntry
	if s.Tools == nil {
		return nil
	}
	for _, name := range s.enabledServerTools(ctx, hh, speaker) {
		t, ok := s.Tools.Get(name)
		if !ok {
			continue
		}
		fn := objObj(t.Definition(), "function")
		params := objObj(fn, "parameters")
		props := objObj(params, "properties")
		args := pyjson.NewObject()
		if props != nil {
			for _, k := range props.Keys() {
				if k == "" {
					continue
				}
				v, _ := props.Get(k)
				spec, _ := v.(*pyjson.Object)
				args.Set(k, orStr(spec, "description", "type"))
			}
		}
		cmd := objStr(fn, "name")
		if cmd == "" {
			cmd = name
		}
		desc := objStr(fn, "description")
		if note := menuNotes[cmd]; note != "" {
			desc = strings.TrimSpace(desc + " " + note)
		}
		menu = append(menu, MenuEntry{Command: cmd, Description: desc, Args: args, IsRisky: toolRisky(t),
			RunWithoutConfirmation: servertools.RunsWithoutConfirmation(t)})
	}
	return menu
}

// RiskyTool is implemented by server tools that spend money, contact a stranger or act
// irreversibly (legacy IServerTool.is_risky). make_phone_call is risky even when its port
// doesn't implement it (legacy make_phone_call_tool.is_risky = True).
type RiskyTool interface{ IsRisky() bool }

func toolRisky(t servertools.ServerTool) bool {
	if r, ok := t.(RiskyTool); ok {
		return r.IsRisky()
	}
	return t.Name() == cmdPhone
}

// FullMenu is build_full_errand_menu: node commands ∪ enabled server tools; on a name
// collision the server tool wins (the executor would run it). With computer_task offered, the
// agent's own browser and desktop commands (browser_*, desktop_*) are left out: a task on a
// website or in an app is one computer_task step, whose loop drives it, never a chain of single
// commands.
func (s *Service) FullMenu(ctx context.Context, available []*pyjson.Object, hh string, speaker *int64) []MenuEntry {
	server := s.serverMenu(ctx, hh, speaker)
	names := map[string]bool{}
	for _, c := range server {
		names[c.Command] = true
	}
	computer := s.computerOffered(ctx, hh, speaker)
	var out []MenuEntry
	for _, c := range NodeMenu(available) {
		if !names[c.Command] && !(computer && (strings.HasPrefix(c.Command, browserPrefix) || strings.HasPrefix(c.Command, desktopPrefix))) {
			out = append(out, c)
		}
	}
	out = append(out, server...)
	if s.Extra != nil {
		out = append(out, s.Extra(ctx, hh, speaker)...)
	}
	if computer {
		out = append(out, computerEntry())
		if e := s.runWorkflowEntry(ctx, hh, speaker); e != nil {
			out = append(out, *e)
		}
	}
	return out
}

// --- prompts (byte-exact) ---

const fabricationGuardrail = "Do NOT invent specific data you weren't given — a made-up email address, " +
	"phone number, or mailing address. You MAY use the user's own words to name " +
	"who to contact (e.g. call the business, or 'the pharmacy' they mentioned); " +
	"the user reviews and confirms every call before it is placed, so keep the " +
	"step. Only leave a step out if performing it would require inventing a " +
	"specific contact detail the user never provided.\n\n"

const decompositionRule = "Create a SEPARATE step for EACH distinct action the user asks for, and keep " +
	"the order they gave. If they say 'first do X, then Y' — or list several " +
	"things — that is MULTIPLE steps, one per action. Do not merge two actions " +
	"into one step and do not drop an action. Only include actions the user " +
	"actually asked for.\n\n"

// budgetRule is the decomposition rule's line for budgets (plan P3 piece 13), in the prompts
// whose menu has write_spreadsheet: the rows are only known once the statements have been read.
const budgetRule = "BUDGETS: for a budget or a spending report from statements, download each statement " +
	"with a computer_task of its own (one per website the user gave), then end the plan with a request_replan checkpoint: the files' names are known only " +
	"once they are downloaded. Then read each downloaded file with read_computer_file, then another " +
	"request_replan checkpoint. Once the statements have been read, write_spreadsheet with one row per " +
	"category: the category and its total over every transaction read; the report then says where the money went.\n\n"

// websiteRule is the decomposition rule's line for computer tasks (plan P3 piece 14): the
// house model split "order the best watch" into a find step and an order step, and the second
// task no longer knew what the first had found.
// Its comparison line (2026-11-25): "compare the price on Amazon and Best Buy" was one quick_search
// for Gemma 4 26B and Qwen3.5-9B alike, and the report said no prices were found: snippets
// rarely carry a store's price.
const websiteRule = "COMPUTER TASKS: everything the user wants done on one website or in one app (find, " +
	"compare, then order, fill in or download) is ONE computer_task step whose goal is the user's whole " +
	"request for that site, with every detail they gave. Start the site at the web address they gave. " +
	"When they name no website (research the best one, find the cheapest listing, add it to my cart), it is still ONE " +
	"computer_task with no site: it starts on a web search. With quick_search on the menu, put ONE quick_search step " +
	"before it for the research (what to buy and why); the computer_task is given what it found. " +
	"To compare prices on websites the user names (Target and Walmart, Amazon and Best Buy), plan ONE computer_task " +
	"per website, each finding the item's price on its site, never a quick_search: search results don't show a store's " +
	"current price. The report compares what they found.\n\n"

// documentRule is the computer rules' line for documents (ELEMENT-LAYER-WORK.md C27): typing a
// document through Writer's window took 15+ rounds and failed at the Save dialog; the file is
// written directly instead.
const documentRule = "DOCUMENTS: to write, summarize into, or change a document or spreadsheet (Writer, Calc, " +
	"Word, Excel), plan ONE write_document step with the file's path, everything the user asked for as its " +
	"instructions and the web page to write from as its source (\"the open page\" when the user means the page they " +
	"have open, e.g. \"this page\"; or search words: it reads the top results " +
	"itself, so research for a document needs no deep_research step); never a computer_task that types in the app. " +
	"A write_document step after other steps (a search, a file read, a computer task) writes from their results.\n\n"

// liveDocumentRule replaces documentRule for a request spoken at the computer (user,
// 2026-11-13: "write a note in LibreOffice and save it" became a write_document plan card on the
// phone; they expected to watch it happen). write_document is off that menu (liveMenu), so work
// in an app is a desktop computer_task in the app's window, which the vision-first loop can do.
const liveDocumentRule = "IN AN APP: the user is at the computer, watching. To write a note or a document, " +
	"summarize into one or change one in an app (LibreOffice Writer, a notes app, a text editor), plan ONE " +
	"computer_task step with target desktop, app the app they named (LibreOffice Writer for a document when " +
	"they named none) and goal their whole request with every detail: what to write, the file's name, and to " +
	"save it. When it writes from a web page, give that page as source: \"the open page\" when the user means " +
	"the page they have open (\"this page\", \"the article\"), else its address or words to search for.\n\n"

// liveMenu is menu for a request spoken at the computer: without write_document, so documents
// are written in the app's window (liveDocumentRule). Spreadsheets keep write_spreadsheet: its
// totals are formulas the file tool checks.
func liveMenu(menu []MenuEntry) []MenuEntry {
	out := make([]MenuEntry, 0, len(menu))
	for _, e := range menu {
		if e.Command != cmdWriteDoc {
			out = append(out, e)
		}
	}
	return out
}

// emailFilesRule is the line for work on an email's attachments (ELEMENT-LAYER-WORK.md C28):
// node step args are fixed when the errand is planned, so both email steps name the same email
// and the reply attaches the very path write_document saves to (draft_reply takes ~/Documents only).
const emailFilesRule = "EMAIL ATTACHMENTS: to work on files someone emailed and answer them, plan email " +
	"save_attachments with a query for that email, then ONE write_document step (it reads the saved files " +
	"itself) with a full path like ~/Documents/<name>, then email draft_reply with the SAME query, a short body " +
	"and that same path as attachments. draft_reply only puts the reply in Drafts for the user to send; never " +
	"plan send or reply for it.\n\n"

// workflowRule is the computer rules' line for saved workflows (plan P3 piece 32): with the
// websiteRule alone the house model planned "download my bank statement for August" as a
// computer_task on a made-up site, though the menu listed the workflow that does it.
const workflowRule = "SAVED WORKFLOWS: when the goal is a task run_workflow lists (the same task, even for another " +
	"month or value), it is ONE run_workflow step with that workflow's name and the user's values as its params, " +
	"not a computer_task.\n\n"

// computerRulesFor is the computer rules for menu: websiteRule when it offers computer_task,
// workflowRule when it offers run_workflow and budgetRule when it offers write_spreadsheet.
// answerRule is the planner's line for questions (#452): Qwen3.5-9B planned quick_search plus a
// remember step ("save a summary") for "find the best espresso machines under $X"; the save held
// autorun and the report said the summary was not sent, with no prices, because the search query
// asked for none. Offered when the menu has quick_search or remember.
const answerRule = "ANSWERS: when the goal asks a question or asks to find, compare or list something, " +
	"plan only the lookup step(s): the finished errand's report IS the answer the user receives, so " +
	"put every fact they asked for (prices, ratings, times) in the search query. Never add a " +
	"remember step unless the user asked to remember, save or note something.\n\n"

// computerRulesFor adds the menu's own rules after the decomposition rule.
func computerRulesFor(menu []MenuEntry) string {
	out := ""
	if menuHas(menu, cmdComputer) {
		out += websiteRule
	}
	if menuHas(menu, cmdRunWorkflow) {
		out += workflowRule
	}
	if menuHas(menu, cmdWriteDoc) {
		out += documentRule
		if menuHas(menu, "email") {
			out += emailFilesRule
		}
	}
	if menuHas(menu, cmdWriteSheet) {
		out += budgetRule
	}
	if menuHas(menu, cmdSearch) || menuHas(menu, cmdRemember) {
		out += answerRule
	}
	return out
}

// sheetFromResults turns a write_spreadsheet that follows a step finding its rows (a search, a
// computer task, research) into a write_document of an .xlsx, which writes from those steps'
// results when it runs: the planner fills write_spreadsheet's rows before anything has run, from
// memory (C27, 21:25 2026-10-29: Saturn's 146 moons, the 2023 count, beside the search). After a
// read_computer_file checkpointSpreadsheet replans it instead (budgetRule).
func sheetFromResults(goal string, steps []Step) []Step {
	found := false
	for i, st := range steps {
		switch st.Command {
		case cmdReadFile:
			return steps
		case cmdSearch, cmdComputer, "deep_research":
			found = true
		case "email": // an email's saved attachments are the rows' source (C29)
			found = found || truthyStr(st.Args, "action") == "save_attachments"
		case cmdWriteSheet:
			if !found {
				continue
			}
			name := truthyStr(st.Args, "name")
			if name == "" {
				name = "Spreadsheet"
			}
			var cols []string
			if v, ok := st.Args.Get("sheets"); ok {
				l, _ := v.([]any)
				for _, s := range l {
					o, _ := s.(*pyjson.Object)
					if c, ok := o.Get("columns"); ok {
						cols = append(cols, pyjson.Dumps(c, false))
					}
				}
			}
			instr := goal + " Put the values from the earlier steps' results in the spreadsheet, one row per item."
			if len(cols) > 0 {
				instr += " Columns: " + strings.Join(cols, "; ") + "."
			}
			out := append([]Step(nil), steps...)
			out[i] = Step{Command: cmdWriteDoc, Label: st.Label, IsRisky: st.IsRisky,
				Args: servertools.Obj("path", name+".xlsx", "instructions", instr)}
			return out
		}
	}
	return steps
}

// dropAttachmentReads drops a read_computer_file planned after an email save_attachments step:
// the planner can't know the saved file's name, so it guessed one (~/Documents/q3-hours.xlsx for
// planets.xlsx, C29) and the errand failed there. write_document reads the saved files itself.
func dropAttachmentReads(steps []Step) []Step {
	saved := false
	out := steps[:0:0]
	for _, st := range steps {
		if saved && st.Command == cmdReadFile {
			continue
		}
		if st.Command == "email" && truthyStr(st.Args, "action") == "save_attachments" {
			saved = true
		}
		out = append(out, st)
	}
	return out
}

// attachmentWork inserts the write_document step a plan left out between saving an email's
// attachments and a reply that attaches a file: the planner went straight from save_attachments
// to draft_reply with a made-up attachment path (C29), so nothing did the work the user asked
// for. The step writes from the saved files with the user's words as its instructions; its name
// is the one the reply meant to attach, and attachWrittenFiles attaches what it actually wrote.
func attachmentWork(goal string, steps []Step, menu []MenuEntry) []Step {
	if !menuHas(menu, cmdWriteDoc) {
		return steps
	}
	saved := false
	for i, st := range steps {
		switch {
		case st.Command == cmdWriteDoc || st.Command == cmdWriteSheet:
			return steps
		case st.Command == "email" && truthyStr(st.Args, "action") == "save_attachments":
			saved = true
		case saved && st.Command == "email" && truthyStr(st.Args, "action") == "draft_reply" && truthyStr(st.Args, "attachments") != "":
			name := path.Base(strings.TrimSpace(strings.Split(truthyStr(st.Args, "attachments"), ",")[0]))
			ext := strings.ToLower(path.Ext(name))
			if ext != ".odt" && ext != ".docx" && ext != ".ods" && ext != ".xlsx" {
				ext = ".docx" // the type most people can open (user, 2026-11-13)
				if g := strings.ToLower(goal); strings.Contains(g, "spreadsheet") || strings.Contains(g, "sheet") || strings.Contains(g, "xlsx") || strings.Contains(g, "excel") {
					ext = ".xlsx"
				}
				name = strings.TrimSuffix(name, path.Ext(name)) + ext
			}
			if strings.TrimSuffix(name, ext) == "" || strings.HasPrefix(name, ".") {
				name = "Reply attachment" + ext
			}
			doc := Step{Command: cmdWriteDoc, Label: "Do the work on the attachment",
				Args: servertools.Obj("path", name, "instructions", goal+" Work from the email's saved attachments.")}
			return append(append(append([]Step(nil), steps[:i]...), doc), steps[i:]...)
		}
	}
	return steps
}

// stepNames is a plan's steps for the log: command, and the action where there is one.
func stepNames(steps []Step) string {
	names := make([]string, len(steps))
	for i, st := range steps {
		names[i] = st.Command
		if a := truthyStr(st.Args, "action"); a != "" {
			names[i] += ":" + a
		}
	}
	return strings.Join(names, ", ")
}

// foldResearchIntoDocument folds a deep_research step into the plan's first write_document step
// when that one has no source: in an errand deep_research only starts a report that arrives after
// the document is written (C27, 2026-10-29: the planner kept it for "deep research X into a
// document" despite the menu note). Its query becomes the document's source, which reads the top
// results itself. A document with a source of its own leaves deep_research alone.
func foldResearchIntoDocument(steps []Step) []Step {
	doc, research := -1, -1
	for i, st := range steps {
		switch {
		case st.Command == cmdWriteDoc && doc < 0:
			doc = i
		case st.Command == "deep_research" && research < 0:
			research = i
		}
	}
	if doc < 0 || research < 0 || truthyStr(steps[doc].Args, "source") != "" {
		return steps
	}
	query := truthyStr(steps[research].Args, "query")
	if query == "" {
		return steps
	}
	if steps[doc].Args == nil {
		steps[doc].Args = pyjson.NewObject()
	}
	steps[doc].Args.Set("source", query)
	return append(steps[:research:research], steps[research+1:]...)
}

// memoryAskRE is a goal that asks for something to be kept: a remember step is the user's.
var memoryAskRE = regexp.MustCompile(`(?i)\b(?:remember|memori[sz]e|note|save|store|record|write\s+(?:it\s+|that\s+)?down|jot|keep\s+(?:in\s+mind|track)|don'?t\s+forget)\b`)

// dropUnaskedRemember removes the remember steps of a plan whose goal asked for nothing to be
// kept (#452): the 9B adds one to a question despite answerRule. A plan of nothing else keeps
// them, so a goal the regexp misses still plans.
func dropUnaskedRemember(goal string, steps []Step) []Step {
	if memoryAskRE.MatchString(goal) {
		return steps
	}
	var out []Step
	for _, st := range steps {
		if st.Command != cmdRemember {
			out = append(out, st)
		}
	}
	if len(out) == 0 {
		return steps
	}
	return out
}

// appJobRE finds the app a goal names as where the work happens ("in the Jarvis Test Notes app",
// "using my notes app"); appDocRE the words that make it a document file after all.
var (
	appJobRE = regexp.MustCompile(`(?i)\b(?:in|into|inside|with|using|open)\s+(?:the\s+|my\s+)?((?:[\w'&.-]+\s+){0,4}?[\w'&.-]+)\s+app\b`)
	appDocRE = regexp.MustCompile(`(?i)\b(document|spreadsheet|workbook|libreoffice|writer|calc|word|excel|\.odt|\.docx|\.ods|\.xlsx)\b`)
)

// appMakeRE: the goal makes or changes something in the app it names (a note, an entry), which
// only working in that app can do.
var appMakeRE = regexp.MustCompile(`(?i)\b(add|adds|create|make|new|write|save|enter|fill|jot|put|edit|change|rename|delete)\b`)

// appWorkNotDocument repairs a plan for work in an app the goal names ("in the Jarvis Test
// Notes app, add a note …") that the planner gave to something else: the house model plans it
// as a document file ("I can write .odt … not plain text notes"), a to-do item or a memory
// (suite on Qwen3.5-9B, 2026-11-13: six notes cases over two runs). A write_document step
// becomes a desktop computer_task in that app; a plan that makes something in the app with no
// computer step at all becomes that one task. Goals about a document or an office app keep the
// file step, as does a menu without computer_task.
func appWorkNotDocument(goal string, steps []Step, menu []MenuEntry) []Step {
	if !menuHas(menu, cmdComputer) || appDocRE.MatchString(goal) || len(steps) == 0 {
		return steps
	}
	m := appJobRE.FindStringSubmatch(goal)
	if m == nil {
		return steps
	}
	task := func(st Step) Step {
		return Step{Command: cmdComputer, Label: st.Label, IsRisky: st.IsRisky,
			Args: servertools.Obj("goal", goal, "target", "desktop", "app", strings.TrimSpace(m[1]))}
	}
	computer, doc := false, false
	for _, st := range steps {
		computer = computer || isComputerStep(strings.TrimSpace(st.Command))
		doc = doc || st.Command == cmdWriteDoc
	}
	if !computer && !doc && appMakeRE.MatchString(goal) {
		return []Step{task(steps[0])} // nothing in the plan works in the app: the task does
	}
	var out []Step
	done := false
	for _, st := range steps {
		if st.Command != cmdWriteDoc {
			out = append(out, st)
			continue
		}
		if done {
			continue // one task does the whole job in the app
		}
		done = true
		out = append(out, task(st))
	}
	return out
}

// checkpointSpreadsheet ends a plan at a write_spreadsheet that follows a read_computer_file with
// a checkpoint in its place: its rows are what the reads find, unknown until they ran, and the
// house model plans it with none (budgetRule).
func checkpointSpreadsheet(steps []Step) []Step {
	read := false
	for i, st := range steps {
		switch st.Command {
		case cmdReadFile:
			read = true
		case cmdWriteSheet:
			if read {
				out := append([]Step(nil), steps[:i]...)
				return append(out, Step{Command: cmdReplan, Label: st.Label, Args: servertools.Obj("reason",
					"write_spreadsheet from the files read above: one row per category with its total")})
			}
		}
	}
	return steps
}

// checkpointGuessedReads turns reads of ~/Downloads files planned right after the computer tasks
// that download them into the checkpoint that reads what they really downloaded (readDownloads):
// a name planned before the download is a guess (the 9B read card-2026-06.csv for the site's
// card-statement-2026-06.csv, 2026-11-28).
func checkpointGuessedReads(steps []Step) []Step {
	download := func(st Step) bool {
		return st.Command == cmdReadFile && strings.HasPrefix(truthyStr(st.Args, "path"), computer.DownloadsDir+"/")
	}
	var out []Step
	for i := 0; i < len(steps); i++ {
		if !download(steps[i]) || len(out) == 0 || out[len(out)-1].Command != cmdComputer {
			out = append(out, steps[i])
			continue
		}
		j := i
		for j < len(steps) && download(steps[j]) {
			j++
		}
		if j == len(steps) || steps[j].Command != cmdReplan {
			out = append(out, Step{Command: cmdReplan, Label: "Read the downloads",
				Args: servertools.Obj("reason", "the files downloaded above: read them, then finish the goal")})
		}
		i = j - 1
	}
	return out
}

// mergeComputerSteps joins adjacent computer tasks on the same target and site (the same web
// address when they were given one: a bank's and a card's statements may share a host) into one, whose
// goal is theirs in order ("find it, then order it") and whose success check is the last's
// (websiteRule, for when the model splits them anyway).
func mergeComputerSteps(steps []Step) []Step {
	// The web address a task was given ("" without one).
	address := func(st Step) string {
		return strings.TrimSuffix(strings.ToLower(startURL(truthyStr(st.Args, "site"))), "/")
	}
	same := func(a, b Step) bool {
		if a.Command != cmdComputer || b.Command != cmdComputer || truthyStr(a.Args, "target") != truthyStr(b.Args, "target") {
			return false
		}
		if ua, ub := address(a), address(b); ua != "" && ub != "" {
			return ua == ub
		}
		return siteOf(truthyStr(a.Args, "site")) == siteOf(truthyStr(b.Args, "site"))
	}
	var out []Step
	for _, st := range steps {
		if n := len(out); n > 0 && same(out[n-1], st) {
			prev := &out[n-1]
			args := copyObj(prev.Args)
			args.Set("goal", parse.PyStrip(truthyStr(prev.Args, "goal"))+", then "+parse.PyStrip(truthyStr(st.Args, "goal")))
			if s := truthyStr(st.Args, "success"); s != "" {
				args.Set("success", s)
			}
			prev.Args, prev.Label = args, st.Label
			continue
		}
		out = append(out, st)
	}
	return out
}

// closeJSON is s with the brackets it leaves open closed, and whether it left any: the house
// model ends a long plan without its last "}" now and then. s cut off inside a string isn't
// closed.
func closeJSON(s string) (string, bool) {
	var open []byte
	inStr, esc := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case esc:
			esc = false
		case inStr && c == '\\':
			esc = true
		case c == '"':
			inStr = !inStr
		case inStr:
		case c == '{':
			open = append(open, '}')
		case c == '[':
			open = append(open, ']')
		case c == '}' || c == ']':
			if len(open) == 0 || open[len(open)-1] != c {
				return s, false
			}
			open = open[:len(open)-1]
		}
	}
	if inStr || len(open) == 0 {
		return s, false
	}
	b := []byte(strings.TrimSpace(s))
	for i := len(open) - 1; i >= 0; i-- {
		b = append(b, open[i])
	}
	return string(b), true
}

// balanceJSON is s with a closer put in wherever one was skipped, and whether any was: Gemma 4
// 26B left out a step's "}" in a long replan ('"computer": "Jarvis"}]}'), the answer couldn't be
// read and the errand never wrote its spreadsheet (2026-11-15). A closer that matches nothing
// open is dropped, and what is still open at the end is closed.
func balanceJSON(s string) (string, bool) {
	var open []byte
	out := make([]byte, 0, len(s)+4)
	inStr, esc, changed := false, false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case esc:
			esc = false
		case inStr && c == '\\':
			esc = true
		case c == '"':
			inStr = !inStr
		case inStr:
		case c == '{':
			open = append(open, '}')
		case c == '[':
			open = append(open, ']')
		case c == '}' || c == ']':
			at := bytes.LastIndexByte(open, c)
			if at < 0 {
				changed = true
				continue
			}
			for j := len(open) - 1; j > at; j-- {
				out = append(out, open[j])
				changed = true
			}
			open = open[:at]
		}
		out = append(out, c)
	}
	if inStr {
		return s, false
	}
	for j := len(open) - 1; j >= 0; j-- {
		out = append(out, open[j])
		changed = true
	}
	return string(out), changed
}

// firstJSON is the first whole JSON value s starts with, when more follows it: Gemma 4 26B
// closed a replan's step early and left "]}" after the object, the answer couldn't be read, and
// the errand ended without its spreadsheet step (2026-11-15).
func firstJSON(s string) (string, bool) {
	var raw json.RawMessage
	if err := json.NewDecoder(strings.NewReader(s)).Decode(&raw); err != nil {
		return "", false
	}
	return string(raw), true
}

// planGap asks the planner's model whether a plan delivers everything goal asks for: done are
// the steps already run, next the ones planned (none: the errand would end here). It is what the
// plan leaves out, in a few words, or "" (covered, or the check itself failed: a plan is never
// held up by its check). A plan that ends at a checkpoint is decided later and isn't checked.
func (s *Service) planGap(ctx context.Context, goal string, done, next []Step) string {
	if n := len(next); n > 0 && next[n-1].Command == cmdReplan {
		return ""
	}
	planned := "none: the errand would end here"
	if len(next) > 0 {
		planned = stepsDumps(next)
	}
	think := planCheckThinkTokens
	data, err := s.runPlannerThinking(ctx, "You check an errand plan for Jarvis before it runs.\n\n"+
		"The user's goal: "+goal+"\n"+
		"Steps already run: "+stepsDumps(done)+"\n"+
		"Steps planned next: "+planned+"\n\n"+
		"Does every result the user asked for have a step, run or planned, that produces it? Judge only "+
		"results the user asked for outright (a file to make, a message to send, a thing to buy, order or "+
		"look up, a change to make). How a step does its work is not your concern, one step may produce "+
		"several results, and a computer_task does everything its goal says. When in doubt, it is covered.\n\n"+
		`Answer with a JSON object only: {"covered": true} or {"covered": false, "missing": "<the result no step produces, in a few words>"}.`, &think)
	if err != nil {
		return ""
	}
	if v, _ := data.Get("covered"); v != false {
		return ""
	}
	return parse.PyStrip(truthyStr(data, "missing"))
}

// splitComputerSteps makes a computer task whose goal names more than one web address (another
// host or path; a query or a trailing slash is the same one) one task per address, in order, each
// starting at its own: the house model wrote one task for the bank's and the card's statements, and
// only the card's was downloaded. Each goal is the whole request with the part it is for; the
// success check, said for the whole request, is left to each task's own checks.
func splitComputerSteps(steps []Step) []Step {
	var out []Step
	for _, st := range steps {
		urls := webAddresses(truthyStr(st.Args, "goal"))
		if st.Command != cmdComputer || len(urls) < 2 {
			out = append(out, st)
			continue
		}
		goal := strings.TrimRight(parse.PyStrip(truthyStr(st.Args, "goal")), ".")
		for _, u := range urls {
			args := pyjson.NewObject()
			for _, k := range st.Args.Keys() {
				if v, _ := st.Args.Get(k); k != "success" {
					args.Set(k, v)
				}
			}
			args.Set("site", u)
			args.Set("goal", goal+". This task is only the part at "+u+": the other addresses are other tasks.")
			out = append(out, Step{Command: st.Command, Args: args, Label: st.Label + " (" + strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://") + ")",
				IsRisky: st.IsRisky, RunWithoutConfirmation: st.RunWithoutConfirmation, Approved: st.Approved})
		}
	}
	return out
}

// webAddresses is the distinct web addresses in s, in order, by host and path.
func webAddresses(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range strings.Fields(s) {
		w = strings.TrimLeft(strings.TrimRight(w, `.,;:!?)"'`), `("'`)
		u, err := url.Parse(w)
		if err != nil || !isWebURL(w) {
			continue
		}
		key := strings.ToLower(u.Host) + strings.TrimSuffix(u.Path, "/")
		if !seen[key] {
			seen[key] = true
			out = append(out, w)
		}
	}
	return out
}

const closingDirective = "Think step by step: list each action the user wants and its order, then output " +
	"ONLY the final JSON object and nothing after it."

const replanCheckpointRule = "CHECKPOINT (rare): if — and ONLY if — a later action genuinely depends on the " +
	"RESULT of an earlier step that cannot be known yet (e.g. 'check the weather and " +
	"IF it's going to rain remind me to bring an umbrella', or 'call the pharmacy and " +
	"then do the right follow-up based on what they say'), end the plan at that point " +
	"with a single checkpoint step " +
	`{"command": "request_replan", "args": {"reason": "<what to decide once the ` +
	`earlier steps have run>"}, "label": "<short label>"} and DO NOT try to guess the ` +
	"steps that come after it — they will be planned once the earlier results are " +
	"known. Most goals do NOT need a checkpoint; only use one when the next actions " +
	"truly cannot be chosen until the earlier steps have run.\n\n"

func menuText(menu []MenuEntry) string {
	lines := make([]string, len(menu))
	for i, c := range menu {
		args := c.Args
		if args == nil {
			args = pyjson.NewObject()
		}
		lines[i] = "- " + c.Command + ": " + c.Description + " | args: " + pyjson.Dumps(args, true)
	}
	return strings.Join(lines, "\n")
}

// BuildPrompt is _build_prompt.
func BuildPrompt(goal string, menu []MenuEntry) string { return buildPrompt(goal, menu, false) }

// buildPrompt is BuildPrompt; live adds liveDocumentRule (a request spoken at the computer).
func buildPrompt(goal string, menu []MenuEntry, live bool) string {
	rules := computerRulesFor(menu)
	if live {
		rules += liveDocumentRule
	}
	return "You are Jarvis's errand planner. Turn the user's goal into an ordered " +
		"list of steps, choosing ONLY from the available commands below. Fill each " +
		"step's args from that command's arg spec, using the user's own words, and " +
		"give each step a short human-readable label.\n\n" +
		decompositionRule + rules +
		replanCheckpointRule +
		"Available commands:\n" + menuText(menu) + "\n\n" +
		"User's goal: " + goal + "\n\n" +
		fabricationGuardrail +
		`Return a JSON object: {"summary": "<one-line plain-English plan>", ` +
		`"steps": [{"command": "<name>", "args": {...}, "label": "<short label>"}]}. ` +
		"No markdown.\n\n" +
		closingDirective
}

// BuildRefinePrompt is _build_refine_prompt.
func BuildRefinePrompt(summary string, current []Step, instruction string, menu []MenuEntry) string {
	return "You are Jarvis's errand planner revising an EXISTING plan. Apply the " +
		"user's change to the current plan, keeping the parts they didn't ask to " +
		"change and choosing ONLY from the available commands.\n\n" +
		decompositionRule + computerRulesFor(menu) +
		"Current plan: " + summary + "\n" +
		"Current steps: " + stepsDumps(current) + "\n\n" +
		"Available commands:\n" + menuText(menu) + "\n\n" +
		"The user wants this change: " + instruction + "\n\n" +
		fabricationGuardrail +
		`Return the revised JSON object: {"summary": "<one-line plan>", ` +
		`"steps": [{"command": "<name>", "args": {...}, "label": "<short label>"}]}. ` +
		"No markdown.\n\n" +
		closingDirective
}

// BuildReplanPrompt is _build_replan_prompt.
func BuildReplanPrompt(goal string, done []Step, progress, reason string, menu []MenuEntry) string {
	return "You are Jarvis's errand planner CONTINUING an errand that is already underway. " +
		"Some steps have run — here is what ACTUALLY happened. Decide the NEXT steps " +
		"needed to finish the goal BASED ON those results, choosing ONLY from the " +
		"available commands. Return ONLY the steps still to run (do not repeat the ones " +
		"already done).\n\n" +
		decompositionRule + computerRulesFor(menu) +
		"Goal: " + goal + "\n" +
		"Steps already run: " + stepsDumps(done) + "\n" +
		"What happened:\n" + progress + "\n\n" +
		"Why we paused to re-plan: " + reason + "\n\n" +
		"Available commands:\n" + menuText(menu) + "\n\n" +
		fabricationGuardrail +
		"If the results mean nothing further is needed, return an EMPTY steps list. " +
		`Return a JSON object: {"summary": "<one-line plan for the remaining work>", ` +
		`"steps": [{"command": "<name>", "args": {...}, "label": "<short label>"}]}. ` +
		"No markdown.\n\n" +
		closingDirective
}

// --- the LLM call ---

// ErrPlan is a planning failure the user can fix by rephrasing (legacy ValueError): an empty
// or unparseable response, or no usable step.
var ErrPlan = errors.New("errands: no usable plan")

// defaultPlannerMaxTokens is errands.planner_max_tokens' default. Legacy used 6000, measured on
// Qwen3.5-9B (~1900 think tokens); Qwen3-8B thought past 6000 on "check the weather, then set a
// timer if it's sunny" and never planned (the dev node, 2026-10-07).
const defaultPlannerMaxTokens = 12000

func (s *Service) plannerMaxTokens(ctx context.Context) int {
	if s.Settings != nil {
		if n := s.Settings.Int(ctx, SettingPlannerMaxTokens, settings.Scope{}); n > 0 {
			return int(n)
		}
	}
	return defaultPlannerMaxTokens
}

// defaultPlannerThinkSeconds is errands.planner_think_seconds' default: about 3,000 think
// tokens on a mid-range GPU, well past the ~1,900 a Qwen3.5-9B plan needs.
const defaultPlannerThinkSeconds = 30

// plannerThinkTimeout is how long a thinking planner call may run before it is cancelled and
// retried without thinking (0 = no limit).
func (s *Service) plannerThinkTimeout(ctx context.Context) time.Duration {
	if s.PlannerThinkTimeout != 0 {
		return max(s.PlannerThinkTimeout, 0)
	}
	n := int64(defaultPlannerThinkSeconds)
	if s.Settings != nil {
		if v := s.Settings.Int(ctx, SettingPlannerThinkSeconds, settings.Scope{}); v != 0 {
			n = v
		}
	}
	if n < 0 {
		return 0
	}
	return time.Duration(n) * time.Second
}

// stripThink keeps only what follows the last </think>.
func stripThink(text string) string {
	if i := strings.LastIndex(text, "</think>"); i >= 0 {
		return text[i+len("</think>"):]
	}
	return text
}

// stripFences is _strip_fences: drop ``` fence lines, then cut to the outer {…}.
func stripFences(text string) string {
	text = parse.PyStrip(text)
	if strings.HasPrefix(text, "```") {
		var kept []string
		for _, ln := range strings.Split(text, "\n") {
			if !strings.HasPrefix(parse.PyStrip(ln), "```") {
				kept = append(kept, ln)
			}
		}
		text = parse.PyStrip(strings.Join(kept, "\n"))
	}
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start != -1 && end != -1 && end > start {
		return text[start : end+1]
	}
	return text
}

// runPlanner is _run_planner: one background-label call (temperature 0, 6000 max tokens,
// thinking left to the label: LD8), parsed to a JSON object. Planning failures wrap ErrPlan;
// an LLM error is returned as-is (infra).
func (s *Service) runPlanner(ctx context.Context, prompt string) (*pyjson.Object, error) {
	return s.runPlannerThinking(ctx, prompt, nil)
}

// planCheckThinkTokens is the plan check's thinking allowance: a yes/no answer left to think as
// long as it liked ran into the planner's time limit on every call and was asked again without.
const planCheckThinkTokens = 512

// defaultPlannerThinkTokens is errands.planner_think_tokens' default. Measured on Qwen3.5-9B
// with a computer errand's planning prompt (2026-11-16): no thinking 1.7 s; 1024 tokens of it
// 11 s, and a plan; unlimited 117 s to the end of the 12,000-token budget, and no plan.
const defaultPlannerThinkTokens = 1024

// plannerThinkTokens is a planning call's thinking allowance: nil for no limit.
func (s *Service) plannerThinkTokens(ctx context.Context) *int {
	n := int64(defaultPlannerThinkTokens)
	if s.Settings != nil {
		if v := s.Settings.Int(ctx, SettingPlannerThinkTokens, settings.Scope{}); v != 0 {
			n = v
		}
	}
	if n < 0 {
		return nil
	}
	v := int(n)
	return &v
}

// thinkOffFor is how long the planner plans without thinking after a plan thought past its time.
const thinkOffFor = 30 * time.Minute

// runPlannerThinking is runPlanner with a set thinking allowance (nil = left to the label).
func (s *Service) runPlannerThinking(ctx context.Context, prompt string, think *int) (*pyjson.Object, error) {
	if s.LLM == nil {
		return nil, errors.New("errands: no LLM")
	}
	temp, maxTok := 0.0, s.plannerMaxTokens(ctx)
	start := time.Now()
	if think == nil {
		think = s.plannerThinkTokens(ctx)
	}
	if (think == nil || *think != 0) && s.now().Unix() < s.thinkOffUntil.Load() {
		// It thought past its time on a plan a little while ago, and would again: the house
		// model spent 30 s on every errand before its 5 s plan (2026-11-16).
		off := 0
		think = &off
	}
	req := llm.ChatRequest{
		Label: s.modelSlot(ctx), Temperature: &temp, MaxTokens: &maxTok, ReasoningBudget: think,
		Messages: []llm.Message{{Role: "user", Content: llm.TextContent(prompt)}},
	}
	// The thinking attempt gets a wall-clock cap as well as max_tokens: the background label
	// often shares the live label's engine (one llama slot), so every second spent thinking
	// here is a second a voice or chat turn waits (the demo dry run: 105 s of thinking on an
	// unplannable "set a timer" held the next reply hostage).
	tctx, cancel := ctx, context.CancelFunc(func() {})
	if d := s.plannerThinkTimeout(ctx); d > 0 {
		tctx, cancel = context.WithTimeout(ctx, d)
	}
	resp, err := s.LLM.Chat(tctx, req)
	capped := err != nil && errors.Is(tctx.Err(), context.DeadlineExceeded) && ctx.Err() == nil
	cancel()
	if err != nil && !capped {
		return nil, err
	}
	if capped {
		s.log().Warn("errands: planner thought past its time budget; retrying without thinking",
			"budget", s.plannerThinkTimeout(ctx), "elapsed", time.Since(start).Round(100*time.Millisecond))
		resp = &llm.ChatResponse{FinishReason: "length"}
		s.thinkOffUntil.Store(s.now().Add(thinkOffFor).Unix())
	} else {
		s.log().Info("errands: planner call", "completion_tokens", resp.Usage.CompletionTokens,
			"prompt_tokens", resp.Usage.PromptTokens, "max_tokens", maxTok, "finish", resp.FinishReason,
			"elapsed", time.Since(start).Round(100*time.Millisecond))
	}
	if resp.Content == "" && resp.FinishReason == "length" {
		// The model thought through the whole budget (tokens or time) without answering
		// (Qwen3-8B does on simple two-step goals; legacy measured ~1900 think tokens on
		// Qwen3.5-9B). Retry once without thinking: a plan that may merge steps beats no plan.
		if !capped {
			s.log().Warn("errands: planner thought past max_tokens; retrying without thinking")
		}
		off := 0
		req.ReasoningBudget = &off
		if resp, err = s.LLM.Chat(ctx, req); err != nil {
			return nil, err
		}
	}
	raw := resp.Content
	if raw == "" {
		s.log().Warn("errands: planner EMPTY response", "finish", resp.FinishReason)
		return nil, fmt.Errorf("%w: planner returned an empty response", ErrPlan)
	}
	text := stripFences(stripThink(raw))
	v, err := pyjson.Loads(text)
	if err != nil {
		if closed, ok := closeJSON(text); ok {
			v, err = pyjson.Loads(closed)
		} else if first, ok := firstJSON(text); ok {
			v, err = pyjson.Loads(first)
		}
		if err != nil {
			if fixed, ok := balanceJSON(text); ok {
				v, err = pyjson.Loads(fixed)
			}
		}
	}
	if err != nil {
		s.log().Warn("errands: planner UNPARSEABLE JSON", "head", truncRunes(raw, 400))
		return nil, fmt.Errorf("%w: planner returned invalid JSON: %v", ErrPlan, err)
	}
	obj, ok := v.(*pyjson.Object)
	if !ok {
		// Legacy data.get on a non-dict raised AttributeError: an infra-style failure.
		return nil, errors.New("errands: planner returned a non-object")
	}
	return obj, nil
}

// Plan is a planner result.
type Plan struct {
	Summary string
	Steps   []Step
}

// planFromData is _plan_from_data: keep steps whose command is allowed, stamp is_risky and
// run_without_confirmation.
func planFromData(data *pyjson.Object, allowed map[string]bool, fallbackSummary string, risky, free map[string]bool, requireNonEmpty bool) (Plan, error) {
	var steps []Step
	sv, _ := data.Get("steps")
	list, _ := sv.([]any)
	for _, raw := range list {
		so, ok := raw.(*pyjson.Object)
		if !ok {
			continue
		}
		cmd := parse.PyStrip(objStr(so, "command"))
		if !allowed[cmd] {
			continue
		}
		args := pyjson.NewObject()
		if av, ok := so.Get("args"); ok {
			if ao, ok := av.(*pyjson.Object); ok {
				args = copyObj(ao)
			}
		}
		label := truthyStr(so, "label")
		if label == "" {
			label = cmd
		}
		steps = append(steps, Step{Command: cmd, Args: args, Label: label, IsRisky: risky[cmd], RunWithoutConfirmation: free[cmd]})
		if cmd == cmdReplan {
			// A checkpoint ends the plan (the prompt's rule): what follows it depends on results
			// not known yet, and the replan decides it. Steps a model guessed past it anyway are
			// dropped; legacy kept them, so "set a timer IF it's raining" set it regardless.
			break
		}
	}
	if len(steps) == 0 && requireNonEmpty {
		return Plan{}, fmt.Errorf("%w: planner produced no usable steps", ErrPlan)
	}
	summary := truthyStr(data, "summary")
	if summary == "" {
		summary = fallbackSummary
	}
	return Plan{Summary: parse.PyStrip(summary), Steps: steps}, nil
}

func allowedOf(menu []MenuEntry) (allowed, risky, free map[string]bool) {
	allowed, risky, free = map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, c := range menu {
		allowed[c.Command] = true
		risky[c.Command] = c.IsRisky
		free[c.Command] = c.RunWithoutConfirmation
	}
	for c := range controlCommands {
		allowed[c] = true
	}
	return allowed, risky, free
}

// PlanErrand is plan_errand. An empty menu falls back to the static menu.
func (s *Service) PlanErrand(ctx context.Context, goal string, menu []MenuEntry) (Plan, error) {
	return s.planErrand(ctx, goal, menu, false)
}

// planErrand is PlanErrand; live plans a request spoken at the computer (buildPrompt).
func (s *Service) planErrand(ctx context.Context, goal string, menu []MenuEntry, live bool) (Plan, error) {
	if len(menu) == 0 {
		menu = commandMenu()
	}
	once := func(prompt string) (Plan, error) {
		data, err := s.runPlanner(ctx, prompt)
		if err != nil {
			return Plan{}, err
		}
		allowed, risky, free := allowedOf(menu)
		plan, err := planFromData(data, allowed, goal, risky, free, true)
		plan.Steps = checkpointGuessedReads(checkpointSpreadsheet(splitComputerSteps(mergeComputerSteps(foldResearchIntoDocument(sheetFromResults(goal, attachmentWork(goal, dropAttachmentReads(dropUnaskedRemember(goal, appWorkNotDocument(goal, plan.Steps, menu))), menu)))))))
		return plan, err
	}
	prompt := buildPrompt(goal, menu, live)
	plan, err := once(prompt)
	if err != nil || live {
		return plan, err // spoken at the computer, the work starts at once: no second look
	}
	// The plan is checked against the request before it runs, and planned once more with what it
	// left out: a plan missing a part of the request ran as it was.
	if gap := s.planGap(ctx, goal, nil, plan.Steps); gap != "" {
		s.log().Info("errands: plan left something out; planning again", "missing", gap)
		if again, err := once(prompt + "\n\nAn earlier plan for this goal left out: " + gap + ". Include a step that produces it."); err == nil {
			return again, nil
		}
	}
	return plan, nil
}

// RefinePlan is refine_errand_plan: the allowed set also keeps the plan's own commands, so a
// degraded menu can't strip steps the user didn't ask to change.
func (s *Service) RefinePlan(ctx context.Context, summary string, current []Step, instruction string, menu []MenuEntry) (Plan, error) {
	if len(menu) == 0 {
		menu = commandMenu()
	}
	data, err := s.runPlanner(ctx, BuildRefinePrompt(summary, current, instruction, menu))
	if err != nil {
		return Plan{}, err
	}
	allowed, risky, free := allowedOf(menu)
	for _, st := range current {
		if st.Command != "" {
			allowed[st.Command] = true
		}
	}
	return planFromData(data, allowed, summary, risky, free, true)
}

// ReplanFromProgress is replan_from_progress: the continuation after a checkpoint, which may be
// empty ("nothing more to do").
func (s *Service) ReplanFromProgress(ctx context.Context, goal string, done []Step, results []Result, reason string, menu []MenuEntry) (Plan, error) {
	if len(menu) == 0 {
		menu = commandMenu()
	}
	progress := summarizeProgress(done, results)
	once := func(reason string) (Plan, error) {
		data, err := s.runPlanner(ctx, BuildReplanPrompt(goal, done, progress, reason, menu))
		if err != nil {
			return Plan{}, err
		}
		allowed, risky, free := allowedOf(menu)
		fallback := truthyStr(data, "summary")
		if fallback == "" {
			fallback = "continue"
		}
		plan, err := planFromData(data, allowed, fallback, risky, free, false)
		plan.Steps = checkpointGuessedReads(checkpointSpreadsheet(foldResearchIntoDocument(sheetFromResults(goal, attachmentWork(goal, dropAttachmentReads(dropUnaskedRemember(goal, appWorkNotDocument(goal, plan.Steps, menu))), menu)))))
		return plan, err
	}
	plan, err := once(reason)
	if err != nil && !errors.Is(err, ErrPlan) {
		return plan, err
	}
	// What is left of the plan is checked against the request, an answer that couldn't be read
	// or had no steps too: the errand would end there with a part of the request undone.
	if gap := s.planGap(ctx, goal, done, plan.Steps); gap != "" {
		s.log().Info("errands: replan left something out; planning again", "missing", gap)
		if again, aerr := once(reason + ". An earlier answer left out: " + gap + ": include a step that produces it"); aerr == nil && len(again.Steps) > 0 {
			return again, nil
		}
	}
	return plan, err
}

// compactResultData is _compact_result_data (cap 320): the step's real result for the replan.
func compactResultData(data *pyjson.Object, limit int) string {
	if data == nil {
		return ""
	}
	skip := map[string]bool{"success": true, "error": true, "actions": true, "status": true, "message": true}
	var parts []string
	total := 0
	for _, k := range data.Keys() {
		if skip[k] {
			continue
		}
		v, _ := data.Get(k)
		var val string
		if isScalar(v) {
			val = pyjson.Str(v)
		} else {
			val = pyjson.Dumps(v, true)
		}
		p := k + "=" + val
		parts = append(parts, p)
		total += runeLen(p)
		if total > limit {
			break
		}
	}
	return truncRunes(strings.Join(parts, "; "), limit)
}

// replanFileText is how much of a file read_computer_file read the replan sees, per step.
const replanFileText = 12000

// summarizeProgress is _summarize_progress. It pairs done[i] with results[i] (legacy §8.10).
func summarizeProgress(done []Step, results []Result) string {
	var lines []string
	for i, st := range done {
		label := st.Label
		if label == "" {
			label = st.Command
		}
		if label == "" {
			label = fmt.Sprintf("step %d", i+1)
		}
		var r Result
		if i < len(results) {
			r = results[i]
		}
		detail := firstNonEmpty(r.Message, r.Summary, compactResultData(r.Data, 320), r.Error)
		if files := downloadsOf(r); len(files) > 0 {
			// The replan plans its reads with the real paths, not guesses (Message wins
			// firstNonEmpty over Data, and may not name the files).
			var missing []string
			for _, f := range files {
				if !strings.Contains(detail, f) {
					missing = append(missing, computer.DownloadsDir+"/"+f)
				}
			}
			if len(missing) > 0 {
				detail = strings.TrimSpace(detail + " Downloaded files: " + strings.Join(missing, ", ") + ".")
			}
		}
		if text := truthyStr(r.Data, "text"); r.Success && r.Command == cmdReadFile && text != "" {
			// A statement read for the replan to categorise: its text, not just "Read it".
			detail += "\n  " + strings.ReplaceAll(strings.TrimRight(truncRunes(text, replanFileText), "\n"), "\n", "\n  ")
		}
		if detail == "" {
			if r.Success {
				detail = "done"
			} else {
				detail = "no result"
			}
		}
		lines = append(lines, "- "+label+": "+detail)
	}
	if len(lines) == 0 {
		return "(nothing has run yet)"
	}
	return strings.Join(lines, "\n")
}
