package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/goals"
)

// pipeline goals measures a goal's wake step (docs/autonomy/ALWAYS-ON.md G4): each case is a
// goal and its log, and the steps that would be right. It sends the planner's own prompt
// (goals.PlannerSystem, PlannerPrompt, ParseStep) to a model, thinking off as cc/goals.go asks.

//go:embed goals/cases.json
var goalCasesJSON []byte

type goalCase struct {
	Name          string `json:"name"`
	Title         string `json:"title"`
	Objective     string `json:"objective"`
	DeadlineHours int    `json:"deadline_hours"` // from now; 0 = none
	Log           []struct {
		AgoHours int    `json:"ago_hours"`
		Kind     string `json:"kind"`
		Text     string `json:"text"`
	} `json:"log"`
	Want         []string `json:"want"`
	MinWakeHours int      `json:"min_wake_hours"`
	MaxWakeHours int      `json:"max_wake_hours"`
}

type goalResult struct {
	Case    string  `json:"case"`
	Want    string  `json:"want"`
	Got     string  `json:"got,omitempty"`
	Message string  `json:"message,omitempty"`
	Wake    int     `json:"next_wake_hours,omitempty"`
	OK      bool    `json:"ok"`
	Why     string  `json:"why,omitempty"`
	Seconds float64 `json:"seconds"`
}

func loadGoalCases() ([]goalCase, error) {
	var cs []goalCase
	if err := json.Unmarshal(goalCasesJSON, &cs); err != nil {
		return nil, err
	}
	for _, c := range cs {
		if c.Name == "" || c.Objective == "" || len(c.Want) == 0 {
			return nil, fmt.Errorf("goal case %q: name, objective and want are required", c.Name)
		}
	}
	return cs, nil
}

// goal builds the case's goal as it stands at now.
func (c goalCase) goal(now time.Time) goals.Goal {
	g := goals.Goal{Title: c.Title, Objective: c.Objective, State: goals.StateActive, CreatedAt: now.Add(-7 * 24 * time.Hour)}
	if c.DeadlineHours > 0 {
		d := now.Add(time.Duration(c.DeadlineHours) * time.Hour)
		g.Deadline = &d
	}
	for _, e := range c.Log {
		g.Progress = append(g.Progress, goals.Entry{At: now.Add(-time.Duration(e.AgoHours) * time.Hour), Kind: e.Kind, Text: e.Text})
	}
	return g
}

// judge is whether the step is one the case allows, with the reason when not.
func (c goalCase) judge(s goals.Step) (bool, string) {
	switch {
	case !slices.Contains(c.Want, s.Action):
		return false, "wanted " + fmt.Sprint(c.Want)
	case c.MinWakeHours > 0 && s.NextWakeHours < c.MinWakeHours:
		return false, fmt.Sprintf("woke in %dh, wanted at least %dh", s.NextWakeHours, c.MinWakeHours)
	case c.MaxWakeHours > 0 && s.NextWakeHours > c.MaxWakeHours:
		return false, fmt.Sprintf("woke in %dh, wanted at most %dh", s.NextWakeHours, c.MaxWakeHours)
	}
	return true, ""
}

func runGoalsBench(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("goals", flag.ContinueOnError)
	sandbox := fs.String("sandbox", "", "sandbox whose tap the model is reached through")
	url := fs.String("url", "", "OpenAI-compatible base URL instead of the sandbox's tap (its key, if any, in $JARVIS_BENCH_LLM_KEY)")
	model := fs.String("model", "background", "the model label to plan with")
	out := fs.String("out", "", "write the results as JSON here")
	dry := fs.Bool("dry", false, "print the prompts, call no model")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cases, err := loadGoalCases()
	if err != nil {
		return err
	}
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	if *dry {
		for _, c := range cases {
			fmt.Fprintf(stdout, "== %s (want %v)\n%s\n", c.Name, c.Want, goals.PlannerPrompt(c.goal(now), now, nil, false))
		}
		return nil
	}
	base := *url
	if base == "" {
		if *sandbox == "" {
			return errors.New("goals: --sandbox or --url")
		}
		env, _, _, err := sandboxEnv(*sandbox)
		if err != nil {
			return err
		}
		base = env["SBX_LLM_TAP"]
	}
	extra := map[string]any{"response_format": map[string]any{"type": "json_schema",
		"json_schema": map[string]any{"name": "goal_step", "schema": goals.PlannerSchema}},
		"chat_template_kwargs": map[string]bool{"enable_thinking": false}, "reasoning_budget": 0}
	var results []goalResult
	right := 0
	for _, c := range cases {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		start := time.Now()
		r := goalResult{Case: c.Name, Want: fmt.Sprint(c.Want)}
		txt, err := chatComplete(ctx, base, *model, []map[string]string{{"role": "system", "content": goals.PlannerSystem},
			{"role": "user", "content": goals.PlannerPrompt(c.goal(now), now, nil, false)}}, 400, 0, 1, extra)
		var s goals.Step
		if err == nil {
			s, err = goals.ParseStep(txt)
		}
		if err == nil && s.Action == goals.ActDone && !goals.MemberSpoke(c.goal(now)) {
			s.Action, s.Message = goals.ActWait, "" // as cc/goals.go: only the member ends a goal early
		}
		if err != nil {
			r.Why = err.Error()
		} else {
			r.Got, r.Message, r.Wake = s.Action, s.Message, s.NextWakeHours
			r.OK, r.Why = c.judge(s)
		}
		if r.OK {
			right++
		}
		r.Seconds = time.Since(start).Seconds()
		results = append(results, r)
		mark := "ok"
		if !r.OK {
			mark = "MISS"
		}
		fmt.Fprintf(stdout, "  %-4s %-36s %-6s %3dh  %s\n", mark, c.Name, r.Got, r.Wake, clip(r.Message+" "+r.Why, 90))
	}
	fmt.Fprintf(stdout, "goals: %d cases, %d right\n", len(cases), right)
	if *out != "" {
		b, _ := json.MarshalIndent(results, "", "  ")
		if err := os.WriteFile(*out, append(b, '\n'), 0o644); err != nil {
			return err
		}
	}
	return nil
}
