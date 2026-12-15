package trading

import (
	"encoding/hex"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestBybitGETSignaturePreimage(t *testing.T) {
	var captured string
	when := time.Unix(1700000000, 0)
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/account/wallet-balance": func(r *http.Request) (int, string) {
			captured = r.Header.Get("X-BAPI-SIGN")
			return 200, `{"retCode":0,"result":{"list":[]}}`
		},
	}
	c := fixedNowClient(t, Config{Exchange: Bybit, Market: Perpetual, APIKey: "k", Secret: "s"}, when, routes)
	if _, e := c.Balances(t.Context()); e != nil {
		t.Fatal(e)
	}
	// Canonical: HMAC_SHA256(secret, timestamp + apiKey + recvWindow + queryString)
	ts := "1700000000000"
	recv := "5000"
	q := url.Values{"accountType": {"UNIFIED"}}
	want := hex.EncodeToString(mac("s", ts+"k"+recv+q.Encode()))
	if captured != want {
		t.Fatalf("Bybit GET signature mismatch:\n got %s\nwant %s\n(path must NOT be in the preimage)", captured, want)
	}
}
