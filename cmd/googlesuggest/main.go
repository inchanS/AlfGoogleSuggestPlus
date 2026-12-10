package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/inchanS/AlfGoogleSuggestPlus/internal/cache"
)

const endpoint = "https://suggestqueries.google.com/complete/search"
const suggestionMaxAge = 3 * time.Minute
const previewMaxAge = 10 * time.Minute
const maxResponse = 1 << 20

var (
	hangulInitials = []rune("ㄱㄲㄴㄷㄸㄹㅁㅂㅃㅅㅆㅇㅈㅉㅊㅋㅌㅍㅎ")
	hangulVowels   = [...]string{"ㅏ", "ㅐ", "ㅑ", "ㅒ", "ㅓ", "ㅔ", "ㅕ", "ㅖ", "ㅗ", "ㅗㅏ", "ㅗㅐ", "ㅗㅣ", "ㅛ", "ㅜ", "ㅜㅓ", "ㅜㅔ", "ㅜㅣ", "ㅠ", "ㅡ", "ㅡㅣ", "ㅣ"}
	hangulFinals   = [...]string{"", "ㄱ", "ㄲ", "ㄱㅅ", "ㄴ", "ㄴㅈ", "ㄴㅎ", "ㄷ", "ㄹ", "ㄹㄱ", "ㄹㅁ", "ㄹㅂ", "ㄹㅅ", "ㄹㅌ", "ㄹㅍ", "ㄹㅎ", "ㅁ", "ㅂ", "ㅂㅅ", "ㅅ", "ㅆ", "ㅇ", "ㅈ", "ㅊ", "ㅋ", "ㅌ", "ㅍ", "ㅎ"}
)

type itemVariables struct {
	Action string `json:"suggest_action"`
}

type item struct {
	Variables    *itemVariables `json:"variables,omitempty"`
	UID          string         `json:"uid"`
	Title        string         `json:"title"`
	Arg          string         `json:"arg"`
	Autocomplete string         `json:"autocomplete"`
	Subtitle     string         `json:"subtitle"`
}

type feedback struct {
	Rerun         float64           `json:"rerun,omitempty"`
	Variables     map[string]string `json:"variables,omitempty"`
	Items         []item            `json:"items"`
	SkipKnowledge bool              `json:"skipknowledge"`
}

func fetch(client *http.Client, endpoint, query string) ([]byte, error) {
	return fetchContext(context.Background(), client, endpoint, query)
}

func fetchContext(ctx context.Context, client *http.Client, endpoint, query string) ([]byte, error) {
	params := url.Values{"output": {"chrome"}, "ie": {"utf8"}, "oe": {"utf8"}, "q": {query}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if len(body) > maxResponse {
		return nil, errors.New("suggestion response too large")
	}
	return body, err
}

type suggestionLoader func(string) ([]byte, error)

func cachedSuggestions(query string) ([]string, time.Time) {
	body, stamp := cache.Read(cache.Key("google", query), previewMaxAge)
	if stamp.IsZero() {
		return nil, stamp
	}
	words, _ := decodeSuggestions(body, query)
	return words, stamp
}

func refreshSuggestions(load suggestionLoader, query string) ([]string, error) {
	body, err := load(query)
	if err != nil {
		return nil, err
	}
	words, err := decodeSuggestions(body, query)
	if err == nil {
		if writeErr := cache.Write(cache.Key("google", query), body); writeErr != nil {
			fmt.Fprintln(os.Stderr, writeErr)
		}
	}
	return words, err
}

func decodeSuggestions(body []byte, query string) ([]string, error) {
	var fields []json.RawMessage
	var words []string
	var echoed string
	if !utf8.Valid(body) || json.Unmarshal(body, &fields) != nil || len(fields) < 2 ||
		json.Unmarshal(fields[0], &echoed) != nil || composeHangul(echoed) != composeHangul(query) ||
		json.Unmarshal(fields[1], &words) != nil || words == nil {
		return nil, errors.New("invalid suggestion response")
	}
	return words, nil
}

// Alfred may pass decomposed modern Hangul while Google's results use
// precomposed syllables. Compose only comparison keys; keep displayed text,
// request parameters and existing cache keys in their original form.
func composeHangul(text string) string {
	var result strings.Builder
	var pending rune
	for _, r := range text {
		switch {
		case pending >= 'ᄀ' && pending <= 'ᄒ' && r >= 'ᅡ' && r <= 'ᅵ':
			pending = '가' + ((pending-'ᄀ')*21+r-'ᅡ')*28
			continue
		case pending >= '가' && pending <= '힣' && (pending-'가')%28 == 0 && r >= 'ᆨ' && r <= 'ᇂ':
			pending += r - 0x11A7
			continue
		}
		if pending != 0 {
			result.WriteRune(pending)
		}
		pending = r
	}
	if pending != 0 {
		result.WriteRune(pending)
	}
	return result.String()
}

// Compare the jamo of the final composing syllable as well as literal prefixes.
// A final consonant can move to the next syllable (e.g. 설 → 서루).
func continuesInput(previous, current string) bool {
	if previous == "" {
		return false
	}
	previous, current = strings.ToLower(composeHangul(previous)), strings.ToLower(composeHangul(current))
	if strings.HasPrefix(current, previous) {
		return true
	}
	last, size := utf8.DecodeLastRuneInString(previous)
	rest, ok := strings.CutPrefix(current, previous[:len(previous)-size])
	if !ok || rest == "" {
		return false
	}
	first, size := utf8.DecodeRuneInString(rest)
	next, _ := utf8.DecodeRuneInString(rest[size:])
	return strings.HasPrefix(hangulKeys(first)+hangulKeys(next), hangulKeys(last))
}

func hangulKeys(r rune) string {
	if r >= 'ᄀ' && r <= 'ᄒ' {
		return string(hangulInitials[r-'ᄀ'])
	}
	if r < '가' || r > '힣' {
		return string(r)
	}
	n := r - '가'
	return string(hangulInitials[n/(21*28)]) + hangulVowels[n/28%21] + hangulFinals[n%28]
}

func search(prefetch func(string), load suggestionLoader, query, pendingQuery, sourceQuery string) feedback {
	out := feedback{Items: []item{}, SkipKnowledge: true}
	if strings.TrimSpace(query) == "" {
		_, _ = load("")
		out.Items = append(out.Items, item{UID: "input", Title: "Google 검색어 입력", Subtitle: "검색어를 입력하세요"})
		return out
	}
	query = strings.TrimLeftFunc(query, unicode.IsSpace)
	direct := strings.TrimSpace(query)
	add := func(uid, word string) {
		out.Items = append(out.Items, item{UID: uid, Title: word, Arg: word, Autocomplete: word, Subtitle: "Google에서 검색"})
	}
	add("direct", direct)
	words, stamp := cachedSuggestions(query)
	listQuery := query
	fresh := words != nil && time.Since(stamp) <= suggestionMaxAge
	if !fresh {
		if pendingQuery != query {
			prefetch(query)
			out.Rerun = 0.1
		} else if updated, err := refreshSuggestions(load, query); err == nil {
			words, fresh = updated, true
		}
	}
	if fresh {
		out.Variables = map[string]string{"suggestion_source": query}
	} else {
		out.Variables = map[string]string{"pending_query": query}
		if pendingQuery == "" {
			pendingQuery = sourceQuery
		}
		if words == nil && sourceQuery != query && sourceQuery != "" && continuesInput(pendingQuery, query) {
			words, _ = cachedSuggestions(sourceQuery)
			listQuery = sourceQuery
		}
		if words != nil {
			out.Variables["suggestion_source"] = listQuery
		}
	}
	seen := map[string]bool{
		"":                       true,
		composeHangul(direct):    true,
		composeHangul(query):     true,
		composeHangul(listQuery): true,
	}
	for _, word := range words {
		key := composeHangul(word)
		if !seen[key] {
			seen[key] = true
			add("suggestion:"+key, word)
		}
	}
	return out
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == "--cache" && os.Args[2] == "prune" {
		cache.Prune()
		return
	}
	if len(os.Args) >= 3 && os.Args[1] == "--session" && os.Args[2] == "serve" {
		initial, ok := parseServeRequest(os.Args[3:])
		if !ok {
			fmt.Fprintln(os.Stderr, "invalid session arguments")
			return
		}
		if err := serveSession(initial); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		return
	}
	current := os.Getenv("alfred_workflow_version")
	if len(os.Args) == 3 && os.Args[1] == "--update" {
		switch os.Args[2] {
		case "check":
			_, err := checkRelease(&http.Client{Timeout: 15 * time.Second})
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
		case "install":
			message, err := install(&http.Client{Timeout: 2 * time.Minute}, current, func(path string) error { return exec.Command("/usr/bin/open", path).Run() })
			if err != nil {
				message = "업데이트 실패 · " + err.Error()
			}
			fmt.Print(message)
		}
		return
	}
	var query string
	if len(os.Args) > 1 {
		query = os.Args[1]
	}
	out := feedback{Items: []item{}, SkipKnowledge: true}
	if strings.TrimSpace(query) == updateCommand {
		out.Items = append(out.Items, item{Variables: &itemVariables{Action: "update"}, UID: updateCommand, Title: "업데이트 확인 및 설치", Arg: updateCommand, Subtitle: "Enter로 최신 GitHub 릴리스를 확인합니다"})
	} else {
		dir := os.Getenv("alfred_workflow_cache")
		auto := dir != "" && current != "" && current != devVersion && os.Getenv("automatic_updates") != "0"
		var tag string
		if auto {
			if os.Getenv("update_checked") == "1" {
				tag = os.Getenv("update_tag")
			} else {
				tag = schedule(dir, startCheck)
			}
		}
		out = search(sessionPrefetch, sessionFetch, query, os.Getenv("pending_query"), os.Getenv("suggestion_source"))
		if auto {
			if out.Variables == nil {
				out.Variables = make(map[string]string, 2)
			}
			out.Variables["update_checked"] = "1"
			if tag != "" {
				out.Variables["update_tag"] = tag
			}
		}
		if newer(tag, current) {
			out.Items = append(out.Items, item{Variables: &itemVariables{Action: "update"}, UID: updateCommand, Title: "AlfGoogleSuggestPlus " + tag + " 업데이트", Arg: updateCommand, Subtitle: "Enter로 내려받고 Alfred에서 설치"})
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		os.Exit(1)
	}
}
