package miner

import (
	"slices"
	"testing"

	"github.com/AndreyKarm/TwitchMiner/internal/config"
)

func liveChannel(id, login string, g *Game, acl bool) *Channel {
	ch := newChannel(id, login, "", acl)
	ch.stream = &Stream{BroadcastID: "b" + id, DropsEnabled: true, Game: g}
	return ch
}

func TestPreferredChannelRanksFirstWithinItsGame(t *testing.T) {
	s := config.Defaults()
	s.PreferredChannels = []string{"cooldee__", "second"}
	m := testMiner(s)
	tarkov := testCampaign(m, "Tarkov", dropSpec{id: "t", name: "T", minutes: 30})
	rust := testCampaign(m, "Rust", dropSpec{id: "r", name: "R", minutes: 30})
	m.wanted = []*Game{rust.Game, tarkov.Game}

	big := liveChannel("1", "bigstreamer", tarkov.Game, true)
	fav := liveChannel("2", "CoolDee__", tarkov.Game, false)
	second := liveChannel("3", "second", tarkov.Game, false)
	rustCh := liveChannel("4", "rustguy", rust.Game, false)

	m.watching = big
	if !m.shouldSwitchLocked(fav) {
		t.Error("a preferred channel should win over an allow-list channel of the same game")
	}
	m.watching = fav
	if m.shouldSwitchLocked(big) || m.shouldSwitchLocked(second) {
		t.Error("should stay on the most preferred channel")
	}
	if !m.shouldSwitchLocked(rustCh) {
		t.Error("game priority still comes before preferred channels")
	}

	chs := []*Channel{big, second, rustCh, fav}
	slices.SortStableFunc(chs, m.comparePriorityLocked)
	var got []string
	for _, ch := range chs {
		got = append(got, ch.Login)
	}
	if want := []string{"rustguy", "CoolDee__", "second", "bigstreamer"}; !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestBlockedChannelIsNeverWatched(t *testing.T) {
	s := config.Defaults()
	s.BlockedChannels = []string{"spammer"}
	m := testMiner(s)
	g := testCampaign(m, "Tarkov", dropSpec{id: "t", name: "T", minutes: 30}).Game
	m.wanted = []*Game{g}

	blocked := liveChannel("1", "Spammer", g, true)
	other := liveChannel("2", "other", g, false)
	if m.canWatchLocked(blocked) {
		t.Error("a blocked channel must not be watchable, even from a campaign's allow list")
	}
	m.watching = other
	if m.shouldSwitchLocked(blocked) && m.canWatchLocked(blocked) {
		t.Error("should never switch to a blocked channel")
	}
	m.watching = blocked
	if !m.shouldSwitchLocked(other) {
		t.Error("should leave a channel that became blocked")
	}
}

func TestNewlyLivePreferredTriggersOneReload(t *testing.T) {
	s := config.Defaults()
	s.GamesToWatch = []string{"Tarkov"}
	s.PreferredChannels = []string{"cooldee__", "tracked"}
	m := testMiner(s)
	tarkov := &Game{ID: "g-Tarkov", Name: "Tarkov"}

	fav := liveChannel("1", "cooldee__", tarkov, false)
	tracked := liveChannel("2", "tracked", tarkov, false)
	m.channels[tracked.ID] = tracked
	chatting := liveChannel("3", "cooldee__", &Game{ID: "g-chat", Name: "Just Chatting"}, false)

	if !m.newlyLivePreferredLocked(fav) {
		t.Fatal("an untracked preferred channel on a listed game should trigger a reload")
	}
	if m.newlyLivePreferredLocked(tracked) {
		t.Error("a channel already tracked needs no reload")
	}
	if m.newlyLivePreferredLocked(chatting) {
		t.Error("a preferred channel on an unlisted game needs no reload")
	}

	if names := m.notePreferredLocked([]*Channel{fav}); len(names) != 1 || !m.inventoryPending {
		t.Fatalf("names = %v, pending = %v", names, m.inventoryPending)
	}
	if m.newlyLivePreferredLocked(fav) {
		t.Error("the same broadcast must not trigger a second reload")
	}
	fav.stream.BroadcastID = "next"
	if !m.newlyLivePreferredLocked(fav) {
		t.Error("a new broadcast should trigger a reload again")
	}
}
