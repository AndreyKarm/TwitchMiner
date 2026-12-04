package update

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		current, latest string
		want            bool
	}{
		{"v0.2.0", "v0.3.0", true},
		{"v0.2.0", "v0.2.1", true},
		{"v0.2.9", "v0.10.0", true},
		{"v0.2.0", "v1.0.0", true},
		{"0.2.0", "v0.3.0", true},
		{"v0.2.0", "v0.2.0", false},
		{"v0.3.0", "v0.2.9", false},
		{"v0.2.0-3-gabc1234", "v0.2.0", false},
		{"v0.2.0-3-gabc1234", "v0.2.1", true},
		{"0.1.0-dev", "v9.0.0", false},
		{"dev", "v9.0.0", false},
		{"abc1234", "v9.0.0", false},
		{"v0.2.0-3-gabc1234-dirty", "v9.0.0", false},
		{"v0.2.0", "v0.3.0-rc1", false},
		{"v0.2.0", "latest", false},
	} {
		if got := Newer(c.current, c.latest); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.current, c.latest, got, c.want)
		}
	}
}

func TestLatest(t *testing.T) {
	status := http.StatusOK
	body := `{"tag_name":"v0.3.0","html_url":"https://github.com/AndreyKarm/TwitchMiner/releases/tag/v0.3.0","published_at":"2026-12-01T10:00:00Z"}`
	var ua string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua = r.Header.Get("User-Agent")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	defer srv.Close()
	old := latestURL
	latestURL = srv.URL
	defer func() { latestURL = old }()

	rel, err := Latest(context.Background(), "", "TwitchMiner/v0.2.0")
	if err != nil || rel.Version != "v0.3.0" || rel.Published.IsZero() || ua != "TwitchMiner/v0.2.0" {
		t.Fatalf("Latest = %+v, %v (user agent %q)", rel, err, ua)
	}
	for _, s := range []int{http.StatusForbidden, http.StatusTooManyRequests, http.StatusNotFound, http.StatusBadGateway} {
		status = s
		if _, err := Latest(context.Background(), "", "x"); err == nil {
			t.Errorf("HTTP %d should fail", s)
		}
	}
	status, body = http.StatusOK, "not json"
	if _, err := Latest(context.Background(), "", "x"); err == nil {
		t.Error("an unreadable reply should fail")
	}
}

func TestCheckerPublishesNewerRelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"tag_name":"v0.3.0","html_url":"https://github.com/x/releases/tag/v0.3.0"}`)
	}))
	defer srv.Close()
	oldURL, oldFirst, oldTick := latestURL, firstCheck, tick
	latestURL, firstCheck, tick = srv.URL, 0, 5*time.Millisecond
	defer func() { latestURL, firstCheck, tick = oldURL, oldFirst, oldTick }()

	var mu sync.Mutex
	var got *Release
	var printed []string
	enabled := true
	c := &Checker{
		Current: "v0.2.0", UserAgent: "test",
		Enabled:  func() bool { mu.Lock(); defer mu.Unlock(); return enabled },
		Proxy:    func() string { return "" },
		Publish:  func(r *Release) { mu.Lock(); got = r; mu.Unlock() },
		Announce: func(r Release) { mu.Lock(); printed = append(printed, r.Version); mu.Unlock() },
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)

	waitFor := func(what string, cond func() bool) {
		t.Helper()
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			mu.Lock()
			ok := cond()
			mu.Unlock()
			if ok {
				return
			}
		}
		t.Fatal(what)
	}
	waitFor("the newer release should be published", func() bool { return got != nil && got.Version == "v0.3.0" })
	mu.Lock()
	enabled = false
	mu.Unlock()
	waitFor("turning checks off should clear it", func() bool { return got == nil })
	mu.Lock()
	enabled = true
	mu.Unlock()
	waitFor("turning checks on should check again", func() bool { return got != nil })
	mu.Lock()
	defer mu.Unlock()
	if len(printed) != 1 {
		t.Errorf("a release should be announced once, got %v", printed)
	}
}
