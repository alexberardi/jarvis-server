//go:build windows

package keychain

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Windows Credential Manager (advapi32 CredWriteW/CredReadW/CredDeleteW): a generic
// credential, encrypted with the user's DPAPI key and readable only by this user.
var (
	advapi32       = windows.NewLazySystemDLL("advapi32.dll")
	procCredWrite  = advapi32.NewProc("CredWriteW")
	procCredRead   = advapi32.NewProc("CredReadW")
	procCredDelete = advapi32.NewProc("CredDeleteW")
	procCredFree   = advapi32.NewProc("CredFree")
)

const (
	credTypeGeneric         = 1
	credPersistLocalMachine = 2
)

// credential is CREDENTIALW.
type credential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        windows.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

type native struct{}

func target(account string) (*uint16, error) {
	return windows.UTF16PtrFromString(Service + ":" + account)
}

func mapErr(err error) error {
	if errors.Is(err, windows.ERROR_NOT_FOUND) {
		return ErrNotFound
	}
	if err := procCredRead.Find(); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return fmt.Errorf("keychain: %w", err)
}

func (native) Get(account string) ([]byte, error) {
	t, err := target(account)
	if err != nil {
		return nil, err
	}
	if err := procCredRead.Find(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	var c *credential
	r, _, e := procCredRead.Call(uintptr(unsafe.Pointer(t)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&c)))
	if r == 0 {
		return nil, mapErr(e)
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(c)))
	out := make([]byte, c.CredentialBlobSize)
	if c.CredentialBlobSize > 0 {
		copy(out, unsafe.Slice(c.CredentialBlob, c.CredentialBlobSize))
	}
	return out, nil
}

func (native) Set(account string, secret []byte) error {
	t, err := target(account)
	if err != nil {
		return err
	}
	user, _ := windows.UTF16PtrFromString(account)
	if err := procCredWrite.Find(); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	c := credential{Type: credTypeGeneric, TargetName: t, UserName: user, Persist: credPersistLocalMachine,
		CredentialBlobSize: uint32(len(secret))}
	if len(secret) > 0 {
		c.CredentialBlob = &secret[0]
	}
	if r, _, e := procCredWrite.Call(uintptr(unsafe.Pointer(&c)), 0); r == 0 {
		return mapErr(e)
	}
	return nil
}

func (native) Delete(account string) error {
	t, err := target(account)
	if err != nil {
		return err
	}
	if err := procCredDelete.Find(); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if r, _, e := procCredDelete.Call(uintptr(unsafe.Pointer(t)), credTypeGeneric, 0); r == 0 {
		if err := mapErr(e); !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	return nil
}
