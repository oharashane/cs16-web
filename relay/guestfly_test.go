package main

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A miptex of w×h with its pixels and palette, as a wad or a map keeps it.
func testMiptex(name string, w, h int, fill byte) []byte {
	b := make([]byte, miptexSize(w, h))
	copy(b, name)
	binary.LittleEndian.PutUint32(b[16:], uint32(w))
	binary.LittleEndian.PutUint32(b[20:], uint32(h))
	o := 40
	for i, d := range []int{1, 2, 4, 8} {
		binary.LittleEndian.PutUint32(b[24+i*4:], uint32(o))
		n := (w / d) * (h / d)
		for k := 0; k < n; k++ {
			b[o+k] = fill
		}
		o += n
	}
	binary.LittleEndian.PutUint16(b[o:], 256)
	return b
}

func testWad(lumps map[string][]byte) []byte {
	var data bytes.Buffer
	data.Write(make([]byte, 12))
	type entry struct {
		pos, n int
		name   string
	}
	var dir []entry
	for name, l := range lumps {
		dir = append(dir, entry{data.Len(), len(l), name})
		data.Write(l)
	}
	b := data.Bytes()
	copy(b, "WAD3")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(dir)))
	binary.LittleEndian.PutUint32(b[8:], uint32(len(b)))
	for _, e := range dir {
		rec := make([]byte, 32)
		binary.LittleEndian.PutUint32(rec, uint32(e.pos))
		binary.LittleEndian.PutUint32(rec[4:], uint32(e.n))
		binary.LittleEndian.PutUint32(rec[8:], uint32(e.n))
		rec[12] = 0x43
		copy(rec[16:], e.name)
		b = append(b, rec...)
	}
	return b
}

// A map with one texture of its own and one from a wad, the lumps in a jumbled order.
func testBSP(ents string) []byte {
	own := testMiptex("OWN", 16, 16, 7)
	ext := make([]byte, 40)
	copy(ext, "{Ext_Wall")
	binary.LittleEndian.PutUint32(ext[16:], 32)
	binary.LittleEndian.PutUint32(ext[20:], 32)
	var tex bytes.Buffer
	tex.Write(make([]byte, 12))
	binary.LittleEndian.PutUint32(tex.Bytes(), 2)
	binary.LittleEndian.PutUint32(tex.Bytes()[4:], 12)
	tex.Write(own)
	binary.LittleEndian.PutUint32(tex.Bytes()[8:], uint32(tex.Len()))
	tex.Write(ext)
	bodies := make([][]byte, bspLumps)
	for i := range bodies {
		bodies[i] = bytes.Repeat([]byte{byte(i + 1)}, 8+i)
	}
	bodies[lumpEntities] = append([]byte(ents), 0)
	bodies[lumpTextures] = tex.Bytes()
	var f bytes.Buffer
	f.Write(make([]byte, 4+bspLumps*8))
	binary.LittleEndian.PutUint32(f.Bytes(), bspVersion)
	for i := bspLumps - 1; i >= 0; i-- { // written back to front: offsets, not order, are what count
		for f.Len()%4 != 0 {
			f.WriteByte(0)
		}
		binary.LittleEndian.PutUint32(f.Bytes()[4+i*8:], uint32(f.Len()))
		binary.LittleEndian.PutUint32(f.Bytes()[8+i*8:], uint32(len(bodies[i])))
		f.Write(bodies[i])
	}
	return f.Bytes()
}

func lumpOf(t *testing.T, b []byte, i int) []byte {
	t.Helper()
	off, n := int(binary.LittleEndian.Uint32(b[4+i*8:])), int(binary.LittleEndian.Uint32(b[8+i*8:]))
	if off%4 != 0 || off+n > len(b) {
		t.Fatalf("lump %d at %d+%d in %d bytes", i, off, n, len(b))
	}
	return b[off : off+n]
}

func TestTrimBSPWritesTheWadsTexturesIntoTheMap(t *testing.T) {
	const ents = `{"classname" "worldspawn" "wad" "\half-life\valve\test.wad;\half-life\cstrike\gone.wad" "skyname" "night"}`
	src := testBSP(ents)
	wadFile := filepath.Join(t.TempDir(), "test.wad")
	wallData := testMiptex("{EXT_WALL", 32, 32, 9)
	os.WriteFile(wadFile, testWad(map[string][]byte{"{EXT_WALL": wallData, "OTHER": testMiptex("OTHER", 16, 16, 3)}), 0o644)
	out, st, err := trimBSP(src, func(name string) string {
		if strings.EqualFold(name, "test.wad") {
			return wadFile
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if st.Textures != 2 || st.Embedded != 1 || st.FromWads != 1 || st.Missing != 0 || len(st.Wads) != 1 {
		t.Fatalf("stats %+v", st)
	}
	if binary.LittleEndian.Uint32(out) != bspVersion {
		t.Fatal("version")
	}
	e := string(lumpOf(t, out, lumpEntities))
	if strings.Contains(e, `"wad"`) || !strings.Contains(e, `"skyname" "night"`) || !strings.HasSuffix(e, "\x00") {
		t.Fatalf("entities: %q", e)
	}
	for i := 0; i < bspLumps; i++ {
		if i == lumpEntities || i == lumpTextures {
			continue
		}
		if !bytes.Equal(lumpOf(t, out, i), lumpOf(t, src, i)) {
			t.Fatalf("lump %d changed", i)
		}
	}
	tex := lumpOf(t, out, lumpTextures)
	if binary.LittleEndian.Uint32(tex) != 2 {
		t.Fatal("texture count")
	}
	o := int(binary.LittleEndian.Uint32(tex[8:]))
	mt := tex[o:]
	if cString(mt[:16]) != "{Ext_Wall" {
		t.Fatalf("name %q: the map's own spelling should stay", cString(mt[:16]))
	}
	if binary.LittleEndian.Uint32(mt[24:]) != 40 || !bytes.Equal(mt[40:len(wallData)], wallData[40:]) {
		t.Fatal("the wad's pixels are not in the map")
	}
	o0 := int(binary.LittleEndian.Uint32(tex[4:]))
	if tex[o0+40] != 7 {
		t.Fatal("the map's own texture changed")
	}
}

func TestTrimBSPLeavesAMissingTextureNamed(t *testing.T) {
	out, st, err := trimBSP(testBSP(`{"classname" "worldspawn" "wad" "nowhere.wad"}`), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if st.Missing != 1 || st.FromWads != 0 {
		t.Fatalf("stats %+v", st)
	}
	tex := lumpOf(t, out, lumpTextures)
	o := int(binary.LittleEndian.Uint32(tex[8:]))
	if cString(tex[o:o+16]) != "{Ext_Wall" || binary.LittleEndian.Uint32(tex[o+24:]) != 0 {
		t.Fatal("a missing texture should keep its name and no data")
	}
}

func TestTrimBSPRefusesWhatIsNotAMap(t *testing.T) {
	if _, _, err := trimBSP([]byte("IBSP\x1e\x00\x00\x00"), func(string) string { return "" }); err == nil {
		t.Fatal("a Quake map or junk should be refused")
	}
}

// The server's real de_dust2, when this machine has it: every texture found, the file far
// smaller than the map and its wads together.
func TestTrimBSPOnTheRealDust2(t *testing.T) {
	cfg := configFromEnv()
	src := rawFile(cfg, "maps/de_dust2.bsp")
	b, err := os.ReadFile(src)
	if err != nil {
		t.Skip("no de_dust2 here")
	}
	out, st, err := trimBSP(b, findWadFor(cfg))
	if err != nil {
		t.Fatal(err)
	}
	if st.Textures < 20 || st.Missing != 0 || st.FromWads == 0 {
		t.Fatalf("de_dust2: %+v", st)
	}
	if strings.Contains(string(lumpOf(t, out, lumpEntities)), `"wad"`) {
		t.Fatal("the wad key is still there")
	}
	if len(out) > 8<<20 {
		t.Fatalf("de_dust2 trimmed is %d bytes", len(out))
	}
}

// --- the routes ---

func guestFlyHandler(t *testing.T) (http.Handler, Config) {
	t.Helper()
	record := func(id int, kind, store, name, path string, shown bool) map[string]any {
		return map[string]any{"id": id, "kind": kind, "store": store, "name": name, "path": path, "shown": shown}
	}
	records := map[string]map[string]any{
		"/api/cs16/museum/artifacts/1": record(1, "map", "server", "testmap", "", true),
		"/api/cs16/museum/artifacts/2": record(2, "map", "server", "secret", "", false),
		"/api/cs16/museum/artifacts/3": record(3, "model", "drive", "v_x", "models/v_x.mdl", true),
		"/api/cs16/museum/artifacts/4": record(4, "model", "drive", "v_y", "models/v_y.mdl", false),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a, ok := records[r.URL.Path]; ok {
			writeJSON(w, map[string]any{"artifact": a})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	shownRecords = &recordCache{entries: map[int64]recordAnswer{}}
	cfg, _ := testPeople(t)
	cfg.AdminKey, cfg.DarkoakURL, cfg.DarkoakKey = "the-key", srv.URL, "dk"
	cfg.ContentDir, cfg.ClientDir, cfg.SharedDir, cfg.DriveDir = t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	write := func(dir, rel string, b []byte) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, b, 0o644)
	}
	write(cfg.SharedDir, "maps/testmap.bsp", testBSP(`{"classname" "worldspawn" "wad" "\valve\test.wad" "skyname" "night"}`))
	write(cfg.SharedDir, "maps/secret.bsp", testBSP(`{"classname" "worldspawn"}`))
	write(cfg.SharedDir, "wads/test.wad", testWad(map[string][]byte{"{EXT_WALL": testMiptex("{EXT_WALL", 32, 32, 9)}))
	write(cfg.SharedDir, "gfx/env/nightup.tga", []byte("tga"))
	write(cfg.SharedDir, "gfx/env/desertup.tga", []byte("tga"))
	write(cfg.DriveDir, "content/models/v_x.mdl", []byte("IDST model"))
	write(cfg.DriveDir, "content/models/V_XT.MDL", []byte("IDST textures"))
	write(cfg.DriveDir, "content/models/v_y.mdl", []byte("IDST hidden"))
	return newHandler(cfg), cfg
}

func TestGuestFlyServesOnlyWhatIsOnDisplay(t *testing.T) {
	h, cfg := guestFlyHandler(t)
	cases := []struct {
		path string
		code int
	}{
		{"/guest/fly?id=1", 200},
		{"/guest/fly/1.bsp", 200},
		{"/guest/fly/1/sky/nightup.tga", 200},
		{"/guest/fly/1/sky/desertup.tga", 404}, // not this map's sky
		{"/guest/fly?id=2", 404},
		{"/guest/fly/2.bsp", 404},
		{"/guest/fly?id=3", 404}, // a model is not a map
		{"/guest/fly?id=../../etc/passwd", 404},
		{"/guest/fly/..%2f..%2fmaps%2fsecret.bsp", 404},
		{"/guest/fly/1/sky/..%2f..%2fmaps%2fsecret.bsp", 404},
		{"/guest/model/3.mdl", 200},
		{"/guest/model/3T.mdl", 200},
		{"/guest/model/4.mdl", 404},
		{"/guest/model/1.mdl", 404}, // a map is not a model
		{"/guest/model/3.bsp", 404},
		{"/raw/maps/secret.bsp", 401},
		{"/drive/content/models/v_y.mdl", 401},
	}
	for _, c := range cases {
		rr := get(h, c.path)
		if rr.Code != c.code {
			t.Errorf("%s: %d, want %d", c.path, rr.Code, c.code)
		}
		if c.code == 200 && !strings.HasSuffix(strings.SplitN(c.path, "?", 2)[0], "/guest/fly") && !strings.Contains(rr.Header().Get("Cache-Control"), "public") {
			t.Errorf("%s: Cache-Control %q", c.path, rr.Header().Get("Cache-Control"))
		}
	}
	page := get(h, "/guest/fly?id=1").Body.String()
	if !strings.Contains(page, "maps: 'fly'") || !strings.Contains(page, "skies: 'fly/1/sky'") || !strings.Contains(page, "v.load('1.bsp')") || strings.Contains(page, "raw/") || strings.Contains(page, "drive/") {
		t.Fatalf("the guest's fly page reads other files: %s", page)
	}
	bsp := get(h, "/guest/fly/1.bsp").Body.Bytes()
	if strings.Contains(string(bsp), `"wad"`) {
		t.Fatal("the guest's map still names its wads")
	}
	if got := get(h, "/guest/model/3T.mdl").Body.String(); got != "IDST textures" {
		t.Fatalf("companion: %q", got)
	}
	if entries, _ := os.ReadDir(filepath.Join(cfg.ContentDir, "fly")); len(entries) != 1 {
		t.Fatalf("built copies: %d", len(entries))
	}
}
