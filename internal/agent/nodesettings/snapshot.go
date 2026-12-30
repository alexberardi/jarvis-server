package nodesettings

import "encoding/json"

// The snapshot's schema versions (settings_snapshot_service.py SCHEMA_VERSION,
// COMMANDS_SCHEMA_VERSION); they also go out as the upload's aad_* fields, with revision 1.
const (
	SchemaVersion         = 1
	CommandsSchemaVersion = 2
)

// SecretSpec is one IJarvisSecret a command declares (jarvis-command-sdk secret.py), as the
// sidecar describes it.
type SecretSpec struct {
	Key          string                       `json:"key"`
	Scope        string                       `json:"scope"`
	Description  string                       `json:"description"`
	ValueType    string                       `json:"value_type"`
	Required     bool                         `json:"required"`
	IsSensitive  bool                         `json:"is_sensitive"`
	FriendlyName string                       `json:"friendly_name,omitempty"`
	EnumValues   []string                     `json:"enum_values,omitempty"`
	Presets      map[string]map[string]string `json:"presets,omitempty"`
	// ShowWhen shows the field only while another key has one of the values (SDK >= v0.33.0).
	ShowWhen map[string][]string `json:"show_when,omitempty"`
}

// Command is one command this node can run, for the snapshot: the agent's built-in tools
// (no secrets) and the sidecar's packages.
type Command struct {
	Name        string
	Description string
	Secrets     []SecretSpec
	// AssociatedService groups a package's commands under one service in the app (its
	// Services tab, and the unit "Sync to other nodes" copies); SetupGuide is shown there.
	AssociatedService string
	SetupGuide        json.RawMessage
	// Parameters are the command's parameters as its available_commands entry has them (name,
	// type, required, enum_values, options_source, ...): the app's routine editor builds a
	// step's fields, and its device pickers, from them.
	Parameters []any
	// FastPaths are the command's patterns the node runs without the model (a routine's trigger
	// phrases), each switchable in the app's Inspect fast-paths screen.
	FastPaths []FastPath
	// SharesContext: the command declares context operations, so the app shows its "Share with
	// phone calls" switch with CallContextDescription (what it shares, for the user).
	SharesContext          bool
	CallContextDescription string
	// Authentication is the command's own OAuth sign-in (no client secret), as the snapshot's user
	// sees it: the app shows "Authenticate with" for it.
	Authentication json.RawMessage
}

// FastPath is one fast-path pattern (jarvis_command_sdk's FastPathPattern).
type FastPath struct {
	ID, Description, Example string
}

// DeviceComponent is a device family or manager in the snapshot: N:'s entry as the sidecar
// builds it (settings_snapshot_service.py), less "secrets", and the secrets it declares.
type DeviceComponent struct {
	Entry   map[string]any
	Secrets []SecretSpec
}

// Devices are the snapshot's device_families and device_managers, and its agents: the
// packages' background agents (an Entry of agent_name, description, enabled, schedule), which
// the app's Tasks tab lists with their settings.
type Devices struct{ Families, Managers, Agents []DeviceComponent }

// deviceEntries are a snapshot list of device components, their secrets' values read here as N:
// does: no requesting user, and a manager's sensitive values never (honor_include_values=False).
func (st *Store) deviceEntries(cs []DeviceComponent, includeValues bool) []map[string]any {
	out := []map[string]any{}
	for _, c := range cs {
		e := make(map[string]any, len(c.Entry)+1)
		for k, v := range c.Entry {
			e[k] = v
		}
		e["secrets"] = st.secretsList(c.Secrets, includeValues, nil)
		out = append(out, e)
	}
	return out
}

// secretsList is _build_secrets_list (honor_include_values=True): every declared secret with
// is_set, and its value when it isn't sensitive or the request asked for values. A user-scoped
// secret is looked up for the requesting user.
func (st *Store) secretsList(specs []SecretSpec, includeValues bool, uid *int64) []map[string]any {
	out := []map[string]any{}
	for _, s := range specs {
		value := st.Secret(s.Key, s.Scope, uid)
		e := map[string]any{
			"key": s.Key, "scope": s.Scope, "description": s.Description, "value_type": s.ValueType,
			"required": s.Required, "is_sensitive": s.IsSensitive, "is_set": value != "",
		}
		if s.FriendlyName != "" {
			e["friendly_name"] = s.FriendlyName
		}
		if len(s.EnumValues) > 0 {
			e["enum_values"] = s.EnumValues
		}
		if len(s.Presets) > 0 {
			e["presets"] = s.Presets
		}
		if len(s.ShowWhen) > 0 {
			e["show_when"] = s.ShowWhen
		}
		if value != "" && (!s.IsSensitive || includeValues) {
			e["value"] = value
		}
		out = append(out, e)
	}
	return out
}

// DesktopNodeConfig is a computer's node_config: none of a Pi's hardware (the app hides the HAT
// card on hat_detected false). The Pi's voice and maintenance keys are left out: they are the
// Pi's, and the agent ignores pushes of them.
func DesktopNodeConfig() map[string]any {
	return map[string]any{
		"hardware": map[string]any{"hat_detected": false, "led_chain_available": false, "button_available": false},
	}
}

func (h *Handler) nodeConfig() map[string]any {
	if h.NodeConfig != nil {
		return h.NodeConfig()
	}
	return DesktopNodeConfig()
}

// Snapshot is build_snapshot for the agent: its commands with their secrets and enabled state;
// the packages' background agents with theirs; the sidecar's device families and managers (a Pi's); and nodeConfig as
// node_config (DesktopNodeConfig on a computer, the HAT and voice settings on a Pi).
func (st *Store) Snapshot(cmds []Command, dev Devices, nodeConfig map[string]any, includeValues bool, uid *int64) map[string]any {
	entries := []map[string]any{}
	for _, c := range cmds {
		e := map[string]any{
			"command_name": c.Name, "description": c.Description,
			"secrets": st.secretsList(c.Secrets, includeValues, uid), "enabled": st.Enabled(c.Name),
		}
		if c.AssociatedService != "" {
			e["associated_service"] = c.AssociatedService
		}
		if g := c.SetupGuide; len(g) > 0 && string(g) != "null" {
			e["setup_guide"] = g
		}
		if a := c.Authentication; len(a) > 0 && string(a) != "null" {
			e["authentication"] = a
		}
		if len(c.Parameters) > 0 {
			e["parameters"] = c.Parameters
		}
		if len(c.FastPaths) > 0 {
			fps := make([]map[string]any, 0, len(c.FastPaths))
			for _, f := range c.FastPaths {
				fps = append(fps, map[string]any{"id": f.ID, "description": f.Description, "example": f.Example,
					"enabled": st.FastPathEnabled(c.Name, f.ID)})
			}
			e["fast_paths"] = fps
		}
		if c.SharesContext {
			e["call_context"] = map[string]any{"enabled": st.ContextShared(c.Name), "description": c.CallContextDescription}
		}
		entries = append(entries, e)
	}
	return map[string]any{
		"schema_version":          SchemaVersion,
		"commands_schema_version": CommandsSchemaVersion,
		"commands":                entries,
		"agents":                  st.deviceEntries(dev.Agents, includeValues),
		"device_families":         st.deviceEntries(dev.Families, includeValues),
		"device_managers":         st.deviceEntries(dev.Managers, false),
		"node_config":             nodeConfig,
	}
}
