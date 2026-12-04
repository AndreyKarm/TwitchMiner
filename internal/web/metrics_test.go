package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/AndreyKarm/TwitchMiner/internal/miner"
)

func TestWriteMetrics(t *testing.T) {
	var b strings.Builder
	writeMetrics(&b, miner.Metrics{
		State:          "mining",
		GameSeconds:    map[string]int64{`Say "Hi" \ Game`: 120, "Rust": 60},
		ChannelSeconds: map[string]int64{"fav": 180},
		DropsClaimed:   map[string]int{"Rust": 2},
		Drop:           &miner.DropMetric{Game: "Rust", Drop: "Key", Progress: 0.5, RemainingMinutes: 30},
		LastInventory:  time.Unix(1764000000, 0),
	})
	out := b.String()
	for _, want := range []string{
		"# TYPE twitchminer_watch_seconds_total counter\n",
		`twitchminer_state{state="mining"} 1` + "\n",
		`twitchminer_state{state="idle"} 0` + "\n",
		`twitchminer_watch_seconds_total{game="Rust"} 60` + "\n",
		`twitchminer_watch_seconds_total{game="Say \"Hi\" \\ Game"} 120` + "\n",
		`twitchminer_channel_watch_seconds_total{channel="fav"} 180` + "\n",
		`twitchminer_drops_claimed_total{game="Rust"} 2` + "\n",
		`twitchminer_drop_progress_ratio{game="Rust",drop="Key"} 0.5` + "\n",
		`twitchminer_drop_remaining_minutes{game="Rust",drop="Key"} 30` + "\n",
		"twitchminer_inventory_last_success_timestamp_seconds 1764000000\n",
		"twitchminer_pubsub_connections 0\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("metrics missing %q in:\n%s", want, out)
		}
	}
}

func TestMetricsAccess(t *testing.T) {
	s, _ := testServer(t)
	s.metricsToken = "scrape-me"
	if w := do(s, "GET", "/metrics", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "twitchminer_info{") {
		t.Fatalf("without a password /metrics is open: %d %s", w.Code, w.Body.String())
	}
	if w := do(s, "POST", "/api/settings", `{"dashboard_password":"open sesame"}`, fromPage); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	bearer := func(token string) reqOpt {
		return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
	}
	if w := do(s, "GET", "/metrics", ""); w.Code == http.StatusOK {
		t.Error("with a password, /metrics needs the token or a session")
	}
	if w := do(s, "GET", "/metrics", "", bearer("wrong")); w.Code == http.StatusOK {
		t.Error("a wrong token must be refused")
	}
	if w := do(s, "GET", "/metrics", "", bearer("scrape-me")); w.Code != http.StatusOK {
		t.Errorf("the token should open /metrics, got %d", w.Code)
	}
	if w := do(s, "GET", "/api/settings", "", bearer("scrape-me")); w.Code != http.StatusUnauthorized {
		t.Errorf("the token must open only /metrics, got %d for the API", w.Code)
	}
}

func TestStatsEndpoint(t *testing.T) {
	today := time.Now().UTC().Format(time.RFC3339)
	s, _ := testServer(t, `{"time":"`+today+`","game":"Rust","drop":"Key"}`)
	w := do(s, "GET", "/api/stats?days=7", "")
	var v miner.StatsView
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatalf("GET /api/stats: %d %s", w.Code, w.Body.String())
	}
	if v.Drops != 1 || len(v.Days) != 7 || len(v.Games) != 1 || v.Games[0].Drops != 1 {
		t.Fatalf("stats = %+v", v)
	}
}
