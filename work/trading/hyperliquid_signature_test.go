package trading

import (
	"encoding/hex"
	"strings"
	"testing"

	secpecdsa "github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
)

func TestHyperliquidCloidMapping(t *testing.T) {
	// OpenBar client IDs are "ob" + 24 hex chars; they must map onto a valid
	// 16-byte Hyperliquid cloid, deterministically, so cancels can find orders.
	id := "ob0123456789abcdef01234567"
	c1 := hlCloid(id)
	if c1 == nil {
		t.Fatal("hlCloid returned nil for a normal OpenBar client ID")
	}
	if len(*c1) != 34 || !strings.HasPrefix(*c1, "0x") {
		t.Fatalf("cloid %q is not 0x + 32 hex", *c1)
	}
	if _, e := hex.DecodeString((*c1)[2:]); e != nil {
		t.Fatalf("cloid %q is not valid hex: %v", *c1, e)
	}
	c2 := hlCloid(id)
	if c2 == nil || *c1 != *c2 {
		t.Fatalf("cloid mapping is not deterministic: %v vs %v", c1, c2)
	}
}

func TestHyperliquidSignatureRecoveryVector(t *testing.T) {
	priv, e := hlPrivateKey("0x0123456789012345678901234567890123456789012345678901234567890123")
	if e != nil {
		t.Fatal(e)
	}
	seen := map[int]bool{}
	for i := 0; i < 12; i++ {
		// Use a struct (not a map): msgpack field order for a Go map is
		// randomized, which would make the two independent hashes differ.
		action := hlOrderAction{Type: "order", Orders: []hlOrderWire{}, Grouping: "na"}
		sig, e := hlSignAction(priv, action, int64(i), true)
		if e != nil {
			t.Fatal(e)
		}
		if sig.V != 27 && sig.V != 28 {
			t.Fatalf("V=%d out of range", sig.V)
		}
		seen[sig.V] = true
		// Recover public key from (EIP-712 digest, V, R, S) and compare with signer.
		hash, _ := hlSignDigest(action, int64(i), true)
		compact := make([]byte, 65)
		// Compact header = recovery id (27/28) + the compressed-key flag (4).
		compact[0] = byte(sig.V + 4)
		rBytes, _ := hex.DecodeString(strings.TrimPrefix(sig.R, "0x"))
		sBytes, _ := hex.DecodeString(strings.TrimPrefix(sig.S, "0x"))
		copy(compact[1:33], rBytes)
		copy(compact[33:65], sBytes)
		pub, _, e := secpecdsa.RecoverCompact(compact, hash)
		if e != nil || pub == nil || !pub.IsEqual(priv.PubKey()) {
			t.Fatalf("i=%d V=%d recovery does not match signer: %v", i, sig.V, e)
		}
	}
	if !seen[27] || !seen[28] {
		t.Fatalf("recovery must vary across actions, saw only %v", seen)
	}
}
