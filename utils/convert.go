package utils

import (
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Conv struct {
	Show   bool
	Result string
	Amt    string
	FromID, ToID string
	Units  []CUnit
}
type CUnit struct{ ID, Label string }
type uref struct{ cat, uid string }

var (
	alias   map[string]uref
	facs    map[string]float64
	catIdx  map[string]int
	ratesMu sync.RWMutex
	rates   map[string]float64
)

func ConvInit() {
	alias = make(map[string]uref, 256)
	facs = make(map[string]float64, 128)
	catIdx = make(map[string]int, len(cats))
	for i, c := range cats {
		catIdx[c.id] = i
		for _, u := range c.units {
			ref := uref{c.id, u.id}
			alias[u.id] = ref
			facs[c.id+":"+u.id] = u.fac
			for _, a := range strings.Fields(u.aka) { alias[a] = ref }
		}
	}
	os.Stderr.WriteString("conv: " + strconv.Itoa(len(alias)) + " aliases loaded\n")
	refreshRates()
	go func() { for range time.Tick(12 * time.Hour) { refreshRates() } }()
}

func refreshRates() {
	req, _ := http.NewRequest("GET", "https://api.frankfurter.app/latest", nil)
	resp, err := client.Do(req)
	if err != nil { os.Stderr.WriteString("rates: " + err.Error() + "\n"); return }
	b := readBody(resp)
	resp.Body.Close()
	var data struct{ Rates map[string]float64 `json:"rates"` }
	if json.Unmarshal(b, &data) != nil || len(data.Rates) == 0 {
		os.Stderr.WriteString("rates: bad response (" + strconv.Itoa(len(b)) + " bytes)\n")
		return
	}
	m := make(map[string]float64, len(data.Rates)+3)
	for k, v := range data.Rates { m[strings.ToLower(k)] = v }
	m["eur"] = 1
	if usd := m["usd"]; usd > 0 { m["aed"] = usd * 3.6725; m["sar"] = usd * 3.75 }
	ratesMu.Lock(); rates = m; ratesMu.Unlock()
	os.Stderr.WriteString("rates: " + strconv.Itoa(len(m)) + " currencies loaded\n")
}

func doConv(amt float64, cat, from, to string) (float64, bool) {
	if cat == "temperature" { return convTemp(amt, from, to), true }
	if cat == "currency" {
		ratesMu.RLock(); rf, ok1 := rates[from]; rt, ok2 := rates[to]; ratesMu.RUnlock()
		if !ok1 || !ok2 || rf == 0 { return 0, false }
		return amt / rf * rt, true
	}
	ff := facs[cat+":"+from]; if ff == 0 { return 0, false }
	return amt / ff * facs[cat+":"+to], true
}

func convTemp(v float64, from, to string) float64 {
	switch from {
	case "f": v = (v - 32) * 5 / 9
	case "k": v -= 273.15
	}
	switch to {
	case "f": return v*9/5 + 32
	case "k": return v + 273.15
	}
	return v
}

func TryConvert(q string) Conv {
	s := strings.ToLower(strings.TrimSpace(q))
	for _, pfx := range []string{"convert ", "how much is ", "what is "} { s = strings.TrimPrefix(s, pfx) }
	idx := strings.LastIndex(s, " to ")
	if idx < 1 { return Conv{} }
	amt, fromStr := parseAmtUnit(s[:idx])
	toStr := strings.ReplaceAll(strings.TrimSpace(s[idx+4:]), " ", "")
	if amt == 0 || fromStr == "" || toStr == "" { return Conv{} }
	fromRef, ok1 := alias[fromStr]; toRef, ok2 := alias[toStr]
	if !ok1 || !ok2 || fromRef.cat != toRef.cat { return Conv{} }
	res, ok := doConv(amt, fromRef.cat, fromRef.uid, toRef.uid)
	if !ok { return Conv{} }
	return buildConv(amt, fromRef, toRef, res)
}

func FormConvert(amtStr, from, to string) Conv {
	amt, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(amtStr), ",", ""), 64)
	if err != nil || amt == 0 { return Conv{} }
	fromRef, ok1 := alias[strings.TrimSpace(from)]; toRef, ok2 := alias[strings.TrimSpace(to)]
	if !ok1 || !ok2 || fromRef.cat != toRef.cat { return Conv{} }
	res, ok := doConv(amt, fromRef.cat, fromRef.uid, toRef.uid)
	if !ok { return Conv{} }
	return buildConv(amt, fromRef, toRef, res)
}

var symMap = [][2]string{{"$", "usd"}, {"\u20ac", "eur"}, {"\u00a3", "gbp"}, {"\u00a5", "jpy"}}

func parseAmtUnit(s string) (float64, string) {
	s = strings.TrimSpace(s)
	sym := ""
	for _, p := range symMap {
		if strings.HasPrefix(s, p[0]) { s, sym = strings.TrimSpace(s[len(p[0]):]), p[1]; break }
	}
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.' || s[i] == ',') { i++ }
	if i == 0 { return 0, "" }
	n, err := strconv.ParseFloat(strings.ReplaceAll(s[:i], ",", ""), 64)
	if err != nil { return 0, "" }
	unit := strings.ReplaceAll(strings.TrimSpace(s[i:]), " ", "")
	if unit == "" { unit = sym }
	return n, unit
}

func buildConv(amt float64, from, to uref, res float64) Conv {
	c := cats[catIdx[from.cat]]
	units := make([]CUnit, len(c.units))
	fl, tl := "", ""
	for i, u := range c.units {
		units[i] = CUnit{u.id, u.label}
		if u.id == from.uid { fl = u.label }
		if u.id == to.uid { tl = u.label }
	}
	return Conv{true, fmtAmt(amt) + " " + fl + " = " + fmtResult(res, from.cat) + " " + tl,
		fmtAmt(amt), from.uid, to.uid, units}
}

func fmtAmt(v float64) string {
	if v == float64(int64(v)) && v < 1e15 { return strconv.FormatInt(int64(v), 10) }
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func fmtResult(v float64, cat string) string {
	if cat == "currency" { return strconv.FormatFloat(v, 'f', 2, 64) }
	if v == float64(int64(v)) && v < 1e15 && v > -1e15 { return strconv.FormatInt(int64(v), 10) }
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(v, 'f', 6, 64), "0"), ".")
}
