package trading

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestCoinbaseIntJWTClaims(t *testing.T) {
	// The gateway auth JWT carries the CDP claims and must be a valid ES256
	// signature over them. It deliberately omits the Advanced Trade uri claim.
	when := time.Unix(1700000000, 0)
	token, e := coinbaseIntJWT(Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "key-name", Secret: testPEMKey}, when)
	if e != nil {
		t.Fatal(e)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT parts = %d", len(parts))
	}
	var header, claims map[string]any
	hb, _ := base64.RawURLEncoding.DecodeString(parts[0])
	pb, _ := base64.RawURLEncoding.DecodeString(parts[1])
	_ = json.Unmarshal(hb, &header)
	_ = json.Unmarshal(pb, &claims)
	if str(header, "alg") != "ES256" || str(header, "kid") != "key-name" {
		t.Errorf("header = %+v", header)
	}
	if claims["sub"] != "key-name" || claims["iss"] != "coinbase-cloud" || claims["aud"] != "retail_rest_api_proxy" {
		t.Errorf("claims = %+v", claims)
	}
	if _, ok := claims["uri"]; ok {
		t.Error("gateway auth JWT must not carry an Advanced Trade uri claim")
	}
	der, _ := pemDecodeBlock([]byte(testPEMKey))
	key, e := parseECKey(der)
	if e != nil {
		t.Fatal(e)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if len(sig) != 64 {
		t.Fatalf("sig len = %d", len(sig))
	}
	r := new(big.Int).SetBytes(sig[:32])
	s := new(big.Int).SetBytes(sig[32:])
	if !ecdsa.Verify(&key.PublicKey, digest[:], r, s) {
		t.Error("CoinbaseInt JWT ES256 signature does not verify")
	}
}

func TestCoinbaseIntEd25519JWTClaims(t *testing.T) {
	seed := bytes.Repeat([]byte{9}, ed25519.SeedSize)
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	secret := base64.StdEncoding.EncodeToString(append(append([]byte{}, seed...), pub...))
	when := time.Unix(1700000000, 0)
	token, e := coinbaseIntJWT(Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "key-name", Secret: secret}, when)
	if e != nil {
		t.Fatal(e)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT parts = %d", len(parts))
	}
	var header, claims map[string]any
	hb, _ := base64.RawURLEncoding.DecodeString(parts[0])
	pb, _ := base64.RawURLEncoding.DecodeString(parts[1])
	_ = json.Unmarshal(hb, &header)
	_ = json.Unmarshal(pb, &claims)
	if str(header, "alg") != "EdDSA" || str(header, "kid") != "key-name" || str(header, "nonce") == "" {
		t.Errorf("header = %+v", header)
	}
	if claims["sub"] != "key-name" || claims["iss"] != "cdp" {
		t.Errorf("claims = %+v", claims)
	}
	aud, _ := claims["aud"].([]any)
	if len(aud) != 1 || aud[0] != "cdp_service" {
		t.Errorf("aud = %v", claims["aud"])
	}
	if _, ok := claims["uri"]; ok {
		t.Error("gateway auth JWT must not carry a uri claim")
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]), sig) {
		t.Error("CoinbaseInt JWT Ed25519 signature does not verify")
	}
}
