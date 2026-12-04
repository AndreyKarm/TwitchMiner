package web

import (
	"crypto/subtle"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/AndreyKarm/TwitchMiner/internal/config"
	"github.com/AndreyKarm/TwitchMiner/internal/miner"
)

// healthStates are the states /healthz reports; each gets a
// twitchminer_state series so dashboards can graph them.
var healthStates = []string{"waiting_for_login", "starting", "mining", "idle", "paused", "outside_mining_hours", "stale"}

// metrics serves the Prometheus text format, written by hand to avoid a
// dependency.
func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	writeMetrics(w, s.miner.MetricsSnapshot())
}

func writeMetrics(w io.Writer, m miner.Metrics) {
	family := func(name, typ, help string) {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
	}
	sample := func(name string, value string, labels ...string) {
		fmt.Fprint(w, name)
		if len(labels) > 0 {
			parts := make([]string, 0, len(labels)/2)
			for i := 0; i+1 < len(labels); i += 2 {
				parts = append(parts, labels[i]+`="`+escapeLabel(labels[i+1])+`"`)
			}
			fmt.Fprint(w, "{"+strings.Join(parts, ",")+"}")
		}
		fmt.Fprintln(w, " "+value)
	}
	num := func(v int64) string { return strconv.FormatInt(v, 10) }

	family("twitchminer_info", "gauge", "TwitchMiner version; always 1.")
	sample("twitchminer_info", "1", "version", config.Version)

	family("twitchminer_state", "gauge", "1 for the miner's current state, 0 for the others.")
	for _, st := range healthStates {
		v := "0"
		if st == m.State {
			v = "1"
		}
		sample("twitchminer_state", v, "state", st)
	}

	family("twitchminer_watch_seconds_total", "counter", "Time spent watching each game.")
	for _, game := range sortedKeys(m.GameSeconds) {
		sample("twitchminer_watch_seconds_total", num(m.GameSeconds[game]), "game", game)
	}
	family("twitchminer_channel_watch_seconds_total", "counter", "Time spent watching each channel.")
	for _, ch := range sortedKeys(m.ChannelSeconds) {
		sample("twitchminer_channel_watch_seconds_total", num(m.ChannelSeconds[ch]), "channel", ch)
	}
	family("twitchminer_drops_claimed_total", "counter", "Drops claimed for each game.")
	for _, game := range sortedKeys(m.DropsClaimed) {
		sample("twitchminer_drops_claimed_total", strconv.Itoa(m.DropsClaimed[game]), "game", game)
	}

	family("twitchminer_drop_progress_ratio", "gauge", "Progress of the drop being mined, from 0 to 1.")
	family("twitchminer_drop_remaining_minutes", "gauge", "Watching left for the drop being mined.")
	if d := m.Drop; d != nil {
		sample("twitchminer_drop_progress_ratio", strconv.FormatFloat(d.Progress, 'f', -1, 64), "game", d.Game, "drop", d.Drop)
		sample("twitchminer_drop_remaining_minutes", strconv.Itoa(d.RemainingMinutes), "game", d.Game, "drop", d.Drop)
	}

	family("twitchminer_inventory_last_success_timestamp_seconds", "gauge", "When the drops inventory last loaded, as a Unix time; 0 if it hasn't.")
	var last int64
	if !m.LastInventory.IsZero() {
		last = m.LastInventory.Unix()
	}
	sample("twitchminer_inventory_last_success_timestamp_seconds", num(last))

	family("twitchminer_pubsub_connections", "gauge", "Twitch PubSub connections that are up.")
	sample("twitchminer_pubsub_connections", strconv.Itoa(m.PubSubConnected))
	family("twitchminer_pubsub_connections_wanted", "gauge", "Twitch PubSub connections the miner wants.")
	sample("twitchminer_pubsub_connections_wanted", strconv.Itoa(m.PubSubTotal))
}

// metricsTokenOK reports whether r carries the metrics token, which lets
// Prometheus read /metrics when the dashboard has a password.
func (s *Server) metricsTokenOK(r *http.Request) bool {
	if s.metricsToken == "" || r.URL.Path != "/metrics" {
		return false
	}
	got := []byte(r.Header.Get("Authorization"))
	return subtle.ConstantTimeCompare(got, []byte("Bearer "+s.metricsToken)) == 1
}

// escapeLabel escapes a label value as the text format requires.
func escapeLabel(v string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(v)
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}
