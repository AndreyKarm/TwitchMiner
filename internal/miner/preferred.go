package miner

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/AndreyKarm/TwitchMiner/internal/config"
	"github.com/AndreyKarm/TwitchMiner/internal/twitch"
)

// Preferred channels are watched ahead of other channels streaming the same
// game. The directory only lists a game's most-watched streams, so they're
// looked up by name whenever channels are gathered or campaigns discovered,
// and checked every preferredEvery for having gone live in between.

// lookupChannels reads the channels behind logins, live or not, 20 per
// batched request. Logins Twitch doesn't know are left out.
func (m *Miner) lookupChannels(ctx context.Context, logins []string) ([]*Channel, error) {
	var (
		out   []*Channel
		first error
	)
	for batch := range slices.Chunk(logins, 20) {
		ops := make([]any, len(batch))
		for i, login := range batch {
			ops[i] = config.OpGetStreamInfo.With(map[string]any{"channel": login})
		}
		resps, err := m.gql.Do(ctx, ops...)
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		// Batched replies come back in request order.
		for i, r := range resps {
			var info rawStreamInfo
			if i >= len(batch) || twitch.Decode(twitch.Dig(r, "data", "user"), &info) != nil || info.ID == "" {
				continue
			}
			ch := newChannel(info.ID, batch[i], info.DisplayName, false)
			ch.stream = info.toStream()
			out = append(out, ch)
		}
	}
	return out, first
}

// livePreferred returns the preferred channels that are live, for keep to
// narrow down under m.mu. The channels aren't shared with anything yet.
func (m *Miner) livePreferred(ctx context.Context, keep func(*Channel) bool) []*Channel {
	m.mu.Lock()
	logins := slices.Clone(m.policy.preferred)
	m.mu.Unlock()
	if len(logins) == 0 {
		return nil
	}
	chs, err := m.lookupChannels(ctx, logins)
	if err != nil && ctx.Err() == nil {
		slog.Warn("looking up preferred channels failed", "err", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.DeleteFunc(chs, func(ch *Channel) bool { return !ch.Online() || !keep(ch) })
}

// preferredLoop checks for preferred channels going live every
// preferredEvery, starting over when that setting changes.
func (m *Miner) preferredLoop(ctx context.Context) {
	for {
		m.mu.Lock()
		wait := m.policy.preferredEvery
		m.mu.Unlock()
		t := time.NewTimer(max(wait, time.Minute))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-m.preferredReset:
			t.Stop()
			continue
		case <-t.C:
		}
		m.checkPreferred(ctx)
	}
}

// checkPreferred reloads the campaigns when a preferred channel the miner
// doesn't track went live with a listed or wanted game. When Twitch hides
// its campaign list, the reload is what finds the campaigns that channel
// carries; then channels are gathered again, which picks it up and watches
// it if it ranks first. Each broadcast triggers one reload at most.
func (m *Miner) checkPreferred(ctx context.Context) {
	m.mu.Lock()
	ready := m.inventoryLoaded && !m.idleLocked() && len(m.policy.preferred) > 0
	m.mu.Unlock()
	if !ready {
		return
	}
	found := m.livePreferred(ctx, m.newlyLivePreferredLocked)
	m.mu.Lock()
	names := m.notePreferredLocked(found)
	m.mu.Unlock()
	if len(names) > 0 {
		m.print("Preferred channel live: " + strings.Join(names, ", ") + ". Reloading campaigns...")
	}
}

// newlyLivePreferredLocked reports whether the live preferred channel ch is
// worth a reload: untracked, streaming a listed or wanted game, and in a
// broadcast that hasn't triggered one yet.
func (m *Miner) newlyLivePreferredLocked(ch *Channel) bool {
	if m.channels[ch.ID] != nil || m.preferredNoted[ch.ID] == ch.stream.BroadcastID {
		return false
	}
	return m.wantedIndexLocked(ch.Game()) >= 0 || m.isListedGame(ch.Game())
}

// notePreferredLocked queues a campaign reload for preferred channels that
// went live, remembering their broadcasts, and names them for the console.
func (m *Miner) notePreferredLocked(found []*Channel) []string {
	if len(found) == 0 {
		return nil
	}
	if m.preferredNoted == nil {
		m.preferredNoted = map[string]string{}
	}
	names := make([]string, len(found))
	for i, ch := range found {
		m.preferredNoted[ch.ID] = ch.stream.BroadcastID
		names[i] = fmt.Sprintf("%s (%s)", ch.Name(), ch.Game().Name)
	}
	m.inventoryPending = true
	signal(m.stateCh)
	return names
}
