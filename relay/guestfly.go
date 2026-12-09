package main

// A guest's 3D views (2026-12-09, at the owner's word): the fly-through of a map on display
// and the turning model of a model on display, for anyone. The member fly-through reads the
// map and every wad it names (Valve's halflife.wad alone is 38 MB); a guest's reads a copy of
// the map with exactly the textures it uses written into it ("trimmed textures", his choice),
// a few MB, so a visitor's first look costs the house little upload and sends out far less of
// Valve's files. Only records with shown=1 are served; the file is always found through the
// record, never through the request. Built copies are kept on disk (content/fly, ignored by
// git) and every file is marked cacheable.

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// flyBuilder is the version of the trimming below; raising it rebuilds every copy.
const flyBuilder = 1

// --- the record behind a guest's file ---------------------------------------------------------

type shownRecord struct {
	ID    int64
	Kind  string
	Store string
	Name  string
	Path  string
}

type recordCache struct {
	sync.Mutex
	entries map[int64]recordAnswer
}

type recordAnswer struct {
	rec   *shownRecord
	until time.Time
}

var shownRecords = &recordCache{entries: map[int64]recordAnswer{}}

// shownRecordOf is the record with this id if it is on display, from darkoak (kept a minute,
// like a guest's other reads); nil for anything not on display or not there.
func shownRecordOf(cfg Config, idText string) *shownRecord {
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || id <= 0 {
		return nil
	}
	shownRecords.Lock()
	if a, ok := shownRecords.entries[id]; ok && time.Now().Before(a.until) {
		shownRecords.Unlock()
		return a.rec
	}
	shownRecords.Unlock()
	var rec *shownRecord
	if v, _, ok := darkoakJSON(cfg, "/artifacts/"+strconv.FormatInt(id, 10), nil); ok {
		d, _ := v.(map[string]any)
		if a, _ := d["artifact"].(map[string]any); a != nil && a["shown"] == true {
			s := func(k string) string { t, _ := a[k].(string); return t }
			rec = &shownRecord{ID: id, Kind: s("kind"), Store: s("store"), Name: s("name"), Path: s("path")}
		}
	}
	shownRecords.Lock()
	if len(shownRecords.entries) > 2000 {
		shownRecords.entries = map[int64]recordAnswer{}
	}
	shownRecords.entries[id] = recordAnswer{rec, time.Now().Add(guestKeep)}
	shownRecords.Unlock()
	return rec
}

// fileOf is where a record's file is on disk: the server's content for store "server", the
// scanned drive for store "drive"; "" when it is not there.
func fileOf(cfg Config, rec *shownRecord) string {
	var p string
	switch rec.Store {
	case "server":
		rel := rec.Path
		if rec.Kind == "map" {
			rel = "maps/" + rec.Name + ".bsp"
		}
		if rel == "" || strings.HasPrefix(rel, "/") {
			return ""
		}
		p = rawFile(cfg, rel)
	case "drive":
		if cfg.DriveDir == "" || rec.Path == "" {
			return ""
		}
		rel := rec.Path
		if strings.HasPrefix(rel, "/") {
			i := strings.Index(rel, "/organized/")
			if i < 0 {
				return ""
			}
			rel = rel[i+len("/organized/"):]
		} else {
			rel = "content/" + rel
		}
		p = foldedUnder(cfg.DriveDir, rel)
	}
	if p == "" {
		return ""
	}
	if info, err := os.Stat(p); err != nil || info.IsDir() {
		return ""
	}
	return p
}

// --- trimming a map: its textures written into it ---------------------------------------------

const (
	lumpEntities = 0
	lumpTextures = 2
	bspLumps     = 15
	bspVersion   = 30
)

type flyStats struct {
	Textures, Embedded, FromWads, Missing int
	Wads                                  []string
}

var flyWadKey = regexp.MustCompile(`"wad"\s*"([^"]*)"`)
var flySkyKey = regexp.MustCompile(`"skyname"\s*"([^"]*)"`)

// wadLumps is a WAD3's miptex lumps by lower-cased name.
func wadLumps(file string) (map[string][]byte, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if len(b) < 12 || string(b[:4]) != "WAD3" && string(b[:4]) != "WAD2" {
		return nil, errors.New("not a wad")
	}
	n := int(int32(binary.LittleEndian.Uint32(b[4:])))
	dir := int(int32(binary.LittleEndian.Uint32(b[8:])))
	out := map[string][]byte{}
	for i := 0; i < n; i++ {
		o := dir + i*32
		if o < 0 || o+32 > len(b) {
			break
		}
		pos := int(int32(binary.LittleEndian.Uint32(b[o:])))
		disk := int(int32(binary.LittleEndian.Uint32(b[o+4:])))
		kind, comp := b[o+12], b[o+13]
		if kind != 0x43 || comp != 0 || pos < 0 || disk < 40 || pos+disk > len(b) {
			continue
		}
		name := strings.ToLower(cString(b[o+16 : o+32]))
		if _, seen := out[name]; !seen {
			out[name] = b[pos : pos+disk]
		}
	}
	return out, nil
}

func cString(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

// miptexSize is the length of an embedded miptex of this size: header, four mips, palette.
func miptexSize(w, h int) int { return 40 + w*h + w*h/4 + w*h/16 + w*h/64 + 2 + 768 + 2 }

// trimBSP is the map with every texture it takes from a wad written into it and its wad key
// removed. findWad resolves a wad's file name to a file ("" when nobody has it).
func trimBSP(src []byte, findWad func(name string) string) ([]byte, flyStats, error) {
	var st flyStats
	if len(src) < 4+bspLumps*8 || binary.LittleEndian.Uint32(src) != bspVersion {
		return nil, st, errors.New("not a GoldSrc map (BSP version 30)")
	}
	type lump struct{ off, n int }
	var lumps [bspLumps]lump
	for i := range lumps {
		o := 4 + i*8
		lumps[i] = lump{int(int32(binary.LittleEndian.Uint32(src[o:]))), int(int32(binary.LittleEndian.Uint32(src[o+4:])))}
		if lumps[i].off < 0 || lumps[i].n < 0 || lumps[i].off+lumps[i].n > len(src) {
			return nil, st, fmt.Errorf("lump %d is outside the file", i)
		}
	}
	body := func(i int) []byte { return src[lumps[i].off : lumps[i].off+lumps[i].n] }

	// The wads the map names, in its order (a later wad never overrides an earlier one).
	ents := body(lumpEntities)
	var wads []map[string][]byte
	if m := flyWadKey.FindSubmatch(ents); m != nil {
		for _, w := range strings.Split(string(m[1]), ";") {
			w = strings.TrimSpace(strings.ReplaceAll(w, "\\", "/"))
			if w == "" {
				continue
			}
			base := path.Base(w)
			if file := findWad(base); file != "" {
				if l, err := wadLumps(file); err == nil {
					wads = append(wads, l)
					st.Wads = append(st.Wads, base)
				}
			}
		}
	}
	newEnts := flyWadKey.ReplaceAll(ents, nil)

	// The texture lump: a count, offsets, then each miptex.
	tex := body(lumpTextures)
	if len(tex) < 4 {
		return nil, st, errors.New("no texture lump")
	}
	count := int(int32(binary.LittleEndian.Uint32(tex)))
	if count < 0 || 4+count*4 > len(tex) {
		return nil, st, errors.New("a texture count past the lump")
	}
	st.Textures = count
	offs := make([]int, count)
	for i := range offs {
		offs[i] = int(int32(binary.LittleEndian.Uint32(tex[4+i*4:])))
	}
	var out bytes.Buffer
	header := make([]byte, 4+count*4)
	binary.LittleEndian.PutUint32(header, uint32(count))
	out.Write(header)
	for i, o := range offs {
		if o < 0 || o+40 > len(tex) {
			binary.LittleEndian.PutUint32(out.Bytes()[4+i*4:], 0xFFFFFFFF)
			continue
		}
		for out.Len()%4 != 0 {
			out.WriteByte(0)
		}
		binary.LittleEndian.PutUint32(out.Bytes()[4+i*4:], uint32(out.Len()))
		mt := tex[o : o+40]
		name := cString(mt[:16])
		w, h := int(binary.LittleEndian.Uint32(mt[16:])), int(binary.LittleEndian.Uint32(mt[20:]))
		if binary.LittleEndian.Uint32(mt[24:]) != 0 {
			// Already in the map: copied as it is.
			size := miptexSize(w, h)
			if w <= 0 || h <= 0 || w > 4096 || h > 4096 || o+size > len(tex) {
				size = min(len(tex)-o, max(40, size))
			}
			out.Write(tex[o : o+size])
			st.Embedded++
			continue
		}
		var data []byte
		for _, l := range wads {
			if d, ok := l[strings.ToLower(name)]; ok {
				data = d
				break
			}
		}
		if data == nil || len(data) < 40 || binary.LittleEndian.Uint32(data[24:]) == 0 {
			out.Write(mt) // no data anywhere: the name stays, the viewer draws its placeholder
			st.Missing++
			continue
		}
		start := out.Len()
		out.Write(data)
		copy(out.Bytes()[start:start+16], mt[:16]) // the map's own spelling of the name
		st.FromWads++
	}
	newTex := out.Bytes()

	// The file again: the header, then every lump in its order, each on a 4-byte boundary.
	var f bytes.Buffer
	f.Write(make([]byte, 4+bspLumps*8))
	binary.LittleEndian.PutUint32(f.Bytes(), bspVersion)
	for i := 0; i < bspLumps; i++ {
		for f.Len()%4 != 0 {
			f.WriteByte(0)
		}
		b := body(i)
		switch i {
		case lumpEntities:
			b = newEnts
		case lumpTextures:
			b = newTex
		}
		binary.LittleEndian.PutUint32(f.Bytes()[4+i*8:], uint32(f.Len()))
		binary.LittleEndian.PutUint32(f.Bytes()[8+i*8:], uint32(len(b)))
		f.Write(b)
	}
	return f.Bytes(), st, nil
}

// findWadFor resolves a wad the way the game's downloads do: the server's content, then the
// drive's merged install, then the drive's own wad folder; ignoring letter case.
func findWadFor(cfg Config) func(string) string {
	return func(name string) string {
		if name == "" || strings.ContainsAny(name, "/\\") {
			return ""
		}
		if p := rawFile(cfg, name); p != "" {
			if info, err := os.Stat(p); err == nil && !info.IsDir() {
				return p
			}
		}
		if cfg.DriveDir != "" {
			if p := foldedUnder(cfg.DriveDir, "content/wad/"+name); p != "" {
				return p
			}
		}
		return ""
	}
}

var flyBuild sync.Mutex // one build at a time

// trimmedMap is the built copy of a map, built now if it is not on disk yet.
func trimmedMap(cfg Config, src string) (string, error) {
	info, err := os.Stat(src)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d|%s|%d|%d", flyBuilder, src, info.Size(), info.ModTime().UnixNano())))
	dir := filepath.Join(cfg.ContentDir, "fly")
	dest := filepath.Join(dir, strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))+"-"+hex.EncodeToString(sum[:6])+".bsp")
	if _, err := os.Stat(dest); err == nil {
		return dest, nil
	}
	flyBuild.Lock()
	defer flyBuild.Unlock()
	if _, err := os.Stat(dest); err == nil {
		return dest, nil
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	out, st, err := trimBSP(b, findWadFor(cfg))
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp := dest + ".tmp"
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dest); err != nil {
		return "", err
	}
	fmt.Printf("fly: %s trimmed, %d textures (%d in the map, %d from %v, %d missing), %d -> %d bytes\n",
		filepath.Base(src), st.Textures, st.Embedded, st.FromWads, st.Wads, st.Missing, len(b), len(out))
	return dest, nil
}

// --- the routes ---------------------------------------------------------------------------------

const guestFileCache = "public, max-age=86400"

// guestFlyPage is the fly-through page for a map on display, reading only the trimmed copy.
func guestFlyPage(cfg Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rec := shownRecordOf(cfg, r.URL.Query().Get("id"))
		if rec == nil || rec.Kind != "map" {
			http.Error(w, "not on display", http.StatusNotFound)
			return
		}
		id := strconv.FormatInt(rec.ID, 10)
		// hlviewer reads its paths against the page's own address (/guest/fly), so they are
		// written relative to /guest/.
		writeGuestFlyPage(w, r, rec.Name, "fly", id, "fly/"+id+"/sky",
			"drag to look, WASD to move. Drawn in your browser from the map and its own textures by hlviewer.js, no engine, so there are no models in it.")
	}
}

// guestFlyFile is the trimmed map (/guest/fly/{id}.bsp).
func guestFlyFile(cfg Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		file := r.PathValue("file")
		if !strings.HasSuffix(file, ".bsp") {
			http.NotFound(w, r)
			return
		}
		rec := shownRecordOf(cfg, strings.TrimSuffix(file, ".bsp"))
		if rec == nil || rec.Kind != "map" {
			http.Error(w, "not on display", http.StatusNotFound)
			return
		}
		src := fileOf(cfg, rec)
		if src == "" {
			http.NotFound(w, r)
			return
		}
		built, err := trimmedMap(cfg, src)
		if err != nil {
			http.Error(w, "this map could not be read", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		serveIfThere(w, r, built, guestFileCache)
	}
}

var skySide = regexp.MustCompile(`(?i)^([a-z0-9_\-]+)(up|dn|lf|rt|ft|bk)\.(tga|bmp)$`)

// guestSkyFile is one of the six sky pictures the map names (/guest/fly/{id}/sky/{file}).
func guestSkyFile(cfg Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rec := shownRecordOf(cfg, r.PathValue("id"))
		file := r.PathValue("file")
		m := skySide.FindStringSubmatch(file)
		if rec == nil || rec.Kind != "map" || m == nil {
			http.NotFound(w, r)
			return
		}
		src := fileOf(cfg, rec)
		if src == "" || !strings.EqualFold(m[1], skyOf(src)) {
			http.NotFound(w, r)
			return
		}
		p := rawFile(cfg, "gfx/env/"+file)
		if p == "" && cfg.DriveDir != "" {
			p = foldedUnder(cfg.DriveDir, "content/gfx/env/"+file)
		}
		if p == "" {
			http.NotFound(w, r)
			return
		}
		serveIfThere(w, r, p, guestFileCache)
	}
}

// skyOf is the sky the map names in its worldspawn, read from the head of the file.
func skyOf(bsp string) string {
	f, err := os.Open(bsp)
	if err != nil {
		return ""
	}
	defer f.Close()
	head := make([]byte, 12)
	if _, err := f.Read(head); err != nil {
		return ""
	}
	off, n := int64(binary.LittleEndian.Uint32(head[4:])), int(binary.LittleEndian.Uint32(head[8:]))
	if n <= 0 || n > 4<<20 {
		return ""
	}
	ents := make([]byte, n)
	if _, err := f.ReadAt(ents, off); err != nil {
		return ""
	}
	if m := flySkyKey.FindSubmatch(ents); m != nil {
		return string(m[1])
	}
	return "desert" // the engine's own default
}

var modelFile = regexp.MustCompile(`^([0-9]+)(T?)\.mdl$`)

// guestModelFile is a model on display (/guest/model/{id}.mdl), and its companion texture
// file ({id}T.mdl) for a model that keeps its textures apart.
func guestModelFile(cfg Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		m := modelFile.FindStringSubmatch(r.PathValue("file"))
		if m == nil {
			http.NotFound(w, r)
			return
		}
		rec := shownRecordOf(cfg, m[1])
		if rec == nil || rec.Kind != "model" {
			http.Error(w, "not on display", http.StatusNotFound)
			return
		}
		p := fileOf(cfg, rec)
		if p == "" {
			http.NotFound(w, r)
			return
		}
		if m[2] == "T" {
			base := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)) + "T.mdl"
			p = foldedUnder(filepath.Dir(p), base)
			if p == "" {
				http.NotFound(w, r)
				return
			}
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		serveIfThere(w, r, p, guestFileCache)
	}
}

// writeGuestFlyPage is the hlviewer page as fly.go writes it, reading only the guest's files:
// no wads (the textures are in the map) and no sounds.
func writeGuestFlyPage(w http.ResponseWriter, r *http.Request, name, mapsBase, file, skyBase, caption string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>` + html.EscapeString(name) + ` — fly-through</title>
<link rel="icon" href="/favicon.png" type="image/png"><link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/hlviewer.js@0.8.5/dist/hlviewer.js.css">
<style>:root{color-scheme:dark}body{margin:0;background:#111;color:#e8e2cf;font:14px system-ui,sans-serif}#hlv{width:100vw;height:calc(100vh - 34px);background:#000}p{margin:0;padding:8px 12px;opacity:.75}body.still #hlv{height:100vh}body.still p{display:none}</style></head><body class="` + map[bool]string{true: "still", false: ""}[r.URL.Query().Get("still") == "1"] + `">
<div id="hlv"></div><p><b>` + html.EscapeString(name) + `</b> — ` + html.EscapeString(caption) + ` <span id="s"></span></p>
<script src="https://cdn.jsdelivr.net/npm/hlviewer.js@0.8.5/dist/hlviewer.min.js"></script>
<script>
try { const v = HLViewer.init('#hlv', { paths: { base: '/', replays: 'content/demos', maps: '` + html.EscapeString(mapsBase) + `', wads: 'nowads', skies: '` + html.EscapeString(skyBase) + `', sounds: 'nosounds' } }); window.hlv = v; v.load('` + html.EscapeString(file) + `.bsp');
` + aerialPose + `}
catch (e) { document.getElementById('s').textContent = 'The viewer refused: ' + e; }
</script></body></html>`))
}

// ?pose=aerial: the whole map from above at an angle, once it has loaded — the museum's camera.
const aerialPose = `  if (new URLSearchParams(location.search).get('pose') === 'aerial') { const t = setInterval(() => { const g = v.game; if (!g || !g.worldScene || !g.worldScene.bsp) return; clearInterval(t); const vs = g.entities.filter(e => e.origin).map(e => (Array.isArray(e.origin) ? e.origin : String(e.origin).split(/\s+/)).map(Number)).filter(o => o.length === 3 && o.every(Number.isFinite)); let lo = [1e9, 1e9, 1e9], hi = [-1e9, -1e9, -1e9]; for (const p of vs) for (let k = 0; k < 3; k++) { lo[k] = Math.min(lo[k], p[k]); hi[k] = Math.max(hi[k], p[k]); } if (vs.length < 2) return; const c = [0, 1, 2].map(k => (lo[k] + hi[k]) / 2), span = Math.max(hi[0] - lo[0], hi[1] - lo[1]); const from = [c[0] - span * 0.55, c[1] - span * 0.55, c[2] + span * 0.7]; const d = [c[0] - from[0], c[1] - from[1], c[2] - from[2]]; g.camera.position[0] = from[0]; g.camera.position[1] = from[1]; g.camera.position[2] = from[2]; g.camera.rotation[0] = Math.atan2(-d[2], Math.hypot(d[0], d[1])); g.camera.rotation[1] = Math.atan2(d[1], d[0]); }, 200); } `
