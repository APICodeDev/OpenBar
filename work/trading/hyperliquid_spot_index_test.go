package trading

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// Hyperliquid names most spot pairs by token index in spotMeta.universe
// ("@107/USDC"), while the tokens array carries the real symbol (HYPE). The
// adapter must resolve HYPEUSDC to that pair so the user can trade it.
func TestHyperliquidSpotAtIndexSymbol(t *testing.T) {
	const meta = `{"tokens":[
		{"name":"USDC","index":0,"szDecimals":8},
		{"name":"HYPE","index":107,"szDecimals":2},
		{"name":"PURR","index":1,"szDecimals":0}
	],"universe":[
		{"name":"PURR/USDC","index":0,"tokens":[1,0]},
		{"name":"@107/USDC","index":1,"tokens":[107,0]}
	]}`
	routes := map[string]func(*http.Request) (int, string){
		"POST /info type=spotMeta": func(*http.Request) (int, string) { return 200, meta },
	}
	c, e := NewClient(Config{Exchange: Hyperliquid, Market: Spot,
		APIKey: "0x0000000000000000000000000000000000000001", Secret: strings.Repeat("a", 64)},
		&http.Client{Transport: bodyAwareRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	pairs, e := c.hlSpotMeta(context.Background())
	if e != nil {
		t.Fatalf("spot meta: %v", e)
	}
	p, ok := pairs["HYPEUSDC"]
	if !ok {
		t.Fatalf("HYPEUSDC not resolvable; keys: %v", keysOf(pairs))
	}
	if p.Name != "@107/USDC" || p.Asset != 10001 || p.SzDecimals != 2 {
		t.Fatalf("HYPEUSDC pair = %+v; want wire @107/USDC asset 10001 sz 2", p)
	}
	if wire := c.hlWireCoin(context.Background(), "HYPEUSDC"); wire != "@107/USDC" {
		t.Fatalf("wire coin for HYPEUSDC = %q, want @107/USDC", wire)
	}
}

func keysOf(m map[string]hlSpotPair) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
