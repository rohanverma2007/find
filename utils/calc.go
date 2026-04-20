package utils

import (
	"math"
	"strconv"
	"strings"
)

type Calc struct{ Show bool; Result string }

func TryCalc(q string) Calc {
	s := strings.ToLower(strings.TrimSpace(q))
	for _, pfx := range []string{"calculate ", "calc ", "what is ", "what's ", "solve "} {
		s = strings.TrimPrefix(s, pfx)
	}
	s = strings.NewReplacer("**", "^", "\u00d7", "*", "\u00f7", "/").Replace(strings.TrimSpace(s))
	if s == "" { return Calc{} }

	p := &par{s: s}
	v, ok := p.expr()
	p.ws()
	if !ok || p.pos != len(p.s) { return Calc{} }

	r := fmtNum(v)
	if math.IsNaN(v) { r = "undefined" } else if math.IsInf(v, 1) { r = "\u221e" } else if math.IsInf(v, -1) { r = "-\u221e" }
	return Calc{true, "= " + r}
}

type par struct{ s string; pos int }

func (p *par) ws() { for p.pos < len(p.s) && p.s[p.pos] == ' ' { p.pos++ } }
func (p *par) eat(c byte) bool {
	p.ws(); if p.pos < len(p.s) && p.s[p.pos] == c { p.pos++; return true }; return false
}

func (p *par) expr() (float64, bool) {
	l, ok := p.term(); if !ok { return 0, false }
	for { switch {
	case p.eat('+'): r, ok := p.term(); if !ok { return 0, false }; l += r
	case p.eat('-'): r, ok := p.term(); if !ok { return 0, false }; l -= r
	default: return l, true
	}}
}

func (p *par) term() (float64, bool) {
	l, ok := p.power(); if !ok { return 0, false }
	for { switch {
	case p.eat('*'): r, ok := p.power(); if !ok { return 0, false }; l *= r
	case p.eat('/'): r, ok := p.power(); if !ok || r == 0 { return 0, false }; l /= r
	case p.eat('%'): r, ok := p.power(); if !ok || r == 0 { return 0, false }; l = math.Mod(l, r)
	default: return l, true
	}}
}

func (p *par) power() (float64, bool) {
	b, ok := p.unary(); if !ok { return 0, false }
	if !p.eat('^') { return b, true }
	e, ok := p.power(); if !ok { return 0, false }
	return math.Pow(b, e), true
}

func (p *par) unary() (float64, bool) {
	if p.eat('-') { v, ok := p.unary(); return -v, ok }
	if p.eat('+') { return p.unary() }
	return p.primary()
}

func (p *par) primary() (float64, bool) {
	p.ws()
	if p.eat('(') { v, ok := p.expr(); return v, ok && p.eat(')') }
	if fn := p.fname(); fn != "" {
		if !p.eat('(') { return 0, false }
		v, ok := p.expr(); if !ok || !p.eat(')') { return 0, false }
		return evalFn(fn, v)
	}
	if v, ok := p.constant(); ok { return v, true }
	return p.number()
}

var fnNames = []string{"sqrt","cbrt","ln","log2","log10","log","sin","cos","tan","asin","acos","atan","abs","ceil","floor","exp","round"}

func (p *par) fname() string {
	p.ws()
	for _, fn := range fnNames {
		end := p.pos + len(fn)
		if end > len(p.s) || p.s[p.pos:end] != fn { continue }
		if end < len(p.s) && p.s[end] >= 'a' && p.s[end] <= 'z' { continue }
		p.pos = end; return fn
	}
	return ""
}

var pos = func(v float64) bool { return v > 0 }
var unit = func(v float64) bool { return v >= -1 && v <= 1 }
var fnTab = map[string]struct{ f func(float64) float64; ok func(float64) bool }{
	"sqrt": {math.Sqrt, func(v float64) bool { return v >= 0 }},
	"cbrt": {math.Cbrt, nil}, "ln": {math.Log, pos}, "log": {math.Log10, pos},
	"log10": {math.Log10, pos}, "log2": {math.Log2, pos},
	"sin": {math.Sin, nil}, "cos": {math.Cos, nil}, "tan": {math.Tan, nil},
	"asin": {math.Asin, unit}, "acos": {math.Acos, unit}, "atan": {math.Atan, nil},
	"abs": {math.Abs, nil}, "ceil": {math.Ceil, nil}, "floor": {math.Floor, nil},
	"exp": {math.Exp, nil}, "round": {math.Round, nil},
}

func evalFn(name string, v float64) (float64, bool) {
	e := fnTab[name]; if e.ok != nil && !e.ok(v) { return 0, false }; return e.f(v), true
}

func (p *par) constant() (float64, bool) {
	p.ws()
	if p.pos+2 <= len(p.s) && p.s[p.pos:p.pos+2] == "pi" &&
		(p.pos+2 >= len(p.s) || p.s[p.pos+2] < 'a' || p.s[p.pos+2] > 'z') {
		p.pos += 2; return math.Pi, true
	}
	if p.pos < len(p.s) && p.s[p.pos] == 'e' {
		if n := p.pos + 1; n >= len(p.s) || (p.s[n] < '0' || p.s[n] > '9') && (p.s[n] < 'a' || p.s[n] > 'z') && p.s[n] != '.' {
			p.pos++; return math.E, true
		}
	}
	return 0, false
}

func (p *par) number() (float64, bool) {
	p.ws(); start := p.pos
	for p.pos < len(p.s) && (p.s[p.pos] >= '0' && p.s[p.pos] <= '9' || p.s[p.pos] == '.') { p.pos++ }
	if p.pos == start { return 0, false }
	v, err := strconv.ParseFloat(p.s[start:p.pos], 64)
	if err != nil { p.pos = start; return 0, false }
	return v, true
}

func fmtNum(v float64) string {
	if v == float64(int64(v)) && v < 1e15 && v > -1e15 { return strconv.FormatInt(int64(v), 10) }
	s := strings.TrimRight(strings.TrimRight(strconv.FormatFloat(v, 'f', 10, 64), "0"), ".")
	if len(s) > 16 { return strconv.FormatFloat(v, 'g', 10, 64) }
	return s
}
