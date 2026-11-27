package web

import (
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AndreyKarm/TwitchMiner/internal/config"
	"github.com/AndreyKarm/TwitchMiner/internal/miner"
	"github.com/AndreyKarm/TwitchMiner/internal/twitch"
)

func init() { loginFailDelay = time.Millisecond }

// testServer builds a dashboard over a miner that never runs. History
// lines, if any, are written to the data folder first.
func testServer(t *testing.T, history ...string) (*Server, *config.Store) {
	t.Helper()
	dir := t.TempDir()
	if len(history) > 0 {
		if err := os.WriteFile(filepath.Join(dir, "claimed-drops.jsonl"), []byte(strings.Join(history, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	settings, err := config.LoadStore(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := twitch.NewHTTP("test", 1, "", func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	hub := NewHub()
	auth := twitch.NewAuth(filepath.Join(dir, "auth.json"), h, config.SmartTV())
	m := miner.New(settings, h, auth, hub, dir)
	return NewServer(hub, m, settings, Options{DataDir: dir, AllowedHosts: []string{"miner.example.com"}}), settings
}

type reqOpt func(*http.Request)

func withHost(host string) reqOpt { return func(r *http.Request) { r.Host = host } }
func withCookie(c *http.Cookie) reqOpt {
	return func(r *http.Request) { r.AddCookie(c) }
}
func fromPage(r *http.Request) { r.Header.Set("X-Requested-With", "TwitchMiner") }

func do(s *Server, method, path, body string, opts ...reqOpt) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "127.0.0.1:8080"
	for _, o := range opts {
		o(r)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestHostAllowed(t *testing.T) {
	extra := []string{"Miner.Example.com"}
	for host, want := range map[string]bool{
		"127.0.0.1:8080":         true,
		"[::1]:8080":             true,
		"192.168.1.20:8080":      true,
		"localhost:8080":         true,
		"app.localhost":          true,
		"nas:8080":               true,
		"nas.local:8080":         true,
		"nas.lan":                true,
		"box.home.arpa":          true,
		"miner.example.com":      true,
		"MINER.EXAMPLE.COM.:443": true,
		"attacker.example:8080":  false,
		"localhost.attacker.com": false,
		"example.com":            false,
		"":                       false,
	} {
		if got := hostAllowed(host, extra); got != want {
			t.Errorf("hostAllowed(%q) = %v, want %v", host, got, want)
		}
	}
}

// A website that points its own domain at the miner (DNS rebinding) must
// not get answers, even for reads.
func TestServerRejectsRebindingHost(t *testing.T) {
	s, _ := testServer(t)
	for _, path := range []string{"/", "/api/settings", "/healthz"} {
		w := do(s, "GET", path, "", withHost("evil.example:8080"))
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "-hosts evil.example") {
			t.Errorf("GET %s from a foreign name: %d %q", path, w.Code, w.Body.String())
		}
	}
	if w := do(s, "POST", "/api/pause", `{"paused":true}`, withHost("evil.example:8080"), fromPage); w.Code != http.StatusForbidden {
		t.Errorf("a write from a foreign name got %d", w.Code)
	}
	if w := do(s, "GET", "/api/settings", "", withHost("miner.example.com")); w.Code != http.StatusOK {
		t.Errorf("a listed name should be served, got %d", w.Code)
	}
}

func TestGuardRejectsCrossSiteWrites(t *testing.T) {
	s, _ := testServer(t)
	if w := do(s, "POST", "/api/reload", "{}"); w.Code != http.StatusForbidden {
		t.Errorf("a write without the page's header got %d", w.Code)
	}
	cross := func(r *http.Request) { r.Header.Set("Origin", "http://other.example") }
	if w := do(s, "POST", "/api/reload", "{}", fromPage, cross); w.Code != http.StatusForbidden {
		t.Errorf("a cross-origin write got %d", w.Code)
	}
	if w := do(s, "POST", "/api/reload", "{}", fromPage); w.Code != http.StatusOK {
		t.Errorf("the page's own write got %d", w.Code)
	}
}

func sessionFrom(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie && c.Value != "" {
			if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
				t.Fatalf("session cookie must be HttpOnly and SameSite=Strict: %+v", c)
			}
			return c
		}
	}
	t.Fatalf("no session cookie in %v", w.Result().Header)
	return nil
}

func TestDashboardPassword(t *testing.T) {
	s, _ := testServer(t)
	if w := do(s, "GET", "/api/settings", ""); w.Code != http.StatusOK {
		t.Fatalf("without a password the dashboard is open, got %d", w.Code)
	}

	// Setting the password keeps the browser that set it signed in.
	w := do(s, "POST", "/api/settings", `{"dashboard_password":"open sesame"}`, fromPage)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "pbkdf2") {
		t.Fatalf("setting the password: %d %s", w.Code, w.Body.String())
	}
	setter := sessionFrom(t, w)

	if w := do(s, "GET", "/api/settings", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("the API needs a session now, got %d", w.Code)
	}
	if w := do(s, "GET", "/api/events", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("the live stream needs a session now, got %d", w.Code)
	}
	if w := do(s, "GET", "/", ""); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
		t.Errorf("the page should send the browser to sign in, got %d %q", w.Code, w.Header().Get("Location"))
	}
	for _, open := range []string{"/login", "/healthz", "/static/app.css", "/api/session"} {
		if w := do(s, "GET", open, ""); w.Code != http.StatusOK {
			t.Errorf("GET %s should work signed out, got %d", open, w.Code)
		}
	}

	if w := do(s, "POST", "/api/login", `{"password":"wrong one"}`, fromPage); w.Code != http.StatusUnauthorized {
		t.Fatalf("a wrong password got %d", w.Code)
	}
	w = do(s, "POST", "/api/login", `{"password":"open sesame"}`, fromPage)
	if w.Code != http.StatusOK {
		t.Fatalf("the right password got %d", w.Code)
	}
	session := sessionFrom(t, w)
	if w := do(s, "GET", "/api/settings", "", withCookie(session)); w.Code != http.StatusOK {
		t.Errorf("a signed-in browser got %d", w.Code)
	}
	if w := do(s, "GET", "/login", "", withCookie(session)); w.Code != http.StatusSeeOther {
		t.Errorf("a signed-in browser should skip the sign-in page, got %d", w.Code)
	}
	if w := do(s, "GET", "/api/settings", "", withCookie(&http.Cookie{Name: sessionCookie, Value: "1700000000.forged"})); w.Code != http.StatusUnauthorized {
		t.Errorf("a forged session got %d", w.Code)
	}

	// A new password signs out other browsers but not the one changing it.
	w = do(s, "POST", "/api/settings", `{"dashboard_password":"new password"}`, fromPage, withCookie(setter))
	if w.Code != http.StatusOK {
		t.Fatalf("changing the password: %d", w.Code)
	}
	changer := sessionFrom(t, w)
	if w := do(s, "GET", "/api/settings", "", withCookie(session)); w.Code != http.StatusUnauthorized {
		t.Errorf("an old session should end when the password changes, got %d", w.Code)
	}
	if w := do(s, "GET", "/api/settings", "", withCookie(changer)); w.Code != http.StatusOK {
		t.Errorf("the browser that changed the password got %d", w.Code)
	}
}

func TestSessionsExpire(t *testing.T) {
	s, settings := testServer(t)
	if _, err := settings.Patch([]byte(`{"dashboard_password":"open sesame"}`)); err != nil {
		t.Fatal(err)
	}
	hash := settings.PasswordHash()
	now := time.Now()
	if !s.gate.validToken(s.gate.sign(hash, now.Add(-sessionLife+time.Hour))) {
		t.Error("a session inside its lifetime should be valid")
	}
	if s.gate.validToken(s.gate.sign(hash, now.Add(-sessionLife-time.Hour))) {
		t.Error("an expired session must be refused")
	}
	if s.gate.validToken(s.gate.sign(hash, now.Add(time.Hour))) {
		t.Error("a session from the future must be refused")
	}
}

func TestHistoryCSV(t *testing.T) {
	s, _ := testServer(t,
		`{"time":"2026-11-20T18:30:00Z","game":"Rust","campaign":"Winter","drop":"Day 1","rewards":"=HYPERLINK(\"x\")","channel":"streamer"}`,
		`not json`,
		`{"time":"2026-11-21T09:00:00Z","game":"Apex Legends","campaign":"Pack, \"Deluxe\"","drop":"Hat","rewards":"Hat"}`,
	)
	w := do(s, "GET", "/api/history.csv", "")
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("CSV download: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	rows, err := csv.NewReader(w.Body).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("want a header and two claims, got %d rows: %v", len(rows), rows)
	}
	if rows[1][1] != "Rust" || rows[1][4] != `'=HYPERLINK("x")` || rows[1][5] != "streamer" {
		t.Errorf("first claim = %q", rows[1])
	}
	if rows[2][2] != `Pack, "Deluxe"` {
		t.Errorf("quoting lost: %q", rows[2][2])
	}
}

func TestHubDropsSlowClients(t *testing.T) {
	hub := NewHub()
	hub.Publish("status", "one")
	ch, snapshot := hub.subscribe()
	if len(snapshot) != 2 || !strings.Contains(string(snapshot[0]), "event: status") {
		t.Fatalf("snapshot = %q", snapshot)
	}
	for range cap(ch) + 1 {
		hub.Print("line")
	}
	// The client fell behind: its channel is closed so it reconnects.
	n := 0
	for range ch {
		n++
	}
	if n != cap(ch) {
		t.Fatalf("got %d frames before the close, want %d", n, cap(ch))
	}
	hub.unsubscribe(ch) // already gone; must not panic
}
