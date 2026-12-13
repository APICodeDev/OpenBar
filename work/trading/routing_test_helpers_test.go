package trading

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type routeRoundTripper struct {
	routes map[string]func(*http.Request) (int, string)
}

func (r routeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	key := req.Method + " " + req.URL.Path
	fn, ok := r.routes[key]
	if !ok && req.Method == "GET" && req.URL.RawQuery != "" {
		fn = r.routes[key+"?"+req.URL.RawQuery]
	}
	if fn == nil {
		return nil, errRouteNotFound(key)
	}
	code, body := fn(req)
	return &http.Response{StatusCode: code, Body: ioNopCloser(strings.NewReader(body)), Header: http.Header{}, Request: req}, nil
}

type routeError struct{ key string }

func errRouteNotFound(key string) error { return &routeError{key: key} }
func (e *routeError) Error() string     { return "route not found: " + e.key }

func ioNopCloser(r *strings.Reader) ioReadCloser { return nopCloser{r} }

type ioReadCloser interface {
	Read([]byte) (int, error)
	Close() error
}

type nopCloser struct{ *strings.Reader }

func (nopCloser) Close() error { return nil }

func bodyField(t *testing.T, r *http.Request, key string) string {
	t.Helper()
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return str(m, key)
}

func newRoutedClient(t *testing.T, cfg Config, routes map[string]func(*http.Request) (int, string)) *Client {
	t.Helper()
	c, e := NewClient(cfg, &http.Client{Transport: routeRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	return c
}

func fixedNowClient(t *testing.T, cfg Config, when time.Time, routes map[string]func(*http.Request) (int, string)) *Client {
	t.Helper()
	c := newRoutedClient(t, cfg, routes)
	c.now = func() time.Time { return when }
	return c
}

// requireVenueRejection keeps rejection tests honest: a definitive venue
// refusal must be an error, never an ambiguous write or a success.
func requireVenueRejection(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatal("venue rejected the order but Place/Close returned success")
	}
	if _, ok := err.(*UnknownOutcome); ok {
		t.Errorf("definitive rejection reported as UnknownOutcome: %v", err)
	}
	_ = want
}

// A locally generated P-256 EC key used only by Coinbase mock tests.
const testPEMKey = "-----BEGIN EC PRIVATE KEY-----\n" +
	"MHcCAQEEIOMkIjVZNTn5hM4+QcUGpnbKVK8VbZZjIwpnN1OzH19AoAoGCCqGSM49\n" +
	"AwEHoUQDQgAEC0ZzJmedh4rzNggTAb2cNYRQgSMOWSPA0tK3ftDlqCJyaKAkX48c\n" +
	"XVvnNEe7IickP0SvLRYjnohG7VYmNCg3fg==\n" +
	"-----END EC PRIVATE KEY-----\n"

// Independent Kraken Futures signature helpers used by the vector test.
func krakenFuturesVectorMAC(secret []byte, preimage string) string {
	h := sha256.Sum256([]byte(preimage))
	m := hmac.New(sha512.New, secret)
	_, _ = m.Write(h[:])
	return base64.StdEncoding.EncodeToString(m.Sum(nil))
}

func krakenFuturesSignatureVector(secretB64, endpoint, postData string) string {
	secret, _ := base64.StdEncoding.DecodeString(secretB64)
	return krakenFuturesVectorMAC(secret, postData+"/api/"+endpoint)
}

type bodyAwareRoundTripper struct {
	routes map[string]func(*http.Request) (int, string)
}

func (r bodyAwareRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	// Read and restore the body so handlers can inspect it too.
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
		req.Body = ioNopCloser(strings.NewReader(string(body)))
	}
	key := req.Method + " " + req.URL.Path
	var info struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(body, &info)
	if info.Type != "" {
		key += " type=" + info.Type
	}
	fn, ok := r.routes[key]
	if !ok {
		fn = r.routes[req.Method+" "+req.URL.Path]
	}
	if fn == nil {
		return nil, errRouteNotFound(key)
	}
	code, resp := fn(req)
	return &http.Response{StatusCode: code, Body: ioNopCloser(strings.NewReader(resp)), Header: http.Header{}, Request: req}, nil
}
