package trading

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestKrakenSignaturePreimage(t *testing.T) {
	var captured string
	when := time.Unix(1700000000, 0)
	routes := map[string]func(*http.Request) (int, string){
		"POST /0/private/Balance": func(r *http.Request) (int, string) {
			captured = r.Header.Get("API-Sign")
			return 200, `{"error":[],"result":{}}`
		},
	}
	c := fixedNowClient(t, Config{Exchange: Kraken, Market: Spot, APIKey: "k", Secret: base64.StdEncoding.EncodeToString([]byte("secret"))}, when, routes)
	if _, e := c.Balances(t.Context()); e != nil {
		t.Fatal(e)
	}
	// Kraken: nonce from c.now().UnixNano(); body includes nonce.
	nonce := "1700000000000000000"
	body := url.Values{"nonce": {nonce}}.Encode()
	sha := sha256.Sum256([]byte(nonce + body))
	h := hmac.New(sha512.New, []byte("secret"))
	_, _ = h.Write(append([]byte("/0/private/Balance"), sha[:]...))
	canonical := base64.StdEncoding.EncodeToString(h.Sum(nil))
	if captured != canonical {
		t.Fatalf("Kraken signature mismatch:\n got %s\nwant %s\n(path must be added only at HMAC stage)", captured, canonical)
	}
}
