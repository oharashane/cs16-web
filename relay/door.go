package main

// The museum's public door (roadmap #83): the lobby and the maps and models wings, read-only,
// for anyone. A visitor with no invitation and no login is a guest. A guest gets the same
// pages with the member-only parts taken out, and reads that show only what is on display,
// without anybody's name, the files' paths or the curators' working fields; every other
// address, the game included, stays behind the login. Nothing here writes: every write
// handler refuses a stranger itself.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// isGuest is a request from somebody the house does not know: no invitation, no family
// login, no admin key, on a relay that has keys at all.
func isGuest(cfg Config, r *http.Request) bool {
	if cfg.AdminKey == "" && cfg.Password == "" {
		return false
	}
	return identify(cfg, r) == nil && !familyOrScript(cfg, r)
}

// museumDoor sends the house's own people to member and everyone else to guest.
func museumDoor(cfg Config, member, guest http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if isGuest(cfg, r) {
			guest(w, r)
			return
		}
		member(w, r)
	}
}

var (
	memberOnly = regexp.MustCompile(`(?s)<!--member-->.*?<!--/member-->`)
	guestOnly  = regexp.MustCompile(`(?s)<!--guest\n?(.*?)guest-->`)
)

// guestPage is a wing as a guest sees it: the member-only parts out, the guest's words in,
// and nobody written in as who is here.
func guestPage(page string) http.HandlerFunc {
	html := memberOnly.ReplaceAllString(page, "")
	html = guestOnly.ReplaceAllString(html, "$1")
	html = strings.Replace(html, "<script>const __ME__ = __ME_JSON__;</script>", "<script>const __ME__ = null, __GUEST__ = true;</script>", 1)
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte(html))
	}
}

// memberPage is a wing as the house's people see it: the guest's words, which are comments
// in the file, taken out.
func memberPage(cfg Config, page string) http.HandlerFunc {
	return wingPage(cfg, guestOnly.ReplaceAllString(page, ""))
}

// --- a guest's reads ------------------------------------------------------------------------

// What a guest may see of a record; everything else (path, sha256, sameAs, status, missing,
// updated, who said what, the asker's own stars) is left out.
var guestFields = []string{"id", "store", "kind", "name", "family", "votes", "stars", "rating", "shown", "bytes",
	"selfDescription", "author", "year", "source", "license", "note", "sky", "inRotation", "fatal", "tags"}

// Mappers wrote their addresses into their maps; the museum shows the credit without them.
var (
	emailAddress = regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9\-]+(\.[a-z0-9\-]+)+` +
		`|[a-z0-9._%+\-]+\s*(\(at\)|\[at\]|\{at\})\s*[a-z0-9\-]+((\.|\s*(\(dot\)|\[dot\]|\sdot\s)\s*)[a-z0-9\-]+)+` +
		`|[a-z0-9._%+\-]+\sat\s[a-z0-9\-]+(\s*(\(dot\)|\[dot\]|\sdot\s)\s*[a-z0-9\-]+)+`)
	emailLabel   = regexp.MustCompile(`(?i)\b(e-?mail|contact)(\s*(me|at|to))?\s*[:\-]?\s*([,;.]|$)`)
	emptyBracket = regexp.MustCompile(`\(\s*\)|\[\s*\]|<\s*>`)
	spaces       = regexp.MustCompile(`[ \t]{2,}`)
)

func withoutEmails(s string) string {
	out := emailAddress.ReplaceAllString(s, "")
	if out == s {
		return s
	}
	out = emptyBracket.ReplaceAllString(out, "")
	out = emailLabel.ReplaceAllString(out, "$4")
	out = spaces.ReplaceAllString(out, " ")
	return strings.TrimSpace(out)
}

func guestRecord(in map[string]any) map[string]any {
	out := map[string]any{"said": []any{}}
	for _, k := range guestFields {
		v, ok := in[k]
		if !ok {
			continue
		}
		switch t := v.(type) {
		case string:
			v = withoutEmails(t)
		case []any:
			if k == "tags" {
				tags := []any{}
				for _, tag := range t {
					if s, ok := tag.(string); ok && !strings.HasPrefix(s, "has:") && !strings.HasPrefix(s, "size:") {
						tags = append(tags, withoutEmails(s))
					}
				}
				v = tags
			}
		}
		out[k] = v
	}
	return out
}

// A guest's answers are kept a minute, so a crawler walking the wings does not reach
// darkoak on every request.
type guestCache struct {
	sync.Mutex
	entries map[string]guestAnswer
}

type guestAnswer struct {
	status int
	body   []byte
	until  time.Time
}

var guestAnswers = &guestCache{entries: map[string]guestAnswer{}}

const guestKeep = time.Minute

func (c *guestCache) get(key string) (guestAnswer, bool) {
	c.Lock()
	defer c.Unlock()
	a, ok := c.entries[key]
	if !ok || time.Now().After(a.until) {
		return guestAnswer{}, false
	}
	return a, true
}

func (c *guestCache) put(key string, status int, body []byte) {
	c.Lock()
	defer c.Unlock()
	if len(c.entries) > 2000 {
		c.entries = map[string]guestAnswer{}
	}
	c.entries[key] = guestAnswer{status, body, time.Now().Add(guestKeep)}
}

// darkoakJSON asks darkoak for one read and decodes it; ok is false for anything but a 200.
func darkoakJSON(cfg Config, path string, query url.Values) (any, int, bool) {
	rec := httptest.NewRecorder()
	darkoak(cfg, rec, "GET", path, query, nil)
	if rec.Code != http.StatusOK {
		return nil, rec.Code, false
	}
	var v any
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		return nil, http.StatusBadGateway, false
	}
	return v, http.StatusOK, true
}

// guestRead answers a guest from the cache or from build, with plain words on failure.
func guestRead(w http.ResponseWriter, key string, build func() (any, int)) {
	if a, ok := guestAnswers.get(key); ok {
		writeGuest(w, a.status, a.body)
		return
	}
	v, status := build()
	var body []byte
	if status == http.StatusOK {
		body, _ = json.Marshal(v)
	} else if status == http.StatusNotFound {
		body = []byte("not on display\n")
	} else {
		status, body = http.StatusServiceUnavailable, []byte("the museum's records are not available just now\n")
	}
	guestAnswers.put(key, status, body)
	writeGuest(w, status, body)
}

func writeGuest(w http.ResponseWriter, status int, body []byte) {
	if status == http.StatusOK {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=60")
	} else {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	w.WriteHeader(status)
	w.Write(body)
}

func guestRooms(cfg Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		guestRead(w, "rooms", func() (any, int) {
			v, status, ok := darkoakJSON(cfg, "/rooms", nil)
			if !ok {
				return nil, status
			}
			rooms, _ := v.(map[string]any)
			out := map[string]any{}
			for _, k := range []string{"total", "shown", "rated", "votes", "families", "tags"} {
				if x, ok := rooms[k]; ok {
					out[k] = x
				}
			}
			out["said"] = []any{} // who said what lately: names
			return out, http.StatusOK
		})
	}
}

func guestArtifacts(cfg Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if id := r.PathValue("id"); id != "" {
			if _, err := strconv.ParseInt(id, 10, 64); err != nil {
				http.Error(w, "not on display", http.StatusNotFound)
				return
			}
			guestRead(w, "artifact/"+id, func() (any, int) {
				v, status, ok := darkoakJSON(cfg, "/artifacts/"+id, nil)
				if !ok {
					return nil, status
				}
				d, _ := v.(map[string]any)
				a, _ := d["artifact"].(map[string]any)
				if a == nil || a["shown"] != true {
					return nil, http.StatusNotFound
				}
				return map[string]any{"artifact": guestRecord(a), "deps": []any{}, "twins": []any{}, "sameName": []any{}, "history": []any{}}, http.StatusOK
			})
			return
		}
		// Only what the wings ask for, and only what is on display.
		in := r.URL.Query()
		q := url.Values{"shown": {"1"}}
		if kind := in.Get("kind"); kind == "map" || kind == "model" {
			q.Set("kind", kind)
		} else {
			http.Error(w, "the open wings are the maps and the models", http.StatusBadRequest)
			return
		}
		if sort := in.Get("sort"); sort == "stars" || sort == "recent" || sort == "" {
			q.Set("sort", sort)
		}
		size, _ := strconv.Atoi(in.Get("size"))
		page, _ := strconv.Atoi(in.Get("page"))
		q.Set("size", strconv.Itoa(min(max(size, 1), 200)))
		q.Set("page", strconv.Itoa(min(max(page, 1), 50)))
		guestRead(w, "list?"+q.Encode(), func() (any, int) {
			v, status, ok := darkoakJSON(cfg, "/artifacts", q)
			if !ok {
				return nil, status
			}
			d, _ := v.(map[string]any)
			items := []any{}
			raw, _ := d["items"].([]any)
			for _, it := range raw {
				if a, ok := it.(map[string]any); ok && a["shown"] == true {
					items = append(items, guestRecord(a))
				}
			}
			return map[string]any{"total": d["total"], "page": d["page"], "size": d["size"], "items": items}, http.StatusOK
		})
	}
}

// --- the few files a guest's pages load -------------------------------------------------------

var previewName = regexp.MustCompile(`^([0-9]+(-[0-9]|-plan)?\.(jpg|png)|lobby-(maps|models)\.jpg)$`)

// previewFile serves the museum's pictures (content/previews), for everyone: three aerial
// renders and a floor plan for each map, no players or names in them.
func previewFile(cfg Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("file")
		if !previewName.MatchString(name) {
			if isGuest(cfg, r) {
				http.NotFound(w, r)
				return
			}
			adminOnly(cfg, staticHandler(cfg))(w, r) // the house's people see every picture, as before
			return
		}
		serveIfThere(w, r, filepath.Join(cfg.ContentDir, "previews", name), "public, max-age=3600")
	}
}

// clientFile serves one named file from the built client (the icon, the background).
func clientFile(cfg Config, name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		serveIfThere(w, r, filepath.Join(cfg.ClientDir, name), "public, max-age=86400")
	}
}

func serveIfThere(w http.ResponseWriter, r *http.Request, path, cache string) {
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", cache)
	http.ServeFile(w, r, path)
}

// robots.txt: the open wings may be read; everything else is the house's.
func robotsTxt(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	var b bytes.Buffer
	b.WriteString("User-agent: *\nAllow: /$\nAllow: /maps\nAllow: /models\nAllow: /museum.css\nAllow: /museum.js\nAllow: /content/previews/\nDisallow: /\n")
	w.Write(b.Bytes())
}
