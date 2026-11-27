package config

import (
	"fmt"
	"time"
)

// parseClock reads a time of day written as HH:MM (24-hour) and returns
// the minutes since midnight.
func parseClock(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, fmt.Errorf("%q isn't a time like 08:00", s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// MiningHours is a daily window in local time when mining may run. A window
// whose end is before its start runs past midnight, and one whose start and
// end are equal covers the whole day.
type MiningHours struct {
	Enabled    bool
	Start, End int // minutes since midnight
}

// MiningHours returns the settings' mining window. Times are checked by
// Normalize, so a bad one only occurs in unnormalized settings and turns
// the window off.
func (s Settings) MiningHours() MiningHours {
	start, err1 := parseClock(s.MiningHoursStart)
	end, err2 := parseClock(s.MiningHoursEnd)
	if err1 != nil || err2 != nil {
		return MiningHours{}
	}
	return MiningHours{Enabled: s.MiningHoursEnabled, Start: start, End: end}
}

// Allows reports whether mining may run at t, in t's location.
func (h MiningHours) Allows(t time.Time) bool {
	if !h.Enabled || h.Start == h.End {
		return true
	}
	m := t.Hour()*60 + t.Minute()
	if h.Start < h.End {
		return m >= h.Start && m < h.End
	}
	return m >= h.Start || m < h.End
}

// NextChange returns the next moment after t when Allows changes, or the
// zero time if it never does.
func (h MiningHours) NextChange(t time.Time) time.Time {
	if !h.Enabled || h.Start == h.End {
		return time.Time{}
	}
	next := h.End
	if !h.Allows(t) {
		next = h.Start
	}
	y, mo, d := t.Date()
	at := time.Date(y, mo, d, next/60, next%60, 0, 0, t.Location())
	if !at.After(t) {
		at = time.Date(y, mo, d+1, next/60, next%60, 0, 0, t.Location())
	}
	return at
}
