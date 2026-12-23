package keychain

import "sync"

// Memory is a Keyring in memory, for tests: Unavailable answers ErrUnavailable as a computer
// with no keychain does; FailGet fails every Get and FailSet every Set.
type Memory struct {
	mu          sync.Mutex
	items       map[string][]byte
	Unavailable bool
	FailGet     error
	FailSet     error
}

func (m *Memory) Get(account string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.Unavailable:
		return nil, ErrUnavailable
	case m.FailGet != nil:
		return nil, m.FailGet
	}
	b, ok := m.items[account]
	if !ok {
		return nil, ErrNotFound
	}
	return append([]byte(nil), b...), nil
}

func (m *Memory) Set(account string, secret []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.Unavailable:
		return ErrUnavailable
	case m.FailSet != nil:
		return m.FailSet
	}
	if m.items == nil {
		m.items = map[string][]byte{}
	}
	m.items[account] = append([]byte(nil), secret...)
	return nil
}

func (m *Memory) Delete(account string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Unavailable {
		return ErrUnavailable
	}
	delete(m.items, account)
	return nil
}

// Len is how many items it holds.
func (m *Memory) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.items)
}
