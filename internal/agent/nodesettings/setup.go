package nodesettings

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
)

// An add-on's Secrets page (docs/SETUP-PARITY.md, build item 3). jarvisd asks the node, as the
// signed-in person, on jarvis/nodes/{id}/setup/{op}: "describe" (its sign-ins, fields and current
// values) and "check" (whether a sealed write was applied, then whether the add-on really works).
// A sensitive value is never in an answer. The answers come from the live package because its
// fields can follow a person's own setting (Calendar's type), which SecretsStatus can't show.

// TopicSetup is the subscription filter for the Secrets page's requests.
const TopicSetup = "setup/+"

// ErrNoPackage: the package isn't installed here, or didn't load.
var ErrNoPackage = errors.New("this add-on isn't running on this device")

// Option is one choice of a picker.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// SetupField is a declared setting, a picker's real choices with it when the package lists them.
type SetupField struct {
	SecretSpec
	Options []Option `json:"options,omitempty"`
}

// PackageSetup is a package's answer about its own setup (the sidecar's).
type PackageSetup struct {
	Fields     []SetupField    `json:"fields"`
	SetupGuide json.RawMessage `json:"setup_guide"`
	SignIns    []string        `json:"sign_ins"` // the shared sign-ins it uses with its settings as they are
	// OwnSignIns are its own OAuth providers (A15), as the page's browser signs in to them: the
	// authentication's fields without a client secret, "browser" and "signed_in".
	OwnSignIns []map[string]any `json:"own_sign_ins"`
	Example    string           `json:"example"`
}

// SignIn is a shared sign-in the package's manifest offers, and the setting that picks it.
type SignIn struct {
	Provider string         `json:"provider" yaml:"provider"`
	Setting  *SignInSetting `json:"setting,omitempty" yaml:"setting"`
}

// SignInSetting is a setting and its value.
type SignInSetting struct {
	Key   string `json:"key" yaml:"key"`
	Value string `json:"value" yaml:"value"`
}

// The states of a check. The last two are the write's, before anything is checked.
const (
	CheckReady     = "ready"
	CheckFailed    = "failed"
	CheckUnchecked = "unchecked" // saved, but nothing in the package can be checked
	CheckRefused   = "refused"   // the node refused the write; message says why
	CheckWaiting   = "waiting"   // the write hasn't reached the node
)

// CheckResult is a check's outcome.
type CheckResult struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

// SetupSource is the packages in service (the sidecar's).
type SetupSource interface {
	PackageSetup(ctx context.Context, pkg string, uid *int64, draft map[string]string, fieldsOnly bool) (PackageSetup, error)
	PackageCheck(ctx context.Context, pkg string, uid *int64) (CheckResult, error)
}

// Setup answers the Secrets page's requests for one node.
type Setup struct {
	Handler *Handler
	Source  SetupSource
	// Manifest is an installed package's title and offered sign-ins.
	Manifest func(pkg string) (title string, signIns []SignIn, ok bool)
	Log      *slog.Logger
}

// Handle answers one request: the response topic and body, or "" when there is nobody to answer.
func (s *Setup) Handle(ctx context.Context, topic string, payload []byte) (string, []byte) {
	var p struct {
		CorrelationID string            `json:"correlation_id"`
		Package       string            `json:"package"`
		UserID        *int64            `json:"user_id"`
		Draft         map[string]string `json:"draft"`
		RequestID     string            `json:"request_id"`
	}
	if json.Unmarshal(payload, &p) != nil || p.CorrelationID == "" || strings.ContainsAny(p.CorrelationID, "/+#") {
		s.Log.Warn("setup: malformed request; ignored")
		return "", nil
	}
	var out map[string]any
	var err error
	switch op := topic[strings.LastIndex(topic, "/")+1:]; {
	case p.Package == "" || p.UserID == nil:
		err = errors.New("package and user_id are required")
	case op == "describe":
		out, err = s.describe(ctx, p.Package, p.UserID, p.Draft)
	case op == "check":
		var r CheckResult
		if r, err = s.check(ctx, p.Package, p.UserID, p.RequestID); err == nil {
			out = map[string]any{"ok": true, "state": r.State, "message": r.Message}
		}
	default:
		return "", nil
	}
	if err != nil {
		code := "failed"
		if errors.Is(err, ErrNoPackage) {
			code = "not_installed"
		}
		s.Log.Warn("setup: not answered", "package", p.Package, "err", err)
		out = map[string]any{"ok": false, "code": code, "error": err.Error()}
	}
	body, err := json.Marshal(out)
	if err != nil || len(body) > MaxContextResponse {
		body = []byte(`{"ok":false,"code":"failed","error":"this add-on's settings can't be shown"}`)
	}
	return topic + "/response/" + p.CorrelationID, body
}

type setupFieldView struct {
	SetupField
	IsSet bool   `json:"is_set"`
	Value string `json:"value,omitempty"` // never for a sensitive one
}

func (s *Setup) describe(ctx context.Context, pkg string, uid *int64, draft map[string]string) (map[string]any, error) {
	title, signIns, ok := s.Manifest(pkg)
	if !ok {
		return nil, ErrNoPackage
	}
	d, err := s.Source.PackageSetup(ctx, pkg, uid, draft, false)
	if err != nil {
		return nil, err
	}
	fields := []setupFieldView{}
	for _, f := range d.Fields {
		who := uid
		if f.Scope != "user" {
			who = nil
		}
		v := s.Handler.Store.Secret(f.Key, f.Scope, who)
		fv := setupFieldView{SetupField: f, IsSet: v != ""}
		if !f.IsSensitive {
			fv.Value = v
		}
		fields = append(fields, fv)
	}
	if len(signIns) == 0 { // the manifest offers none: what its code signs in with
		signIns = []SignIn{}
		for _, p := range d.SignIns {
			signIns = append(signIns, SignIn{Provider: p})
		}
	}
	own := d.OwnSignIns
	if own == nil {
		own = []map[string]any{}
	}
	return map[string]any{"ok": true, "name": pkg, "title": title, "fields": fields, "sign_ins": signIns,
		"own_sign_ins": own, "setup_guide": d.SetupGuide, "example": d.Example}, nil
}

// check first applies what waits when requestID names a write, so "ready" is about the values
// just saved.
func (s *Setup) check(ctx context.Context, pkg string, uid *int64, requestID string) (CheckResult, error) {
	if requestID != "" {
		s.Handler.ConfigPush(ctx)
		if applied, refused := s.Handler.sealedOutcome(requestID); refused != "" {
			return CheckResult{State: CheckRefused, Message: refused}, nil
		} else if !applied {
			return CheckResult{State: CheckWaiting}, nil
		}
	}
	return s.Source.PackageCheck(ctx, pkg, uid)
}
