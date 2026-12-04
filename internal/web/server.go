package web

import (
	"context"
	"embed"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/AndreyKarm/TwitchMiner/internal/config"
	"github.com/AndreyKarm/TwitchMiner/internal/i18n"
	"github.com/AndreyKarm/TwitchMiner/internal/miner"
)

//go:embed static
var staticFiles embed.FS

// Server is the dashboard HTTP server.
type Server struct {
	hub      *Hub
	miner    *miner.Miner
	settings *config.Store
	mux      *http.ServeMux
	gate     *gate
	hosts    []string
	// metricsToken, when set, opens /metrics to requests that send it.
	metricsToken string
}

// Options configures the dashboard server.
type Options struct {
	// DataDir holds the key that signs dashboard sessions.
	DataDir string
	// AllowedHosts are extra host names the dashboard answers to, beyond IP
	// addresses and local names, such as a reverse proxy's public name.
	AllowedHosts []string
	// MetricsToken lets Prometheus read /metrics with a bearer token when
	// the dashboard has a password.
	MetricsToken string
}

// NewServer builds the dashboard routes.
func NewServer(hub *Hub, m *miner.Miner, settings *config.Store, opts Options) *Server {
	s := &Server{
		hub:      hub,
		miner:    m,
		settings: settings,
		mux:      http.NewServeMux(),
		gate:     newGate(settings, opts.DataDir),
		hosts:    opts.AllowedHosts,

		metricsToken: opts.MetricsToken,
	}
	static, _ := fs.Sub(staticFiles, "static")

	s.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, static, "index.html")
	})
	s.mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if !s.gate.enabled() || s.gate.allowed(r) {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, static, "login.html")
	})
	s.mux.HandleFunc("GET /api/session", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"password": s.gate.enabled(), "signed_in": s.gate.allowed(r)})
	})
	s.mux.HandleFunc("POST /api/login", s.guard(s.login))
	s.mux.HandleFunc("POST /api/signout", s.guard(func(w http.ResponseWriter, r *http.Request) {
		clearSession(w, r)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
	s.mux.HandleFunc("GET /api/history.csv", s.historyCSV)
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", noCache(http.FileServerFS(static))))
	// The translations live in internal/i18n, shared with the server.
	s.mux.HandleFunc("GET /static/i18n/{file}", catalog)
	// 503 when the miner has stopped working, so container health reflects
	// the miner and not just this web server.
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		h := s.miner.Health()
		status := http.StatusOK
		if !h.OK {
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, h)
	})
	s.mux.HandleFunc("GET /metrics", s.metrics)
	s.mux.HandleFunc("GET /api/stats", s.stats)
	s.mux.HandleFunc("GET /api/events", s.events)
	s.mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.settings.Get().Public())
	})
	s.mux.HandleFunc("GET /api/games/search", s.guard(s.searchGames))
	s.mux.HandleFunc("POST /api/pause", s.guard(s.setPaused))
	s.mux.HandleFunc("POST /api/alerts/test", s.guard(s.testAlert))
	s.mux.HandleFunc("POST /api/settings", s.guard(s.patchSettings))
	s.mux.HandleFunc("POST /api/channels/select", s.guard(s.selectChannel))
	s.mux.HandleFunc("POST /api/manual/exit", s.guard(func(w http.ResponseWriter, r *http.Request) {
		s.miner.ExitManualMode()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
	s.mux.HandleFunc("POST /api/reload", s.guard(func(w http.ResponseWriter, r *http.Request) {
		s.miner.RequestInventoryRefresh()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
	s.mux.HandleFunc("POST /api/logout", s.guard(func(w http.ResponseWriter, r *http.Request) {
		s.miner.Logout()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// net/http would recover a panic too, but the miner must check it
	// didn't leave its state locked.
	defer func() {
		if rec := recover(); rec != nil {
			if rec == http.ErrAbortHandler {
				panic(rec)
			}
			s.miner.Recovered("dashboard request "+r.URL.Path, rec)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": s.tr("server.error.internal")})
		}
	}()
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	if !hostAllowed(r.Host, s.hosts) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprintf(w, "TwitchMiner's dashboard doesn't answer to the name %q. This protects it from websites that point "+
			"their own domain at it. Open the dashboard by its IP address, or allow this name by starting TwitchMiner "+
			"with -hosts %s (or TWITCHMINER_HOSTS=%s).\n", r.Host, hostName(r.Host), hostName(r.Host))
		return
	}
	if !openPath(r.URL.Path) && !s.gate.allowed(r) && !s.metricsTokenOK(r) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": s.tr("server.error.sign_in_first")})
		} else {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
		}
		return
	}
	s.mux.ServeHTTP(w, r)
}

// language is the chosen language for messages, English when the
// dashboard follows the browser.
func (s *Server) language() string {
	if l := s.settings.Get().Language; l != "" {
		return l
	}
	return i18n.Fallback
}

func (s *Server) tr(key string, args ...any) string { return i18n.T(s.language(), key, args...) }

// catalog serves a translation catalog, such as /static/i18n/uk.json.
func catalog(w http.ResponseWriter, r *http.Request) {
	code, ok := strings.CutSuffix(r.PathValue("file"), ".json")
	data, known := i18n.Catalog(code)
	if !ok || !known {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(data)
}

// hostName strips the port from a Host header.
func hostName(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "password required"})
		return
	}
	if err := s.gate.login(w, r, req.Password); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": s.tr("server.error.wrong_password")})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// historyCSV downloads every claimed drop as a spreadsheet.
func (s *Server) historyCSV(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="twitchminer-claimed-drops.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	cw := csv.NewWriter(w)
	cw.Write([]string{"Claimed at", "Game", "Campaign", "Drop", "Rewards", "Channel"})
	for _, c := range s.miner.ClaimHistory() {
		cw.Write([]string{
			c.Time.Local().Format("2006-01-02 15:04:05"),
			csvCell(c.Game), csvCell(c.Campaign), csvCell(c.Drop), csvCell(c.Rewards), csvCell(c.Channel),
		})
	}
	cw.Flush()
}

// stats sums up watch time and claims for the Stats tab: ?days=7 for the
// last week, today included, or 0 (the default) for all time.
func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	writeJSON(w, http.StatusOK, s.miner.Stats(min(max(days, 0), 100*365)))
}

// csvCell keeps a spreadsheet from running text that starts like a formula.
// Campaign and drop names come from Twitch.
func csvCell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

// guard rejects cross-site writes, and reads that spend the Twitch login.
// Browsers can't add the custom header to a cross-origin request without a
// CORS preflight, which we never approve.
func (s *Server) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Requested-With") != "TwitchMiner" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "missing request header"})
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			if u, err := url.Parse(origin); err != nil || u.Host != r.Host {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross-origin request"})
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		next(w, r)
	}
}

func (s *Server) patchSettings(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unreadable request"})
		return
	}
	before := s.settings.PasswordHash()
	next, err := s.settings.Patch(body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": i18n.Text(s.language(), err), "settings": next.Public()})
		return
	}
	// Setting a password signs out every other browser; keep this one in.
	if hash := next.DashboardPasswordHash; hash != "" && hash != before {
		s.gate.setSession(w, r, hash)
	}
	s.miner.SettingsChanged(next)
	writeJSON(w, http.StatusOK, next.Public())
}

func (s *Server) searchGames(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		writeJSON(w, http.StatusOK, []miner.GameResult{})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	games, err := s.miner.SearchGames(ctx, query)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, games)
}

func (s *Server) setPaused(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paused bool `json:"paused"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "paused must be true or false"})
		return
	}
	s.miner.SetPaused(req.Paused)
	writeJSON(w, http.StatusOK, map[string]bool{"paused": req.Paused})
}

func (s *Server) testAlert(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Target string `json:"target"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "target required"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.miner.TestAlert(ctx, req.Target); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": i18n.Text(s.language(), err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) selectChannel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "channel id required"})
		return
	}
	if !s.miner.SelectChannel(req.ID) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": s.tr("server.error.channel_gone")})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// events streams dashboard sections as Server-Sent Events.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")

	ch, snapshot := s.hub.subscribe()
	defer s.hub.unsubscribe(ch)
	io.WriteString(w, "retry: 3000\n\n")
	for _, f := range snapshot {
		w.Write(f)
	}
	flusher.Flush()

	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case f, ok := <-ch:
			if !ok {
				return
			}
			if _, err := w.Write(f); err != nil {
				return
			}
			flusher.Flush()
		case <-keepalive.C:
			// A password set or changed since this stream opened ends it,
			// and the browser then has to sign in.
			if !s.gate.allowed(r) {
				return
			}
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func noCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
