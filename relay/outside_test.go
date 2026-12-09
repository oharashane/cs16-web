package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOnInternet(t *testing.T) {
	for _, c := range []struct {
		ip   string
		want bool
	}{
		{"8.8.8.8", true}, {"1.1.1.1", true}, {"2606:4700:4700::1111", true},
		{"127.0.0.1", false}, {"10.0.0.5", false}, {"172.16.3.4", false}, {"192.168.1.10", false},
		{"100.64.0.1", false}, {"100.101.102.103", false}, {"100.127.255.254", false}, // the tailnet
		{"169.254.169.254", false}, {"0.0.0.0", false}, {"255.255.255.255", false}, {"224.0.0.1", false},
		{"::1", false}, {"fe80::1", false}, {"fd7a:115c:a1e0::1", false}, {"::ffff:192.168.1.1", false},
		{"192.0.2.1", false},
	} {
		if got := onInternet(net.ParseIP(c.ip)); got != c.want {
			t.Errorf("%s: got %v, want %v", c.ip, got, c.want)
		}
	}
	if err := publicOnly("tcp", "127.0.0.1:80", nil); err == nil {
		t.Error("the dialer let a loopback address through")
	}
	if err := publicOnly("tcp", "100.100.100.100:80", nil); err == nil {
		t.Error("the dialer let a tailnet address through")
	}
}

// A stranger cannot have the relay bridge them to a server outside the house; an invited
// person, the family login and the admin key can (they get as far as the probe).
func TestOutsideBridgeIsForInvitedPeople(t *testing.T) {
	cfg, ps := testPeople(t)
	cfg.AdminKey = "the-key"
	friend, _ := ps.Add("friend", "player")
	handler := newHandler(cfg)
	ask := func(prepare func(*http.Request)) int {
		r := httptest.NewRequest("GET", "/ws/27015?to=192.168.1.1:27015", nil)
		if prepare != nil {
			prepare(r)
		}
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, r)
		return rr.Code
	}
	if got := ask(nil); got != http.StatusForbidden {
		t.Errorf("stranger: %d, want 403", got)
	}
	// The others pass the door and are stopped by the address, which is not outside.
	for name, prepare := range map[string]func(*http.Request){
		"invited": func(r *http.Request) { r.AddCookie(&http.Cookie{Name: personCookie, Value: friend.Token}) },
		"family":  func(r *http.Request) { r.SetBasicAuth("family", "pw") },
		"key":     func(r *http.Request) { r.SetBasicAuth("x", "the-key") },
	} {
		if got := ask(prepare); got != http.StatusBadGateway {
			t.Errorf("%s: %d, want 502 (refused as not outside)", name, got)
		}
	}
}

// The fetch proxy will not reach the house: not by address, and not by a site that
// redirects inward.
func TestFetchRefusesInwardAddresses(t *testing.T) {
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("secret")) }))
	defer inside.Close()
	cfg := Config{ContentDir: t.TempDir()}
	handler := fetchHandler(cfg)
	for _, target := range []string{inside.URL + "/maps/a.bsp", "http://100.100.100.100/maps/a.bsp", "http://169.254.169.254/latest/meta-data"} {
		rr := httptest.NewRecorder()
		handler(rr, httptest.NewRequest("GET", "/fetch?url="+target, nil))
		if rr.Code == http.StatusOK || strings.Contains(rr.Body.String(), "secret") {
			t.Errorf("%s: %d %q, want refused", target, rr.Code, rr.Body.String())
		}
	}
}

// Without the admin key the sessions list carries no names or addresses.
func TestSessionsHideNamesWithoutTheKey(t *testing.T) {
	freshManager(t)
	serverManager.updateServer("127.0.0.1:27015", "127.0.0.1", 27015, &ServerInfo{Name: "Up"}, 1)
	conn := serverManager.AddClientConnection([4]byte{10, 0, 0, 9}, "127.0.0.1:27015", nil, nil)
	conn.Name, conn.Remote = "friend", "203.0.113.9:5555"
	cfg := Config{AdminKey: "the-key", User: "family", Password: "pw"}
	handler := newHandler(cfg)
	read := func(prepare func(*http.Request)) Session {
		r := httptest.NewRequest("GET", "/api/sessions", nil)
		if prepare != nil {
			prepare(r)
		}
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, r)
		var body struct{ Sessions []Session }
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil || len(body.Sessions) != 1 {
			t.Fatalf("%d %s", rr.Code, rr.Body.String())
		}
		return body.Sessions[0]
	}
	if s := read(nil); s.Name != "" || s.Remote != "" {
		t.Errorf("stranger sees %q from %q", s.Name, s.Remote)
	}
	if s := read(func(r *http.Request) { r.SetBasicAuth("family", "pw") }); s.Name != "" || s.Remote != "" {
		t.Errorf("the family login sees %q from %q; only the key should", s.Name, s.Remote)
	}
	if s := read(func(r *http.Request) { r.SetBasicAuth("darkoak", "the-key") }); s.Name != "friend" || s.Remote != "203.0.113.9:5555" {
		t.Errorf("the key sees %q from %q", s.Name, s.Remote)
	}
	if s := read(func(r *http.Request) { r.Header.Set("Authorization", "Bearer the-key") }); s.Name != "friend" {
		t.Errorf("the key as a bearer token sees %q", s.Name)
	}
	_ = time.Now
}
