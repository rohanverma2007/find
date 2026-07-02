package main

import (
	_ "embed"
	"encoding/json"
	"find/utils"
	"html"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cacheTTL = 24 * time.Hour
	cacheMax = 5 << 30
)

//go:embed index.html
var indexHTML string

//go:embed favicon.ico
var favicon []byte

type (
	Link    struct{ Title, URL string }
	WebRes  struct{ Title, URL, Desc string; Sub []Link }
	NewsRes struct{ Title, URL, Desc, Date string }
	ImgRes  struct{ Title, URL, Thumb, Dims string }
)

type Page struct {
	Tab, Query, Error          string
	EscQ, EscNPT               template.URL
	Spelling, AnswerTitle      string
	Answer                     template.HTML
	Conv                       utils.Conv
	Calc                       utils.Calc
	Dict                       utils.Dict
	Web                        []WebRes
	News                       []NewsRes
	Images                     []ImgRes
	ImgRows                    [][]ImgRes
	Count                      int
	ShowTabs, ShowNews         bool
	HasPrev, HasNext           bool
	Page, PrevPage, NextPage   int
	PrevNPT, PrevH, NextH     template.URL
}

type apiResp struct {
	Status string    `json:"status"`
	NPT    string    `json:"npt"`
	Web    []apiWeb  `json:"web"`
	News   []apiNews `json:"news"`
	Image  []apiImg  `json:"image"`
	Spell  *apiSpell `json:"spelling"`
	Answer []apiAns  `json:"answer"`
}
type apiWeb struct{ Title, URL, Description string; Sublink []Link }
type apiNews struct{ Title, URL, Description string; Date json.RawMessage }
type apiImg struct{ Title string; Source []struct{ URL string }; Width, Height *int }
type apiSpell struct{ Type, Using, Correction string }
type apiAns struct{ Title string; Description []struct{ Type, Value, URL string } }

var (
	tpl = template.Must(template.New("").Funcs(template.FuncMap{
		"safe": func(s string) template.URL { return template.URL(s) },
	}).Parse(indexHTML))
	homeHTML   []byte
	client     = &http.Client{Timeout: 12 * time.Second, Transport: &http.Transport{
		MaxIdleConns: 64, MaxIdleConnsPerHost: 64, IdleConnTimeout: 90 * time.Second,
	}}
	ramMu      sync.RWMutex
	ram        = map[string]Page{}
	cdir, base string
	backend    string // "4get" or "librey"
)

// --- helpers ---

func env(k, d string) string  { if v := trim(os.Getenv(k)); v != "" { return v }; return d }
func atoi(s string, d int) int { n, e := strconv.Atoi(trim(s)); if e != nil || n < 1 { return d }; return n }
func trim(s string) string    { return strings.TrimSpace(s) }
func esc(s string) string     { return url.QueryEscape(s) }

func fnv64(s string) uint64 {
	h := uint64(14695981039346656037)
	for i := 0; i < len(s); i++ { h ^= uint64(s[i]); h *= 1099511628211 }
	return h
}

func splitHist(h string) []string {
	if trim(h) == "" { return nil }
	var out []string
	for _, p := range strings.Split(h, ",") { if p = trim(p); p != "" { out = append(out, p) } }
	return out
}

// --- cache ---

func ramKey(tab, q, npt string, pg int, h []string) string {
	return tab + "\x00" + q + "\x00" + npt + "\x00" + strconv.Itoa(pg) + "\x00" + strings.Join(h, ",")
}
func ramGet(k string) (Page, bool) { ramMu.RLock(); p, ok := ram[k]; ramMu.RUnlock(); return p, ok }
func ramSet(k string, p Page)      { ramMu.Lock(); if len(ram) > 8192 { clear(ram) }; ram[k] = p; ramMu.Unlock() }

func diskPath(tab, q, npt string) string {
	k := tab + "\n" + strings.ToLower(strings.Join(strings.Fields(q), " ")) + "\n" + npt
	return cdir + "/" + strconv.FormatUint(fnv64(k), 36) + ".bin"
}
func diskGet(tab, q, npt string) ([]byte, bool) {
	p := diskPath(tab, q, npt)
	i, err := os.Stat(p); if err != nil || time.Since(i.ModTime()) > cacheTTL { return nil, false }
	b, err := os.ReadFile(p); if err != nil { return nil, false }
	return b, true
}
func diskSet(tab, q, npt string, b []byte) {
	p := diskPath(tab, q, npt)
	if os.WriteFile(p+".tmp", b, 0o644) == nil { _ = os.Rename(p+".tmp", p) }
}
func pruneDisk() {
	es, _ := os.ReadDir(cdir); var total int64
	for _, e := range es {
		if e.IsDir() { continue }
		i, err := e.Info(); if err != nil { continue }
		if time.Since(i.ModTime()) > cacheTTL { _ = os.Remove(cdir + "/" + e.Name()); continue }
		total += i.Size()
	}
	if total <= cacheMax { return }
	es, _ = os.ReadDir(cdir)
	for _, e := range es {
		if total <= cacheMax { break }
		if e.IsDir() { continue }
		i, _ := e.Info(); if i == nil { continue }
		if os.Remove(cdir+"/"+e.Name()) == nil { total -= i.Size() }
	}
}

// --- API ---

func endpoint(tab string) string {
	switch tab {
	case "images": return "/api/v1/images"
	case "news":   return "/api/v1/news"
	default:       return "/api/v1/web"
	}
}

func spellText(s *apiSpell) string {
	if s == nil { return "" }
	u, c := strings.Trim(trim(s.Using), "\""), strings.Trim(trim(s.Correction), "\"")
	if u == "" || c == "" { return "" }
	switch trim(s.Type) {
	case "including": return "Including results for " + u + ". Did you mean \"" + c + "\"?"
	case "not_many":  return "Not many results for " + c + ". Did you mean \"" + u + "\"?"
	}
	return ""
}

func answerHTML(bs []struct{ Type, Value, URL string }) template.HTML {
	var b strings.Builder
	for _, x := range bs {
		v, u := template.HTMLEscapeString(trim(x.Value)), template.HTMLEscapeString(trim(x.URL))
		switch trim(x.Type) {
		case "text", "italic", "quote", "code", "inline_code", "title":
			if v != "" { if b.Len() > 0 { b.WriteString("<br>") }; b.WriteString(v) }
		case "link":
			if u != "" {
				if b.Len() > 0 { b.WriteString("<br>") }
				if v == "" { v = u }
				b.WriteString(`<a href="` + u + `">` + v + `</a>`)
			}
		}
	}
	return template.HTML(b.String())
}

func fetchParse(tab, q, npt string, p *Page) error {
	var body []byte; cached := false
	if b, ok := diskGet(tab, q, npt); ok {
		body, cached = b, true
	} else {
		qs := "s=" + esc(q); if npt != "" { qs = "npt=" + esc(npt) }
		req, _ := http.NewRequest("GET", base+endpoint(tab)+"?"+qs, nil)
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req); if err != nil { return err }
		body, _ = io.ReadAll(resp.Body); resp.Body.Close()
	}
	var a apiResp
	if err := json.Unmarshal(body, &a); err != nil { return err }
	if a.Status != "" && a.Status != "ok" { p.Error = a.Status; return nil }
	if !cached { diskSet(tab, q, npt, body) }
	if t := trim(a.NPT); t != "" { p.EscNPT = template.URL(esc(t)); p.HasNext = true }

	switch tab {
	case "web":
		p.Spelling = spellText(a.Spell)
		if len(a.Answer) > 0 { p.AnswerTitle = trim(a.Answer[0].Title); p.Answer = answerHTML(a.Answer[0].Description) }
		for _, r := range a.Web {
			t, u, d := trim(r.Title), trim(r.URL), trim(r.Description)
			if t == "" && u == "" && d == "" { continue }
			if t == "" { t = u }
			w := WebRes{Title: t, URL: u, Desc: d}
			for _, sl := range r.Sublink {
				st, su := trim(sl.Title), trim(sl.URL)
				if st != "" && su != "" { w.Sub = append(w.Sub, Link{Title: st, URL: su}) }
			}
			p.Web = append(p.Web, w)
		}
		p.Count = len(p.Web)
	case "news":
		for _, r := range a.News {
			t, u, d := trim(r.Title), trim(r.URL), trim(r.Description)
			if t == "" && u == "" && d == "" { continue }
			if t == "" { t = u }
			p.News = append(p.News, NewsRes{t, u, d, strings.Trim(trim(string(r.Date)), "\"")})
		}
		p.Count = len(p.News)
	case "images":
		for _, r := range a.Image {
			t, u, th := trim(r.Title), "", ""
			if len(r.Source) > 0 { u = trim(r.Source[0].URL); th = trim(r.Source[len(r.Source)-1].URL) }
			if t == "" { t = u }
			if t == "" && u == "" && th == "" { continue }
			dims := ""
			if r.Width != nil && r.Height != nil { dims = strconv.Itoa(*r.Width) + " × " + strconv.Itoa(*r.Height) }
			p.Images = append(p.Images, ImgRes{t, u, th, dims})
		}
		p.Count = len(p.Images)
	}
	return nil
}

// --- librey backend ---

type libItem struct {
	Title, URL, Description string
	Thumbnail, Alt          string
	Special                 *struct{ Response, Source, Image string } `json:"special_response"`
}

// LibreY's api.php returns a plain JSON array, except when PHP string keys
// ("results_source", "error") are mixed in, in which case it becomes an
// object with numeric string keys. Handle both.
func libreyItems(body []byte) ([]libItem, string, error) {
	var arr []libItem
	if json.Unmarshal(body, &arr) == nil { return arr, "", nil }
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil { return nil, "", err }
	if e, ok := obj["error"]; ok {
		var em struct{ Message string }
		_ = json.Unmarshal(e, &em)
		if em.Message == "" { em.Message = "backend error" }
		return nil, em.Message, nil
	}
	var out []libItem
	for i := 0; ; i++ {
		raw, ok := obj[strconv.Itoa(i)]
		if !ok { break }
		var it libItem
		if json.Unmarshal(raw, &it) == nil { out = append(out, it) }
	}
	return out, "", nil
}

func fetchLibrey(tab, q string, pg int, p *Page) error {
	t := "0"
	if tab == "images" { t = "1" }
	ck := "librey" + t
	pgs := strconv.Itoa(pg)
	var body []byte; cached := false
	if b, ok := diskGet(ck, q, pgs); ok {
		body, cached = b, true
	} else {
		req, _ := http.NewRequest("GET", base+"/api.php?q="+esc(q)+"&t="+t+"&p="+strconv.Itoa(pg-1), nil)
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req); if err != nil { return err }
		body, _ = io.ReadAll(resp.Body); resp.Body.Close()
	}
	items, apiErr, err := libreyItems(body)
	if err != nil { return err }
	if apiErr != "" { p.Error = apiErr; return nil }
	if !cached && len(items) > 0 { diskSet(ck, q, pgs, body) }

	un := html.UnescapeString // librey htmlspecialchars()-escapes everything
	for _, it := range items {
		if it.Special != nil {
			r, s := trim(un(it.Special.Response)), trim(it.Special.Source)
			if r != "" {
				var b strings.Builder
				b.WriteString(template.HTMLEscapeString(r))
				if s != "" {
					b.WriteString(`<br><a href="` + template.HTMLEscapeString(s) + `">` + template.HTMLEscapeString(s) + `</a>`)
				}
				p.Answer = template.HTML(b.String())
			}
			continue
		}
		switch tab {
		case "images":
			ti, u, th := trim(un(it.Alt)), trim(un(it.URL)), trim(un(it.Thumbnail))
			if u == "" && th == "" { continue }
			if ti == "" { ti = u }
			p.Images = append(p.Images, ImgRes{Title: ti, URL: u, Thumb: th})
		default:
			ti, u, d := trim(un(it.Title)), trim(un(it.URL)), trim(un(it.Description))
			if ti == "" && u == "" { continue }
			if ti == "" { ti = u }
			p.Web = append(p.Web, WebRes{Title: ti, URL: u, Desc: d})
		}
	}
	if tab == "images" { p.Count = len(p.Images) } else { p.Count = len(p.Web) }
	p.HasNext = p.Count > 0
	return nil
}

func chunkImgs(in []ImgRes, n int) [][]ImgRes {
	var rows [][]ImgRes
	for i := 0; i < len(in); i += n {
		j := i + n; if j > len(in) { j = len(in) }
		rows = append(rows, in[i:j])
	}
	return rows
}

// --- handlers ---

func home(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" { http.NotFound(w, r); return }
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(homeHTML)
}

func search(w http.ResponseWriter, r *http.Request) {
	q := trim(r.URL.Query().Get("q"))
	npt := trim(r.URL.Query().Get("npt"))
	h := splitHist(r.URL.Query().Get("h"))
	tab := trim(r.URL.Query().Get("tab"))
	pg := atoi(r.URL.Query().Get("page"), 1)
	if tab != "images" && tab != "news" { tab = "web" }
	if backend == "librey" && tab == "news" { tab = "web" } // librey has no news

	var conv utils.Conv
	if amtStr := r.URL.Query().Get("amt"); amtStr != "" {
		conv = utils.FormConvert(amtStr, r.URL.Query().Get("cfrom"), r.URL.Query().Get("cto"))
		if conv.Show { q = amtStr + " " + r.URL.Query().Get("cfrom") + " to " + r.URL.Query().Get("cto") }
	}
	if !conv.Show && q != "" { conv = utils.TryConvert(q) }
	var calc utils.Calc
	if !conv.Show && q != "" { calc = utils.TryCalc(q) }
	var dict utils.Dict
	if !conv.Show && !calc.Show && q != "" { dict = utils.TryDict(q) }
	if q == "" && npt == "" { http.Redirect(w, r, "/", http.StatusFound); return }

	p := Page{
		Tab: tab, Query: q,
		EscQ: template.URL(esc(q)), EscNPT: template.URL(esc(npt)),
		ShowTabs: true, ShowNews: backend != "librey",
		Page: pg, PrevPage: pg - 1, NextPage: pg + 1, HasPrev: pg > 1,
		Conv: conv, Calc: calc, Dict: dict,
	}
	if p.HasPrev && len(h) > 0 {
		p.PrevNPT = template.URL(esc(h[len(h)-1]))
		if len(h) > 1 { p.PrevH = template.URL(esc(strings.Join(h[:len(h)-1], ","))) }
	}

	rk := ramKey(tab, q, npt, pg, h)
	if c, ok := ramGet(rk); ok {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "private, max-age=60")
		_ = tpl.ExecuteTemplate(w, "head", c); _ = tpl.ExecuteTemplate(w, "tail", c)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=60")
	_ = tpl.ExecuteTemplate(w, "head", p)
	if f, ok := w.(http.Flusher); ok { f.Flush() }

	var ferr error
	if backend == "librey" { ferr = fetchLibrey(tab, q, pg, &p) } else { ferr = fetchParse(tab, q, npt, &p) }
	if ferr != nil { p.Error = ferr.Error() }
	p.ImgRows = chunkImgs(p.Images, 4)
	if p.HasNext {
		nh := append(append([]string{}, h...), npt); if npt == "" { nh = h }
		p.NextH = template.URL(esc(strings.Join(nh, ",")))
	}
	_ = tpl.ExecuteTemplate(w, "tail", p)
	if p.Error == "" { ramSet(rk, p) }
}

func main() {
	cdir = env("CACHE_DIR", "/cache")
	backend = env("BACKEND", "4get") // "4get" or "librey"
	def := "http://10.88.0.134"
	if backend == "librey" { def = "http://127.0.0.1:8080" }
	base = strings.TrimRight(env("BACKEND_URL", env("FOURGET_URL", def)), "/")
	_ = os.MkdirAll(cdir, 0o755)
	utils.ConvInit()

	var b strings.Builder
	_ = tpl.ExecuteTemplate(&b, "head", Page{Tab: "web", ShowNews: backend != "librey"})
	_ = tpl.ExecuteTemplate(&b, "tail", Page{Tab: "web"})
	homeHTML = []byte(b.String())

	go func() { for range time.Tick(5 * time.Minute) { pruneDisk() } }()
	go func() { for range time.Tick(30 * time.Minute) { ramMu.Lock(); clear(ram); ramMu.Unlock() } }()

	port := env("PORT", "11081")

	http.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/x-icon")
		w.Write(favicon)
	})

	http.HandleFunc("/", home)
	http.HandleFunc("/search", search)
	os.Stderr.WriteString(":" + port + " cache=" + cdir + "\n")
	if err := http.ListenAndServe(":"+port, nil); err != nil { os.Stderr.WriteString(err.Error() + "\n"); os.Exit(1) }
}
