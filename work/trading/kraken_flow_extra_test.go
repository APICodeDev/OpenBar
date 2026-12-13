package trading

import (
	"strings"
	"testing"
)

func TestKrakenClientIDRoundTrip(t *testing.T) {
	for _, id := range []string{"ob3bbb8a47790e884af8b62641", "ob000000000000000000000001", "obffffffffffffffffffffffff"} {
		wire := krakenWireClientID(id)
		if len(wire) != 18 || strings.IndexByte(krakenIDAlphabet, wire[0]) < 0 {
			t.Fatalf("wire id %q is not 18-char Kraken free text", wire)
		}
		if got := krakenOriginalClientID(wire); got != id {
			t.Fatalf("round trip %q -> %q -> %q", id, wire, got)
		}
	}
	if got := krakenOriginalClientID("someone-elses-id"); got != "someone-elses-id" {
		t.Fatalf("unrelated cl_ord_id changed to %q", got)
	}

	// The validated wire shape is accepted by Kraken; the old one was not.
	if strings.Contains(krakenWireClientID("ob3bbb8a47790e884af8b62641"), "ob") {
		t.Fatal("encoded client id still contains the rejected ob prefix")
	}
}
