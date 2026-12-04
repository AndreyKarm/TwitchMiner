package miner

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/AndreyKarm/TwitchMiner/internal/config"
	"github.com/AndreyKarm/TwitchMiner/internal/i18n"
	"github.com/AndreyKarm/TwitchMiner/internal/notify"
)

// seenCampaigns remembers which active campaigns were already announced,
// so restarts and inventory reloads don't repeat alerts.
type seenCampaigns struct {
	path   string
	saveMu sync.Mutex
	// ids maps a campaign ID to its end time, used for pruning. Guarded by
	// Miner.mu.
	ids     map[string]time.Time
	existed bool
}

func loadSeenCampaigns(path string) *seenCampaigns {
	s := &seenCampaigns{path: path, ids: map[string]time.Time{}}
	data, err := os.ReadFile(path)
	if err == nil && json.Unmarshal(data, &s.ids) == nil {
		s.existed = true
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("reading seen campaigns", "err", err)
	}
	return s
}

func (s *seenCampaigns) save(snapshot map[string]time.Time) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	if err := config.WriteJSONAtomic(s.path, snapshot); err != nil {
		slog.Error("saving seen campaigns", "err", err)
	}
}

// startedAlertWindow is how recently a campaign must have started to be
// announced as started.
const startedAlertWindow = 24 * time.Hour

// collectStartedLocked marks every active campaign as seen and returns an
// alert for each newly started one the user would mine. The first run only
// records what's already running.
func (m *Miner) collectStartedLocked() (alerts []notify.Message, snapshot map[string]time.Time) {
	seen := m.seen
	if seen == nil {
		return nil, nil
	}
	seeding := !seen.existed
	changed := false
	for _, c := range m.inventory {
		if !c.Active() {
			continue
		}
		if _, ok := seen.ids[c.ID]; ok {
			continue
		}
		seen.ids[c.ID] = c.EndsAt
		changed = true
		// A campaign seen for the first time can be old, for example after
		// adding its game to the watch list; that isn't news.
		if !seeding && m.wouldMineLocked(c) && time.Since(c.StartsAt) < startedAlertWindow {
			alerts = append(alerts, m.campaignAlertLocked(c))
		}
	}
	for id, ends := range seen.ids {
		if time.Since(ends) > 7*24*time.Hour {
			delete(seen.ids, id)
			changed = true
		}
	}
	if seeding {
		seen.existed = true
		changed = true
	}
	if !changed {
		return alerts, nil
	}
	return alerts, maps.Clone(seen.ids)
}

// wouldMineLocked reports whether c belongs to a game the miner would mine
// and still has rewards of a wanted type.
func (m *Miner) wouldMineLocked(c *Campaign) bool {
	if !c.Eligible() || !c.hasWantedUnclaimedBenefits(m.policy.benefits) {
		return false
	}
	return !m.policy.priorityOnly || m.isListedGame(c.Game)
}

func (m *Miner) campaignAlertLocked(c *Campaign) notify.Message {
	lang := m.language()
	lines := []string{i18n.T(lang, "server.alert.game", "game", c.Game.Name)}
	lines = append(lines, i18n.T(lang, "server.alert.ends",
		"time", i18n.FormatTime(lang, c.EndsAt.Local()), "duration", roughDuration(lang, time.Until(c.EndsAt))))
	var rewards []string
	seen := map[string]bool{}
	for _, d := range c.watchDrops() {
		for _, name := range d.wantedUnclaimedBenefits(m.policy.benefits) {
			if !seen[name] {
				seen[name] = true
				rewards = append(rewards, name)
			}
		}
	}
	if len(rewards) > 6 {
		rewards = append(rewards[:6], i18n.T(lang, "server.alert.more", "n", len(rewards)-6))
	}
	if len(rewards) > 0 {
		lines = append(lines, i18n.T(lang, "server.alert.rewards", "rewards", strings.Join(rewards, ", ")))
	}
	return notify.Message{Title: i18n.T(lang, "server.alert.campaign_started", "campaign", c.Name), URL: c.URL(), Lines: lines, Image: c.Game.BoxArtURL}
}

func roughDuration(lang string, d time.Duration) string {
	hours := int(d.Hours())
	switch {
	case hours >= 48:
		return i18n.T(lang, "time.dh", "d", hours/24, "h", hours%24)
	case hours >= 1:
		return i18n.T(lang, "time.hm", "h", hours, "m", int(d.Minutes())%60)
	}
	return i18n.T(lang, "time.m", "m", max(int(d.Minutes()), 0))
}

// deliverStarted saves the seen list and announces newly started campaigns.
func (m *Miner) deliverStarted(alerts []notify.Message, snapshot map[string]time.Time) {
	if snapshot != nil {
		m.seen.save(snapshot)
	}
	for _, a := range alerts {
		m.print(a.Title)
	}
	m.sendAlerts(config.AlertCampaignStarted, alerts...)
}

// sendAlerts delivers messages for one event to every configured channel,
// if the user turned that event on. It runs on its own context so an alert
// about a session ending isn't cancelled with it. Failures are shown in the
// console without secrets.
func (m *Miner) sendAlerts(event string, msgs ...notify.Message) {
	if len(msgs) == 0 {
		return
	}
	s := m.settings.Get()
	if !s.AlertOn(event) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, msg := range msgs {
		msg.Event = event
		for _, err := range m.send(ctx, s, msg) {
			m.print(m.tr("server.console.alert_failed", "error", err))
		}
	}
}

// claimAlertsLocked describes a drop that was just claimed, plus its
// campaign when that claim completed it.
func (m *Miner) claimAlertsLocked(d *Drop) (claimed notify.Message, completed *notify.Message) {
	c := d.Campaign
	n, total := c.claimedCount()
	rewards := d.rewardsText()
	if rewards == "" {
		rewards = d.Name
	}
	image := c.Game.BoxArtURL
	if len(d.Benefits) > 0 && d.Benefits[0].ImageURL != "" {
		image = d.Benefits[0].ImageURL
	}
	lang := m.language()
	game := i18n.T(lang, "server.alert.game", "game", c.Game.Name)
	claimed = notify.Message{
		Title: i18n.T(lang, "server.alert.drop_received", "rewards", rewards),
		URL:   "https://www.twitch.tv/drops/inventory",
		Lines: []string{game, i18n.T(lang, "server.alert.campaign_line", "campaign", c.Name, "n", n, "total", total)},
		Image: image,
	}
	if total > 0 && n == total {
		completed = &notify.Message{
			Title: i18n.T(lang, "server.alert.campaign_completed", "campaign", c.Name),
			URL:   c.URL(),
			Lines: []string{game, i18n.T(lang, "server.alert.all_claimed", "n", total)},
			Image: c.Game.BoxArtURL,
		}
	}
	return claimed, completed
}

// loginAlert asks the user to log in again, with the code so it can be done
// from a phone.
func loginAlert(lang, code, link string) notify.Message {
	return notify.Message{
		Title: i18n.T(lang, "server.alert.login_title"),
		URL:   link,
		Lines: []string{
			i18n.T(lang, "server.alert.login_line1"),
			i18n.T(lang, "server.alert.login_line2", "code", code),
		},
	}
}

// outdatedAlert says Twitch stopped accepting requests the miner relies on.
func outdatedAlert(lang string, ops []string) notify.Message {
	return notify.Message{
		Title: i18n.T(lang, "server.alert.outdated_title"),
		URL:   config.ReleasesURL,
		Lines: []string{
			i18n.T(lang, "server.alert.outdated_line1", "requests", strings.Join(ops, ", ")),
			i18n.T(lang, "server.alert.outdated_line2"),
		},
	}
}

// outdatedChanged reports the Twitch requests the miner can no longer make.
// The dashboard always shows the current list; the console and alerts hear
// about each request once per run.
func (m *Miner) outdatedChanged(ops []string) {
	m.ui.Publish("outdated", ops)
	m.outdatedMu.Lock()
	var fresh []string
	for _, op := range ops {
		if !m.outdatedAlerted[op] {
			m.outdatedAlerted[op] = true
			fresh = append(fresh, op)
		}
	}
	m.outdatedMu.Unlock()
	if len(fresh) == 0 {
		return
	}
	msg := outdatedAlert(m.language(), fresh)
	m.print(msg.Title + ". " + strings.Join(msg.Lines, " "))
	m.goSafe("update alert", func() { m.sendAlerts(config.AlertUpdateNeeded, msg) })
}

func (m *Miner) send(ctx context.Context, s config.Settings, msg notify.Message) []error {
	n := notify.New(s.Proxy)
	var errs []error
	if s.TelegramBotToken != "" && s.TelegramChatID != "" {
		if err := n.Telegram(ctx, s.TelegramBotToken, s.TelegramChatID, msg); err != nil {
			errs = append(errs, err)
		}
	}
	if s.DiscordWebhookURL != "" {
		if err := n.Discord(ctx, s.DiscordWebhookURL, msg); err != nil {
			errs = append(errs, err)
		}
	}
	if s.WebhookURL != "" {
		if err := n.Webhook(ctx, s.WebhookURL, s.WebhookFormat, msg); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

// TestAlert sends a sample alert to one channel ("telegram", "discord" or
// "webhook").
func (m *Miner) TestAlert(ctx context.Context, target string) error {
	s := m.settings.Get()
	msg := notify.Message{
		Event: "test",
		Title: m.tr("server.alert.test_title"),
		Lines: []string{m.tr("server.alert.test_line")},
	}
	n := notify.New(s.Proxy)
	switch target {
	case "telegram":
		if s.TelegramBotToken == "" || s.TelegramChatID == "" {
			return i18n.E("server.error.test_telegram")
		}
		return n.Telegram(ctx, s.TelegramBotToken, s.TelegramChatID, msg)
	case "discord":
		if s.DiscordWebhookURL == "" {
			return i18n.E("server.error.test_discord")
		}
		return n.Discord(ctx, s.DiscordWebhookURL, msg)
	case "webhook":
		if s.WebhookURL == "" {
			return i18n.E("server.error.test_webhook")
		}
		return n.Webhook(ctx, s.WebhookURL, s.WebhookFormat, msg)
	}
	return i18n.E("server.error.unknown_target")
}
