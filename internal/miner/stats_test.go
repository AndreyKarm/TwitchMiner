package miner

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/AndreyKarm/TwitchMiner/internal/config"
)

func at(day string, clock string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", day+" "+clock, time.Local)
	if err != nil {
		panic(err)
	}
	return t
}

func dayTotal(s *watchStats, day, channel string) int64 {
	var n int64
	s.entries(day, func(d string, e WatchEntry) {
		if d == day && e.Channel == channel {
			n += e.Seconds
		}
	})
	return n
}

func TestWatchTimeRecording(t *testing.T) {
	s := loadWatchStats("")
	s.record(at("2026-12-01", "10:00:00"), "Tarkov", "Fav", "Fav")
	s.record(at("2026-12-01", "10:00:10"), "Tarkov", "Fav", "Fav")
	s.record(at("2026-12-01", "10:00:20"), "Tarkov", "Fav", "Fav")
	if got := dayTotal(s, "2026-12-01", "fav"); got != 20 {
		t.Fatalf("two 10 s polls = %d s, want 20 (logins are lowercased)", got)
	}
	// A stall or sleep isn't watching.
	s.record(at("2026-12-01", "11:00:00"), "Tarkov", "Fav", "Fav")
	if got := dayTotal(s, "2026-12-01", "fav"); got != 20 {
		t.Fatalf("a long gap was counted: %d s", got)
	}
	// Switching channel starts over rather than crediting the new one.
	s.record(at("2026-12-01", "11:00:10"), "Tarkov", "other", "Other")
	if got := dayTotal(s, "2026-12-01", "other"); got != 0 {
		t.Fatalf("the first request on a channel counted %d s", got)
	}
	// A gap across midnight is split between the days.
	s.record(at("2026-12-01", "23:59:50"), "Tarkov", "fav", "Fav")
	s.record(at("2026-12-02", "00:00:15"), "Tarkov", "fav", "Fav")
	if a, b := dayTotal(s, "2026-12-01", "fav"), dayTotal(s, "2026-12-02", "fav"); a != 30 || b != 15 {
		t.Fatalf("midnight split = %d + %d, want 30 + 15", a, b)
	}
}

func TestWatchTimeSavesAndLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "watch-time.json")
	s := loadWatchStats(path)
	s.record(at("2026-12-01", "10:00:00"), "Rust", "a", "A")
	s.record(at("2026-12-01", "10:00:25"), "Rust", "a", "A")
	s.save()
	again := loadWatchStats(path)
	if got := dayTotal(again, "2026-12-01", "a"); got != 25 {
		t.Fatalf("reloaded total = %d, want 25", got)
	}
	if again.dirty {
		t.Error("a freshly loaded file has nothing to save")
	}
}

func TestStatsRange(t *testing.T) {
	m := testMiner(config.Defaults())
	add := func(day, game, channel string, secs int64) {
		m.stats.mu.Lock()
		m.stats.addLocked(day, game, channel, channel, secs)
		m.stats.mu.Unlock()
	}
	add("2026-11-01", "Rust", "old", 5000)
	add("2026-11-30", "Tarkov", "fav", 3600)
	add("2026-12-02", "Tarkov", "fav", 1800)
	add("2026-12-02", "Rust", "fav", 600)
	m.history.add(ClaimRecord{Time: at("2026-12-02", "12:00:00"), Game: "Tarkov", Drop: "Key"})
	m.history.add(ClaimRecord{Time: at("2026-11-01", "12:00:00"), Game: "Rust", Drop: "Old"})

	now := at("2026-12-02", "18:00:00")
	week := m.statsAt(now, 7)
	if week.From != "2026-11-26" || week.To != "2026-12-02" || len(week.Days) != 7 {
		t.Fatalf("range %s..%s with %d days", week.From, week.To, len(week.Days))
	}
	if week.Seconds != 6000 || week.Drops != 1 {
		t.Fatalf("week totals = %d s, %d drops", week.Seconds, week.Drops)
	}
	if g := week.Games[0]; g.Game != "Tarkov" || g.Seconds != 5400 || g.Drops != 1 {
		t.Fatalf("top game = %+v", g)
	}
	if c := week.Channels[0]; c.Channel != "fav" || c.Seconds != 6000 || len(c.Games) != 2 {
		t.Fatalf("top channel = %+v", c)
	}
	if d := week.Days[6]; d.Day != "2026-12-02" || d.Seconds != 2400 || d.Drops != 1 {
		t.Fatalf("today = %+v", d)
	}

	all := m.statsAt(now, 0)
	if all.Seconds != 11000 || all.Drops != 2 || all.Days[0].Day != "2026-11-01" || len(all.Days) != 32 {
		t.Fatalf("all time = %d s, %d drops, from %s over %d days", all.Seconds, all.Drops, all.Days[0].Day, len(all.Days))
	}

	empty := testMiner(config.Defaults()).statsAt(now, 0)
	if empty.Games == nil || empty.Channels == nil || empty.Days == nil || len(empty.Days) != 0 {
		t.Fatalf("no data should give empty lists, got %+v", empty)
	}
}
