package market

import (
	"slices"
	"strings"
	"time"
)

// metals are the precious metals the CFD feeds quote against currencies.
var metals = []string{"XAU", "XAG", "XPT", "XPD"}

// currencies are the currencies the pairs of OANDA's and biquote's feeds are
// quoted in: a six-letter code of two of them is a currency pair, while
// XAUUSD is gold and BCOUSD, XCUUSD and XNGUSD are commodities.
var currencies = map[string]bool{
	"AED": true, "AMD": true, "AOA": true, "ARS": true, "AUD": true, "BDT": true, "BGN": true,
	"BHD": true, "BND": true, "BRL": true, "CAD": true, "CHF": true, "CLP": true, "CNH": true,
	"CNY": true, "COP": true, "CZK": true, "DKK": true, "DZD": true, "EGP": true, "EUR": true,
	"GBP": true, "GEL": true, "GHS": true, "GTQ": true, "HKD": true, "HNL": true, "HRK": true,
	"HUF": true, "IDR": true, "ILS": true, "INR": true, "IQD": true, "ISK": true, "JPY": true,
	"KES": true, "KRW": true, "KWD": true, "KZT": true, "LBP": true, "LKR": true, "MAD": true,
	"MXN": true, "MYR": true, "NGN": true, "NOK": true, "NPR": true, "NZD": true, "PHP": true,
	"PKR": true, "PLN": true, "RON": true, "RUB": true, "SAR": true, "SEK": true, "SGD": true,
	"SYP": true, "THB": true, "TMT": true, "TND": true, "TRY": true, "TWD": true, "UAH": true,
	"USD": true, "UZS": true, "VND": true, "VUV": true, "XOF": true, "ZAR": true,
}

// biquoteIndices are the index CFDs biquote's Broker 1 feed quotes: they keep
// the CME's hours, from 18:00 to 17:00 in New York, as the metals do. The
// feed's US30_X10, US500_X100 and USTEC_X100 are the same indices in other
// contract sizes.
var biquoteIndices = map[string]bool{
	"AUS200": true, "DE30": true, "FR40": true, "HK50": true, "JP225": true,
	"STOXX50": true, "UK100": true, "US30": true, "US500": true, "USTEC": true,
}

// oandaCme are the energy and metal CFDs OANDA quotes on the CME's hours,
// from 18:00 to 17:00 in New York: WTI, natural gas and copper, which OANDA
// takes from COMEX. OANDA has no LME metals.
var oandaCme = map[string]bool{"WTICOUSD": true, "NATGASUSD": true, "XCUUSD": true}

// biquoteCme are biquote's energy CFDs on the CME's hours: WTI and natural
// gas.
var biquoteCme = map[string]bool{"USOIL": true, "XNGUSD": true}

// lmeMetals are biquote's industrial metals: the LME trades them from 01:00
// to 19:00 in London, 18 hours a day.
var lmeMetals = map[string]bool{"XCUUSD": true, "XALUSD": true, "XZNUSD": true, "XPBUSD": true, "XNIUSD": true}

// SpotSession is the session of a market OANDA or biquote quotes as a CFD or
// a pair:
//   - the precious metals, the index CFDs and WTI and natural gas, which keep
//     the CME's hours — from 18:00 in New York to 17:00 the next day, Sunday
//     evening to Friday, where their hourly bars break for an hour; gold's
//     day begins at 18:00 there, 7 in the morning in Shanghai in winter;
//   - Brent (biquote's UKOIL, OANDA's BCO_USD), which trades from 01:00 to
//     22:00 in London, 20:00 to 17:00 in New York, 21 hours a day;
//   - the LME's metals biquote quotes (copper, aluminium, zinc, lead, nickel),
//     from 01:00 to 19:00 in London, 18 hours a day;
//   - the currency pairs, which trade round the clock, their day at the
//     midnight their feed's daily bars open at: London for OANDA's, UTC for
//     biquote's, and biquote's DXY with them.
//
// ok is false for any other market.
func SpotSession(id string) (Instrument, bool) {
	var code string
	oanda := false
	switch {
	case IsOanda(id):
		c, err := oandaCode(id)
		if err != nil {
			return Instrument{}, false
		}
		code, oanda = strings.ReplaceAll(c, "_", ""), true
	case IsBiquote(id):
		c, err := biquoteCode(id)
		if err != nil {
			return Instrument{}, false
		}
		code = c
	default:
		return Instrument{}, false
	}
	if len(code) == 6 && slices.Contains(metals, code[:3]) && currencies[code[3:]] {
		return cmeSpot(id, code), true
	}
	if oanda {
		for base := range oandaIndices {
			if strings.HasPrefix(code, base) && currencies[code[len(base):]] {
				return cmeSpot(id, code), true
			}
		}
		if len(code) == 6 && currencies[code[:3]] && currencies[code[3:]] {
			return Instrument{ID: id, Code: code, Loc: london, Opens: 0, FX: true}, true
		}
		switch {
		case oandaCme[code]:
			return cmeSpot(id, code), true
		case code == "BCOUSD":
			return brentSpot(id, code), true
		}
		return Instrument{}, false
	}
	if biquoteIndex(code) {
		return cmeSpot(id, code), true
	}
	switch {
	case biquoteCme[code]:
		return cmeSpot(id, code), true
	case code == "UKOIL":
		return brentSpot(id, code), true
	case lmeMetals[code]:
		return lmeSpot(id, code), true
	}
	if code == "DXY" || len(code) == 6 && currencies[code[:3]] && currencies[code[3:]] {
		return Instrument{ID: id, Code: code, Loc: time.UTC, Opens: 0, FX: true}, true
	}
	return Instrument{}, false
}

// biquoteIndex is whether code is one of biquote's index CFDs.
func biquoteIndex(code string) bool {
	if biquoteIndices[code] {
		return true
	}
	for name := range biquoteIndices {
		if strings.HasPrefix(code, name+"_") {
			return true
		}
	}
	return false
}

// cmeSpot is a market on the CME's hours: its day opens at 18:00 in New York
// and trades 23 hours.
func cmeSpot(id, code string) Instrument {
	return Instrument{ID: id, Code: code, Opens: hm(18, 0), Spot: 23 * time.Hour}
}

// brentSpot is Brent: its day opens at 01:00 in London, 20:00 in New York,
// and trades 21 hours, to 22:00 in London.
func brentSpot(id, code string) Instrument {
	return Instrument{ID: id, Code: code, Loc: london, Opens: time.Hour, Spot: 21 * time.Hour}
}

// lmeSpot is an LME metal: its day opens at 01:00 in London and trades 18
// hours, to 19:00 there.
func lmeSpot(id, code string) Instrument {
	return Instrument{ID: id, Code: code, Loc: london, Opens: time.Hour, Spot: 18 * time.Hour}
}

// spotDay is how a spot CFD's day is made from its hours: one hourly bar per
// hour its day trades, from its open.
func spotDay(id string) (grouping, bool) {
	in, ok := SpotSession(id)
	if !ok || in.Spot == 0 {
		return grouping{}, false
	}
	return grouping{iv: Interval{1, 'd'}, base: "1h", n: int(in.Spot / time.Hour), loc: in.clock(), session: in.SessionStart}, true
}
