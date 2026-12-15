package market

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ErrThrottled is what a throttled request says, and every request to the
// same host while OpenBar rests from it: asking again before the exchange
// lets this address back in is what turns a throttle into a ban.
var ErrThrottled = errors.New("交易所说这台电脑请求太频繁，OpenBar 先停一会儿再问，免得 IP 被封")

// hostRests is when each host that throttled a client may be asked again
// through it. The app asks every exchange through one client, so its
// address rests as a whole.
var hostRests = struct {
	sync.Mutex
	until map[restKey]time.Time
}{until: map[restKey]time.Time{}}

type restKey struct {
	c    *http.Client
	host string
}

func keyOf(c *http.Client, host string) restKey {
	if c == nil {
		c = http.DefaultClient
	}
	return restKey{c, host}
}

// resting is how long host is still left alone through c, and whether it is.
func resting(c *http.Client, host string) (time.Duration, bool) {
	hostRests.Lock()
	defer hostRests.Unlock()
	d := time.Until(hostRests.until[keyOf(c, host)])
	return d, d > 0
}

// noteThrottle leaves host alone through c after err, if err is a throttle,
// for as long as restFor says, or longer if it already is.
func noteThrottle(c *http.Client, host string, err error) {
	se := (*StatusError)(nil)
	if !errors.As(err, &se) || !se.Throttled() {
		return
	}
	hostRests.Lock()
	defer hostRests.Unlock()
	k := keyOf(c, host)
	if until := time.Now().Add(se.restFor()); until.After(hostRests.until[k]) {
		hostRests.until[k] = until
	}
}

// restingError is what a request to host gets while OpenBar rests from it.
func restingError(host string, d time.Duration) error {
	return &StatusError{Code: http.StatusTooManyRequests, Text: fmt.Sprintf("%s: resting %s after a throttle", host, d.Round(time.Second)), RetryAfter: d}
}

// Throttled is whether the server is turning requests away for their rate:
// Binance answers 429 to too many and 418 once it has banned the address,
// Bybit 403 "access too frequent" for its limit by address.
func (e *StatusError) Throttled() bool {
	return e.Code == http.StatusTooManyRequests || e.Code == http.StatusTeapot ||
		e.Code == http.StatusForbidden && strings.Contains(e.Text, "access too frequent")
}

// restFor is how long a throttled host is left alone: as long as it asks, a
// minute at least, and the ten Bybit asks after its 403.
func (e *StatusError) restFor() time.Duration {
	if e.Code == http.StatusForbidden {
		return max(e.RetryAfter, 10*time.Minute)
	}
	return max(e.RetryAfter, time.Minute)
}

func (e *StatusError) Unwrap() error {
	if e.Throttled() {
		return ErrThrottled
	}
	return nil
}
