package miner

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AndreyKarm/TwitchMiner/internal/config"
)

// maxWatchGap is the most one successful watch request adds. Requests go
// out every config.WatchPoll; a longer gap means the miner stalled or the
// computer slept, which isn't watching.
const maxWatchGap = 30 * time.Second

// statsSaveEvery is how often changed watch time is written to disk.
var statsSaveEvery = time.Minute

const dayLayout = "2006-01-02"

// WatchEntry is the time spent on one channel and game in a day.
type WatchEntry struct {
	Game    string `json:"game"`
	Channel string `json:"channel"`
	Name    string `json:"name,omitempty"`
	Seconds int64  `json:"seconds"`
}

type watchKey struct{ game, channel string }

// watchStats keeps watch time per local day, game and channel in a JSON
// file. It has its own lock and is never used under m.mu.
type watchStats struct {
	path string

	mu    sync.Mutex
	days  map[string]map[watchKey]*WatchEntry
	dirty bool
	// last is the previous successful watch request.
	lastChannel, lastGame string
	lastAt                time.Time
}

type watchStatsFile struct {
	Days map[string][]WatchEntry `json:"days"`
}

func loadWatchStats(path string) *watchStats {
	s := &watchStats{path: path, days: map[string]map[watchKey]*WatchEntry{}}
	if path == "" {
		return s
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("can't read the watch time", "err", err)
		}
		return s
	}
	var f watchStatsFile
	if err := json.Unmarshal(data, &f); err != nil {
		slog.Warn("can't read the watch time; starting it over", "err", err)
		return s
	}
	for day, entries := range f.Days {
		if _, err := time.Parse(dayLayout, day); err != nil {
			continue
		}
		for _, e := range entries {
			if e.Seconds > 0 {
				s.addLocked(day, e.Game, e.Channel, e.Name, e.Seconds)
			}
		}
	}
	s.dirty = false
	return s
}

func (s *watchStats) addLocked(day, game, channel, name string, seconds int64) {
	m := s.days[day]
	if m == nil {
		m = map[watchKey]*WatchEntry{}
		s.days[day] = m
	}
	k := watchKey{game, strings.ToLower(channel)}
	e := m[k]
	if e == nil {
		e = &WatchEntry{Game: game, Channel: k.channel}
		m[k] = e
	}
	if name != "" {
		e.Name = name
	}
	e.Seconds += seconds
	s.dirty = true
}

// record notes a successful watch request at now. It credits the time
// since the previous one on the same channel and game, up to maxWatchGap,
// split at midnight when the gap crosses it.
func (s *watchStats) record(now time.Time, game, channel, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev, same := s.lastAt, s.lastChannel == channel && s.lastGame == game
	s.lastChannel, s.lastGame, s.lastAt = channel, game, now
	if !same || prev.IsZero() || !now.After(prev) || now.Sub(prev) > maxWatchGap {
		return
	}
	y, mo, d := now.Date()
	midnight := time.Date(y, mo, d, 0, 0, 0, 0, now.Location())
	if prev.Before(midnight) {
		s.addLocked(prev.Format(dayLayout), game, channel, name, int64(midnight.Sub(prev).Seconds()))
		prev = midnight
	}
	if secs := int64(now.Sub(prev).Seconds()); secs > 0 {
		s.addLocked(now.Format(dayLayout), game, channel, name, secs)
	}
}

// save writes the file if anything changed since the last save.
func (s *watchStats) save() {
	s.mu.Lock()
	if !s.dirty || s.path == "" {
		s.mu.Unlock()
		return
	}
	f := watchStatsFile{Days: make(map[string][]WatchEntry, len(s.days))}
	for day, m := range s.days {
		entries := make([]WatchEntry, 0, len(m))
		for _, e := range m {
			entries = append(entries, *e)
		}
		slices.SortFunc(entries, func(a, b WatchEntry) int { return cmp.Compare(b.Seconds, a.Seconds) })
		f.Days[day] = entries
	}
	s.dirty = false
	s.mu.Unlock()
	if err := config.WriteJSONAtomic(s.path, f); err != nil {
		slog.Warn("can't save the watch time", "err", err)
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
	}
}

// entries calls fn for every entry from the day from on (all days when
// from is empty), oldest first.
func (s *watchStats) entries(from string, fn func(day string, e WatchEntry)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	days := make([]string, 0, len(s.days))
	for day := range s.days {
		if day >= from {
			days = append(days, day)
		}
	}
	slices.Sort(days)
	for _, day := range days {
		for _, e := range s.days[day] {
			fn(day, *e)
		}
	}
}

// saveStatsLoop writes changed watch time every statsSaveEvery. Run saves
// it once more on the way out.
func (m *Miner) saveStatsLoop(ctx context.Context) {
	t := time.NewTicker(statsSaveEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.stats.save()
		}
	}
}

// GameStat is one game's line on the Stats tab.
type GameStat struct {
	Game    string `json:"game"`
	Seconds int64  `json:"seconds"`
	Drops   int    `json:"drops"`
}

// ChannelStat is one channel's line on the Stats tab.
type ChannelStat struct {
	Channel string   `json:"channel"`
	Name    string   `json:"name"`
	Seconds int64    `json:"seconds"`
	Games   []string `json:"games"`
}

// DayStat is the watch time of one day.
type DayStat struct {
	Day     string `json:"day"`
	Seconds int64  `json:"seconds"`
	Drops   int    `json:"drops"`
}

// StatsView is the Stats tab for a range of days.
type StatsView struct {
	From     string        `json:"from,omitempty"`
	To       string        `json:"to"`
	Seconds  int64         `json:"seconds"`
	Drops    int           `json:"drops"`
	Games    []GameStat    `json:"games"`
	Channels []ChannelStat `json:"channels"`
	Days     []DayStat     `json:"days"`
}

// Stats adds up the watch time and claimed drops of the last days days,
// today included; 0 means all of it.
func (m *Miner) Stats(days int) StatsView {
	return m.statsAt(time.Now(), days)
}

func (m *Miner) statsAt(now time.Time, days int) StatsView {
	v := StatsView{To: now.Format(dayLayout), Games: []GameStat{}, Channels: []ChannelStat{}, Days: []DayStat{}}
	if days > 0 {
		v.From = now.AddDate(0, 0, -(days - 1)).Format(dayLayout)
	}
	games := map[string]*GameStat{}
	channels := map[string]*ChannelStat{}
	perDay := map[string]*DayStat{}
	dayStat := func(day string) *DayStat {
		d := perDay[day]
		if d == nil {
			d = &DayStat{Day: day}
			perDay[day] = d
		}
		return d
	}
	gameStat := func(name string) *GameStat {
		g := games[name]
		if g == nil {
			g = &GameStat{Game: name}
			games[name] = g
		}
		return g
	}
	m.stats.entries(v.From, func(day string, e WatchEntry) {
		if day > v.To {
			return
		}
		v.Seconds += e.Seconds
		gameStat(e.Game).Seconds += e.Seconds
		dayStat(day).Seconds += e.Seconds
		c := channels[e.Channel]
		if c == nil {
			c = &ChannelStat{Channel: e.Channel, Name: e.Name}
			channels[e.Channel] = c
		}
		if e.Name != "" {
			c.Name = e.Name
		}
		c.Seconds += e.Seconds
		if !slices.Contains(c.Games, e.Game) {
			c.Games = append(c.Games, e.Game)
		}
	})
	for _, r := range m.history.all() {
		day := r.Time.In(now.Location()).Format(dayLayout)
		if day < v.From || day > v.To {
			continue
		}
		v.Drops++
		dayStat(day).Drops++
		if r.Game != "" {
			gameStat(r.Game).Drops++
		}
	}

	for _, g := range games {
		v.Games = append(v.Games, *g)
	}
	slices.SortFunc(v.Games, func(a, b GameStat) int {
		return cmp.Or(cmp.Compare(b.Seconds, a.Seconds), cmp.Compare(b.Drops, a.Drops), cmp.Compare(a.Game, b.Game))
	})
	for _, c := range channels {
		if c.Name == "" {
			c.Name = c.Channel
		}
		v.Channels = append(v.Channels, *c)
	}
	slices.SortFunc(v.Channels, func(a, b ChannelStat) int {
		return cmp.Or(cmp.Compare(b.Seconds, a.Seconds), cmp.Compare(a.Channel, b.Channel))
	})

	// Every day of the range, empty ones too, so the chart has no holes.
	first := v.From
	if first == "" {
		for day := range perDay {
			if first == "" || day < first {
				first = day
			}
		}
	}
	if first != "" {
		start, _ := time.ParseInLocation(dayLayout, first, now.Location())
		for d := start; d.Format(dayLayout) <= v.To; d = d.AddDate(0, 0, 1) {
			day := d.Format(dayLayout)
			if s := perDay[day]; s != nil {
				v.Days = append(v.Days, *s)
			} else {
				v.Days = append(v.Days, DayStat{Day: day})
			}
		}
	}
	return v
}

// watchTotals returns all-time watch seconds per game and per channel, for
// the metrics.
func (m *Miner) watchTotals() (games, channels map[string]int64) {
	games, channels = map[string]int64{}, map[string]int64{}
	m.stats.entries("", func(_ string, e WatchEntry) {
		games[e.Game] += e.Seconds
		channels[e.Channel] += e.Seconds
	})
	return games, channels
}
