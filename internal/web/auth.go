package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AndreyKarm/TwitchMiner/internal/config"
)

// --- host check ---

// localSuffixes are name endings no public DNS answers for, so a website
// can't point one at the miner. lan isn't reserved, but routers use it and
// it has never been delegated.
var localSuffixes = []string{"localhost", "local", "lan", "home.arpa", "internal"}

// hostAllowed reports whether a request's Host header names the dashboard
// in a way a website can't take over through DNS rebinding: an IP address,
// a name without dots, a local-only name, or one the user listed. A
// rebinding attack needs a public name pointed at the miner's address, and
// the browser then sends that name.
func hostAllowed(host string, extra []string) bool {
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	name = strings.TrimSuffix(strings.ToLower(strings.Trim(name, "[]")), ".")
	switch {
	case name == "":
		return false
	case net.ParseIP(name) != nil, !strings.Contains(name, "."):
		return true
	}
	for _, suffix := range localSuffixes {
		if name == suffix || strings.HasSuffix(name, "."+suffix) {
			return true
		}
	}
	return slices.ContainsFunc(extra, func(e string) bool {
		e = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(e)), ".")
		return e != "" && e == name
	})
}

// --- dashboard password ---

const (
	sessionCookie = "twitchminer_session"
	sessionLife   = 30 * 24 * time.Hour
)

// loginFailDelay is how long a failed login holds up the next attempt, so a
// password can only be guessed slowly. Tests shorten it.
var loginFailDelay = time.Second

// gate checks the dashboard password and the sessions it grants. Sessions
// are signed cookies: the signature covers the password hash, so changing
// or removing the password signs everyone out, and the key lives in the
// data folder, so a restart doesn't.
type gate struct {
	settings *config.Store
	key      []byte
	// loginMu runs password checks one at a time.
	loginMu sync.Mutex
	now     func() time.Time
}

// newGate loads the session key from dataDir, creating it on first use.
// Without a data folder (tests), the key only lasts until exit.
func newGate(settings *config.Store, dataDir string) *gate {
	g := &gate{settings: settings, now: time.Now}
	if dataDir != "" {
		g.key = loadSessionKey(filepath.Join(dataDir, "session.key"))
	}
	if len(g.key) == 0 {
		g.key = make([]byte, 32)
		rand.Read(g.key)
	}
	return g
}

func loadSessionKey(path string) []byte {
	if data, err := os.ReadFile(path); err == nil && len(data) >= 32 {
		return data
	}
	key := make([]byte, 32)
	rand.Read(key)
	if err := os.WriteFile(path, key, 0o600); err != nil {
		slog.Warn("can't save the dashboard session key; sign-ins end when TwitchMiner restarts", "err", err)
	}
	return key
}

// enabled reports whether the dashboard has a password.
func (g *gate) enabled() bool { return g.settings.PasswordHash() != "" }

// sign returns a session token issued at t for the current password.
func (g *gate) sign(hash string, t time.Time) string {
	issued := strconv.FormatInt(t.Unix(), 10)
	return issued + "." + g.mac(hash, issued)
}

func (g *gate) mac(hash, issued string) string {
	m := hmac.New(sha256.New, g.key)
	m.Write([]byte(hash))
	m.Write([]byte{0})
	m.Write([]byte(issued))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// validToken reports whether token is a live session for the current
// password.
func (g *gate) validToken(token string) bool {
	hash := g.settings.PasswordHash()
	issued, sig, ok := strings.Cut(token, ".")
	if hash == "" || !ok {
		return false
	}
	secs, err := strconv.ParseInt(issued, 10, 64)
	if err != nil {
		return false
	}
	age := g.now().Sub(time.Unix(secs, 0))
	if age < -time.Minute || age > sessionLife {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(g.mac(hash, issued)))
}

// allowed reports whether r may use the dashboard.
func (g *gate) allowed(r *http.Request) bool {
	if !g.enabled() {
		return true
	}
	c, err := r.Cookie(sessionCookie)
	return err == nil && g.validToken(c.Value)
}

var errWrongPassword = errors.New("wrong password")

// login checks pw and, when it's right, sets a session cookie on w.
func (g *gate) login(w http.ResponseWriter, r *http.Request, pw string) error {
	g.loginMu.Lock()
	defer g.loginMu.Unlock()
	hash := g.settings.PasswordHash()
	if hash == "" {
		return nil
	}
	if !config.CheckPassword(hash, pw) {
		slog.Warn("wrong dashboard password", "from", r.RemoteAddr)
		time.Sleep(loginFailDelay)
		return errWrongPassword
	}
	g.setSession(w, r, hash)
	return nil
}

// setSession gives this browser a session for the password hash.
func (g *gate) setSession(w http.ResponseWriter, r *http.Request, hash string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    g.sign(hash, g.now()),
		Path:     "/",
		MaxAge:   int(sessionLife.Seconds()),
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteStrictMode,
	})
}

func clearSession(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteStrictMode,
	})
}

// isHTTPS reports whether the browser reached the dashboard over HTTPS,
// directly or through a reverse proxy.
func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// openPath reports whether path is reachable without signing in: the
// sign-in page and what it needs, and the health check.
func openPath(path string) bool {
	switch path {
	case "/login", "/api/login", "/api/session", "/healthz":
		return true
	}
	return strings.HasPrefix(path, "/static/")
}
