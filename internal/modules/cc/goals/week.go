package goals

import (
	"fmt"
	"strings"
	"time"
)

// Week is how often an active goal sends its summary card (decision 2026-12-14-goals item 2).
const Week = 7 * 24 * time.Hour

// WeekDue is when g's next weekly card is due: a week after the last one, or after it started.
func WeekDue(g Goal) time.Time {
	last := g.CreatedAt
	for _, e := range g.Progress {
		if e.Kind == EntryWeek && e.At.After(last) {
			last = e.At
		}
	}
	return last.Add(Week)
}

// WeekSummary is the weekly card's text, from the log alone (no model call): what the goal did
// in the week before now, and the latest news.
func WeekSummary(g Goal, now time.Time) string {
	from := now.Add(-Week)
	var errandsN, results, told int
	latest := ""
	for _, e := range g.Progress {
		if e.At.Before(from) {
			continue
		}
		switch e.Kind {
		case EntryErrand:
			errandsN++
		case EntryResult:
			results++
			latest = e.Text
		case EntryUpdate, EntryAsk:
			told++
			latest = e.Text
		}
	}
	if errandsN == 0 && results == 0 && told == 0 {
		return "A quiet week: nothing new yet. I'm still on it."
	}
	var parts []string
	if errandsN > 0 {
		parts = append(parts, plural(errandsN, "errand"))
	}
	if results > 0 {
		parts = append(parts, plural(results, "result"))
	}
	if told > 0 {
		parts = append(parts, plural(told, "message")+" to you")
	}
	s := "This week: " + strings.Join(parts, ", ") + "."
	if latest != "" {
		if r := []rune(latest); len(r) > 240 {
			latest = string(r[:240]) + "…"
		}
		s += " Latest: " + latest
	}
	return s
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
