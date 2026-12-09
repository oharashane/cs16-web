package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A darkoak that answers the three museum reads with one record on display and one not.
func fakeDarkoak(t *testing.T) (*httptest.Server, *int) {
	t.Helper()
	calls := 0
	record := func(id int, shown bool) map[string]any {
		return map[string]any{"id": id, "store": "server", "kind": "map", "name": "fy_pool2", "path": "/home/someone/organized/maps/fy_pool2.bsp",
			"family": "arena", "sameAs": "x", "votes": 3, "shown": shown, "bytes": 1000, "sha256": "abc", "selfDescription": "fy_pool2 por mapper@example.com",
			"author": "Mapper (mapper@example.com)", "source": "https://gamebanana.com/x", "license": "", "status": "plays", "note": "", "missing": 1,
			"fatal": false, "updated": "2026-12-01", "tags": []any{"pool", "has:sky", "size:small"}, "said": []any{map[string]any{"by": "friend", "value": "fun"}}}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer dk" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/api/cs16/museum/rooms":
			writeJSON(w, map[string]any{"total": 10, "shown": 1, "rated": 1, "votes": 3, "families": []any{}, "tags": []any{},
				"said": []any{map[string]any{"caller": "friend", "artifact": "fy_pool2"}}})
		case r.URL.Path == "/api/cs16/museum/artifacts":
			if r.URL.Query().Get("shown") != "1" {
				t.Errorf("a guest's list asked for shown=%q", r.URL.Query().Get("shown"))
			}
			writeJSON(w, map[string]any{"total": 2, "page": 1, "size": 200, "items": []any{record(1, true), record(2, false)}})
		case r.URL.Path == "/api/cs16/museum/artifacts/1":
			writeJSON(w, map[string]any{"artifact": record(1, true), "deps": []any{map[string]any{"path": "x"}}, "twins": []any{}, "sameName": []any{},
				"history": []any{map[string]any{"caller": "friend"}}, "mine": 4})
		case r.URL.Path == "/api/cs16/museum/artifacts/2":
			writeJSON(w, map[string]any{"artifact": record(2, false), "deps": []any{}, "twins": []any{}, "sameName": []any{}, "history": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func guestHandler(t *testing.T) (http.Handler, *int) {
	t.Helper()
	srv, calls := fakeDarkoak(t)
	guestAnswers = &guestCache{entries: map[string]guestAnswer{}}
	cfg, _ := testPeople(t)
	cfg.AdminKey, cfg.DarkoakURL, cfg.DarkoakKey = "the-key", srv.URL, "dk"
	cfg.ContentDir, cfg.ClientDir = t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(cfg.ContentDir, "previews"), 0o755)
	os.WriteFile(filepath.Join(cfg.ContentDir, "previews", "1.jpg"), []byte("jpg"), 0o644)
	os.WriteFile(filepath.Join(cfg.ContentDir, "previews", "lobby-recordings.jpg"), []byte("jpg"), 0o644)
	os.WriteFile(filepath.Join(cfg.ClientDir, "favicon.png"), []byte("png"), 0o644)
	os.WriteFile(filepath.Join(cfg.ClientDir, "background.jpg"), []byte("jpg"), 0o644)
	return newHandler(cfg), calls
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
	return rr
}

func TestGuestPagesOpenWithoutTheMemberParts(t *testing.T) {
	h, _ := guestHandler(t)
	for _, path := range []string{"/", "/maps", "/models"} {
		rr := get(h, path)
		body := rr.Body.String()
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, rr.Code)
		}
		for _, banned := range []string{"__ME_JSON__", "/play/tour", "href=\"/play\"", "/recordings", "/story", "/engine", "href=\"/curators\"", "/world", "/cs_museum", "invitation", "<!--member", "guest-->", "family login"} {
			if strings.Contains(body, banned) {
				t.Errorf("%s: a guest's page carries %q", path, banned)
			}
		}
		if !strings.Contains(body, "__GUEST__ = true") {
			t.Errorf("%s: no guest flag", path)
		}
	}
	// the house's people see the page as before, and no guest words
	cfgBody := func(path string) string {
		r := httptest.NewRequest("GET", path, nil)
		r.SetBasicAuth("family", "pw")
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, r)
		return rr.Body.String()
	}
	if b := cfgBody("/"); !strings.Contains(b, "/play/tour/clip.webm") || strings.Contains(b, "guest-->") || strings.Contains(b, "__GUEST__ = true") {
		t.Error("the family's lobby changed")
	}
}

func TestGuestReadsShowOnlyWhatIsOnDisplay(t *testing.T) {
	h, calls := guestHandler(t)
	rr := get(h, "/api/museum/artifacts?kind=map&shown=0&size=9999&page=1&q=secret")
	if rr.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rr.Code, rr.Body.String())
	}
	var list struct{ Items []map[string]any }
	json.Unmarshal(rr.Body.Bytes(), &list)
	if len(list.Items) != 1 {
		t.Fatalf("items %d, want only the one on display", len(list.Items))
	}
	a := list.Items[0]
	for _, k := range []string{"path", "sha256", "sameAs", "status", "missing", "updated"} {
		if _, ok := a[k]; ok {
			t.Errorf("a guest's record carries %s", k)
		}
	}
	if s, _ := json.Marshal(a); strings.Contains(string(s), "@") || strings.Contains(string(s), "friend") || strings.Contains(string(s), "has:") {
		t.Errorf("a guest's record: %s", s)
	}
	if a["selfDescription"] != "fy_pool2 por" || a["author"] != "Mapper" {
		t.Errorf("credit without the address: %q / %q", a["selfDescription"], a["author"])
	}
	// one record: shown → stripped; not shown → 404; not a number → 404
	rr = get(h, "/api/museum/artifacts/1")
	var one map[string]any
	json.Unmarshal(rr.Body.Bytes(), &one)
	if rr.Code != http.StatusOK || len(one["history"].([]any)) != 0 || len(one["deps"].([]any)) != 0 || one["mine"] != nil {
		t.Errorf("record 1: %d %s", rr.Code, rr.Body.String())
	}
	if rr := get(h, "/api/museum/artifacts/2"); rr.Code != http.StatusNotFound {
		t.Errorf("record 2, not on display: %d", rr.Code)
	}
	if rr := get(h, "/api/museum/artifacts/..%2Fjournal"); rr.Code != http.StatusNotFound {
		t.Errorf("a path for an id: %d", rr.Code)
	}
	if rr := get(h, "/api/museum/artifacts?kind=demo"); rr.Code != http.StatusBadRequest {
		t.Errorf("recordings through the list: %d", rr.Code)
	}
	rooms := get(h, "/api/museum/rooms").Body.String()
	if strings.Contains(rooms, "friend") {
		t.Errorf("rooms names who said what: %s", rooms)
	}
	// kept a minute: asking again does not reach darkoak
	before := *calls
	get(h, "/api/museum/rooms")
	get(h, "/api/museum/artifacts/1")
	if *calls != before {
		t.Errorf("darkoak asked again within the minute (%d → %d)", before, *calls)
	}
}

func TestGuestStaysOutOfEverythingElse(t *testing.T) {
	h, _ := guestHandler(t)
	for _, path := range []string{"/play/", "/recordings", "/curators", "/cs_museum", "/world", "/story", "/fly", "/raw/maps/de_dust2.bsp",
		"/content/manifest.json", "/content/previews/lobby-recordings.jpg", "/api/plan?map=x", "/api/demos", "/fetch?url=http://example.com/a", "/people", "/api/me"} {
		if rr := get(h, path); rr.Code != http.StatusUnauthorized && rr.Code != http.StatusNotFound {
			t.Errorf("%s: %d for a guest, want 401 or 404", path, rr.Code)
		}
	}
	for _, path := range []string{"/museum.js", "/museum.css", "/api/previews", "/content/previews/1.jpg", "/favicon.png", "/play/background.jpg", "/robots.txt"} {
		if rr := get(h, path); rr.Code != http.StatusOK {
			t.Errorf("%s: %d for a guest, want 200", path, rr.Code)
		}
	}
	// writes refuse a guest whatever the door
	for _, path := range []string{"/api/museum/artifacts/1/say", "/api/museum/artifacts/1/vote", "/api/museum/play", "/api/museum/curate/import"} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest("POST", path, strings.NewReader(`{"stars":5}`)))
		if rr.Code < 400 {
			t.Errorf("POST %s: %d for a guest", path, rr.Code)
		}
	}
}

func TestWithoutEmails(t *testing.T) {
	for in, want := range map[string]string{
		"fy_pool2 por mapper@example.com":            "fy_pool2 por",
		"Made by Bob (bob@mail.com)":                 "Made by Bob",
		"by Ann, email: ann [at] site [dot] org":     "by Ann,",
		"Made at night.Then more":                    "Made at night.Then more",
		"de_dust2 by Dave Johnston":                  "de_dust2 by Dave Johnston",
		"contact: x (at) y.net":                      "",
		"Meet at the station dot by the clock tower": "Meet at the station dot by the clock tower",
	} {
		if got := withoutEmails(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}
