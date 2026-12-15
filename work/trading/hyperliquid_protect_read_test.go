package trading

import "testing"

// frontendOpenOrders returns resting TP/SL with isTrigger/triggerPx/orderType;
// the adapter must mark them Algo=true with a protective type so
// ReplaceProtection can find and replace them.
func TestHLFrontendOpenOrderIsProtection(t *testing.T) {
	o := hlOrderFromInfo(map[string]any{
		"oid":        9,
		"coin":       "BTC",
		"side":       "S",
		"sz":         "0.01",
		"limitPx":    "55000",
		"orderType":  "Stop Market",
		"isTrigger":  true,
		"triggerPx":  "56000",
		"reduceOnly": true,
	}, false)
	if !o.Algo {
		t.Fatal("trigger order read back with Algo=false")
	}
	if !isProtectionType(o.Type) {
		t.Fatalf("trigger order Type = %q, not a protective type", o.Type)
	}
	if o.TriggerPrice != "56000" || o.StopLoss != "56000" {
		t.Fatalf("trigger fields: TriggerPrice=%q StopLoss=%q", o.TriggerPrice, o.StopLoss)
	}
}

// frontendOpenOrders names a take-profit "Take Profit Market" or "Take Profit
// Limit"; it must not read back as a stop-loss.
func TestHLFrontendOpenOrderTakeProfit(t *testing.T) {
	o := hlOrderFromInfo(map[string]any{
		"oid": 10, "coin": "BTC", "side": "S", "sz": "0.01", "limitPx": "70000",
		"orderType": "Take Profit Market", "isTrigger": true, "triggerPx": "70000", "reduceOnly": true,
	}, false)
	if !o.Algo || o.Type != "take_profit" || o.TakeProfit != "70000" || o.StopLoss != "" {
		t.Fatalf("take-profit read back as %+v", o)
	}
}

// A plain resting limit must not be misidentified as a protection order.
func TestHLFrontendOpenOrderPlainIsNotProtection(t *testing.T) {
	o := hlOrderFromInfo(map[string]any{
		"oid": 8, "coin": "BTC", "side": "B", "sz": "0.01",
		"limitPx": "59000", "orderType": "limit",
		// Hyperliquid includes triggerPx:"0.0" and isTrigger:false on every
		// ordinary resting limit. Neither is a trigger.
		"isTrigger": false, "triggerPx": "0.0",
	}, false)
	if o.Algo || isProtectionType(o.Type) {
		t.Fatalf("plain limit misidentified as protection: %+v", o)
	}
}
