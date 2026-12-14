package trading

// Kraken Pro spot adapter. Private requests are POST form calls signed with
// HMAC-SHA512 over nonce + path + SHA256(body), using the base64-decoded API
// secret. Kraken's futures API has a different credential and position model,
// so perpetual accounts are rejected in Config.Validate.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type krakenAmount struct {
	Value string `json:"value"`
}

// Kraken only accepts cl_ord_id as a UUID, 32 hex chars, or free ASCII text up
// to 18 chars. OpenBar's own IDs ("ob" + 24 hex) are 26 chars and Kraken
// answers EGeneral:Invalid arguments, which reads as an unknown write
// outcome. Encode the hex tail in base62 with a marker prefix: 17 base62
// digits hold 96 bits, so the original ID survives a round trip and order
// reconciliation can still match query rows by client ID.
const krakenIDAlphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

func krakenBase62(n *big.Int, digits int) string {
	base := big.NewInt(62)
	b := make([]byte, digits)
	for i := digits - 1; i >= 0; i-- {
		rem := new(big.Int).Mod(n, base)
		b[i] = krakenIDAlphabet[rem.Int64()]
		n.Div(n, base)
	}
	return string(b)
}

func krakenWireClientID(id string) string {
	if id == "" {
		return ""
	}
	if len(id) <= 18 {
		return id
	}
	if strings.HasPrefix(id, "ob") && len(id) == 26 {
		if n, ok := new(big.Int).SetString(id[2:], 16); ok {
			return "z" + krakenBase62(n, 17)
		}
	}
	sum := sha256.Sum256([]byte(id))
	return "y" + krakenBase62(new(big.Int).SetBytes(sum[:13]), 17)
}

func krakenOriginalClientID(id string) string {
	if len(id) != 18 || id[0] != 'z' {
		return id
	}
	n := new(big.Int)
	base := big.NewInt(62)
	for _, ch := range id[1:] {
		i := strings.IndexByte(krakenIDAlphabet, byte(ch))
		if i < 0 {
			return id
		}
		n.Mul(n, base)
		n.Add(n, big.NewInt(int64(i)))
	}
	return "ob" + fmt.Sprintf("%024x", n)
}

func (c *Client) krakenRequest(ctx context.Context, path string, q url.Values, write bool) (any, error) {
	q = cloneValues(q)
	nonce := strconv.FormatInt(c.now().UnixNano(), 10)
	q.Set("nonce", nonce)
	body := q.Encode()
	secret, e := base64.StdEncoding.DecodeString(strings.TrimSpace(c.cfg.Secret))
	if e != nil {
		return nil, errors.New("Kraken API secret must be base64")
	}
	// Kraken signs SHA256(nonce + POST body); the URI path is only prepended
	// at the HMAC-SHA512 stage. Including path in the SHA256 preimage (as was
	// done here) produces a signature Kraken rejects for every private call.
	sha := sha256.Sum256([]byte(nonce + body))
	h := hmac.New(sha512.New, secret)
	_, _ = h.Write(append([]byte(path), sha[:]...))
	form, e := url.ParseQuery(body)
	if e != nil {
		return nil, e
	}
	r, e := http.NewRequestWithContext(ctx, "POST", c.host+path, strings.NewReader(form.Encode()))
	if e != nil {
		return nil, errors.New("Could not construct Kraken request")
	}
	r.Header.Set("API-Key", c.cfg.APIKey)
	r.Header.Set("API-Sign", base64.StdEncoding.EncodeToString(h.Sum(nil)))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, e := c.http.Do(r)
	if e != nil {
		// The request may already have reached the venue. A write must not be
		// reported as a failure or the user may retry and double-order.
		if write {
			return nil, &UnknownOutcome{ClientID: krakenOriginalClientID(q.Get("cl_ord_id"))}
		}
		return nil, fmt.Errorf("Kraken request failed: %v", e)
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024+1))
	if e != nil || len(b) > 8*1024*1024 {
		if write {
			return nil, &UnknownOutcome{ClientID: krakenOriginalClientID(q.Get("cl_ord_id"))}
		}
		return nil, errors.New("Invalid Kraken response")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var out map[string]any
	if d.Decode(&out) != nil {
		return nil, errors.New("Invalid Kraken response JSON")
	}
	if errs, _ := out["error"].([]any); len(errs) > 0 {
		msg := ""
		for _, v := range errs {
			if s, ok := v.(string); ok {
				msg += s + "; "
			}
		}
		// Only a server-side/transport failure leaves the write outcome unknown.
		// EGeneral:Invalid arguments is an explicit venue rejection: the order
		// was not placed, so reporting "unknown" makes the user reconcile a
		// trade that never happened. Match client.go's classification.
		if resp.StatusCode >= 500 {
			if write {
				return nil, &UnknownOutcome{ClientID: krakenOriginalClientID(q.Get("cl_ord_id"))}
			}
			return nil, &APIError{Exchange: Kraken, Code: strconv.Itoa(resp.StatusCode), Message: c.redact(msg)}
		}
		return nil, &APIError{Exchange: Kraken, Code: strconv.Itoa(resp.StatusCode), Message: c.redact(msg)}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &APIError{Exchange: Kraken, Code: strconv.Itoa(resp.StatusCode), Message: c.redact(string(b))}
	}
	return out["result"], nil
}

func krakenFree(v any) string {
	if m, ok := v.(map[string]any); ok {
		return firstText(m, "value", "free")
	}
	if s, ok := v.(string); ok {
		return s
	}
	if n, ok := v.(json.Number); ok {
		return string(n)
	}
	return ""
}

func (c *Client) krakenBalances(ctx context.Context) ([]Balance, error) {
	v, e := c.krakenRequest(ctx, "/0/private/Balance", values(), false)
	if e != nil {
		return nil, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid Kraken balance response")
	}
	out := make([]Balance, 0, len(m))
	for asset, raw := range m {
		free := krakenFree(raw)
		if !number(free) {
			continue
		}
		out = append(out, Balance{Asset: asset, Free: free, Locked: "0", Total: free})
	}
	return out, nil
}

// krakenMillis converts Kraken's epoch-second timestamps (often fractional,
// e.g. 1797004421.123456) into the epoch milliseconds the order table uses.
// Values already in milliseconds pass through unchanged.
func krakenMillis(raw string) string {
	f, e := strconv.ParseFloat(raw, 64)
	if e != nil || f <= 0 {
		return raw
	}
	if f < 1e12 {
		f *= 1000
	}
	return strconv.FormatInt(int64(f), 10)
}

func krakenOrder(r map[string]any) Order {
	status := str(r, "status")
	if status == "" {
		status = str(r, "state")
	}
	// OpenOrders/ClosedOrders put the pair, side, order type and limit price
	// inside "descr"; only volumes, costs and times are top level. Reading
	// them from the top level alone made every closed order look symbol-less
	// and the history query silently returned no rows.
	d := obj(r["descr"])
	first := func(keys ...string) string {
		if v := firstText(r, keys...); v != "" {
			return v
		}
		for _, k := range keys {
			if v := str(d, k); v != "" {
				return v
			}
		}
		return ""
	}
	o := Order{
		ID:       firstText(r, "id", "txid"),
		ClientID: krakenOriginalClientID(str(r, "cl_ord_id")),
		Symbol:   first("pair", "symbol"),
		Side:     strings.ToLower(first("side", "type")),
		Type:     strings.ToLower(first("ordertype")),
		Amount:   firstText(r, "vol", "amount"),
		Filled:   str(r, "vol_exec"),
		Status:   status,
		Time:     krakenMillis(firstText(r, "opentm", "opentime")),
	}
	if o.Amount == "" {
		o.Amount = str(obj(r["amount"]), "value")
	}
	// descr.price is the limit (0 for a market order); the top-level price
	// is the average fill. Keep them in their own fields.
	o.Price = str(d, "price")
	if o.Price == "" || o.Price == "0" {
		o.Price = firstText(r, "price")
	}
	if o.Price == "" {
		o.Price = str(obj(r["price"]), "value")
	}
	o.AvgPrice = firstText(r, "avgprice")
	if o.AvgPrice == "" {
		o.AvgPrice = str(r, "price") // Kraken's filled average
	}
	return o
}

func (c *Client) krakenOrders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	path := "/0/private/OpenOrders"
	if history {
		path = "/0/private/ClosedOrders"
	}
	v, e := c.krakenRequest(ctx, path, values(), false)
	if e != nil {
		return nil, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid Kraken order response")
	}
	key := "open"
	if history {
		key = "closed"
	}
	orders, e := queryRows(m[key])
	if e != nil {
		// Kraken returns open/closed orders as an object keyed by order ID.
		byID, ok := m[key].(map[string]any)
		if !ok {
			return nil, e
		}
		orders = make([]map[string]any, 0, len(byID))
		for id, raw := range byID {
			row, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if str(row, "id") == "" {
				row["id"] = id
			}
			orders = append(orders, row)
		}
	}
	var out []Order
	for _, r := range orders {
		o := krakenOrder(r)
		if o.ID == "" {
			continue
		}
		// Kraken's closed orders name the pair in descr, and its trade
		// history uses another alias (XXBTZUSD for XBTUSD). Compare them
		// after folding both onto the same name.
		if symbol != "" && !krakenSamePair(o.Symbol, symbol) {
			continue
		}
		out = append(out, o)
	}
	return out, nil
}

func krakenSamePair(a, b string) bool {
	fold := func(s string) string {
		s = strings.ToUpper(s)
		for _, pair := range [][2]string{{"XXBTZ", "XBT"}, {"XETHZ", "ETH"}, {"XBT", "BTC"}, {"ZUSD", "USD"}} {
			s = strings.ReplaceAll(s, pair[0], pair[1])
		}
		return s
	}
	return fold(a) == fold(b)
}

func (c *Client) krakenPlace(ctx context.Context, r OrderRequest) (Order, error) {
	q := values("pair", r.Symbol, "type", r.Side, "ordertype", r.Type, "volume", r.Amount)
	if id := krakenWireClientID(r.ClientID); id != "" {
		q.Set("cl_ord_id", id)
	}
	if r.Type == "limit" {
		q.Set("price", r.Price)
	}
	if r.QuantityUnit == "quote" {
		return Order{}, errors.New("Kraken does not support quote-denominated market buys in this adapter")
	}
	v, e := c.krakenRequest(ctx, "/0/private/AddOrder", q, true)
	if e != nil {
		return Order{}, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return Order{}, &UnknownOutcome{ClientID: r.ClientID}
	}
	ids, _ := m["txid"].([]any)
	id := ""
	if len(ids) > 0 {
		id, _ = ids[0].(string)
	}
	if id == "" {
		return Order{}, &UnknownOutcome{ClientID: r.ClientID}
	}
	return completeOrder(Order{ID: id, ClientID: r.ClientID}, r), nil
}

func (c *Client) krakenCancel(ctx context.Context, o Order) error {
	if o.ID == "" {
		return errors.New("Kraken cancel requires an order ID")
	}
	_, e := c.krakenRequest(ctx, "/0/private/CancelOrder", values("txid", o.ID), true)
	return e
}

func (c *Client) krakenPositions(ctx context.Context, symbol string) ([]Position, error) {
	return []Position{}, nil
}

func (c *Client) krakenLeverages(ctx context.Context, symbol string) ([]LeverageSetting, error) {
	return nil, nil
}

func (c *Client) krakenProtect(ctx context.Context, p Position, stopLoss, takeProfit, id string) (Order, error) {
	return Order{}, errors.New("Kraken exchange-hosted stop loss and take profit are not available in this adapter")
}
