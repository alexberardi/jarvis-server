package nodesettings

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The computer's own settings page edits its packages' secrets (decision
// 2026-12-22-desktop-agent-local-secrets-and-k2-keychain): the same store and declarations the
// phone's snapshot reads, so a value set on one shows on the other. Nothing goes to jarvisd.

// LocalPackage is one package's settings as the local page shows them.
type LocalPackage struct {
	// Name is the package's service (its commands' associated_service), else its command.
	Name       string          `json:"name"`
	SetupGuide json.RawMessage `json:"setup_guide,omitempty"`
	Secrets    []LocalSecret   `json:"secrets"`
	// Personal counts the per-person (scope user) settings: they are set in the Jarvis app,
	// which knows who is asking.
	Personal int `json:"personal,omitempty"`
}

// LocalSecret is a declared secret, whether it is set and, unless it is sensitive, its value.
type LocalSecret struct {
	Key          string                       `json:"key"`
	Scope        string                       `json:"scope"`
	Description  string                       `json:"description"`
	ValueType    string                       `json:"value_type"`
	Required     bool                         `json:"required"`
	IsSensitive  bool                         `json:"is_sensitive"`
	FriendlyName string                       `json:"friendly_name,omitempty"`
	EnumValues   []string                     `json:"enum_values,omitempty"`
	Presets      map[string]map[string]string `json:"presets,omitempty"`
	ShowWhen     map[string][]string          `json:"show_when,omitempty"`
	IsSet        bool                         `json:"is_set"`
	Value        string                       `json:"value,omitempty"` // never for a sensitive one
	// UsersSet are the people a per-person (scope user) key is set for: only in the status the
	// node reports to jarvisd (SecretsStatus), which shows each person their own.
	UsersSet []int64 `json:"users_set,omitempty"`
}

// MaxLocalSecret bounds one value set from the page.
const MaxLocalSecret = 8 << 10

func groupName(c Command) string {
	if c.AssociatedService != "" {
		return c.AssociatedService
	}
	return c.Name
}

// LocalSecrets lists the secrets cmds declare, by package, in their order. A key two commands
// of a package declare is listed once; packages with nothing to set are left out.
func (st *Store) LocalSecrets(cmds []Command) []LocalPackage { return st.packages(cmds, false) }

// SecretsStatus is what the node reports to jarvisd (docs/SETUP-PARITY.md, build item 2): the
// packages' secrets as LocalSecrets, which are set and the non-sensitive values (Q2), and the
// per-person keys with the people they are set for. Never a sensitive value.
func (st *Store) SecretsStatus(cmds []Command) []LocalPackage { return st.packages(cmds, true) }

func (st *Store) packages(cmds []Command, personal bool) []LocalPackage {
	var users map[string][]int64
	if personal {
		users = map[string][]int64{}
		for _, r := range st.Secrets("user", nil) {
			if r.UserID != nil {
				users[r.Key] = append(users[r.Key], *r.UserID)
			}
		}
	}
	out := []LocalPackage{}
	at := map[string]int{}
	seen := map[string]bool{}
	for _, c := range cmds {
		name := groupName(c)
		i, ok := at[name]
		if !ok {
			i = len(out)
			at[name] = i
			out = append(out, LocalPackage{Name: name, Secrets: []LocalSecret{}})
		}
		p := &out[i]
		if g := c.SetupGuide; len(p.SetupGuide) == 0 && len(g) > 0 && string(g) != "null" {
			p.SetupGuide = g
		}
		for _, s := range c.Secrets {
			id := name + "\x00" + s.Scope + "\x00" + s.Key
			if seen[id] {
				continue
			}
			seen[id] = true
			if s.Scope == "user" {
				p.Personal++
				if personal {
					// shortcut: no per-person value, even a non-sensitive one; add one if a package needs it.
					p.Secrets = append(p.Secrets, LocalSecret{Key: s.Key, Scope: s.Scope, Description: s.Description,
						ValueType: s.ValueType, Required: s.Required, IsSensitive: s.IsSensitive, FriendlyName: s.FriendlyName,
						EnumValues: s.EnumValues, Presets: s.Presets, ShowWhen: s.ShowWhen,
						IsSet: len(users[s.Key]) > 0, UsersSet: users[s.Key]})
				}
				continue
			}
			value := st.Secret(s.Key, s.Scope, nil)
			ls := LocalSecret{Key: s.Key, Scope: s.Scope, Description: s.Description, ValueType: s.ValueType,
				Required: s.Required, IsSensitive: s.IsSensitive, FriendlyName: s.FriendlyName,
				EnumValues: s.EnumValues, Presets: s.Presets, ShowWhen: s.ShowWhen, IsSet: value != ""}
			if !s.IsSensitive {
				ls.Value = value
			}
			p.Secrets = append(p.Secrets, ls)
		}
	}
	return slices.DeleteFunc(out, func(p LocalPackage) bool { return len(p.Secrets) == 0 && p.Personal == 0 })
}

// declared finds a key cmds declare outside scope user.
func declared(cmds []Command, key string) (SecretSpec, bool) {
	for _, c := range cmds {
		for _, s := range c.Secrets {
			if s.Key == key && s.Scope != "user" {
				return s, true
			}
		}
	}
	return SecretSpec{}, false
}

// checkLocal says what is wrong with value for s ("" clears, and is always fine).
func checkLocal(s SecretSpec, value string) error {
	name := s.FriendlyName
	if name == "" {
		name = s.Key
	}
	switch {
	case value == "":
		return nil
	case len(value) > MaxLocalSecret:
		return fmt.Errorf("%s is too long", name)
	case strings.ContainsRune(value, 0):
		return fmt.Errorf("%s contains a character it can't hold", name)
	case len(s.EnumValues) > 0 && !slices.Contains(s.EnumValues, value):
		return fmt.Errorf("choose one of the listed values for %s", name)
	}
	v := strings.TrimSpace(value)
	switch strings.ToLower(s.ValueType) {
	case "int", "integer":
		if _, err := strconv.ParseInt(v, 10, 64); err != nil {
			return fmt.Errorf("%s must be a whole number", name)
		}
	case "float", "number":
		if _, err := strconv.ParseFloat(v, 64); err != nil {
			return fmt.Errorf("%s must be a number", name)
		}
	case "bool", "boolean":
		if !slices.Contains([]string{"true", "false", "1", "0", "yes", "no", "on", "off"}, strings.ToLower(v)) {
			return fmt.Errorf("%s must be true or false", name)
		}
	}
	return nil
}

// SetLocalSecrets stores patch (key → value; "" clears) for keys cmds declare, under their
// declared scope as the phone's snapshot and the packages read them. Every value is checked
// before any is stored. Per-person (scope user) keys are refused: the page knows no person.
func (st *Store) SetLocalSecrets(cmds []Command, patch map[string]string) error {
	if len(patch) == 0 {
		return fmt.Errorf("choose at least one setting")
	}
	specs := make(map[string]SecretSpec, len(patch))
	for k, v := range patch {
		s, ok := declared(cmds, k)
		if !ok {
			return fmt.Errorf("no package on this computer has the setting %q", k)
		}
		if err := checkLocal(s, v); err != nil {
			return err
		}
		specs[k] = s
	}
	keys := make([]string, 0, len(patch))
	for k := range patch {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		s := specs[k]
		if err := st.SetSecret(k, patch[k], s.Scope, s.ValueType, nil); err != nil {
			return err
		}
	}
	return nil
}

// LocalSecretsView is the Secrets section's answer.
type LocalSecretsView struct {
	Packages []LocalPackage `json:"packages"`
	// HasK2: the phone has set this computer's settings key, so it reads these values too.
	HasK2 bool `json:"has_k2"`
	// Running: the agent answered (false: it is stopped, and the packages aren't loaded).
	Running bool `json:"running"`
}
