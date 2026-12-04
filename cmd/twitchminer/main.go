// Command twitchminer mines timed Twitch drops and serves a dashboard to
// control it.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	// Mining hours use the local time zone. The Docker image has no zone
	// database, so embed one for TZ to work there.
	_ "time/tzdata"

	"github.com/AndreyKarm/TwitchMiner/internal/config"
	"github.com/AndreyKarm/TwitchMiner/internal/i18n"
	"github.com/AndreyKarm/TwitchMiner/internal/miner"
	"github.com/AndreyKarm/TwitchMiner/internal/twitch"
	"github.com/AndreyKarm/TwitchMiner/internal/update"
	"github.com/AndreyKarm/TwitchMiner/internal/web"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "twitchminer:", err)
		slog.Error("fatal", "err", err)
		// The Windows tray build has no console, so say it in a dialog too.
		showFatal("TwitchMiner couldn't start:\n\n" + err.Error())
		os.Exit(1)
	}
}

const defaultAddr = "127.0.0.1:8080"

// trayOptions is what the tray needs to open the dashboard and register
// autostart with the same settings.
type trayOptions struct {
	url     string
	dataDir string
	addr    string
}

func run() error {
	addr := flag.String("addr", envOr("TWITCHMINER_ADDR", defaultAddr), "dashboard listen address")
	dataDir := flag.String("data", envOr("TWITCHMINER_DATA", "data"), "directory for settings, login and the log file")
	open := flag.Bool("open", os.Getenv("TWITCHMINER_NO_BROWSER") == "", "open the dashboard in a browser on start")
	tray := flag.Bool("tray", trayAvailable && os.Getenv("TWITCHMINER_NO_TRAY") == "", "show a system tray icon (Windows only)")
	hosts := flag.String("hosts", os.Getenv("TWITCHMINER_HOSTS"), "comma-separated extra host names the dashboard answers to, such as a reverse proxy's")
	password := flag.String("password", os.Getenv("TWITCHMINER_PASSWORD"), "dashboard password (overrides the one set in the dashboard)")
	metricsToken := flag.String("metrics-token", os.Getenv("TWITCHMINER_METRICS_TOKEN"), "bearer token that lets Prometheus read /metrics when the dashboard has a password")
	verbose := flag.Bool("v", false, "verbose logging")
	version := flag.Bool("version", false, "print the version and exit")
	healthcheck := flag.Bool("healthcheck", false, "check that a running dashboard on -addr responds, then exit")
	flag.Parse()

	if *version {
		fmt.Println(config.Version)
		return nil
	}
	if *healthcheck {
		return checkHealth(*addr)
	}
	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		return err
	}
	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	logOut := openLogFile(filepath.Join(*dataDir, "twitchminer.log"))
	if logOut != nil {
		defer logOut.Close()
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(teeWriter{os.Stderr, logOut}, &slog.HandlerOptions{Level: level})))

	settings, err := config.LoadStore(filepath.Join(*dataDir, "settings.json"))
	if err != nil {
		return err
	}
	if *password != "" {
		if err := settings.FixPassword(*password); err != nil {
			return fmt.Errorf("dashboard password: %w", err)
		}
	}
	s := settings.Get()

	hub := web.NewHub()
	hub.Publish("version", config.Version)
	hub.Publish("settings", s.Public())
	hub.Publish("status", "Starting...")

	client := config.SmartTV()
	httpClient, err := twitch.NewHTTP(client.UserAgent, s.ConnectionQuality, s.Proxy, hub.Print)
	if err != nil {
		return err
	}
	auth := twitch.NewAuth(filepath.Join(*dataDir, "auth.json"), httpClient, client)
	m := miner.New(settings, httpClient, auth, hub, *dataDir)

	listener, err := listenDashboard(*addr)
	if err != nil {
		return err
	}
	handler := web.NewServer(hub, m, settings, web.Options{
		DataDir: *dataDir, AllowedHosts: splitList(*hosts), MetricsToken: strings.TrimSpace(*metricsToken),
	})
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("dashboard server stopped", "err", err)
		}
	}()
	url := dashboardURL(listener.Addr().(*net.TCPAddr))
	slog.Info("dashboard ready", "url", url, "version", config.Version)
	if *open {
		openBrowser(url)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	rival := make(chan error, 1)
	go watchForRival(ctx, *addr, func(err error) {
		slog.Error("stopping", "err", err)
		rival <- err
		stop()
	})
	updates := &update.Checker{
		Current:   config.Version,
		UserAgent: "TwitchMiner/" + config.Version,
		Enabled:   func() bool { return settings.Get().CheckUpdates },
		Proxy:     func() string { return settings.Get().Proxy },
		Publish:   func(r *update.Release) { hub.Publish("update", r) },
		Announce: func(r update.Release) {
			lang := settings.Get().Language
			if lang == "" {
				lang = i18n.Fallback
			}
			hub.Print(i18n.T(lang, "server.console.new_version", "version", r.Version, "url", r.URL))
		},
	}
	go updates.Run(ctx)
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()
	if *tray {
		// Blocks until Quit is chosen or the miner stops.
		runTray(trayOptions{url: url, dataDir: *dataDir, addr: *addr}, m, stop, done)
	}
	<-done

	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(shutdownCtx)
	if err := settings.Save(); err != nil {
		return err
	}
	select {
	case err := <-rival:
		return err
	default:
		return nil
	}
}

// checkHealth is used by container health checks, since the runtime image
// has no curl or shell.
func checkHealth(addr string) error {
	target, err := localTarget(addr)
	if err != nil {
		return err
	}
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + target + "/healthz")
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health check returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// teeWriter writes to the console and the log file. Write errors are
// ignored, because a GUI build on Windows has no valid stderr.
type teeWriter struct {
	console io.Writer
	file    *logFile
}

func (t teeWriter) Write(p []byte) (int, error) {
	t.console.Write(p)
	if t.file != nil {
		t.file.Write(p)
	}
	return len(p), nil
}

// splitList splits a comma-separated flag value, dropping blanks.
func splitList(v string) []string {
	var out []string
	for item := range strings.SplitSeq(v, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func dashboardURL(a *net.TCPAddr) string {
	host := a.IP.String()
	if a.IP.IsUnspecified() {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, fmt.Sprint(a.Port))
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		slog.Info("open the dashboard manually", "url", url)
		return
	}
	go cmd.Wait()
}
