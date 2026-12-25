package mdns

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/libp2p/zeroconf/v2"
)

// Found is one service announcement a Browse heard.
type Found struct {
	// Service is the DNS-SD type browsed for, e.g. "_hue._tcp".
	Service string
	// Instance is the announced name with DNS-SD escapes decoded (see Unescape), e.g. "Philips Hue - 1A2B3C".
	Instance string
	Host     string
	Port     int
	// Addrs are IPv4 first, then IPv6.
	Addrs []string
	// TXT is the raw key=value records.
	TXT []string
}

// browseOne stands in for zeroconf.Browse in tests.
var browseOne = func(ctx context.Context, service string, ch chan *zeroconf.ServiceEntry) error {
	return zeroconf.Browse(ctx, service, Domain, ch)
}

// Browse listens for the given service types at once for wait (or until ctx ends) and returns
// every distinct instance heard, sorted by service then instance. A type that fails to start
// browsing (no multicast interface) is skipped; err is the last such failure when nothing was
// found at all.
func Browse(ctx context.Context, services []string, wait time.Duration) ([]Found, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var (
		mu      sync.Mutex
		seen    = map[string]Found{}
		lastErr error
		wg      sync.WaitGroup
	)
	for _, svc := range services {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ch := make(chan *zeroconf.ServiceEntry, 16)
			done := make(chan struct{})
			go func() {
				defer close(done)
				for {
					select {
					case <-ctx.Done():
						return
					case e, ok := <-ch:
						if !ok {
							return
						}
						f := found(svc, e)
						mu.Lock()
						seen[svc+"\x00"+f.Instance] = f
						mu.Unlock()
					}
				}
			}()
			if err := browseOne(ctx, svc, ch); err != nil {
				mu.Lock()
				lastErr = err
				mu.Unlock()
				cancel() // shortcut: one failing type ends every browse early; they share the interfaces.
			}
			<-ctx.Done()
			<-done
		}()
	}
	wg.Wait()
	out := make([]Found, 0, len(seen))
	for _, f := range seen {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Service != out[j].Service {
			return out[i].Service < out[j].Service
		}
		return out[i].Instance < out[j].Instance
	})
	if len(out) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return out, nil
}

func found(svc string, e *zeroconf.ServiceEntry) Found {
	f := Found{Service: svc, Instance: Unescape(e.Instance), Host: e.HostName,
		Port: e.Port, TXT: e.Text}
	for _, ip := range e.AddrIPv4 {
		f.Addrs = append(f.Addrs, ip.String())
	}
	for _, ip := range e.AddrIPv6 {
		f.Addrs = append(f.Addrs, ip.String())
	}
	return f
}

// Unescape decodes a DNS name label in presentation form, as zeroconf hands it over: \DDD is
// the byte DDD (non-ASCII UTF-8 arrives this way, ’ as \226\128\153) and \X is X.
func Unescape(s string) string {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b = append(b, s[i])
			continue
		}
		if i+3 < len(s) && isDigit(s[i+1]) && isDigit(s[i+2]) && isDigit(s[i+3]) {
			if n := int(s[i+1]-'0')*100 + int(s[i+2]-'0')*10 + int(s[i+3]-'0'); n < 256 {
				b = append(b, byte(n))
				i += 3
				continue
			}
		}
		if i+1 < len(s) {
			i++
			b = append(b, s[i])
		}
	}
	return string(b)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
