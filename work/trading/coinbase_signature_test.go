package trading

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCoinbaseJWTClaims(t *testing.T) {
	var captured string
	when := time.Unix(1700000000, 0)
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v3/brokerage/accounts": func(r *http.Request) (int, string) {
			captured = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			return 200, `{"accounts":[]}`
		},
	}
	c := fixedNowClient(t, Config{Exchange: Coinbase, Market: Spot, APIKey: "key", Secret: testPEMKey}, when, routes)
	if _, e := c.Balances(t.Context()); e != nil {
		t.Fatal(e)
	}
	parts := strings.Split(captured, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT has %d parts", len(parts))
	}
	payload, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil {
		t.Fatal(e)
	}
	var claims map[string]any
	if e = json.Unmarshal(payload, &claims); e != nil {
		t.Fatal(e)
	}
	if claims["uri"] != "GET api.coinbase.com/api/v3/brokerage/accounts" {
		t.Errorf("uri = %v, want no scheme and no query", claims["uri"])
	}
	if claims["iss"] != "coinbase-cloud" {
		t.Errorf("iss = %v, want coinbase-cloud", claims["iss"])
	}
	if claims["aud"] != "retail_rest_api_proxy" {
		t.Errorf("aud = %v, want retail_rest_api_proxy", claims["aud"])
	}
	// ES256 signature must verify against the PEM key's public point.
	der, _ := pemDecodeBlock([]byte(testPEMKey))
	key, e := parseECKey(der)
	if e != nil {
		t.Fatal(e)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	sig, e := base64.RawURLEncoding.DecodeString(parts[2])
	if e != nil || len(sig) != 64 {
		t.Fatalf("bad signature: %v len=%d", e, len(sig))
	}
	r := new(big.Int).SetBytes(sig[:32])
	s := new(big.Int).SetBytes(sig[32:])
	if !ecdsa.Verify(&key.PublicKey, digest[:], r, s) {
		t.Error("ES256 signature does not verify")
	}
}

func TestCoinbaseCDPEd25519JWTClaims(t *testing.T) {
	seed := bytes.Repeat([]byte{7}, ed25519.SeedSize)
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	secret := base64.StdEncoding.EncodeToString(append(append([]byte{}, seed...), pub...))

	var captured string
	when := time.Unix(1700000000, 0)
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v3/brokerage/accounts": func(r *http.Request) (int, string) {
			captured = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			return 200, `{"accounts":[]}`
		},
	}
	cfg := Config{Exchange: Coinbase, Market: Spot, APIKey: "organizations/o/apiKeys/k", Secret: secret}
	c := fixedNowClient(t, cfg, when, routes)
	if _, e := c.Balances(t.Context()); e != nil {
		t.Fatal(e)
	}
	parts := strings.Split(captured, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT has %d parts", len(parts))
	}
	headerJSON, e := base64.RawURLEncoding.DecodeString(parts[0])
	if e != nil {
		t.Fatal(e)
	}
	var header map[string]any
	if e = json.Unmarshal(headerJSON, &header); e != nil {
		t.Fatal(e)
	}
	if header["alg"] != "EdDSA" || header["kid"] != cfg.APIKey || header["nonce"] == "" {
		t.Errorf("unexpected EdDSA header: %v", header)
	}
	payload, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil {
		t.Fatal(e)
	}
	var claims map[string]any
	if e = json.Unmarshal(payload, &claims); e != nil {
		t.Fatal(e)
	}
	if claims["iss"] != "cdp" || claims["sub"] != cfg.APIKey {
		t.Errorf("unexpected CDP claims: %v", claims)
	}
	aud, _ := claims["aud"].([]any)
	if len(aud) != 1 || aud[0] != "cdp_service" {
		t.Errorf("aud = %v, want [cdp_service]", claims["aud"])
	}
	if claims["uri"] != "GET api.coinbase.com/api/v3/brokerage/accounts" {
		t.Errorf("uri = %v", claims["uri"])
	}
	sig, e := base64.RawURLEncoding.DecodeString(parts[2])
	if e != nil || !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]), sig) {
		t.Errorf("Ed25519 signature does not verify: %v", e)
	}
}
