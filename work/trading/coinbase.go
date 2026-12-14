package trading

// Coinbase Advanced Trade adapter (spot). Authentication is a JWT built from
// the API key name (APIKey) and either a PEM EC key (ES256) or a base64
// Ed25519 CDP key (EdDSA).
// Coinbase Advanced does not offer the exchange-hosted hedge/perpetual
// semantics OpenBar uses for futures, so perpetual accounts are rejected in
// Config.Validate rather than silently downgraded.

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type coinbaseAmount struct {
	Value string `json:"value"`
}

type coinbaseAccount struct {
	UUID             string         `json:"uuid"`
	Name             string         `json:"name"`
	Currency         string         `json:"currency"`
	AvailableBalance coinbaseAmount `json:"available_balance"`
	Hold             coinbaseAmount `json:"hold"`
}

// Advanced Trade returns order amounts as plain strings inside
// order_configuration (not as {"value": ...} objects). Keeping the real wire
// shape here matters: the mock in the old tests used the wrong shape and
// would have hidden empty Amount/Price fields in live account rows.
type coinbaseConfig struct {
	BaseSize   string `json:"base_size"`
	QuoteSize  string `json:"quote_size"`
	LimitPrice string `json:"limit_price"`
	StopPrice  string `json:"stop_price"`
}

type coinbaseOrder struct {
	OrderID       string                    `json:"order_id"`
	ClientOrderID string                    `json:"client_order_id"`
	ProductID     string                    `json:"product_id"`
	Side          string                    `json:"side"`
	OrderType     string                    `json:"order_type"`
	Status        string                    `json:"status"`
	CreatedAt     string                    `json:"created_time"`
	FilledSize    string                    `json:"filled_size"`
	FilledValue   string                    `json:"filled_value"`
	AverageFill   string                    `json:"average_filled_price"`
	OrderConfig   map[string]coinbaseConfig `json:"order_configuration"`
}

func cbB64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func coinbaseJWT(cfg Config, method, host, path string, now time.Time) (string, error) {
	key, e := parseCoinbaseKey(cfg.Secret)
	if e != nil {
		return "", e
	}
	// Coinbase's uri claim is "<METHOD> <host+path>" with no scheme and no
	// query string. Both the "https://" prefix and a trailing "?..." make the
	// token fail verification on every Advanced Trade request.
	uri := method + " " + strings.TrimPrefix(host, "https://") + path

	// New CDP keys use a base64 Ed25519 secret (32-byte seed + 32-byte public
	// key) and the cdp/cdp_service JWT audience.
	if key.ed != nil {
		nonce := make([]byte, 12)
		if _, e := rand.Read(nonce); e != nil {
			return "", e
		}
		header := map[string]any{"alg": "EdDSA", "kid": cfg.APIKey, "typ": "JWT", "nonce": cbB64(nonce)}
		payload := map[string]any{
			"sub": cfg.APIKey, "iss": "cdp", "aud": []string{"cdp_service"},
			"nbf": now.Unix(), "exp": now.Add(2 * time.Minute).Unix(), "uri": uri,
		}
		h, _ := json.Marshal(header)
		p, _ := json.Marshal(payload)
		unsigned := cbB64(h) + "." + cbB64(p)
		return unsigned + "." + cbB64(ed25519.Sign(key.ed, []byte(unsigned))), nil
	}

	// Legacy/Advanced EC keys keep the original claims.
	header := map[string]string{"alg": "ES256", "kid": cfg.APIKey, "typ": "JWT"}
	payload := map[string]any{
		"sub": cfg.APIKey, "iss": "coinbase-cloud", "nbf": now.Add(-30 * time.Second).Unix(),
		"exp": now.Add(2 * time.Minute).Unix(), "iat": now.Unix(),
		"aud": "retail_rest_api_proxy", "uri": uri,
	}
	h, _ := json.Marshal(header)
	p, _ := json.Marshal(payload)
	unsigned := cbB64(h) + "." + cbB64(p)
	return jwtSign(unsigned, key.ec)
}

// jwtSign signs a pre-built ES256 JWT with a P-256 key, producing a 64-byte
// raw R||S signature. Both Coinbase adapters share it.
func jwtSign(unsigned string, key *ecdsa.PrivateKey) (string, error) {
	digest := sha256.Sum256([]byte(unsigned))
	r, s, e := ecdsa.Sign(rand.Reader, key, digest[:])
	if e != nil {
		return "", e
	}
	sig := make([]byte, 64)
	copy(sig[:32], r.FillBytes(make([]byte, 32)))
	copy(sig[32:], s.FillBytes(make([]byte, 32)))
	return unsigned + "." + cbB64(sig), nil
}

func (c *Client) coinbaseRequest(ctx context.Context, method, path string, q url.Values, body any) (any, error) {
	q = cloneValues(q)
	var raw []byte
	if body != nil {
		var e error
		raw, e = json.Marshal(body)
		if e != nil {
			return nil, e
		}
	}
	u := c.host + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	r, e := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(raw))
	if e != nil {
		return nil, errors.New("Could not construct Coinbase request")
	}
	token, e := coinbaseJWT(c.cfg, method, c.host, path, c.now())
	if e != nil {
		return nil, e
	}
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	resp, e := c.http.Do(r)
	if e != nil {
		if method != "GET" {
			return nil, &UnknownOutcome{ClientID: ""}
		}
		return nil, fmt.Errorf("Coinbase request failed: %v", e)
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024+1))
	if e != nil || len(b) > 8*1024*1024 {
		return nil, errors.New("Invalid Coinbase response")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var out map[string]any
	if d.Decode(&out) != nil {
		return nil, &APIError{Exchange: Coinbase, Code: strconv.Itoa(resp.StatusCode), Message: c.redact(string(b))}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || str(out, "message") != "" && out["data"] == nil {
		return nil, &APIError{Exchange: Coinbase, Code: strconv.Itoa(resp.StatusCode), Message: c.redact(firstText(out, "message", "error"))}
	}
	return out, nil
}

func cbOrder(o coinbaseOrder) Order {
	amount, price, trigger := "", "", ""
	for _, cfg := range o.OrderConfig {
		if cfg.BaseSize != "" {
			amount = cfg.BaseSize
		} else if cfg.QuoteSize != "" && amount == "" {
			amount = cfg.QuoteSize
		}
		if cfg.LimitPrice != "" {
			price = cfg.LimitPrice
		}
		if cfg.StopPrice != "" {
			trigger = cfg.StopPrice
		}
	}
	filled := o.FilledSize
	if filled == "" {
		filled = o.FilledValue
	}
	return Order{
		ID: o.OrderID, ClientID: o.ClientOrderID, Symbol: o.ProductID,
		Side: strings.ToLower(o.Side), Type: strings.ToLower(o.OrderType),
		Amount: amount, Price: price, Filled: filled,
		Status: strings.ToLower(o.Status), AvgPrice: o.AverageFill, Time: o.CreatedAt,
		TriggerPrice: trigger,
	}
}

func (c *Client) coinbaseBalances(ctx context.Context) ([]Balance, error) {
	v, e := c.coinbaseRequest(ctx, "GET", "/api/v3/brokerage/accounts", nil, nil)
	if e != nil {
		return nil, e
	}
	m, _ := v.(map[string]any)
	rs, e := queryRows(m["accounts"])
	if e != nil {
		return nil, e
	}
	out := make([]Balance, 0, len(rs))
	for _, r := range rs {
		free := str(obj(r["available_balance"]), "value")
		locked := str(obj(r["hold"]), "value")
		asset := str(r, "currency")
		if asset == "" || !number(free) || !number(locked) {
			return nil, errors.New("Invalid Coinbase balance row")
		}
		out = append(out, Balance{Asset: asset, Free: free, Locked: locked, Total: add(free, locked)})
	}
	return out, nil
}

func (c *Client) coinbaseOrders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	// Coinbase's documented list-orders endpoint serves both open and closed
	// orders. The parameter is product_ids (plural) per the Advanced Trade
	// docs; product_id is ignored. Filter the response as well, since the
	// venue may return other products in the batch.
	q := values("limit", "100")
	if symbol != "" {
		q.Set("product_ids", symbol)
	}
	if !history {
		q.Set("order_status", "OPEN")
	}
	v, e := c.coinbaseRequest(ctx, "GET", "/api/v3/brokerage/orders/historical/batch", q, nil)
	if e != nil {
		return nil, e
	}
	m, _ := v.(map[string]any)
	rs, e := queryRows(m["orders"])
	if e != nil {
		return nil, e
	}
	var out []Order
	for _, r := range rs {
		if str(r, "order_id") == "" {
			continue
		}
		var o coinbaseOrder
		b, _ := json.Marshal(r)
		_ = json.Unmarshal(b, &o)
		order := cbOrder(o)
		if symbol != "" && !strings.EqualFold(order.Symbol, symbol) {
			continue
		}
		out = append(out, order)
	}
	return out, nil
}

func (c *Client) coinbasePlace(ctx context.Context, r OrderRequest) (Order, error) {
	cfg := map[string]any{"product_id": r.Symbol, "side": strings.ToUpper(r.Side), "client_order_id": r.ClientID}
	if r.Type == "market" {
		if r.QuantityUnit == "quote" {
			cfg["order_configuration"] = map[string]any{"market_market_ioc": map[string]any{"quote_size": r.Amount}}
		} else {
			cfg["order_configuration"] = map[string]any{"market_market_ioc": map[string]any{"base_size": r.Amount}}
		}
	} else {
		cfg["order_configuration"] = map[string]any{"limit_limit_gtc": map[string]any{"base_size": r.Amount, "limit_price": r.Price, "post_only": false}}
	}
	body := map[string]any{"client_order_id": r.ClientID, "product_id": r.Symbol, "side": strings.ToUpper(r.Side), "order_configuration": cfg["order_configuration"]}
	v, e := c.coinbaseRequest(ctx, "POST", "/api/v3/brokerage/orders", nil, body)
	if e != nil {
		return Order{}, e
	}
	m, _ := v.(map[string]any)
	if !successBool(m["success"]) {
		// A structured error_response is a definitive venue rejection, not an
		// unknown write outcome. Surface it so callers can tell account/API
		// problems apart from ambiguous transport failures.
		er := obj(m["error_response"])
		code := firstText(er, "code", "error_code")
		msg := firstText(er, "msg", "message", "error")
		if msg == "" {
			msg = firstText(m, "message", "error")
		}
		if code == "" {
			code = "ORDER_REJECTED"
		}
		if msg == "" {
			return Order{}, &UnknownOutcome{ClientID: r.ClientID}
		}
		return Order{}, &APIError{Exchange: Coinbase, Code: code, Message: msg}
	}
	// Different Advanced Trade releases return the acknowledged order either
	// nested under "order" or with ids at the top level. Accept both so the
	// caller always gets a cancellable order id.
	ack := obj(m["order"])
	if len(ack) == 0 {
		ack = obj(m["success_response"])
	}
	id := firstText(ack, "order_id")
	if id == "" {
		id = firstText(m, "order_id")
	}
	clientID := firstText(ack, "client_order_id")
	if clientID == "" {
		clientID = firstText(m, "client_order_id")
	}
	if clientID == "" {
		clientID = r.ClientID
	}
	return completeOrder(Order{ID: id, ClientID: clientID}, r), nil
}

func successBool(v any) bool {
	switch b := v.(type) {
	case bool:
		return b
	case string:
		return b == "true"
	}
	return false
}

func (c *Client) coinbaseCancel(ctx context.Context, o Order) error {
	if o.ID == "" {
		return errors.New("Coinbase cancel requires an order ID")
	}
	body := map[string]any{"order_ids": []string{o.ID}}
	v, e := c.coinbaseRequest(ctx, "POST", "/api/v3/brokerage/orders/batch_cancel", nil, body)
	if e != nil {
		return e
	}
	// batch_cancel answers 200 even when an individual order_id is rejected.
	m, _ := v.(map[string]any)
	results, e := queryRows(m["results"])
	if e != nil {
		return nil // older responses may omit results; the HTTP status already passed
	}
	for _, r := range results {
		ok, _ := r["success"].(bool)
		if !ok {
			return &APIError{Exchange: Coinbase, Code: str(r, "order_id"), Message: c.redact(firstText(r, "failure_reason", "message"))}
		}
	}
	return nil
}

func (c *Client) coinbasePositions(ctx context.Context, symbol string) ([]Position, error) {
	return []Position{}, nil
}

func (c *Client) coinbaseLeverages(ctx context.Context, symbol string) ([]LeverageSetting, error) {
	return nil, nil
}

func (c *Client) coinbaseProtect(ctx context.Context, p Position, stopLoss, takeProfit, id string) (Order, error) {
	return Order{}, errors.New("Coinbase exchange-hosted stop loss and take profit are not available in this adapter")
}
