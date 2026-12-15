package trading

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"strings"
)

func pemDecodeBlock(b []byte) ([]byte, []byte) {
	block, rest := pem.Decode(b)
	if block == nil {
		return nil, rest
	}
	return block.Bytes, rest
}

func parseECKey(der []byte) (*ecdsa.PrivateKey, error) {
	if key, e := x509.ParseECPrivateKey(der); e == nil {
		return key, nil
	}
	k, e := x509.ParsePKCS8PrivateKey(der)
	if e != nil {
		return nil, errors.New("Invalid EC private key")
	}
	key, ok := k.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("Coinbase requires a P-256 EC private key")
	}
	return key, nil
}

// coinbaseKey holds either the legacy/Advanced ES256 EC key or the newer CDP
// Ed25519 key. Coinbase issues both under an organizations/.../apiKeys/... name;
// only the secret encoding differs.
type coinbaseKey struct {
	ec *ecdsa.PrivateKey
	ed ed25519.PrivateKey
}

func parseCoinbaseKey(secret string) (coinbaseKey, error) {
	if block, _ := pem.Decode([]byte(secret)); block != nil {
		key, e := parseECKey(block.Bytes)
		if e != nil {
			return coinbaseKey{}, e
		}
		return coinbaseKey{ec: key}, nil
	}
	raw, e := base64.StdEncoding.DecodeString(strings.TrimSpace(secret))
	if e == nil && len(raw) == ed25519.SeedSize+ed25519.PublicKeySize {
		seed := raw[:ed25519.SeedSize]
		pub := raw[ed25519.SeedSize:]
		key := ed25519.NewKeyFromSeed(seed)
		if !bytes.Equal(key.Public().(ed25519.PublicKey), pub) {
			return coinbaseKey{}, errors.New("Coinbase Ed25519 public key does not match seed")
		}
		return coinbaseKey{ed: key}, nil
	}
	return coinbaseKey{}, errors.New("Coinbase secret must be a PEM EC key or a base64 64-byte Ed25519 key")
}
