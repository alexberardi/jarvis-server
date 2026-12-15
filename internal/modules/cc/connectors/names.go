package connectors

import (
	"fmt"
	"strings"
)

// AliasPrefix starts every connector tool's name for the model: mcp_<slug>__<tool>, within the
// 64 letters, digits, _ and - a function name may have. The prefix keeps them apart from
// jarvisd's own tools and a node's.
const AliasPrefix = "mcp_"

// IsAlias reports whether name is a connector tool's name.
func IsAlias(name string) bool {
	return strings.HasPrefix(name, AliasPrefix) && strings.Contains(name[len(AliasPrefix):], "__")
}

// Slug is a connector's name made into the part of its tools' names that says whose they are:
// lower-case letters and digits joined by _, at most 20.
func Slug(name string) string {
	s := clean(strings.ToLower(name), 20)
	if s == "" {
		return "server"
	}
	return s
}

// clean keeps letters, digits, - and _, joining the rest into single _, trimmed to n.
func clean(s string, n int) string {
	var b strings.Builder
	under := false
	for _, r := range s {
		ok := r == '-' || r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !ok {
			if b.Len() > 0 && !under {
				b.WriteByte('_')
				under = true
			}
			continue
		}
		b.WriteRune(r)
		under = r == '_'
	}
	out := strings.Trim(b.String(), "_-")
	if len(out) > n {
		out = strings.Trim(out[:n], "_-")
	}
	return out
}

// uniqueAlias is the model's name for the server's tool under slug, made unique in taken
// (truncation can make two the same).
func uniqueAlias(slug, tool string, taken map[string]bool) string {
	base := AliasPrefix + slug + "__"
	t := clean(tool, 64-len(base))
	if t == "" {
		t = "tool"
	}
	a := base + t
	for i := 2; taken[a]; i++ {
		suffix := fmt.Sprintf("_%d", i)
		a = base + clean(tool, 64-len(base)-len(suffix)) + suffix
	}
	taken[a] = true
	return a
}
