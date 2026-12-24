package cc

import "github.com/alexberardi/jarvis-server/internal/platform/netaddr"

// nodeLANAddr is this host's LAN address (the mDNS / setup-link rules), or "".
func (m *Module) nodeLANAddr() string {
	if m.lanAddr != nil {
		return m.lanAddr()
	}
	return netaddr.LANAddr(m.deps.Config.MDNSInterfaces)
}
