package cc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/channels"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
)

// Jarvis's cards for a member, in their thread and on their linked chat accounts (ALWAYS-ON.md
// G3, slice 3). Every card addressed to one member lands in their thread; one that was pushed
// to their phone is also sent to each account they let Jarvis message, with its buttons as
// numbered choices. A reply of a bare number there presses that button.

const (
	channelChoicesFor = 24 * time.Hour   // a card's numbers answer it for this long
	channelChoiceWait = 20 * time.Second // how long a reply waits for the button's job
)

// channelChoice is a card's button as a numbered choice.
type channelChoice struct {
	Label    string         `json:"label"`
	Command  string         `json:"command"`
	Callback string         `json:"callback"`
	Server   bool           `json:"server,omitempty"`
	NodeID   string         `json:"node_id,omitempty"`
	Data     map[string]any `json:"data"`
}

// cardChoices reads a card's buttons (metadata.interactive_elements, as the apps do). needsApp:
// the card asks for something a number can't give (fields to fill, a confirmation's actions).
func cardChoices(md map[string]any) (choices []channelChoice, needsApp bool) {
	raw, err := json.Marshal(md)
	if err != nil {
		return nil, false
	}
	var meta struct {
		Elements []struct {
			Label, Sublabel, Command, Callback, Target string
			Data                                       map[string]any
		} `json:"interactive_elements"`
		NodeID  string            `json:"node_id"`
		Fields  []json.RawMessage `json:"editable_fields"`
		Text    json.RawMessage   `json:"editable_text"`
		Actions []json.RawMessage `json:"actions"`
	}
	if json.Unmarshal(raw, &meta) != nil {
		return nil, false
	}
	if len(meta.Fields) > 0 || (len(meta.Text) > 0 && string(meta.Text) != "null") || len(meta.Actions) > 0 {
		return nil, true
	}
	for _, e := range meta.Elements {
		if e.Label == "" || e.Command == "" || e.Callback == "" {
			continue
		}
		c := channelChoice{Label: e.Label, Command: e.Command, Callback: e.Callback, Server: e.Target == "server", Data: e.Data}
		if e.Sublabel != "" {
			c.Label += " · " + e.Sublabel
		}
		if !c.Server {
			if meta.NodeID == "" {
				return nil, true // a node's button with no node to send it to: the app says why
			}
			c.NodeID = meta.NodeID
		}
		if c.Data == nil {
			c.Data = map[string]any{}
		}
		choices = append(choices, c)
	}
	return choices, false
}

// channelCardText is a card as a chat message: its title and summary, then its numbered choices.
func channelCardText(title, summary string, choices []channelChoice, needsApp bool) string {
	var b strings.Builder
	b.WriteString(threadInboxText(title, summary))
	switch {
	case needsApp:
		b.WriteString("\n\nOpen Jarvis to answer this one.")
	case len(choices) > 0:
		b.WriteString("\n\nReply with a number:")
		for i, c := range choices {
			fmt.Fprintf(&b, "\n%d. %s", i+1, c.Label)
		}
	}
	return b.String()
}

// memberCard is what happens to a card addressed to one member after it is created: it lands
// in their thread, and when it was pushed (they are being told now, not just filed) it goes to
// their linked chat accounts too.
func (m *Module) memberCard(ctx context.Context, hh string, uid *int64, itemID, title, summary, category string, md map[string]any, pushed bool) {
	if uid == nil {
		return
	}
	m.appendThread(ctx, hh, *uid, "assistant", threadSourceInbox, threadInboxText(title, summary), itemID, category, "", "")
	if pushed {
		m.cardToChannels(ctx, hh, *uid, title, summary, md)
	}
}

func (m *Module) cardToChannels(ctx context.Context, hh string, uid int64, title, summary string, md map[string]any) {
	if m.channelStore == nil {
		return
	}
	links, err := m.channelStore.Proactive(ctx, hh, uid)
	if err != nil {
		m.deps.Log.Warn("channels: a card's links not read", "err", err)
		return
	}
	if len(links) == 0 {
		return
	}
	choices, needsApp := cardChoices(md)
	text := channelCardText(title, summary, choices, needsApp)
	saved := ""
	if len(choices) > 0 {
		b, _ := json.Marshal(choices)
		saved = string(b)
	}
	for _, l := range links {
		if err := m.channelStore.Enqueue(ctx, uuid4(), hh, l.Provider, l.ExternalID, text); err != nil {
			m.deps.Log.Warn("channels: a card not queued", "provider", l.Provider, "err", err)
			continue
		}
		// The newest card's numbers answer it; an older card's no longer do.
		if err := m.channelStore.SetChoices(ctx, hh, l.Provider, l.ExternalID, saved); err != nil {
			m.deps.Log.Warn("channels: a card's choices not kept", "provider", l.Provider, "err", err)
		}
	}
}

// channelChoiceReply answers a bare number sent to a linked account while its last card's
// choices are open: it presses that button. ok=false: not a choice; the message is a chat turn.
func (m *Module) channelChoiceReply(ctx context.Context, l channels.Link, text string) (reply string, ok bool) {
	n, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), ".")))
	if err != nil {
		return "", false
	}
	saved, at, err := m.channelStore.Choices(ctx, l.HouseholdID, l.Provider, l.ExternalID)
	if err != nil || saved == "" || m.now().Sub(at) > channelChoicesFor {
		return "", false
	}
	var choices []channelChoice
	if json.Unmarshal([]byte(saved), &choices) != nil || len(choices) == 0 {
		return "", false
	}
	if n < 1 || n > len(choices) {
		return fmt.Sprintf("Pick a number from 1 to %d.", len(choices)), true
	}
	c := choices[n-1]
	// One answer per card, as a tapped card in the app.
	if err := m.channelStore.SetChoices(ctx, l.HouseholdID, l.Provider, l.ExternalID, ""); err != nil {
		m.deps.Log.Warn("channels: a card's choices not cleared", "err", err)
	}
	reply = m.runChannelChoice(ctx, l, c)
	m.appendThreadTurn(ctx, l.HouseholdID, l.UserID, threadSourceChannel, "", "", c.Label, reply)
	return reply, true
}

// runChannelChoice starts the button's callback job as the linked member (the job the app's tap
// would create) and waits a little for its outcome. Its follow-up card arrives on its own.
func (m *Module) runChannelChoice(ctx context.Context, l channels.Link, c channelChoice) string {
	uid := l.UserID
	nj := newCallbackJob{command: c.Command, callback: c.Callback, dataJSON: pyjson.Dumps(toPy(c.Data), true),
		nav: "new_notification", userID: &uid, householdID: l.HouseholdID}
	var job *callbackJob
	var err error
	if c.Server {
		if _, ok := m.serverCallbacks()[callbackKey(c.Command, c.Callback)]; !ok {
			return "That button doesn't work any more."
		}
		if job, err = m.insertCallbackJob(ctx, nj); err == nil {
			m.dispatchServerCallback(job.id)
		}
	} else {
		var n *nodeRow
		n, err = m.nodeByID(ctx, c.NodeID)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (!n.householdID.Valid || n.householdID.String != l.HouseholdID)) {
			return "The device that card came from isn't in your household any more."
		}
		if err == nil {
			// N15: a numbered reply is the member's tap, held to their house rules the same.
			if status, msg := m.houseRuleTold(ctx, l.HouseholdID, uid, c.Command, houseRuleCallbackArgs(c.Callback, c.Data)); status != 0 {
				return msg
			}
			nj.node = n
			job, err = m.startNodeCallback(ctx, nj)
			if errors.Is(err, errNodeUnreachable) {
				return "The device is offline, so I couldn't do that."
			}
		}
	}
	if err != nil {
		m.deps.Log.Error("channels: a choice's callback failed", "command", c.Command, "callback", c.Callback, "err", err)
		return "That didn't work."
	}
	woken := m.cbWait.wait(job.id)
	defer m.cbWait.forget(job.id)
	deadline := time.NewTimer(channelChoiceWait)
	defer deadline.Stop()
	tick := time.NewTicker(callbackPoll)
	defer tick.Stop()
	for {
		j, err := m.loadCallbackJob(ctx, m.deps.DB.Read, job.id)
		if err == nil {
			switch j.status {
			case "completed":
				return "Done: " + c.Label + "."
			case "failed", "expired":
				return choiceFailure(j)
			}
		}
		select {
		case <-ctx.Done():
			return "Sent. I'll tell you how it went."
		case <-deadline.C:
			return "Sent. I'll tell you how it went."
		case <-woken:
			woken = nil
		case <-tick.C:
		}
	}
}

// choiceFailure is a failed job's message: the server's card if it wrote one, else its error.
func choiceFailure(j *callbackJob) string {
	if raw, ok := jsonObject(j.result); ok {
		var cd struct {
			Inbox struct{ Title, Summary string } `json:"inbox"`
		}
		if json.Unmarshal(raw, &cd) == nil && cd.Inbox.Summary != "" {
			return "That didn't work: " + cd.Inbox.Summary
		}
	}
	if j.errMsg.Valid && j.errMsg.String != "" {
		return "That didn't work: " + j.errMsg.String
	}
	if j.status == "expired" {
		return "That didn't run in time. Try again from the app."
	}
	return "That didn't work."
}

// memberCards is a Notifier for cc's subpackages (phone, research) that post their own cards: a
// card for one member goes through memberCard, as cc's own do. Those producers push every card
// they create. (cc itself calls memberCard directly: wrapping m.Notify would hide the optional
// interfaces it type-asserts.)
// cardNotifier is m.Notify for a subpackage, through memberCards (nil when there is none).
func (m *Module) cardNotifier() Notifier {
	if m.Notify == nil {
		return nil
	}
	return memberCards{Notifier: m.Notify, m: m}
}

type memberCards struct {
	Notifier
	m *Module
}

func (c memberCards) CreateInboxItem(ctx context.Context, tx *sql.Tx, in notifications.NewInboxItem) (notifications.InboxItem, error) {
	it, err := c.Notifier.CreateInboxItem(ctx, tx, in)
	if err == nil {
		c.m.memberCard(ctx, in.HouseholdID, in.UserID, it.ID, in.Title, in.Summary, in.Category, in.Metadata, true)
	}
	return it, err
}
