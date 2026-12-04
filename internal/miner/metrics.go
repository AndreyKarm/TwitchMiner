package miner

import "time"

// DropMetric is the drop being mined, for the metrics.
type DropMetric struct {
	Game             string
	Drop             string
	Progress         float64
	RemainingMinutes int
}

// Metrics is a snapshot for the Prometheus endpoint.
type Metrics struct {
	State string
	// All-time watch seconds per game and per channel login.
	GameSeconds    map[string]int64
	ChannelSeconds map[string]int64
	// All-time claimed drops per game.
	DropsClaimed    map[string]int
	Drop            *DropMetric
	LastInventory   time.Time
	PubSubConnected int
	PubSubTotal     int
}

// MetricsSnapshot gathers the metrics. Watch time and claims are read
// outside m.mu, since they have their own locks.
func (m *Miner) MetricsSnapshot() Metrics {
	var out Metrics
	out.GameSeconds, out.ChannelSeconds = m.watchTotals()
	out.DropsClaimed = map[string]int{}
	for _, r := range m.history.all() {
		if r.Game != "" {
			out.DropsClaimed[r.Game]++
		}
	}
	if s := m.pubsubStatus.Load(); s != nil {
		out.PubSubConnected, out.PubSubTotal = s.Connected, s.Total
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	h := m.healthLocked(time.Now())
	out.State, out.LastInventory = h.State, h.LastInventory
	if m.watching != nil {
		if p := m.progressViewLocked(); p != nil {
			out.Drop = &DropMetric{Game: p.GameName, Drop: p.DropName, Progress: p.Progress, RemainingMinutes: p.RemainingMinutes}
		}
	}
	return out
}
