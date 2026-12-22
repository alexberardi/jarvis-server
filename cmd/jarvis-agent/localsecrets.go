package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"

	"github.com/alexberardi/jarvis-server/internal/agent/control"
	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
)

// localSecrets answers the setup page's Secrets section in the running agent, which holds the
// store and the packages' declarations (the page's process asks over the control socket).
type localSecrets struct {
	store    *nodesettings.Store
	commands func(context.Context) []nodesettings.Command
	changed  func() // as after the phone's secrets push: families described again, daemons restarted
	log      *slog.Logger
}

func (l *localSecrets) answer(ctx context.Context, values map[string]any) (string, error) {
	cmds := l.commands(ctx)
	if values != nil {
		patch := make(map[string]string, len(values))
		for k, v := range values {
			s, ok := v.(string)
			if !ok {
				return "", errors.New("settings are text")
			}
			patch[k] = s
		}
		if err := l.store.SetLocalSecrets(cmds, patch); err != nil {
			return "", err
		}
		keys := make([]string, 0, len(patch))
		for k := range patch {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		l.log.Info("secrets: set on this computer's settings page", "keys", keys) // never the values
		if l.changed != nil {
			l.changed()
		}
	}
	b, err := json.Marshal(nodesettings.LocalSecretsView{Packages: l.store.LocalSecrets(cmds), HasK2: l.store.HasK2(), Running: true})
	return string(b), err
}

// localSecretsView is the setup page's Secrets section: the running agent's answer. A stopped
// agent has no packages loaded; the page says to start Jarvis.
func localSecretsView(_ context.Context, patch map[string]any) (nodesettings.LocalSecretsView, error) {
	var v nodesettings.LocalSecretsView
	reply, err := control.AskSecrets(controlDial, patch)
	switch {
	case errors.Is(err, control.ErrNotRunning):
		if patch != nil {
			return v, errors.New("Jarvis isn't running. Start it to change these settings.")
		}
		return nodesettings.LocalSecretsView{Packages: []nodesettings.LocalPackage{}}, nil
	case err != nil:
		var rejected *control.RejectedError
		if errors.As(err, &rejected) {
			return v, rejected
		}
		return v, errors.New("could not reach Jarvis; reload or restart it")
	}
	if err := json.Unmarshal([]byte(reply.Answer), &v); err != nil {
		return v, errors.New("invalid answer from Jarvis")
	}
	return v, nil
}
