package utils

import (
	"encoding/json"
	"net/http"
	"strings"
)

type Dict struct {
	Show     bool
	Word, Phonetic string
	Meanings []DictMeaning
}
type DictMeaning struct {
	Speech string
	Defs   []DictDef
}
type DictDef struct {
	Num     int
	Def, Example, Syns string
}

type dictEntry struct {
	Word      string `json:"word"`
	Phonetic  string `json:"phonetic"`
	Phonetics []struct{ Text string } `json:"phonetics"`
	Meanings  []struct {
		PartOfSpeech string `json:"partOfSpeech"`
		Definitions  []struct {
			Definition string   `json:"definition"`
			Example    string   `json:"example"`
			Synonyms   []string `json:"synonyms"`
		} `json:"definitions"`
		Synonyms []string `json:"synonyms"`
	} `json:"meanings"`
}

var dictPrefixes = []string{"define ", "def ", "mean ", "meaning of ", "definition of ",
	"what does ", "what is the definition of ", "what is the meaning of "}
var dictSuffixes = []string{" definition", " meaning", " def", " mean"}

func TryDict(q string) Dict {
	s := strings.ToLower(strings.TrimSpace(q))
	var word string
	for _, sfx := range dictSuffixes {
		if strings.HasSuffix(s, sfx) { word = strings.TrimSuffix(s, sfx); break }
	}
	if word == "" {
		for _, pfx := range dictPrefixes {
			if strings.HasPrefix(s, pfx) { word = strings.TrimPrefix(s, pfx); break }
		}
	}
	word = strings.TrimSuffix(strings.TrimSpace(word), " mean") // "what does X mean"
	if word == "" || len(strings.Fields(word)) > 2 { return Dict{} }

	u := "https://api.dictionaryapi.dev/api/v2/entries/en/" + strings.ReplaceAll(esc(word), "+", "%20")
	req, _ := http.NewRequest("GET", u, nil)
	resp, err := client.Do(req)
	if err != nil { return Dict{} }
	if resp.StatusCode != 200 { resp.Body.Close(); return Dict{} }
	body := readBody(resp)
	resp.Body.Close()

	var entries []dictEntry
	if json.Unmarshal(body, &entries) != nil || len(entries) == 0 { return Dict{} }
	e := entries[0]

	d := Dict{Show: true, Word: e.Word, Phonetic: e.Phonetic}
	if d.Phonetic == "" {
		for _, ph := range e.Phonetics {
			if ph.Text != "" { d.Phonetic = ph.Text; break }
		}
	}

	for _, m := range e.Meanings[:min(3, len(e.Meanings))] {
		dm := DictMeaning{Speech: m.PartOfSpeech}
		for i, def := range m.Definitions[:min(4, len(m.Definitions))] {
			syns := def.Synonyms
			if i == 0 { syns = append(syns, m.Synonyms...) }
			dm.Defs = append(dm.Defs, DictDef{i + 1, def.Definition, def.Example, joinUniq(syns, 6)})
		}
		d.Meanings = append(d.Meanings, dm)
	}
	return d
}

func joinUniq(ss []string, max int) string {
	seen := map[string]bool{}
	var out []string
	for _, s := range ss {
		if s != "" && !seen[s] { seen[s] = true; out = append(out, s); if len(out) >= max { break } }
	}
	return strings.Join(out, ", ")
}
