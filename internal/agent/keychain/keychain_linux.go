//go:build linux

package keychain

import (
	"errors"
	"fmt"

	"github.com/godbus/dbus/v5"
)

// The freedesktop Secret Service API (GNOME Keyring, KWallet 5.97+, KeePassXC).
const (
	ssDest       = "org.freedesktop.secrets"
	ssPath       = dbus.ObjectPath("/org/freedesktop/secrets")
	ssDefault    = dbus.ObjectPath("/org/freedesktop/secrets/aliases/default")
	ssService    = "org.freedesktop.Secret.Service"
	ssCollection = "org.freedesktop.Secret.Collection"
	ssItem       = "org.freedesktop.Secret.Item"
	noPrompt     = dbus.ObjectPath("/")
)

// ssSecret is the API's Secret struct (oayays).
type ssSecret struct {
	Session     dbus.ObjectPath
	Params      []byte
	Value       []byte
	ContentType string
}

type native struct{}

// session is one private session-bus connection and a "plain" Secret Service session (the bus
// is the user's own; nothing leaves the machine). A Pi with no desktop session has no session
// bus, and nothing is launched to get one: ErrUnavailable.
type session struct {
	c    *dbus.Conn
	svc  dbus.BusObject
	path dbus.ObjectPath
}

func open() (*session, error) {
	c, err := dbus.SessionBusPrivateNoAutoStartup()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if err := c.Auth(nil); err != nil {
		c.Close()
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if err := c.Hello(); err != nil {
		c.Close()
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	s := &session{c: c, svc: c.Object(ssDest, ssPath)}
	var out dbus.Variant
	if err := s.svc.Call(ssService+".OpenSession", 0, "plain", dbus.MakeVariant("")).Store(&out, &s.path); err != nil {
		c.Close()
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return s, nil
}

func (s *session) close() {
	_ = s.c.Object(ssDest, s.path).Call("org.freedesktop.Secret.Session.Close", 0).Err
	_ = s.c.Close()
}

func attrs(account string) map[string]string {
	return map[string]string{"service": Service, "account": account}
}

// unlock unlocks paths when that needs no prompt; a locked keyring that would ask the user is
// an error (the caller keeps its file for this run).
func (s *session) unlock(paths []dbus.ObjectPath) error {
	var done []dbus.ObjectPath
	var prompt dbus.ObjectPath
	if err := s.svc.Call(ssService+".Unlock", 0, paths).Store(&done, &prompt); err != nil {
		return err
	}
	if prompt != noPrompt {
		return errors.New("keychain: the keyring is locked")
	}
	return nil
}

func (s *session) search(account string) ([]dbus.ObjectPath, error) {
	var unlocked, locked []dbus.ObjectPath
	if err := s.svc.Call(ssService+".SearchItems", 0, attrs(account)).Store(&unlocked, &locked); err != nil {
		return nil, err
	}
	if len(locked) > 0 {
		if err := s.unlock(locked); err != nil {
			return nil, err
		}
		unlocked = append(unlocked, locked...)
	}
	return unlocked, nil
}

func (native) Get(account string) ([]byte, error) {
	s, err := open()
	if err != nil {
		return nil, err
	}
	defer s.close()
	items, err := s.search(account)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrNotFound
	}
	var sec ssSecret
	if err := s.c.Object(ssDest, items[0]).Call(ssItem+".GetSecret", 0, s.path).Store(&sec); err != nil {
		return nil, err
	}
	return sec.Value, nil
}

func (native) Set(account string, secret []byte) error {
	s, err := open()
	if err != nil {
		return err
	}
	defer s.close()
	if err := s.unlock([]dbus.ObjectPath{ssDefault}); err != nil {
		return err
	}
	props := map[string]dbus.Variant{
		ssItem + ".Label":      dbus.MakeVariant("Jarvis Automation Agent settings key"),
		ssItem + ".Attributes": dbus.MakeVariant(attrs(account)),
	}
	sec := ssSecret{Session: s.path, Params: []byte{}, Value: secret, ContentType: "application/octet-stream"}
	var item, prompt dbus.ObjectPath
	if err := s.c.Object(ssDest, ssDefault).Call(ssCollection+".CreateItem", 0, props, sec, true).Store(&item, &prompt); err != nil {
		return err
	}
	if prompt != noPrompt {
		return errors.New("keychain: the keyring is locked")
	}
	return nil
}

func (native) Delete(account string) error {
	s, err := open()
	if err != nil {
		return err
	}
	defer s.close()
	items, err := s.search(account)
	if err != nil {
		return err
	}
	for _, it := range items {
		var prompt dbus.ObjectPath
		if err := s.c.Object(ssDest, it).Call(ssItem+".Delete", 0).Store(&prompt); err != nil {
			return err
		}
	}
	return nil
}
