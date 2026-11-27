package twitch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AndreyKarm/TwitchMiner/internal/config"
)

func TestMergeDataPrefersPrimary(t *testing.T) {
	primary := map[string]any{
		"name":  "inventory",
		"self":  map[string]any{"isAccountConnected": true},
		"drops": []any{"from-inventory"},
	}
	secondary := map[string]any{
		"name":  "details",
		"game":  "Rust",
		"self":  map[string]any{"isAccountConnected": false, "extra": 1},
		"drops": []any{"from-details"},
	}
	got := MergeData(primary, secondary)
	if got["name"] != "inventory" || got["game"] != "Rust" {
		t.Fatalf("unexpected merge: %v", got)
	}
	self := got["self"].(map[string]any)
	if self["isAccountConnected"] != true || self["extra"] != 1 {
		t.Fatalf("nested objects should merge key by key: %v", self)
	}
	if got["drops"].([]any)[0] != "from-inventory" {
		t.Fatal("lists come from the primary side")
	}
}

func TestNullifyPath(t *testing.T) {
	r := map[string]any{"data": map[string]any{"user": map[string]any{"stream": "broken", "id": "1"}}}
	nullifyPath(r, []any{"user", "stream"})
	user := Dig(r, "data", "user").(map[string]any)
	if user["stream"] != nil || user["id"] != "1" {
		t.Fatalf("only the failed field should be cleared: %v", user)
	}
}

func TestRateLimiterWindow(t *testing.T) {
	r := NewRateLimiter(2, 100*time.Millisecond)
	ctx := context.Background()
	start := time.Now()
	for range 3 {
		release, err := r.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		release()
	}
	if elapsed := time.Since(start); elapsed < 90*time.Millisecond {
		t.Fatalf("third request started after %v, want it to wait for the window", elapsed)
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		header string
		want   time.Duration
	}{
		{"", 0},
		{"7", 7 * time.Second},
		{"-3", 0},
		{"soon", 0},
		{"99999", maxRetryAfter},
		{now.Add(30 * time.Second).Format(http.TimeFormat), 30 * time.Second},
	} {
		if got := retryAfter(c.header, now); got != c.want {
			t.Errorf("Retry-After %q: got %v, want %v", c.header, got, c.want)
		}
	}
}

// A rate-limited request waits and is sent again, instead of failing on
// the unreadable 429 body.
func TestGQLRetriesRateLimit(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`{"data":{"ok":true}}`))
	}))
	defer srv.Close()
	old := gqlURL
	gqlURL = srv.URL
	defer func() { gqlURL = old }()

	h, err := NewHTTP("test", 1, "", func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	g := NewGQL(h, NewAuth(filepath.Join(t.TempDir(), "auth.json"), h, config.SmartTV()))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	resp, err := g.Do1(ctx, map[string]any{"query": "{ ok }"})
	if err != nil {
		t.Fatal(err)
	}
	if Dig(resp, "data", "ok") != true || calls.Load() != 2 {
		t.Fatalf("want one retry and the second reply, got %v after %d calls", resp, calls.Load())
	}
}

func TestBackoffCaps(t *testing.T) {
	b := NewBackoff(5 * time.Second)
	var last time.Duration
	for range 10 {
		last = b.Next()
	}
	if last != 5*time.Second {
		t.Fatalf("backoff should cap at 5s, got %v", last)
	}
}
