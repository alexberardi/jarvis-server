//go:build darwin

package keychain

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// security is /usr/bin/security: items it creates list it as a trusted app, so reading them
// back never prompts, across agent updates too (a new binary's signature doesn't matter).
var security = "/usr/bin/security"

// notFound is security's exit status for a missing item (errSecItemNotFound).
const notFound = 44

type native struct{}

func (native) Get(account string) ([]byte, error) {
	out, err := exec.Command(security, "find-generic-password", "-s", Service, "-a", account, "-w").Output()
	if err != nil {
		return nil, mapErr(err)
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
	if err != nil {
		return nil, fmt.Errorf("keychain: item is not ours: %w", err)
	}
	return b, nil
}

// Set adds or replaces the item. The secret goes in on stdin (security's interactive mode),
// never on a command line another process could read; base64 keeps it one shell-safe token.
func (n native) Set(account string, secret []byte) error {
	enc := base64.StdEncoding.EncodeToString(secret)
	cmd := exec.Command(security, "-i")
	cmd.Stdin = strings.NewReader(fmt.Sprintf("add-generic-password -U -s %s -a %s -w %s\n", Service, account, enc))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return mapErr(err)
	}
	// Interactive mode may exit 0 when a command fails: read it back.
	got, err := n.Get(account)
	if err != nil {
		return fmt.Errorf("keychain: item not stored: %w %s", err, strings.TrimSpace(stderr.String()))
	}
	if !bytes.Equal(got, secret) {
		return errors.New("keychain: item reads back different")
	}
	return nil
}

func (native) Delete(account string) error {
	err := exec.Command(security, "delete-generic-password", "-s", Service, "-a", account).Run()
	if err = mapErr(err); errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

func mapErr(err error) error {
	if err == nil {
		return nil
	}
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee) && ee.ExitCode() == notFound:
		return ErrNotFound
	case errors.As(err, &ee):
		return fmt.Errorf("keychain: security exited %d: %s", ee.ExitCode(), strings.TrimSpace(string(ee.Stderr)))
	}
	return fmt.Errorf("%w: %v", ErrUnavailable, err)
}
