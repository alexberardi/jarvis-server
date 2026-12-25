package cc

import (
	"errors"
	"net/http"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/mailsettings"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// GET …/mail-settings?address=: an address's IMAP and SMTP servers and whether its provider
// needs an app password (SIMPLE-SETUP.md N9), for the Connect screens. Nothing is stored.
func (m *Module) handleMailSettings(w http.ResponseWriter, r *http.Request, u authn.User) {
	if _, ok := m.threadCaller(w, r, u); !ok {
		return
	}
	res := m.MailSettings
	if res == nil {
		res = &mailsettings.Resolver{}
	}
	s, err := res.Lookup(r.Context(), r.URL.Query().Get("address"))
	if errors.Is(err, mailsettings.ErrBadAddress) {
		detail(w, http.StatusBadRequest, "address: "+err.Error())
		return
	}
	if err != nil {
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, s)
}
