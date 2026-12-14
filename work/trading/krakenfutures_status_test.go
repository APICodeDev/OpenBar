package trading

import (
	"context"
	"net/http"
	"testing"
)

func TestKrakenFuturesOrderTypeParsing(t *testing.T) {
	cases := map[string]string{
		"lmt":         "limit",
		"stop":        "stop_loss",
		"stp":         "stop_loss",
		"trigger":     "stop_loss",
		"take_profit": "take_profit",
	}
	for in, want := range cases {
		if got := krakenFuturesOrderType(in); got != want {
			t.Errorf("krakenFuturesOrderType(%q) = %q, want %q", in, got, want)
		}
	}
}

// A protective order rejected with invalidPrice must not be reported as
// placed; otherwise the position looks protected while no stop exists.
func TestKrakenFuturesProtectReject(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /derivatives/api/v3/sendorder": func(*http.Request) (int, string) {
			return 200, `{"result":"success","sendStatus":{"order_id":"o1","status":"invalidPrice","reason":"Invalid price"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: KrakenFutures, Market: Perpetual, APIKey: "api-key", Secret: "dGVzdC1zZWNyZXQ="}, routes)
	p := Position{Symbol: "PF_XBTUSD", Side: "long", Amount: "1"}
	if _, e := c.krakenFuturesProtect(context.Background(), p, "55000", "stop_loss", "sl1"); e == nil {
		t.Fatal("rejected protective order returned no error")
	}
}

// A cancel answered with "filled" means the order completed and could not be
// cancelled; the user must be told instead of believing the position closed.
func TestKrakenFuturesCancelFilledIsError(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /derivatives/api/v3/cancelorder": func(*http.Request) (int, string) {
			return 200, `{"result":"success","cancelStatus":{"order_id":"o1","status":"filled"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: KrakenFutures, Market: Perpetual, APIKey: "api-key", Secret: "dGVzdC1zZWNyZXQ="}, routes)
	if e := c.krakenFuturesCancel(context.Background(), Order{ID: "o1"}); e == nil {
		t.Fatal("filled cancel returned no error")
	}
}
