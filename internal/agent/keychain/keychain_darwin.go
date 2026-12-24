//go:build darwin

package keychain

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// security is /usr/bin/security: items it creates list it as a trusted app, so reading them
// back never prompts, across agent updates too (a new binary's signature doesn't matter).
var security = "/usr/bin/security"

// timeout bounds one security call: where it can't reach a keychain (a fenced session) an add
// never returns, and SetK2 holds the store's lock while it waits. Past it the keychain is
// unavailable and K2 stays in k2.json.
var timeout = 30 * time.Second

// notFound is security's exit status for a missing item (errSecItemNotFound).
const notFound = 44

type native struct{}

func (native) Get(account string) ([]byte, error) {
	var out bytes.Buffer
	if err := run(nil, &out, "find-generic-password", "-s", Service, "-a", account, "-w"); err != nil {
		return nil, err
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(out.String()))
	if err != nil {
		return nil, fmt.Errorf("keychain: item is not ours: %w", err)
	}
	return b, nil
}

// Set adds or replaces the item. The secret goes in on stdin (security's interactive mode),
// never on a command line another process could read; base64 keeps it one shell-safe token.
func (n native) Set(account string, secret []byte) error {
	enc := base64.StdEncoding.EncodeToString(secret)
	in := strings.NewReader(fmt.Sprintf("add-generic-password -U -s %s -a %s -w %s\n", Service, account, enc))
	if err := run(in, nil, "-i"); err != nil {
		return err
	}
	// Interactive mode may exit 0 when a command fails: read it back.
	got, err := n.Get(account)
	if err != nil {
		return fmt.Errorf("keychain: item not stored: %w", err)
	}
	if !bytes.Equal(got, secret) {
		return errors.New("keychain: item reads back different")
	}
	return nil
}

func (native) Delete(account string) error {
	err := run(nil, nil, "delete-generic-password", "-s", Service, "-a", account)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// run runs security with args, at most timeout, and maps its failure.
func run(stdin *strings.Reader, stdout *bytes.Buffer, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, security, args...)
	if stdin != nil {
		cmd.Stdin = stdin
	}
	if stdout != nil {
		cmd.Stdout = stdout
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second // a child left holding its pipes doesn't hold us
	err := cmd.Run()
	if err == nil {
		return nil
	}
	var ee *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("%w: security did not answer in %v", ErrUnavailable, timeout)
	case errors.As(err, &ee) && ee.ExitCode() == notFound:
		return ErrNotFound
	case errors.As(err, &ee):
		return fmt.Errorf("keychain: security exited %d: %s", ee.ExitCode(), strings.TrimSpace(stderr.String()))
	}
	return fmt.Errorf("%w: %v", ErrUnavailable, err)
}
