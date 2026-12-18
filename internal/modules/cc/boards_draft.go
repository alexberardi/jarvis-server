package cc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// The board builder's chat (docs/BOARDS.md Q16–Q19, step 4b): you describe a board, Jarvis
// drafts it as a document (boards_doc.go) on the boards.model slot, and the server's own check
// feeds its fixes, as the Forge's test install does for packages. It saves nothing: the editor
// shows the draft, and Save stores it with the boards API.

const (
	// SettingBoardsModel is the slot the builder drafts on (auto: live, since you wait on it).
	SettingBoardsModel = "boards.model"

	boardDraftTimeout = 90 * time.Second
	boardDraftFixes   = 2 // extra rounds when the check finds problems
	boardDraftTurns   = 20
	boardDraftTurnLen = 4000
	boardDraftCatalog = 400  // names per kind put in the prompt
	boardDraftLogLen  = 4000 // characters of an unreadable answer logged on staging and dev
)

const boardDraftSystem = `You build boards for a smart-home app. A board is a page of tiles, written as JSON. This example shows the form only: its names are made up, so never copy its tiles:

{"name": "Bedtime", "visibility": "private", "tiles": [
  {"heading": "Bedroom"},
  {"device": "Lamp", "room": "Bedroom"},
  {"scene": "Movie time"},
  {"routine": "Good night", "size": "wide"},
  {"camera": "Nursery", "size": "large"},
  {"room": "Bedroom"},
  {"now_playing": true},
  {"inbox": true, "size": "large"},
  {"doorbell": "Front door"},
  {"chart": "line", "series": [{"sensor": "Bedroom temperature"}, {"sensor": "Outside temperature"}], "range": "24h", "size": "large"},
  {"tile": "weather.forecast", "params": {"location": "Boston"}, "size": "wide"}
]}

Rules:
- name: 1 to 60 characters. visibility: "private" (only the user) or "household" (everyone). Keep the current visibility unless asked.
- Each tile has exactly one of: heading (its text), device, scene, camera, routine, room (names from the lists below), now_playing (true), inbox (true), doorbell (a camera's name) or chart.
- An inbox tile lists the viewer's own unread inbox items (each person sees their own). Add "priority": "high" for only the urgent ones (an "alerts" tile).
- A doorbell tile shows a camera's last ring or visitor (its picture, time and who it was): {"doorbell": "<a camera from Cameras>"}.
- A chart draws sensors over time: {"chart": "line", "series": [{"sensor": "<a sensor or thermostat from Devices>"}, ...]} with 1 to 4 series, "range" "6h", "24h" (default), "7d" or "30d", and "size" "wide" (default) or "large". The series of one chart share a unit: temperatures together, humidity on a chart of its own. A thermostat charts its current temperature. Add "room" to a series only when two sensors share a name.
- Use names exactly as listed. Add "room" to a device, scene, camera or doorbell only when two share a name.
- "title" is optional on any tile but a heading or now_playing: it renames the tile on this board only (two forecasts for two places, "Kids' lamp"). Leave it out to show the tile's own name, and only add one when the user asks or two tiles would otherwise look the same.
- size is optional. device, scene, routine and room: "small" (default) or "wide". camera: "wide" (default) or "large". now_playing: "wide". inbox and doorbell: "wide" (default) or "large". heading: no size.
- A tile that reads {"device": "<id>", "removed": true} points at something deleted: keep it unless asked to remove it.
- A package tile is {"tile": "<ref>"} with a ref from "Package tiles" below, its "params" (only the listed ones; a listed choice when it has choices; always the required ones) and a "size" from its sizes (the first is the default). A {"tile": ..., "removed": true} is a package that isn't installed now: keep it unless asked.
- Never invent a device, sensor, scene, camera, routine, room or package tile. If the user asks for something that isn't listed, leave it out and say so in reply.
- If what the user names could be more than one listed item (two "Lamp"s, say), don't guess: leave it out and ask which in reply.
- If the board already has what the user asks for, leave the board as it is and say so in reply: never say you added something you didn't.
- Add only what the user asked for; "everything in the kitchen" means what is listed in the Kitchen.
- Group related tiles under headings when the board has more than a few tiles.

Answer with JSON only: {"reply": "<one or two sentences to the user about what you did>", "board": <the whole board>}.`

// boardDraftSchema holds a local engine's answer to {reply, board}.
var boardDraftSchema = json.RawMessage(`{"type":"object","properties":{"reply":{"type":"string"},` +
	`"board":{"type":"object"}},"required":["reply","board"]}`)

// BoardDraft is one answer of the builder.
type BoardDraft struct {
	Reply    string     `json:"reply"`
	Document any        `json:"document"` // the model's board, or once it checks, the JSON tab's own form
	Check    BoardCheck `json:"check"`
}

// catalogPrompt lists what a document can name, for the model.
func (c *boardCatalog) prompt() string {
	var b strings.Builder
	list := func(title string, items []boardItem, line func(boardItem) string) {
		fmt.Fprintf(&b, "\n%s:\n", title)
		if len(items) == 0 {
			b.WriteString("(none)\n")
		}
		for i, it := range items {
			if i == boardDraftCatalog {
				fmt.Fprintf(&b, "(and %d more)\n", len(items)-i)
				break
			}
			b.WriteString("- " + line(it) + "\n")
		}
	}
	var devices, scenes, cameras []boardItem
	for _, d := range c.devices {
		switch d.domain {
		case "scene":
			scenes = append(scenes, d)
		case "camera":
			cameras = append(cameras, d)
		default:
			devices = append(devices, d)
		}
	}
	withRoom := func(it boardItem) string {
		s := it.name
		if it.domain != "" && it.domain != "scene" && it.domain != "camera" {
			s += " (" + strings.ReplaceAll(it.domain, "_", " ") + ")"
		}
		if it.room != "" {
			s += " in " + it.room
		}
		return s
	}
	name := func(it boardItem) string { return it.name }
	list("Devices", devices, withRoom)
	list("Scenes", scenes, withRoom)
	list("Cameras", cameras, withRoom)
	list("Routines", c.routines, name)
	list("Rooms", c.rooms, name)
	tiles := c.packagePrompt()
	b.WriteString("\nPackage tiles (ref: title (shape; sizes; params)):\n")
	if len(tiles) == 0 {
		b.WriteString("(none)\n")
	}
	for i, s := range tiles {
		if i == boardDraftCatalog {
			fmt.Fprintf(&b, "(and %d more)\n", len(tiles)-i)
			break
		}
		b.WriteString("- " + s + "\n")
	}
	return b.String()
}

type boardDraftTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// draft asks the model for a board, then checks it and hands the problems back up to
// boardDraftFixes times. The last draft comes back even with problems: the editor underlines them.
func (m *Module) draftBoard(ctx context.Context, c *boardCatalog, current map[string]any, turns []boardDraftTurn) (*BoardDraft, error) {
	ctx, cancel := context.WithTimeout(ctx, boardDraftTimeout)
	defer cancel()
	sys := boardDraftSystem + "\n\nWhat this household has:\n" + c.prompt()
	if current != nil {
		cur, _ := json.Marshal(current)
		sys += "\nThe board as it is now (change it as asked; keep what wasn't mentioned):\n" + string(cur) + "\n"
	} else {
		// "Add the thermostat" with no board made models start from the example's tiles.
		sys += "\nThere is no board yet: start a new one holding only what the user asks for, named for it.\n"
	}
	msgs := []llm.Message{{Role: "system", Content: llm.TextContent(sys)}}
	for _, t := range turns {
		msgs = append(msgs, llm.Message{Role: t.Role, Content: llm.TextContent(t.Content)})
	}
	// No max tokens: the answer is the whole board, so it may use what the context leaves.
	temp, budget := 0.2, 0
	label := m.featureSlot(ctx, SettingBoardsModel, llm.LabelLive)
	var out *BoardDraft
	for round := 0; round <= boardDraftFixes; round++ {
		resp, err := m.LLM.Chat(ctx, llm.ChatRequest{Label: label, Messages: msgs, Temperature: &temp,
			ReasoningBudget: &budget, ResponseFormat: &llm.ResponseFormat{Type: llm.ResponseSchema, JSONSchema: boardDraftSchema}})
		if err != nil {
			if out != nil {
				return out, nil // a fix round failed: the last draft still stands
			}
			return nil, err
		}
		var ans struct {
			Reply string         `json:"reply"`
			Board map[string]any `json:"board"`
		}
		err = json.Unmarshal([]byte(unfence(resp.Content)), &ans)
		if err == nil && ans.Board == nil && strings.TrimSpace(ans.Reply) != "" {
			// "board": null with a reply: the model couldn't do what was asked ("there is no
			// stock ticker tile"). Its reply stands; the board stays as it was.
			if current == nil {
				return nil, errors.New(strings.TrimSpace(ans.Reply))
			}
			ans.Board = make(map[string]any, len(current))
			for k, v := range current {
				ans.Board[k] = v
			}
		}
		if err != nil || ans.Board == nil {
			m.logUnreadableDraft(round, resp)
			if out != nil {
				return out, nil
			}
			if resp.FinishReason == "length" {
				return nil, errors.New("the model's answer was cut off before the board was complete")
			}
			return nil, errors.New("the model's answer was not a board")
		}
		// A draft that leaves out the name or visibility keeps the board's: a dropped visibility
		// would otherwise make a shared board private.
		for _, k := range []string{"name", "visibility"} {
			if _, has := ans.Board[k]; !has && current != nil && current[k] != nil {
				ans.Board[k] = current[k]
			}
		}
		out = &BoardDraft{Reply: strings.TrimSpace(ans.Reply), Document: ans.Board, Check: c.check(ans.Board)}
		if out.Check.OK {
			// Hand back the board as the JSON tab writes it (rooms only where a name needs one),
			// not the model's spelling of it; the tiles and their paths stay the same.
			b := out.Check.Board
			out.Document = c.document(&boardRow{name: b.Name, visibility: b.Visibility, tiles: b.Tiles})
			break
		}
		var probs []string
		for _, e := range out.Check.Errors {
			p, _ := json.Marshal(e.Path)
			probs = append(probs, fmt.Sprintf("- at %s: %s", p, e.Message))
		}
		msgs = append(msgs,
			llm.Message{Role: "assistant", Content: llm.TextContent(resp.Content)},
			llm.Message{Role: "user", Content: llm.TextContent("The board check found these problems:\n" +
				strings.Join(probs, "\n") + "\nAnswer again with the whole corrected board, in the same JSON form. " +
				"Your reply still tells the user what you did about their request; don't mention this check.")})
	}
	return out, nil
}

// logUnreadableDraft says why a draft couldn't be read. Staging and dev (JARVIS_ENVIRONMENT) log
// the answer itself; a real install only its size, as it names the household's things.
func (m *Module) logUnreadableDraft(round int, resp *llm.ChatResponse) {
	args := []any{"round", round, "finish_reason", resp.FinishReason, "chars", len(resp.Content),
		"completion_tokens", resp.Usage.CompletionTokens}
	if m.testingEnv() {
		a := resp.Content
		if r := []rune(a); len(r) > boardDraftLogLen {
			a = string(r[:boardDraftLogLen]) + "…"
		}
		args = append(args, "answer", a)
	}
	m.deps.Log.Warn("cc: board draft unreadable", args...)
}

// handleDraftBoard is one turn of the builder's chat: {messages, document?} → {reply, document, check}.
func (m *Module) handleDraftBoard(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, _, ok := m.boardCaller(w, r, u)
	if !ok {
		return
	}
	var in struct {
		Messages []boardDraftTurn `json:"messages"`
		Document map[string]any   `json:"document"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*boardMaxBodySize)).Decode(&in); err != nil {
		validationError(w, "body: Input should be an object with messages and document")
		return
	}
	if len(in.Messages) == 0 || len(in.Messages) > boardDraftTurns || in.Messages[len(in.Messages)-1].Role != "user" {
		validationError(w, "body -> messages: 1 to 20 turns, ending with the user's")
		return
	}
	for i, t := range in.Messages {
		if (t.Role != "user" && t.Role != "assistant") || strings.TrimSpace(t.Content) == "" || len([]rune(t.Content)) > boardDraftTurnLen {
			validationError(w, fmt.Sprintf("body -> messages -> %d: a user or assistant turn of 1 to 4000 characters", i))
			return
		}
	}
	if m.LLM == nil {
		detail(w, http.StatusServiceUnavailable, "No model is set up to build boards")
		return
	}
	c, err := m.loadBoardCatalog(r.Context(), hh)
	if err != nil {
		m.internalError(w, err)
		return
	}
	c.units = m.unitsFor(r.Context(), hh) // the fix rounds catch a chart mixing °F and %, as Check does
	d, err := m.draftBoard(r.Context(), c, in.Document, in.Messages)
	if err != nil {
		m.deps.Log.Warn("cc: board draft failed", "household", hh, "err", err)
		// Not a 502: Cloudflare swaps an origin 502 for its own page, hiding this message.
		detail(w, http.StatusUnprocessableEntity, "Jarvis couldn't draft the board: "+err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, d)
}

// unfence drops a ```json fence a cloud model may wrap its answer in (local engines are held
// to the schema).
func unfence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	s = strings.TrimPrefix(s[strings.IndexByte(s+"\n", '\n'):], "\n")
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "```"))
}
