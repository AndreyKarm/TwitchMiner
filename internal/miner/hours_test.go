package miner

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/AndreyKarm/TwitchMiner/internal/config"
	"github.com/AndreyKarm/TwitchMiner/internal/i18n"
)

// recordUI keeps the last value published to each section.
type recordUI struct {
	nopUI
	sections map[string]any
}

func (u *recordUI) Publish(section string, v any) {
	if u.sections == nil {
		u.sections = map[string]any{}
	}
	u.sections[section] = v
}

func TestMiningHoursHoldAndResume(t *testing.T) {
	s := config.Defaults()
	s.MiningHoursEnabled, s.MiningHoursStart, s.MiningHoursEnd = true, "08:00", "23:00"
	m := testMiner(s)
	ui := &recordUI{}
	m.ui = ui
	m.stateCh, m.watchCh, m.watchRestart = make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{}, 1)
	m.inventoryLoaded = true
	m.endSession = func() {} // logged in
	day := func(h int) time.Time { return time.Date(2026, 11, 27, h, 0, 0, 0, time.Local) }

	m.applyMiningHours(day(12))
	if m.offHours || m.idleLocked() {
		t.Fatal("noon is inside the mining hours")
	}

	m.applyMiningHours(day(23))
	if !m.offHours || m.state != StateIdle {
		t.Fatal("mining should stop when the hours end")
	}
	if h := m.Health(); h.State != "outside_mining_hours" || !h.OK {
		t.Fatalf("health outside the hours = %+v", h)
	}
	sched := ui.sections["schedule"].(MiningSchedule)
	if sched.Allowed || !sched.Next.Equal(day(8).AddDate(0, 0, 1)) {
		t.Fatalf("schedule = %+v", sched)
	}
	m.gamesUpdatePending = true
	m.activatePendingLocked()
	if m.state != StateIdle {
		t.Fatal("queued work must wait while outside the hours")
	}

	m.applyMiningHours(day(8).AddDate(0, 0, 1))
	if m.offHours || !m.gamesUpdatePending {
		t.Fatal("mining should pick up again when the hours start")
	}
}

// Pausing and the mining hours are separate holds: resuming during off
// hours doesn't start mining.
func TestResumeOutsideMiningHoursStaysIdle(t *testing.T) {
	s := config.Defaults()
	s.MiningHoursEnabled, s.MiningHoursStart, s.MiningHoursEnd = true, "08:00", "09:00"
	m := testMiner(s)
	m.ui = nopUI{}
	m.stateCh, m.watchCh, m.watchRestart = make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{}, 1)
	m.inventoryLoaded = true
	m.applyMiningHours(time.Date(2026, 11, 27, 20, 0, 0, 0, time.Local))
	m.SetPaused(true)
	m.gamesUpdatePending = false
	m.SetPaused(false)
	if !m.idleLocked() || m.gamesUpdatePending {
		t.Fatal("resuming outside the mining hours must not start mining")
	}
}

func TestSettingsChangeAppliesMiningHours(t *testing.T) {
	s := config.Defaults()
	m := testMiner(s)
	m.ui = nopUI{}
	m.stateCh, m.watchCh, m.watchRestart = make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{}, 1)
	m.netQuality, m.netProxy = s.ConnectionQuality, s.Proxy

	// A window that excludes the current minute, whatever time it is.
	now := time.Now()
	from := now.Add(2 * time.Hour).Format("15:04")
	until := now.Add(3 * time.Hour).Format("15:04")
	next := s.Clone()
	next.MiningHoursEnabled, next.MiningHoursStart, next.MiningHoursEnd = true, from, until
	m.SettingsChanged(next)
	if !m.offHours {
		t.Fatalf("saving hours %s-%s at %s should stop mining now", from, until, now.Format("15:04"))
	}
	next.MiningHoursEnabled = false
	m.SettingsChanged(next)
	if m.offHours {
		t.Fatal("turning the hours off should resume mining")
	}
}

func TestLanguageChangeRetranslatesStatus(t *testing.T) {
	s := config.Defaults()
	m := testMiner(s)
	ui := &recordUI{}
	m.ui = ui
	m.lang.Store(s.Language)
	m.netQuality, m.netProxy = s.ConnectionQuality, s.Proxy

	m.setStatus("server.status.watching", "channel", "dima_wallhacks")
	if got, want := ui.sections["status"], "Watching: dima_wallhacks"; got != want {
		t.Fatalf("status = %q, want %q", got, want)
	}
	next := s.Clone()
	next.Language = "uk"
	m.SettingsChanged(next)
	if got, want := ui.sections["status"], i18n.T("uk", "server.status.watching", "channel", "dima_wallhacks"); got != want {
		t.Fatalf("status after switching to Ukrainian = %q, want %q", got, want)
	}
}

func TestClaimHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "claimed-drops.jsonl")
	h := loadClaimHistory(path)
	if v := h.view(); v.Recent == nil {
		t.Fatal("an empty history must still be a list for the dashboard")
	}
	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for i := range historyShown + 5 {
		h.add(ClaimRecord{Time: base.Add(time.Duration(i) * time.Minute), Game: "Rust", Drop: "drop"})
	}
	reloaded := loadClaimHistory(path)
	if got := len(reloaded.all()); got != historyShown+5 {
		t.Fatalf("reloaded %d claims, want %d", got, historyShown+5)
	}
	v := reloaded.view()
	if v.Total != historyShown+5 || len(v.Recent) != historyShown {
		t.Fatalf("view has %d of %d", len(v.Recent), v.Total)
	}
	if !v.Recent[0].Time.After(v.Recent[1].Time) {
		t.Fatal("the dashboard shows the newest claim first")
	}
}

func TestClaimRecordNamesEarningChannel(t *testing.T) {
	m := testMiner(config.Defaults())
	c := testCampaign(m, "Rust", dropSpec{id: "d1", name: "Day 1", minutes: 60})
	d := c.Drops[0]
	d.Benefits[0].ImageURL = "https://static-cdn.jtvnw.net/reward.png"
	watching := &Channel{ID: "1", Login: "streamer", DisplayName: "Streamer", stream: &Stream{Game: c.Game}}
	other := &Channel{ID: "2", Login: "other", stream: &Stream{Game: &Game{ID: "g-other", Name: "Other"}}}

	r := claimRecordLocked(d, watching, time.Now())
	if r.Game != "Rust" || r.Campaign != c.Name || r.Rewards != "Day 1 reward" || r.Channel != watching.Name() || r.Icon != d.Benefits[0].ImageURL {
		t.Fatalf("record = %+v", r)
	}
	if r := claimRecordLocked(d, other, time.Now()); r.Channel != "" {
		t.Fatalf("a channel of another game didn't earn the drop: %+v", r)
	}
}
