//go:build !darwin && !linux && !windows

package keychain

type native struct{}

func (native) Get(string) ([]byte, error) { return nil, ErrUnavailable }
func (native) Set(string, []byte) error   { return ErrUnavailable }
func (native) Delete(string) error        { return ErrUnavailable }
