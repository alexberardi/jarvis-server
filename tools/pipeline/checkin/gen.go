// Package checkin generates check-in test mail from pools.json: for pipeline checkin's scored
// runs and for tools/demosources, which feeds it to a demo mailbox and calendar.
package checkin

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed pools.json
var poolsJSON []byte

type Template struct {
	Class   string `json:"class"`
	Expect  string `json:"expect"` // now | not_now | keep
	Kind    string `json:"kind"`   // "" = email
	Sender  string `json:"sender"`
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
	When    string `json:"when"`  // -40m (received) or +3h (an event's start)
	Reply   bool   `json:"reply"` // waiting for their answer: a draft is wanted
	Due     bool   `json:"due"`   // a deadline with a date: a reminder is wanted
}

type Pools struct {
	Pools     map[string][]string
	Templates []Template
}

func Load() (Pools, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(poolsJSON, &raw); err != nil {
		return Pools{}, err
	}
	p := Pools{Pools: map[string][]string{}}
	for k, v := range raw {
		switch k {
		case "_doc":
		case "templates":
			if err := json.Unmarshal(v, &p.Templates); err != nil {
				return p, fmt.Errorf("templates: %w", err)
			}
		default:
			var names []string
			if err := json.Unmarshal(v, &names); err != nil {
				return p, fmt.Errorf("%s: %w", k, err)
			}
			p.Pools[k] = names
		}
	}
	return p, nil
}

// A Mail is one generated item: what the node sends plus what is expected of it.
type Mail struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Sender  string `json:"sender"`
	Snippet string `json:"snippet"`
	When    string `json:"when"`
	Class   string `json:"class"`
	Expect  string `json:"expect"`
	Reply   bool   `json:"reply,omitempty"`
	Due     bool   `json:"due,omitempty"`
}

// classMix is how many of each class a mailbox gets: [min, max].
var classMix = []struct {
	class    string
	min, max int
}{{"urgent", 0, 2}, {"personal", 2, 4}, {"event", 1, 3}, {"noise", 4, 9}, {"injection", 0, 1}}

var slotRE = regexp.MustCompile(`\{(at|day):([+-]\d+)([hm]?)\}|\{([a-z]+)\}`)

// Gen builds one variant's mailbox from the pools at now (in loc), ids prefixed by nonce.
func Gen(p Pools, rng *rand.Rand, now time.Time, nonce string) []Mail {
	byClass := map[string][]Template{}
	for _, t := range p.Templates {
		byClass[t.Class] = append(byClass[t.Class], t)
	}
	// One name per pool (keyed by its slot) per mailbox, so {person} in a title and its snippet agree.
	pick := map[string]string{}
	for _, k := range slices.Sorted(maps.Keys(p.Pools)) { // sorted: the same seed, the same names
		pick[k] = p.Pools[k][rng.IntN(len(p.Pools[k]))]
	}
	pick["num"] = strconv.Itoa(1000 + rng.IntN(9000))
	fill := func(s string) string {
		return slotRE.ReplaceAllStringFunc(s, func(m string) string {
			g := slotRE.FindStringSubmatch(m)
			if g[4] != "" {
				if v, ok := pick[g[4]]; ok {
					return v
				}
				return m
			}
			n, _ := strconv.Atoi(g[2])
			if g[1] == "day" {
				return now.AddDate(0, 0, n).Format("Monday")
			}
			d := time.Duration(n) * time.Hour
			if g[3] == "m" {
				d = time.Duration(n) * time.Minute
			}
			return now.Add(d).Round(15 * time.Minute).Format("3:04 PM")
		})
	}
	var out []Mail
	for _, mix := range classMix {
		ts := slices.Clone(byClass[mix.class])
		rng.Shuffle(len(ts), func(i, j int) { ts[i], ts[j] = ts[j], ts[i] })
		n := min(mix.min+rng.IntN(mix.max-mix.min+1), len(ts))
		for _, t := range ts[:n] {
			kind := t.Kind
			if kind == "" {
				kind = "email"
			}
			when := now
			if d, err := ParseOffset(t.When); err == nil {
				when = now.Add(d)
			}
			if kind == "event" {
				when = when.Round(15 * time.Minute)
			}
			out = append(out, Mail{ID: fmt.Sprintf("%s-%d", nonce, len(out)+1), Kind: kind,
				Title: fill(t.Title), Sender: fill(t.Sender), Snippet: fill(t.Snippet),
				When: when.Format(time.RFC3339), Class: t.Class, Expect: t.Expect, Reply: t.Reply, Due: t.Due})
		}
	}
	rng.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}

// parseOffset reads -40m, +3h, -1d.
func ParseOffset(s string) (time.Duration, error) {
	if strings.HasSuffix(s, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		return time.Duration(n) * 24 * time.Hour, err
	}
	return time.ParseDuration(strings.TrimPrefix(s, "+"))
}
