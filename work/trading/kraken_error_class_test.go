package trading

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"testing"
)

// errTransport fails at the transport layer, after the request has been handed
// to the network: the venue may already have accepted the write.
type errTransport struct{ err error }

func (e errTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, e.err
}

func krakenTestClient(rt http.RoundTripper) *Client {
	c, e := NewClient(Config{
		Exchange: Kraken, Market: Spot, APIKey: "key",
		Secret: base64.StdEncoding.EncodeToString([]byte("secret")),
	}, &http.Client{Transport: rt})
	if e != nil {
		panic(e)
	}
	return c
}

// A connection reset on a write must not be reported as a definitive failure:
// the order may have reached Kraken, and a retry would double it.
func TestKrakenWriteTransportErrorIsUnknown(t *testing.T) {
	c := krakenTestClient(errTransport{err: errors.New("connection reset by peer")})
	_, e := c.Place(context.Background(), OrderRequest{Symbol: "XBTUSD", Side: "buy", Type: "market", Amount: "0.01", ClientID: "ob1234567890abcdef12345678"})
	var unknown *UnknownOutcome
	if !errors.As(e, &unknown) {
		t.Fatalf("write transport error = %v, want UnknownOutcome", e)
	}
}

// An explicit EGeneral:Invalid arguments rejection means the order was not
// placed. Reporting UnknownOutcome makes the user reconcile a trade that never
// happened, so it must be a definitive API error instead.
func TestKrakenExplicitRejectIsNotUnknown(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /0/private/AddOrder": func(*http.Request) (int, string) {
			return 200, `{"error":["EGeneral:Invalid arguments"],"result":null}`
		},
	}
	c := krakenTestClient(routeRoundTripper{routes: routes})
	_, e := c.Place(context.Background(), OrderRequest{Symbol: "XBTUSD", Side: "buy", Type: "market", Amount: "0.01", ClientID: "ob1234567890abcdef12345678"})
	var unknown *UnknownOutcome
	if errors.As(e, &unknown) {
		t.Fatalf("explicit rejection reported as UnknownOutcome: %v", e)
	}
	var apiErr *APIError
	if !errors.As(e, &apiErr) {
		t.Fatalf("explicit rejection = %v, want APIError", e)
	}
}

// A gateway error page (Cloudflare's 502/504 HTML) arrives after the request
// left: the write may have reached Kraken, so its outcome is unknown.
func TestKrakenWriteGatewayPageIsUnknown(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /0/private/AddOrder": func(*http.Request) (int, string) {
			return 502, `<html><head><title>502 Bad Gateway</title></head></html>`
		},
	}
	c := krakenTestClient(routeRoundTripper{routes: routes})
	_, e := c.Place(context.Background(), OrderRequest{Symbol: "XBTUSD", Side: "buy", Type: "market", Amount: "0.01", ClientID: "ob1234567890abcdef12345678"})
	var unknown *UnknownOutcome
	if !errors.As(e, &unknown) {
		t.Fatalf("write behind a gateway error page = %v, want UnknownOutcome", e)
	}
}
