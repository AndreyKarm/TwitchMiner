package miner

import (
	"bufio"
	"encoding/json"
	"log/slog"
	"os"
	"slices"
	"sync"
	"time"
)

// ClaimRecord is one drop the miner claimed.
type ClaimRecord struct {
	Time     time.Time `json:"time"`
	Game     string    `json:"game"`
	Campaign string    `json:"campaign"`
	Drop     string    `json:"drop"`
	Rewards  string    `json:"rewards"`
	Channel  string    `json:"channel,omitempty"`
	Icon     string    `json:"icon,omitempty"`
}

// historyShown is how many recent claims the dashboard gets; the CSV
// export has them all.
const historyShown = 200

// claimHistory keeps claimed drops in a JSON Lines file, one claim per
// line, so recording one only appends to it.
type claimHistory struct {
	path string

	mu      sync.Mutex
	records []ClaimRecord
}

// loadClaimHistory reads the history at path, skipping lines it can't read.
func loadClaimHistory(path string) *claimHistory {
	h := &claimHistory{path: path}
	f, err := os.Open(path)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("can't read the claimed drops history", "err", err)
		}
		return h
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var r ClaimRecord
		if json.Unmarshal(sc.Bytes(), &r) == nil && !r.Time.IsZero() {
			h.records = append(h.records, r)
		}
	}
	if err := sc.Err(); err != nil {
		slog.Warn("stopped reading the claimed drops history early", "err", err)
	}
	// Appends keep the file in order, unless it was edited by hand.
	slices.SortStableFunc(h.records, func(a, b ClaimRecord) int { return a.Time.Compare(b.Time) })
	return h
}

// add records a claim and appends it to the file.
func (h *claimHistory) add(r ClaimRecord) {
	line, err := json.Marshal(r)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, r)
	if h.path == "" {
		return
	}
	f, err := os.OpenFile(h.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		slog.Warn("can't save a claimed drop to the history", "err", err)
		return
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		slog.Warn("can't save a claimed drop to the history", "err", err)
	}
}

// all returns every claim, oldest first.
func (h *claimHistory) all() []ClaimRecord {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.records)
}

// HistoryView is the dashboard's history section: the latest claims,
// newest first, and how many there are in all.
type HistoryView struct {
	Recent []ClaimRecord `json:"recent"`
	Total  int           `json:"total"`
}

func (h *claimHistory) view() HistoryView {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := min(len(h.records), historyShown)
	// Never nil, so the dashboard gets a list rather than null.
	recent := append(make([]ClaimRecord, 0, n), h.records[len(h.records)-n:]...)
	slices.Reverse(recent)
	return HistoryView{Recent: recent, Total: len(h.records)}
}

// claimRecordLocked describes a claim of d made at t. The watched channel
// counts as where it was earned when it streams the drop's game.
func claimRecordLocked(d *Drop, watching *Channel, t time.Time) ClaimRecord {
	c := d.Campaign
	r := ClaimRecord{Time: t, Campaign: c.Name, Drop: d.Name, Rewards: d.rewardsText()}
	if c.Game != nil {
		r.Game, r.Icon = c.Game.Name, c.Game.BoxArtURL
	}
	for _, b := range d.Benefits {
		if b.ImageURL != "" {
			r.Icon = b.ImageURL
			break
		}
	}
	if watching != nil && c.Game != nil {
		if g := watching.Game(); g != nil && g.ID == c.Game.ID {
			r.Channel = watching.Name()
		}
	}
	return r
}

// ClaimHistory returns every drop the miner has claimed, oldest first.
func (m *Miner) ClaimHistory() []ClaimRecord { return m.history.all() }

// recordClaim saves a claim and shows it on the dashboard. It does file
// I/O, so it runs without m.mu.
func (m *Miner) recordClaim(r ClaimRecord) {
	m.history.add(r)
	m.ui.Publish("history", m.history.view())
}
