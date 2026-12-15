package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/deriv"
	"candle/lang"
	"candle/market"
	"candle/pine"
)

// A priceAlert watches a market's price cross Price, or an indicator's
// plot or alertcondition fire on its chart. Once, it stops watching when it
// fires; otherwise it fires again on the next crossing a minute or more
// later (or on the next bar for an indicator condition). Note is its
// message, TradingView's {{placeholders}} filled in as it fires; it tells
// on the chart and the desktop unless NoToast or NoDesktop, and POSTs the
// message to Webhook when set. It stops watching at ExpiresAt, Unix ms,
// when set.
type priceAlert struct {
	ID          int64   `json:"id"`
	Symbol      string  `json:"symbol"`
	Interval    string  `json:"interval,omitempty"`
	Price       float64 `json:"price"`
	Cond        string  `json:"cond"` // "cross", "up", "down", "cond", "call"
	IndKind     string  `json:"indKind,omitempty"`
	IndParams   string  `json:"indParams,omitempty"`
	IndSource   string  `json:"indSource,omitempty"`
	IndItem     int     `json:"indItem,omitempty"`
	IndLabel    string  `json:"indLabel,omitempty"`
	Note        string  `json:"note,omitempty"`
	NoToast     bool    `json:"noToast,omitempty"`
	NoDesktop   bool    `json:"noDesktop,omitempty"`
	Webhook     string  `json:"webhook,omitempty"`
	WebhookErr  string  `json:"webhookErr,omitempty"` // why the last POST failed
	ExpiresAt   int64   `json:"expiresAt,omitempty"`
	Once        bool    `json:"once"`
	Active      bool    `json:"active"`
	TriggeredAt int64   `json:"triggeredAt,omitempty"` // Unix ms, the last time it fired
	LastBarT    int64   `json:"lastBarT,omitempty"`
}

func (al priceAlert) expired(now time.Time) bool {
	return al.ExpiresAt > 0 && now.UnixMilli() >= al.ExpiresAt
}

func encodeIndParams(ps []float64) string {
	if len(ps) == 0 {
		return ""
	}
	parts := make([]string, len(ps))
	for i, v := range ps {
		parts[i] = strconv.FormatFloat(v, 'g', -1, 64)
	}
	return strings.Join(parts, ",")
}

func decodeIndParams(s string) []float64 {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]float64, 0, len(parts))
	for _, p := range parts {
		v, err := strconv.ParseFloat(p, 64)
		if err == nil {
			out = append(out, v)
		}
	}
	return out
}

var alertConds = []option{{"cross", "穿过"}, {"up", "上穿"}, {"down", "下穿"}, {"liq", "大额爆仓 ≥"}}

// alertCooldown keeps an alert that fires every time from firing again
// while the price hovers about its level.
const alertCooldown = time.Minute

func (al priceAlert) valid() bool {
	if al.Symbol == "" {
		return false
	}
	if al.IndKind != "" {
		if al.Cond == "cond" || al.Cond == "call" {
			return true
		}
		return !math.IsNaN(al.Price) && !math.IsInf(al.Price, 0) &&
			slices.ContainsFunc(alertConds, func(o option) bool { return o.key == al.Cond })
	}
	return al.Price > 0 && !math.IsInf(al.Price, 0) &&
		slices.ContainsFunc(alertConds, func(o option) bool { return o.key == al.Cond })
}

// crossed is whether the price moving from prev to cur goes through al's
// level the way al watches for.
func (al priceAlert) crossed(prev, cur float64) bool {
	up := prev < al.Price && cur >= al.Price
	down := prev > al.Price && cur <= al.Price
	switch al.Cond {
	case "up":
		return up
	case "down":
		return down
	}
	return up || down
}

func maxAlertID(as []priceAlert) (id int64) {
	for _, al := range as {
		id = max(id, al.ID)
	}
	return id
}

// checkAlerts hears sym's newest price, from its quotes or its live bar,
// and fires the alerts it crossed since the one before. The first price
// heard of a market only sets where it is.
func (a *application) checkAlerts(sym string, price float64) {
	if price <= 0 {
		return
	}
	prev, seen := a.alertPrev[sym]
	a.alertPrev[sym] = price
	if !seen || prev == price {
		return
	}
	now := time.Now()
	fired := a.expireAlerts(now)
	for i := range a.set.Alerts {
		al := &a.set.Alerts[i]
		if !al.Active || al.IndKind != "" || al.Cond == "liq" || al.Symbol != sym || !al.crossed(prev, price) {
			continue
		}
		if !al.Once && al.TriggeredAt > 0 && now.Sub(time.UnixMilli(al.TriggeredAt)) < alertCooldown {
			continue
		}
		al.TriggeredAt = now.UnixMilli()
		if al.Once {
			al.Active = false
		}
		fired = true
		a.fireAlert(*al, price, 0, "", now)
	}
	if fired {
		a.save()
	}
}

// expireAlerts stops the alerts whose time is up, reporting whether any.
func (a *application) expireAlerts(now time.Time) bool {
	changed := false
	for i := range a.set.Alerts {
		if al := &a.set.Alerts[i]; al.Active && al.expired(now) {
			al.Active, changed = false, true
			a.dropIndicatorAlert(al.ID)
		}
	}
	return changed
}

// fireAlert tells that al fired at close on the bar opening at barT (0:
// none known), scriptMsg the script's message for al lacking its own: on
// the chart, on the desktop and to its webhook, as al says.
func (a *application) fireAlert(al priceAlert, close float64, barT int64, scriptMsg string, now time.Time) {
	text := lang.F("警报触发：%s", a.alertText(al))
	msg := a.alertMessage(al, cmp.Or(al.Note, scriptMsg), close, barT, now)
	if !al.NoToast {
		toast := text
		if msg != "" {
			toast += " · " + strings.Join(strings.Fields(msg), " ")
		}
		a.notify(toast, "")
	}
	if !al.NoDesktop {
		body := text
		if msg != "" {
			body += "\n" + msg
		}
		a.notifyDesktop(lang.T("OpenBar 价格警报"), body)
	}
	if al.Webhook != "" {
		id, hook, body, client := al.ID, al.Webhook, cmp.Or(msg, text), a.webhookHTTP
		a.spawn(func() {
			err := postWebhook(client, hook, body)
			a.post(func() { a.webhookSent(id, err) })
		})
	}
}

// alertPlaceholders are what a message may hold, TradingView's, for the
// alerts dialog to list.
const alertPlaceholders = "{{ticker}} {{exchange}} {{close}} {{price}} {{interval}} {{time}} {{timenow}} {{condition}}"

// alertMessage is msg with its placeholders filled in for al firing at
// close on the bar opening at barT: {{price}} is the level al watches, the
// close for a script's condition; {{time}} the bar's time, now's when not
// known; times in UTC.
func (a *application) alertMessage(al priceAlert, msg string, close float64, barT int64, now time.Time) string {
	if !strings.Contains(msg, "{{") {
		return msg
	}
	interval := cmp.Or(al.Interval, a.interval)
	if iv, ok := intervalOf(interval); ok {
		interval = tvPeriod(iv.ms)
	}
	at := now
	if barT > 0 {
		at = time.UnixMilli(barT)
	}
	price := strconv.FormatFloat(al.Price, 'f', -1, 64)
	switch {
	case al.Cond == "cond" || al.Cond == "call":
		price = a.priceText(al.Symbol, close)
	case al.IndKind == "":
		price = a.priceText(al.Symbol, al.Price)
	}
	return strings.NewReplacer(
		"{{ticker}}", a.tickerName(al.Symbol),
		"{{exchange}}", exchangeName(al.Symbol),
		"{{close}}", a.priceText(al.Symbol, close),
		"{{price}}", price,
		"{{interval}}", interval,
		"{{time}}", at.UTC().Format(time.RFC3339),
		"{{timenow}}", now.UTC().Format(time.RFC3339),
		"{{condition}}", a.alertText(al),
	).Replace(msg)
}

// exchangeName is where sym trades: Binance, Bybit, Cboe.
func exchangeName(sym string) string {
	if ex, ok := market.ExchangeOf(sym); ok {
		return ex.Name
	}
	in, _ := market.InstrumentOf(sym)
	return in.Venue
}

// postWebhook POSTs msg to hook, as JSON when it is a JSON object or
// array, as TradingView does, else as plain text.
func postWebhook(c *http.Client, hook, msg string) error {
	ct := "text/plain; charset=utf-8"
	if t := strings.TrimSpace(msg); (strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[")) && json.Valid([]byte(t)) {
		ct = "application/json; charset=utf-8"
	}
	resp, err := c.Post(hook, ct, strings.NewReader(msg))
	if err != nil {
		if ue := (*url.Error)(nil); errors.As(err, &ue) {
			return ue.Err // without the URL, which may hold a token
		}
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return errors.New("HTTP " + resp.Status)
	}
	return nil
}

// webhookSent keeps how alert id's POST went, and says when it failed.
func (a *application) webhookSent(id int64, err error) {
	i := slices.IndexFunc(a.set.Alerts, func(al priceAlert) bool { return al.ID == id })
	if i < 0 {
		return
	}
	why := ""
	if err != nil {
		why = err.Error()
		a.notify(lang.F("警报的 Webhook 没发出去：%s", why), "")
	}
	if a.set.Alerts[i].WebhookErr != why {
		a.set.Alerts[i].WebhookErr = why
		a.save()
	}
}

// alertText is what an alert watches for: BTCUSDT 上穿 85,000.00.
func (a *application) alertText(al priceAlert) string {
	if al.IndKind != "" {
		if al.Cond == "cond" || al.Cond == "call" {
			return fmt.Sprintf("%s · %s", a.alertName(al.Symbol), al.IndLabel)
		}
		valText := strconv.FormatFloat(al.Price, 'f', -1, 64)
		if k, ok := kindOf(al.IndKind); ok {
			valText = a.valueText(k, al.Price)
		}
		return fmt.Sprintf("%s · %s %s %s", a.alertName(al.Symbol), al.IndLabel, lang.T(labelOf(alertConds, al.Cond)), valText)
	}
	return fmt.Sprintf("%s %s %s", a.alertName(al.Symbol), lang.T(labelOf(alertConds, al.Cond)), a.alertLevel(al))
}

// alertLevel is the level a price alert watches: a price, or a large
// liquidation's notional.
func (a *application) alertLevel(al priceAlert) string {
	if al.Cond == "liq" {
		return "$" + formatVolume(al.Price)
	}
	return a.commaPrice(al.Symbol, al.Price)
}

// tickerName is a market as TradingView's {{ticker}} names it: BTCUSDT,
// ETHUSDT.P, NQ.
func (a *application) tickerName(sym string) string {
	base, quote := a.names(sym)
	name := base + quote
	if market.IsPerp(sym) {
		name += ".P"
	}
	return name
}

// alertName is a market as an alert names it: its ticker, and the
// exchange but for Binance.
func (a *application) alertName(sym string) string {
	name := a.tickerName(sym)
	if tag := exchangeTag(sym); tag != "" {
		name += " " + tag
	}
	return name
}

// activeAlertSymbols are the markets an alert watches, once each.
func (a *application) activeAlertSymbols() []string {
	var out []string
	for _, al := range a.set.Alerts {
		if al.Active && !slices.Contains(out, al.Symbol) {
			out = append(out, al.Symbol)
		}
	}
	return out
}

func (a *application) activeAlertCount() (n int) {
	for _, al := range a.set.Alerts {
		if al.Active {
			n++
		}
	}
	return n
}

// changeAlerts changes the alerts with fn and saves them, following the
// prices of the markets they watch now: a market no longer watched by the
// watchlist or an alert is let go, a new one followed.
func (a *application) changeAlerts(fn func(as []priceAlert) []priceAlert) {
	before := a.quotedSymbols()
	a.set.Alerts = fn(slices.Clone(a.set.Alerts))
	a.save()
	if !slices.Equal(before, a.quotedSymbols()) {
		a.watchQuotes()
	}
}

// Edits and imported settings replace the alerts slice. Runtime events
// update it in place and retire one-shot and expired IDs when they fire.
func (a *application) syncIndicatorAlerts() {
	old, current := a.evaluatedAlerts, a.set.Alerts
	if len(old) == len(current) && (len(old) == 0 || &old[0] == &current[0]) {
		return
	}
	a.evaluatedAlerts = current
	if len(a.indAlertSeries) == 0 {
		return
	}
	active := make(map[int64]priceAlert, len(current))
	for _, al := range current {
		if al.Active && al.IndKind != "" {
			active[al.ID] = al
		}
	}
	for _, al := range old {
		if active[al.ID] != al {
			a.dropIndicatorAlert(al.ID)
		}
	}
}

func (a *application) dropIndicatorAlert(id int64) {
	delete(a.indAlertSeries, id)
	delete(a.indAlertPrev, id)
	delete(a.indAlertSeen, id)
}

// addAlert keeps al, watching, and says so.
func (a *application) addAlert(al priceAlert) {
	a.alertID++
	al.ID, al.Active, al.TriggeredAt = a.alertID, true, 0
	if al.IndKind != "" && al.Symbol == a.symbol && (al.Interval == "" || al.Interval == a.interval) && len(a.bars) > 0 {
		a.seedOneIndicatorAlert(&al, a.bars)
	}
	a.changeAlerts(func(as []priceAlert) []priceAlert { return append(as, al) })
	a.notify(lang.F("已添加警报：%s", a.alertText(al)), "")
}

func (a *application) canAlertIndicator(kind *indKind) bool {
	if kind == nil || kind.broken != "" || kind.key == "vpvr" || kind.live != nil {
		return false
	}
	if kind.script != nil && (len(kind.script.Alerts) > 0 || kind.script.HasAlertCall) {
		return true
	}
	return slices.ContainsFunc(kind.plots, func(pl plotDef) bool { return !pl.hidden })
}

func (a *application) evalIndAlertSeries(al *priceAlert, kind *indKind, bars []market.Bar, closed bool) *series {
	a.syncIndicatorAlerts()
	if a.indAlertSeries == nil {
		a.indAlertSeries = map[int64]*series{}
	}
	s := a.indAlertSeries[al.ID]
	var params []float64
	if s == nil {
		params = decodeIndParams(al.IndParams)
		s = &series{}
		a.indAlertSeries[al.ID] = s
	} else {
		params = s.params
	}
	var env pine.Env
	var envKey string
	if kind.script != nil {
		iv, _ := intervalOf(cmp.Or(al.Interval, a.interval))
		env, envKey = a.indEnvFor(al.Symbol, iv.ms, closed)
	}
	s.update(kind, params, al.IndSource, bars, 1, env, envKey, nil)
	return s
}

func (a *application) seedOneIndicatorAlert(al *priceAlert, bars []market.Bar) {
	if len(bars) == 0 {
		return
	}
	kind, ok := kindOf(al.IndKind)
	if !ok || kind.broken != "" {
		return
	}
	if a.indAlertPrev == nil {
		a.indAlertPrev = map[int64]float64{}
	}
	if a.indAlertSeen == nil {
		a.indAlertSeen = map[int64]bool{}
	}
	s := a.evalIndAlertSeries(al, kind, bars, false)
	last := len(bars) - 1
	a.indAlertSeen[al.ID] = true
	if al.Cond != "cond" && al.Cond != "call" {
		a.indAlertPrev[al.ID] = s.at(al.IndItem, last)
	}
}

func (a *application) seedIndicatorAlerts(sym, iv string, bars []market.Bar) {
	for i := range a.set.Alerts {
		al := &a.set.Alerts[i]
		if al.Active && al.IndKind != "" && al.Symbol == sym && (al.Interval == "" || al.Interval == iv) {
			a.seedOneIndicatorAlert(al, bars)
		}
	}
}

func (a *application) checkIndicatorAlerts(sym, iv string, bars []market.Bar, closed bool) {
	if len(bars) == 0 {
		return
	}
	if a.indAlertPrev == nil {
		a.indAlertPrev = map[int64]float64{}
	}
	if a.indAlertSeen == nil {
		a.indAlertSeen = map[int64]bool{}
	}
	last := len(bars) - 1
	barT := bars[last].T
	now := time.Now()
	saved := a.expireAlerts(now)
	for i := range a.set.Alerts {
		al := &a.set.Alerts[i]
		if !al.Active || al.IndKind == "" || al.Symbol != sym || (al.Interval != "" && al.Interval != iv) {
			continue
		}
		kind, ok := kindOf(al.IndKind)
		if !ok || kind.broken != "" {
			continue
		}
		s := a.evalIndAlertSeries(al, kind, bars, closed)
		if !a.indAlertSeen[al.ID] {
			a.indAlertSeen[al.ID] = true
			if al.Cond != "cond" && al.Cond != "call" {
				a.indAlertPrev[al.ID] = s.at(al.IndItem, last)
			}
			continue
		}
		triggered, extraMsg := false, ""
		switch al.Cond {
		case "cond":
			if s.vm != nil && al.IndItem >= 0 && al.IndItem < len(s.vm.AlertVals) && last < len(s.vm.AlertVals[al.IndItem]) {
				if pine.Truth(s.vm.AlertVals[al.IndItem][last]) && al.LastBarT != barT {
					triggered = true
					if kind.script != nil && al.IndItem < len(kind.script.Alerts) {
						extraMsg = kind.script.Alerts[al.IndItem].Message
					}
				}
			}
		case "call":
			if s.vm != nil && len(s.vm.AlertCalls) > 0 {
				ac := s.vm.AlertCalls[len(s.vm.AlertCalls)-1]
				if ac.Bar == last && (!ac.CloseOnly || closed) && al.LastBarT != barT {
					triggered, extraMsg = true, ac.Message
				}
			}
		default:
			cur := s.at(al.IndItem, last)
			prev, hasPrev := a.indAlertPrev[al.ID]
			a.indAlertPrev[al.ID] = cur
			if hasPrev && !math.IsNaN(prev) && !math.IsNaN(cur) && prev != cur && al.crossed(prev, cur) {
				if al.Once || al.TriggeredAt == 0 || now.Sub(time.UnixMilli(al.TriggeredAt)) >= alertCooldown {
					triggered = true
				}
			}
		}
		if !triggered {
			continue
		}
		al.TriggeredAt, al.LastBarT = now.UnixMilli(), barT
		if al.Once {
			al.Active = false
			a.dropIndicatorAlert(al.ID)
		}
		saved = true
		a.fireAlert(*al, bars[last].C, barT, extraMsg, now)
	}
	if saved {
		a.save()
	}
}

// quotedSymbols are the markets whose prices are followed: the watchlist's,
// those an alert watches, and the tabs' — the ones not shown too, whose
// strips keep up with the stream.
func (a *application) quotedSymbols() []string {
	list := a.watchedSymbols()
	for _, s := range append(a.activeAlertSymbols(), a.tabSymbols()...) {
		if !slices.Contains(list, s) {
			list = append(list, s)
		}
	}
	return list
}

// roundPrice is p at sym's step, where known.
func (a *application) roundPrice(sym string, p float64) float64 {
	if tick := a.tick(sym); tick > 0 {
		r := math.Round(p/tick) * tick
		v, _ := strconv.ParseFloat(formatPrice(r, decimals(tick)), 64)
		return v
	}
	return p
}

var (
	bellIcon  = svg("<path d='M4 11.5V7.2a4 4 0 0 1 8 0v4.3l1 1H3z'/><path d='M6.6 14a1.5 1.5 0 0 0 2.8 0'/>")
	alarmIcon = svg("<circle cx='8' cy='8.8' r='5'/><path d='M8 6.3v2.6l1.7 1.1M2.4 3.6l2-1.6M13.6 3.6l-2-1.6'/>")
)

// alertsButton, beside 指标, opens the alerts: a bell and 警报, and the
// number watching.
func (a *application) alertsButton(t *ui.Theme, k palette) {
	pad := float32(10)
	if a.bar.fold >= foldWords {
		pad = 7
	}
	b := ui.Row().Key("alerts").Style(mygostyle.Height(28), mygostyle.Padding(0, pad), mygostyle.Gap(6), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).
		Label(lang.T("警报")).Tooltip(lang.T("价格警报（Alt+A）"))
	switch {
	case a.alertsOpen:
		b.Style(mygostyle.Background(k.chosen))
	default:
		b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	b.Children(func() {
		ui.Icon(alarmIcon).Style(mygostyle.Width(18), mygostyle.Height(18), mygostyle.TextColor(t.Text))
		if a.bar.fold < foldWords {
			fixedText(ui.Span{Text: lang.T("警报"), Style: mygostyle.Of(mygostyle.FontSize(13.5), mygostyle.FontWeight(500), mygostyle.TextColor(t.Text))})
		}
		if n := a.activeAlertCount(); n > 0 {
			pill(strconv.Itoa(n), k.amber, 16)
		}
	})
	b.OnClick(func() {
		a.openAlerts(0)
	})
}

// alertForm is the alerts dialog's form for a new one, or for alert
// editID's, as typed. Its channels stay from one alert to the next.
type alertForm struct {
	symbol, target, cond, price, note string
	repeat                            bool // fires every time, not once
	noToast, noDesktop, hook          bool
	webhook                           string
	expiry                            string // a key of alertExpiries, or "keep" the alert's own
	editID                            int64
	err                               string
	focus                             bool
}

var alertExpiries = []option{{"", "永不过期"}, {"1d", "24 小时后"}, {"7d", "7 天后"}, {"30d", "30 天后"}}

var alertExpiryDays = map[string]int{"1d": 1, "7d": 7, "30d": 30}

// fill puts what f says of every alert into al: its message, how often it
// fires, how it tells and when it expires; or says what is wrong.
func (f *alertForm) fill(al *priceAlert, now time.Time) bool {
	al.Note, al.Once = strings.TrimSpace(f.note), !f.repeat
	al.NoToast, al.NoDesktop = f.noToast, f.noDesktop
	hook := ""
	if f.hook {
		hook = strings.TrimSpace(f.webhook)
		u, err := url.Parse(hook)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			f.err = lang.T("Webhook 地址要是 http:// 或 https:// 开头的网址")
			return false
		}
	}
	if hook != al.Webhook {
		al.Webhook, al.WebhookErr = hook, ""
	}
	if f.expiry != "keep" {
		al.ExpiresAt = 0
		if d := alertExpiryDays[f.expiry]; d > 0 {
			al.ExpiresAt = now.AddDate(0, 0, d).UnixMilli()
		}
	}
	return true
}

// openAlerts opens the alerts, the form for one on the chart's market at
// price, or at its last price for 0.
func (a *application) openAlerts(price float64) {
	defer a.publishUI()
	if price <= 0 && len(a.bars) > 0 {
		price = a.bars[len(a.bars)-1].C
	}
	text := ""
	if price > 0 {
		text = a.priceText(a.symbol, a.roundPrice(a.symbol, price))
	}
	a.alertsOpen = true
	f := a.af
	a.af = alertForm{symbol: a.symbol, target: "price", cond: cmp.Or(f.cond, "cross"), repeat: f.repeat, price: text, focus: true,
		noToast: f.noToast, noDesktop: f.noDesktop, hook: f.hook, webhook: f.webhook}
}

// editAlert opens the alerts with al in the form, to change.
func (a *application) editAlert(al priceAlert) {
	defer a.publishUI()
	f := a.af
	a.af = alertForm{symbol: al.Symbol, target: "price", cond: cmp.Or(al.Cond, "cross"), repeat: !al.Once, note: al.Note,
		noToast: al.NoToast, noDesktop: al.NoDesktop, hook: al.Webhook != "", webhook: cmp.Or(al.Webhook, f.webhook),
		editID: al.ID, focus: true}
	if al.ExpiresAt > 0 {
		a.af.expiry = "keep"
	}
	switch {
	case al.Cond == "liq":
		a.af.target, a.af.price = "liq", strconv.FormatFloat(al.Price, 'f', -1, 64)
	case al.IndKind == "":
		a.af.price = a.priceText(al.Symbol, al.Price)
	case al.Cond != "cond" && al.Cond != "call":
		a.af.price = strconv.FormatFloat(al.Price, 'f', -1, 64)
		if k, ok := kindOf(al.IndKind); ok {
			a.af.price = a.valueText(k, al.Price)
		}
	}
	a.alertsOpen = true
}

// editedAlert is the alert the form changes, if it still is.
func (a *application) editedAlert() (priceAlert, bool) {
	i := slices.IndexFunc(a.set.Alerts, func(al priceAlert) bool { return al.ID == a.af.editID })
	if a.af.editID == 0 || i < 0 {
		return priceAlert{}, false
	}
	return a.set.Alerts[i], true
}

func (a *application) openIndicatorAlert(indID int64) {
	defer a.publishUI()
	a.openAlerts(0)
	prefixCond := fmt.Sprintf("cond:%d:", indID)
	prefixCall := fmt.Sprintf("call:%d", indID)
	prefixPlot := fmt.Sprintf("plot:%d:", indID)
	for _, opt := range a.alertTargets(a.symbol) {
		if strings.HasPrefix(opt.key, prefixCond) || opt.key == prefixCall || strings.HasPrefix(opt.key, prefixPlot) {
			a.pickAlertTarget(opt.key)
			return
		}
	}
}

func (a *application) alertTargets(sym string) []option {
	opts := []option{{"price", lang.T("最新价")}}
	if binancePerp(sym) {
		opts = append(opts, option{"liq", lang.T("大额爆仓")})
	}
	if sym != a.symbol {
		return opts
	}
	for i := range a.indicators {
		ind := &a.indicators[i]
		kind, ok := kindOf(ind.Kind)
		if !ok || kind.broken != "" || kind.key == "vpvr" {
			continue
		}
		if kind.script != nil {
			for j, ac := range kind.script.Alerts {
				opts = append(opts, option{fmt.Sprintf("cond:%d:%d", ind.ID, j), kind.short + " · " + lang.T(ac.Title)})
			}
			if kind.script.HasAlertCall {
				opts = append(opts, option{fmt.Sprintf("call:%d", ind.ID), kind.short + " · " + lang.T("脚本警报")})
			}
		}
		for j, pl := range kind.plots {
			if !pl.hidden {
				opts = append(opts, option{fmt.Sprintf("plot:%d:%d", ind.ID, j), kind.short + " · " + lang.T(pl.name)})
			}
		}
	}
	return opts
}

func (a *application) pickAlertTarget(target string) {
	defer a.publishUI()
	f := &a.af
	f.target, f.err = target, ""
	if target == "liq" {
		f.price = strconv.Itoa(deriv.LargeLiquidation)
		return
	}
	if target == "price" || target == "" {
		f.target = "price"
		if len(a.bars) > 0 {
			p := a.bars[len(a.bars)-1].C
			f.price = a.priceText(f.symbol, a.roundPrice(f.symbol, p))
		}
		return
	}
	kindTag, rest, _ := strings.Cut(target, ":")
	idStr, itemStr, _ := strings.Cut(rest, ":")
	indID, _ := strconv.ParseInt(idIDOrZero(idStr), 10, 64)
	itemIdx, _ := strconv.Atoi(itemStr)
	ind := a.indicatorByID(indID)
	if ind == nil {
		f.target = "price"
		return
	}
	kind, ok := kindOf(ind.Kind)
	if !ok {
		f.target = "price"
		return
	}
	switch kindTag {
	case "cond":
		if kind.script != nil && itemIdx >= 0 && itemIdx < len(kind.script.Alerts) && f.note == "" {
			f.note = kind.script.Alerts[itemIdx].Message
		}
	case "plot":
		s := a.seriesFor(ind)
		if bars, _ := a.displayBars(); len(bars) > 0 {
			if v := s.at(itemIdx, len(bars)-1); !math.IsNaN(v) && !math.IsInf(v, 0) {
				f.price = a.valueText(kind, v)
			}
		}
	}
}

func idIDOrZero(s string) string {
	if s == "" {
		return "0"
	}
	return s
}

// alertsDialog is the alerts: the form for a new one over the list of them.
func (a *application) alertsDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	if !a.alertsOpen {
		return
	}
	size := c.Size()
	f := &a.af
	dialogBase(&a.alertsOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))

		panel.Style(mygostyle.Width(660), mygostyle.Height(func() float32 { return min(720, size.Get().Height-48) })).Style(mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.T("价格警报"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "价格警报", "关闭警报", func() { a.alertsOpen = false; a.publishUI() })
			type formMode struct {
				id             int64
				symbol, target string
			}
			mode := modelValue(a, func() formMode { return formMode{f.editID, f.symbol, f.target} })
			ui.DynamicOn(mode.Get, func(formMode) { a.alertFormView(t, k, f) })
			ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.NoShrink(true), mygostyle.Background(k.line))
			type listState struct {
				first         *priceAlert
				count, active int
				all           bool
				symbol        string
			}
			state := modelValue(a, func() listState {
				var first *priceAlert
				if len(a.set.Alerts) > 0 {
					first = &a.set.Alerts[0]
				}
				return listState{first, len(a.set.Alerts), a.activeAlertCount(), a.set.AlertsEvery, f.symbol}
			})
			ui.DynamicOn(state.Get, func(listState) { a.alertList(t, k, f) })
		})
	}, func() { a.alertsOpen = false; a.publishUI() })
}

// pill is a short text on a tint of its color, h high: a count, a state.
func pill(text string, col mygostyle.Color, h float32) {
	ui.Row().Style(mygostyle.Height(h), mygostyle.Padding(0, h/2-2, 0, h/2-2), mygostyle.Radius(h/2), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Background(col.Alpha(0.14))).Children(func() {
		ui.Text(text).Style(mygostyle.FontSize(11), mygostyle.FontWeight(600), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(col), mygostyle.SingleLine(true))
	})
}

// formLabel is the name before a field of a dialog's form, the names one
// width so the fields line up.
func formLabel(t *ui.Theme, text string) {
	w := float32(32)
	if lang.English() {
		w = 64
	}
	ui.Text(lang.T(text)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Width(w), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
}

func (a *application) alertFormView(t *ui.Theme, k palette, f *alertForm) {
	editing, editingOK := a.editedAlert()
	if f.editID != 0 && !editingOK {
		f.editID = 0
	}
	targets := a.alertTargets(f.symbol)
	if f.target == "" || !slices.ContainsFunc(targets, func(o option) bool { return o.key == f.target }) {
		f.target = "price"
	}
	isCond := strings.HasPrefix(f.target, "cond:") || strings.HasPrefix(f.target, "call:")
	threshold := f.target != "price"
	liq := f.target == "liq"
	if editingOK {
		isCond = editing.Cond == "cond" || editing.Cond == "call"
		threshold = editing.IndKind != "" || editing.Cond == "liq"
		liq = editing.Cond == "liq"
	}
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(4, 20, 16, 20), mygostyle.Gap(10)).Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
			formLabel(t, "品种")
			a.symIcon(f.symbol, 20)
			base, _ := a.names(f.symbol)
			ui.RichText(func() {
				ui.Text(base).Style(mygostyle.FontSize(14), mygostyle.FontWeight(600))
				ui.Text(a.after(f.symbol)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
			}).Style(mygostyle.SingleLine(true), mygostyle.MinWidth(0), mygostyle.Shrink(1))
			ui.Box().Style(mygostyle.Grow(1))
			if editingOK {
				formLabel(t, "监控")
				what := cmp.Or(editing.IndLabel, lang.T("最新价"))
				if liq {
					what = lang.T("大额爆仓")
				}
				ui.Text(what).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true), mygostyle.MinWidth(0), mygostyle.Shrink(1), mygostyle.Width(210))
			} else if len(targets) > 1 {
				formLabel(t, "监控")
				a.dropdown("alert-target", targets, f.target, func(v string) { a.pickAlertTarget(v) }).Style(mygostyle.Width(210), mygostyle.MinWidth(160)).Label(lang.T("监控对象"))
			} else if q, ok := a.quotes[f.symbol]; ok {
				ui.Text(lang.F("现价 %s", a.commaPrice(f.symbol, q.Last))).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
			}
		})
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
			formLabel(t, "条件")
			switch {
			case isCond:
				ui.Text(lang.T("满足警报条件")).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.Text), mygostyle.NoShrink(true))
				ui.Box().Style(mygostyle.Grow(1))
			case liq:
				ui.Text(lang.T("单笔爆仓金额不小于阈值（币安每秒只推一笔）")).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.Text), mygostyle.Shrink(1), mygostyle.MinWidth(0))
				ui.Box().Style(mygostyle.Grow(1))
			default:
				conds := []tradeOption{{"cross", lang.T("穿过")}, {"up", lang.T("上穿")}, {"down", lang.T("下穿")}}
				tradeSegments(t, k, "alert-cond", conds, f.cond, false, func(picked string) {
					f.cond = picked
				})
				ui.Box().Style(mygostyle.Width(8))
			}
			formLabel(t, "触发")
			curMode := "once"
			if f.repeat {
				curMode = "every"
			}
			tradeSegments(t, k, "alert-mode", []tradeOption{{"once", lang.T("仅一次")}, {"every", lang.T("每次")}}, curMode, false, func(picked string) {
				f.repeat = picked == "every"
			})
		})
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
			if !isCond {
				lbl := "价格"
				switch {
				case threshold:
					lbl = "阈值"
				}
				formLabel(t, lbl)

				priceValue := ui.NewSignal(f.price)
				in := ui.TextInput(priceValue).OnChange(func() { f.price = priceValue.Peek() })
				in.Key("alert-price").Style(mygostyle.Width(150), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).Label(lang.T(lbl))
				if f.focus {
					in.Focus()
					f.focus = false
				}
				in.OnSubmit(func() {
					a.submitAlert()
				})
			}
			ui.Box().Style(mygostyle.Grow(1))
			formLabel(t, "过期")
			expiries := alertExpiries
			if f.expiry == "keep" && editingOK {
				expiries = append(slices.Clone(alertExpiries), option{"keep", lang.F("到 %s 为止", a.alertTime(editing.ExpiresAt))})
			}
			a.dropdown("alert-expiry", expiries, f.expiry, func(v string) { f.expiry = v }).Style(mygostyle.Width(180)).Label(lang.T("过期时间"))
		})
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10), mygostyle.Align(mygostyle.Start)).Children(func() {
			ui.Box().Style(mygostyle.Padding(7, 0, 0, 0), mygostyle.NoShrink(true)).Children(func() { formLabel(t, "消息") })
			ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(4)).Children(func() {
				noteValue := ui.NewSignal(f.note)
				msg := ui.TextArea(noteValue).OnChange(func() { f.note = noteValue.Peek() }).
					Placeholder(lang.T("留空则用默认的警报文字")).Key("alert-note").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(56), mygostyle.FontSize(13), mygostyle.Background(k.field)).
					Label(lang.T("消息"))
				if isCond && f.focus {
					msg.Focus()
					f.focus = false
				}
				ui.Text(lang.F("可用占位符：%s", alertPlaceholders)).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.MinWidth(0))
			})
		})
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
			formLabel(t, "通知")

			toastValue := ui.NewSignal(!f.noToast)
			ui.Checkbox(toastValue, lang.T("弹出提示")).OnChange(func() { f.noToast = !toastValue.Peek() }).Key("alert-toast").Style(mygostyle.NoShrink(true))

			desktopValue := ui.NewSignal(!f.noDesktop)
			ui.Checkbox(desktopValue, lang.T("桌面通知")).OnChange(func() { f.noDesktop = !desktopValue.Peek() }).Key("alert-desktop").Style(mygostyle.NoShrink(true))

			hookValue := ui.NewSignal(f.hook)
			ui.Checkbox(hookValue, "Webhook").OnChange(func() { f.hook = hookValue.Peek() }).Key("alert-hook").Style(mygostyle.NoShrink(true))
			ui.Show(hookValue, func() {
				webhookValue := ui.NewSignal(f.webhook)
				ui.TextInput(webhookValue).OnChange(func() { f.webhook = webhookValue.Peek() }).
					Placeholder("https://").Key("alert-webhook").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.Background(k.field)).
					Label(lang.T("Webhook 地址"))
			})
		})
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
			message := modelValue(a, func() string { return f.err })
			ui.Show(func() bool { return message.Get() != "" }, func() {
				ui.Text(message).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.down), mygostyle.SingleLine(true), mygostyle.MinWidth(0), mygostyle.Shrink(1))
			})
			ui.Box().Style(mygostyle.Grow(1))
			if editingOK {
				ui.Button(lang.T("取消编辑")).Key("alert-edit-cancel").OnClick(func() {
					a.openAlerts(0)
				})
				ui.PrimaryButton(lang.T("保存警报")).Key("alert-save").Label(lang.T("保存警报")).OnClick(func() {
					a.submitAlert()
				})
			} else {
				ui.PrimaryButton(lang.T("创建警报")).Key("alert-create").Label(lang.T("创建警报")).OnClick(func() {
					a.submitAlert()
				})
			}
		})
	})
}

// submitAlert keeps the alert the form says, or says what is wrong with it.
func (a *application) submitAlert() {
	defer a.publishUI()
	f := &a.af
	if f.editID != 0 {
		a.saveEditedAlert()
		return
	}
	if f.target == "liq" {
		p, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(f.price), ",", ""), 64)
		if err != nil || p <= 0 || math.IsInf(p, 0) {
			f.err = lang.T("金额要是大于 0 的数字")
			return
		}
		al := priceAlert{Symbol: f.symbol, Price: p, Cond: "liq"}
		if !f.fill(&al, time.Now()) {
			return
		}
		f.err = ""
		a.addAlert(al)
		f.note = ""
		return
	}
	if f.target != "" && f.target != "price" {
		targets := a.alertTargets(f.symbol)
		lbl := labelOf(targets, f.target)
		kindTag, rest, _ := strings.Cut(f.target, ":")
		idStr, itemStr, _ := strings.Cut(rest, ":")
		indID, _ := strconv.ParseInt(idIDOrZero(idStr), 10, 64)
		itemIdx, _ := strconv.Atoi(itemStr)
		ind := a.indicatorByID(indID)
		if ind == nil {
			f.err = lang.T("指标已不在图表上")
			return
		}
		al := priceAlert{
			Symbol: f.symbol, Interval: a.interval,
			IndKind: ind.Kind, IndParams: encodeIndParams(ind.Params), IndSource: ind.Source,
			IndItem: itemIdx, IndLabel: lbl,
		}
		switch kindTag {
		case "cond", "call":
			al.Cond = kindTag
		default:
			p, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(f.price), ",", ""), 64)
			if err != nil || math.IsNaN(p) || math.IsInf(p, 0) {
				f.err = lang.T("请输入有效的数值")
				return
			}
			al.Cond, al.Price = f.cond, p
		}
		if !f.fill(&al, time.Now()) {
			return
		}
		f.err = ""
		a.addAlert(al)
		f.note = ""
		return
	}
	p, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(f.price), ",", ""), 64)
	if err != nil || p <= 0 || math.IsInf(p, 0) {
		f.err = lang.T("价格要是大于 0 的数字")
		return
	}
	al := priceAlert{Symbol: f.symbol, Price: p, Cond: f.cond}
	if !f.fill(&al, time.Now()) {
		return
	}
	f.err = ""
	a.addAlert(al)
	f.note = ""
}

// saveEditedAlert keeps the form's changes to the alert it edits, which
// watches again, or says what is wrong with them.
func (a *application) saveEditedAlert() {
	f := &a.af
	al, ok := a.editedAlert()
	if !ok {
		f.editID = 0
		return
	}
	if al.Cond != "cond" && al.Cond != "call" {
		p, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(f.price), ",", ""), 64)
		switch {
		case al.IndKind == "" && (err != nil || p <= 0 || math.IsInf(p, 0)):
			f.err = lang.T("价格要是大于 0 的数字")
			return
		case err != nil || math.IsNaN(p) || math.IsInf(p, 0):
			f.err = lang.T("请输入有效的数值")
			return
		}
		al.Price = p
		if al.Cond != "liq" {
			al.Cond = f.cond
		}
	}
	now := time.Now()
	if !f.fill(&al, now) {
		return
	}
	if al.expired(now) {
		al.ExpiresAt = 0 // saved past its time: open-ended, as resuming does
	}
	al.Active = true
	a.changeAlerts(func(as []priceAlert) []priceAlert {
		for i := range as {
			if as[i].ID == al.ID {
				as[i] = al
			}
		}
		return as
	})
	a.notify(lang.F("已更新警报：%s", a.alertText(al)), "")
	a.openAlerts(0)
}

// alertList is the alerts kept, the chart's market's or every market's,
// the newest first.
func (a *application) alertList(t *ui.Theme, k palette, f *alertForm) {
	var shown []priceAlert
	for _, al := range slices.Backward(a.set.Alerts) {
		if a.set.AlertsEvery || al.Symbol == f.symbol {
			shown = append(shown, al)
		}
	}
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(44), mygostyle.NoShrink(true), mygostyle.Padding(0, 20), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
		curFilter := "here"
		if a.set.AlertsEvery {
			curFilter = "all"
		}
		tradeSegments(t, k, "alert-filter", []tradeOption{{"here", lang.T("当前品种")}, {"all", lang.T("全部")}}, curFilter, false, func(picked string) {
			a.set.AlertsEvery = picked == "all"
			a.save()
		})
		ui.Box().Style(mygostyle.Grow(1))
		ui.Text(lang.F("%d 个监控中", a.activeAlertCount())).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
	})
	if len(shown) == 0 {
		ui.Text(lang.T("还没有警报。在价格轴上点 ⊕，或在上面填好价格创建一个")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(12, 20))
		return
	}
	ui.ScrollView().Key("alert-rows").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
		for _, al := range shown {
			a.alertRow(t, k, al)
		}
	})
}

// alertRow is an alert in the list: its market, a click on which shows it
// on the chart; what it watches for and its note; its state; and buttons
// pausing or resuming it and deleting it.
func (a *application) alertRow(t *ui.Theme, k palette, al priceAlert) {
	id := strconv.FormatInt(al.ID, 10)
	ui.Row().Key("alert-"+id).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(48), mygostyle.NoShrink(true), mygostyle.Padding(0, 12, 0, 20), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line.Alpha(0.6)), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
		name := ui.Row().Key("alert-sym-"+id).Style(mygostyle.Width(150), mygostyle.NoShrink(true), mygostyle.Height(32), mygostyle.Padding(0, 4, 0, 4), mygostyle.Gap(8), mygostyle.Radius(4), mygostyle.Align(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.F("在图表上显示%s", a.alertName(al.Symbol)))
		name.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
		name.Children(func() {
			a.symIcon(al.Symbol, 18)
			ui.Text(a.alertName(al.Symbol)).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.SingleLine(true), mygostyle.MinWidth(0), mygostyle.Shrink(1))
		})
		name.OnClick(func() {
			sym, iv := al.Symbol, cmp.Or(al.Interval, a.interval)
			a.alertsOpen = false
			if sym != a.symbol || iv != a.interval {
				a.openSynced(sym, iv)
			}
		})
		ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(2)).Children(func() {
			switch {
			case al.IndKind != "" && (al.Cond == "cond" || al.Cond == "call"):
				ui.RichText(func() { ui.Text(al.IndLabel).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600)) }).Style(mygostyle.SingleLine(true))
			case al.IndKind != "":
				valText := strconv.FormatFloat(al.Price, 'f', -1, 64)
				if kind, ok := kindOf(al.IndKind); ok {
					valText = a.valueText(kind, al.Price)
				}
				ui.RichText(func() {
					ui.Text(al.IndLabel+" ").Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
					ui.Text(lang.T(labelOf(alertConds, al.Cond))+" ").Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted))
					ui.Text(valText).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.FontFeatures("tnum"))
				}).Style(mygostyle.SingleLine(true))
			default:
				ui.RichText(func() {
					ui.Text(lang.T(labelOf(alertConds, al.Cond))+" ").Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted))
					ui.Text(a.alertLevel(al)).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.FontFeatures("tnum"))
				}).Style(mygostyle.SingleLine(true))
			}
			sub := lang.T(map[bool]string{true: "仅一次", false: "每次"}[al.Once])
			if al.Interval != "" {
				if iv, ok := intervalOf(al.Interval); ok {
					sub = iv.name() + " · " + sub
				}
			}
			spans := []ui.Span{{Text: sub, Style: mygostyle.Of(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))}}
			if al.WebhookErr != "" {
				spans = append(spans, ui.Span{Text: " · " + lang.F("Webhook 失败：%s", al.WebhookErr), Style: mygostyle.Of(mygostyle.FontSize(11), mygostyle.TextColor(k.down))})
			}
			rest := ""
			if al.ExpiresAt > 0 {
				rest += " · " + lang.F("到 %s 为止", a.alertTime(al.ExpiresAt))
			}
			if al.Webhook != "" && al.WebhookErr == "" {
				rest += " · Webhook"
			}
			if al.Note != "" {
				rest += " · " + strings.Join(strings.Fields(al.Note), " ")
			}
			spans = append(spans, ui.Span{Text: rest, Style: mygostyle.Of(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))})
			ui.Spans(spans).Style(mygostyle.SingleLine(true), mygostyle.MinWidth(0))
		})
		text, col := lang.T("监控中"), k.accent
		expired := al.expired(time.Now())
		switch {
		case !al.Active && al.TriggeredAt > 0 && (al.Once || !expired):
			text, col = lang.F("已触发 %s", a.alertTime(al.TriggeredAt)), k.amber
		case expired:
			text, col = lang.T("已过期"), t.TextMuted
		case !al.Active:
			text, col = lang.T("已暂停"), t.TextMuted
		}
		pill(text, col, 20)
		ui.Button(lang.T("编辑")).Key("alert-edit-" + id).Label(lang.T("编辑这个警报")).OnClick(func() {
			a.editAlert(al)
		})
		pause := map[bool]string{true: "暂停", false: "恢复"}[al.Active]
		ui.Button(lang.T(pause)).Key("alert-toggle-" + id).Label(lang.F("%s这个警报", lang.T(pause))).OnClick(func() {
			a.changeAlerts(func(as []priceAlert) []priceAlert {
				for i := range as {
					if as[i].ID == al.ID {
						as[i].Active = !as[i].Active
						if as[i].Active && as[i].expired(time.Now()) {
							as[i].ExpiresAt = 0 // resumed past its time: open-ended
						}
					}
				}
				return as
			})
		})
		del := ui.ButtonBase().Key("alert-del-"+id).Style(mygostyle.Width(28), mygostyle.Height(28), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).
			Label(lang.T("删除警报")).Tooltip(lang.T("删除警报"))
		del.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
		del.Children(func() {
			ui.Icon(trashIcon).Style(mygostyle.Width(15), mygostyle.Height(15), mygostyle.TextColor(t.TextMuted))
		}).OnClick(func() {
			a.changeAlerts(func(as []priceAlert) []priceAlert {
				return slices.DeleteFunc(as, func(x priceAlert) bool { return x.ID == al.ID })
			})
		})
	})
}

// alertTime is when an alert fired, in the chart's zone: 14:05 today,
// 12-01 14:05 before.
func (a *application) alertTime(ms int64) string {
	loc := a.set.Chart.loc()
	at, now := time.UnixMilli(ms).In(loc), time.Now().In(loc)
	if at.YearDay() == now.YearDay() && at.Year() == now.Year() {
		return clockText(at, a.set.Chart.Clock12)
	}
	return at.Format("01-02 ") + clockText(at, a.set.Chart.Clock12)
}

// plusButton is TradingView's ⊕ by the price axis, at the crosshair's
// price: a menu adding an alert there, or a horizontal line. While its menu
// is open it stays at the price it was opened at.
func (a *application) plusButton(k palette) func(float32, float32, bool) {
	const size = 20
	cl := a.cell
	plot, hover, open := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
	y := ui.NewSignal(float32(0))
	b := ui.ButtonBase().Key("price-plus").Group().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Right(axisW+4), mygostyle.Top(0), ui.LivePose(func() mygostyle.Transform { return mygostyle.Transform{Y: y.Get()} }), mygostyle.Width(size), mygostyle.Height(size), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(size/2), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Background(func() mygostyle.Color {
		if open.Get() {
			return k.label
		}
		return k.bg
	}), mygostyle.Hover(mygostyle.Background(k.label))).Label(lang.T("在这个价格添加警报或水平线")).Tooltip(lang.T("在这个价格添加警报或水平线"))
	b.Hidden(func() bool { return !plot.Get() && !hover.Get() && !open.Get() }).OnHover(func(in bool) {
		hover.Set(in)
		if cl == a.plus.cell {
			a.plus.hovered = in
		}
	})
	b.Children(func() {
		ui.Icon(plusIcon).Style(mygostyle.Width(12), mygostyle.Height(12), mygostyle.TextColor(func() mygostyle.Color {
			if open.Get() {
				return k.onLabel
			}
			return k.text
		}), mygostyle.GroupHover(mygostyle.TextColor(k.onLabel)))
	})
	b.OnClick(func() { open.Set(!open.Peek()) })
	ui.Watch(open.Get, func(on, _ bool) {
		if on || a.plus.cell == cl {
			a.plus.menu = on
		}
	})
	ui.Popover(b, open, func(panel ui.Element) {
		price, sym := a.plus.price, cl.symbol
		ui.Column().Style(mygostyle.Width(240), mygostyle.Padding(4), mygostyle.Gap(2)).Children(func() {
			text := a.commaPrice(sym, price)
			menuItem(k, "plus-alert", alarmIcon, lang.F("在 %s 添加警报", text)).OnClick(func() {
				open.Set(false)
				a.on(cl, func() { a.addAlert(priceAlert{Symbol: sym, Price: price, Cond: "cross", Once: true}) })
			})
			menuItem(k, "plus-hline", hlineIcon, lang.F("在 %s 画水平线", text)).OnClick(func() { open.Set(false); a.on(cl, func() { a.addHLine(price) }) })
		})
	})
	return func(hx, hy float32, over bool) {
		inside := over && hx >= 0 && hx < cl.plotW && hy >= 0 && hy < cl.plotH && cl.shown.hi > cl.shown.lo && (!a.plus.menu || a.plus.cell == cl)
		plot.Set(inside)
		if inside && !hover.Peek() && !open.Peek() {
			a.plus.cell, a.plus.y, a.plus.price = cl, hy, a.roundPrice(cl.symbol, cl.shown.at(hy, cl.axis))
			y.Set(min(max(hy-size/2, 0), cl.plotH-size))
		}
	}
}

// plusState is plusButton's: the chart it is on, where on it, at what
// price, whether the pointer is on it and whether its menu is open.
type plusState struct {
	cell          *cell
	y             float32
	price         float64
	hovered, menu bool
}

var hlineIcon = svg("<path d='M1.5 8h13'/><circle cx='8' cy='8' r='1.6' fill='currentColor'/>")

// menuItem is a row of a popover's menu, an icon and its text; it reports
// a click.
func menuItem(k palette, key string, icon *ui.SVG, text string) ui.Element {
	row := ui.Row().Key(key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.Padding(0, 10), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(text)
	row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	row.Children(func() {
		ui.Icon(icon).Style(mygostyle.Width(16), mygostyle.Height(16), mygostyle.TextColor(k.text))
		ui.Text(text).Style(mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(k.text), mygostyle.SingleLine(true))
	})
	return row
}

// addHLine draws a horizontal line at price on the chart's market, for 撤销
// to take back.
func (a *application) addHLine(price float64) {
	if len(a.bars) == 0 {
		return
	}
	a.remember("")
	d := a.newDrawing("hline", a.newID(), 1)
	d.Pts[0] = point{T: a.bars[len(a.bars)-1].T, P: price}
	a.setDrawings(append(cloneDrawings(a.set.Drawings[a.symbol]), d))
	a.save()
}

// alertLevels are the prices of the chart's market's alerts watching that
// are in sight on plot, y giving their heights: drawChart draws them as
// dashed amber lines across it, labeled on the price axis.
func (a *application) alertLevels(plot ui.Rect, y func(float64) float32) (out []float64) {
	for _, al := range a.set.Alerts {
		if yy := y(al.Price); al.Active && al.IndKind == "" && al.Cond != "liq" && al.Symbol == a.symbol && yy >= plot.Y && yy <= plot.Y+plot.H {
			out = append(out, al.Price)
		}
	}
	return out
}

// alertInk is the text on an alert's amber label: dark, which white on
// the light theme's amber is too faint against (2.2:1).
var alertInk = mygostyle.Hex("#131722")

// alertTag is an alert's label on the price axis at yy: a bell and its
// price, on amber.
func alertTag(p *ui.Painter, x, yy float32, text ui.Span, k palette) {
	p.Fill(ui.Rect{X: x, Y: yy - 10, W: axisW, H: 20}, k.amber, 2)
	p.Icon(bellIcon, ui.Rect{X: x + 5, Y: yy - 6, W: 12, H: 12}, alertInk)
	label(p, x+20, yy, text, alignStart)
}

// microAlert tells of an absorption or iceberg the 吸收与冰山 kind found,
// where its 警报 is on: a toast, and the desktop's notification.
func (a *application) microAlert(sym, text string) {
	text = a.tickerName(sym) + " · " + text
	a.notify(text, "")
	a.notifyDesktop(lang.T("OpenBar 订单流警报"), text)
}
