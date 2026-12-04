package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func init() { passwordIterations = 1000 }

func TestOpWithMergesNestedVariables(t *testing.T) {
	op := OpGameDirectory.With(map[string]any{
		"slug":    "rust",
		"options": map[string]any{"systemFilters": []any{"DROPS_ENABLED"}},
	})
	opts := op.Variables["options"].(map[string]any)
	if op.Variables["slug"] != "rust" || opts["sort"] != "RELEVANCE" {
		t.Fatalf("defaults lost while merging: %v", op.Variables)
	}
	if f := opts["systemFilters"].([]any); len(f) != 1 {
		t.Fatalf("override not applied: %v", opts)
	}
	if base := OpGameDirectory.Variables["options"].(map[string]any)["systemFilters"].([]any); len(base) != 0 {
		t.Fatal("With must not modify the shared operation")
	}
}

func TestStorePatchValidatesAndPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	st, err := LoadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := st.Patch([]byte(`{"games_to_watch":[" Rust ","rust","","Apex Legends"],"connection_quality":42}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Rust", "Apex Legends"}; !slices.Equal(s.GamesToWatch, want) {
		t.Fatalf("games = %v, want %v", s.GamesToWatch, want)
	}
	if s.ConnectionQuality != 6 {
		t.Fatalf("quality should clamp to 6, got %d", s.ConnectionQuality)
	}

	if _, err := st.Patch([]byte(`{"proxy":"ftp://nope"}`)); err == nil {
		t.Fatal("unsupported proxy scheme should be rejected")
	}
	if st.Get().Proxy != "" {
		t.Fatal("a rejected patch must not change settings")
	}

	reloaded, err := LoadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Get().GamesToWatch; !slices.Equal(got, s.GamesToWatch) {
		t.Fatalf("persisted games = %v", got)
	}
}

func TestSecretsStayServerSide(t *testing.T) {
	st, err := LoadStore(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	const token = "123456:ABCDEFGHIJKLMNOPQRSTUVWXYZ_abc"
	const hook = "https://discord.com/api/webhooks/123/abc-DEF_1"
	if _, err := st.Patch([]byte(`{"telegram_bot_token":"` + token + `","telegram_chat_id":"-100123","discord_webhook_url":"` + hook + `"}`)); err != nil {
		t.Fatal(err)
	}

	pub := st.Get().Public()
	if pub.TelegramBotToken != "" || pub.DiscordWebhookURL != "" {
		t.Fatal("Public must blank the secrets")
	}
	if !pub.TelegramConfigured || !pub.DiscordConfigured || pub.TelegramChatID != "-100123" {
		t.Fatalf("Public flags wrong: %+v", pub)
	}

	// A form that sends blank secrets keeps the saved ones.
	s, err := st.Patch([]byte(`{"telegram_bot_token":"","discord_webhook_url":"","telegram_chat_id":"@drops_chan"}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.TelegramBotToken != token || s.DiscordWebhookURL != hook || s.TelegramChatID != "@drops_chan" {
		t.Fatalf("blank secrets should be kept: %+v", s)
	}

	s, err = st.Patch([]byte(`{"clear_discord":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.DiscordWebhookURL != "" || s.TelegramBotToken != token {
		t.Fatal("clear_discord should remove only the webhook")
	}

	_, err = st.Patch([]byte(`{"discord_webhook_url":"https://evil.example/api/webhooks/1/x"}`))
	if err == nil || strings.Contains(err.Error(), "evil") {
		t.Fatalf("bad webhook must be rejected without echoing it, got %v", err)
	}
}

func TestGenericWebhookIsSecret(t *testing.T) {
	st, err := LoadStore(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Get().WebhookFormat != WebhookJSON {
		t.Fatalf("default format = %q", st.Get().WebhookFormat)
	}
	const hook = "http://homeassistant.local:8123/api/webhook/secret-id"
	s, err := st.Patch([]byte(`{"webhook_url":"` + hook + `","webhook_format":"text"}`))
	if err != nil {
		t.Fatal(err)
	}
	if pub := s.Public(); pub.WebhookURL != "" || !pub.WebhookConfigured || pub.WebhookFormat != WebhookText {
		t.Fatalf("Public must hide the URL but say it's set: %+v", pub)
	}
	if s, _ = st.Patch([]byte(`{"webhook_url":"","webhook_format":"bogus"}`)); s.WebhookURL != hook || s.WebhookFormat != WebhookJSON {
		t.Fatalf("a blank URL keeps the saved one and an unknown format means JSON: %q %q", s.WebhookURL, s.WebhookFormat)
	}
	if s, _ = st.Patch([]byte(`{"clear_webhook":true}`)); s.WebhookURL != "" {
		t.Fatal("clear_webhook should remove the URL")
	}
	for _, bad := range []string{"ftp://secret-host/x", "secret-host/hook", "https://"} {
		_, err := st.Patch([]byte(`{"webhook_url":"` + bad + `"}`))
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%q must be rejected without echoing it, got %v", bad, err)
		}
	}
}

func TestAlertEventsDefaultOnAndPatchIndividually(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	// An older settings file has no alert_events at all.
	if err := os.WriteFile(path, []byte(`{"games_to_watch":["Rust"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := LoadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range AlertEvents {
		if !st.Get().AlertOn(e) {
			t.Fatalf("%s should default to on", e)
		}
	}
	s, err := st.Patch([]byte(`{"alert_events":{"drop_claimed":false,"bogus":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.AlertOn(AlertDropClaimed) || !s.AlertOn(AlertCampaignStarted) || len(s.AlertEvents) != len(AlertEvents) {
		t.Fatalf("patch should switch off one event only and drop unknown keys: %v", s.AlertEvents)
	}
}

func TestDashboardPassword(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	st, err := LoadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Patch([]byte(`{"dashboard_password":"short"}`)); err == nil {
		t.Fatal("a short password must be refused")
	}
	if _, err := st.Patch([]byte(`{"dashboard_password_hash":"pbkdf2-sha256$1$AAAA$AAAA"}`)); err != nil {
		t.Fatal(err)
	}
	if st.PasswordHash() != "" {
		t.Fatal("a patch must not set the hash directly")
	}

	s, err := st.Patch([]byte(`{"dashboard_password":"correct horse"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(s.DashboardPasswordHash, "correct horse") || CheckPassword(s.DashboardPasswordHash, "wrong horse") {
		t.Fatal("the saved hash should match only the new password")
	}
	pub := s.Public()
	if pub.DashboardPasswordHash != "" || !pub.DashboardPasswordSet {
		t.Fatalf("Public must hide the hash and say it's set: %+v", pub)
	}
	reloaded, err := LoadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.PasswordHash() != s.DashboardPasswordHash {
		t.Fatal("the password should be saved")
	}

	if s, err = st.Patch([]byte(`{"clear_dashboard_password":true}`)); err != nil || s.DashboardPasswordHash != "" {
		t.Fatalf("clearing the password: %v", err)
	}
}

func TestFixedPasswordCantBeChanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	st, err := LoadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FixPassword("from the environment"); err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(st.PasswordHash(), "from the environment") || !st.Get().Public().DashboardPasswordFixed {
		t.Fatal("the fixed password should apply")
	}
	if _, err := st.Patch([]byte(`{"dashboard_password":"something else"}`)); err == nil {
		t.Fatal("a fixed password can't be changed from the dashboard")
	}
	if _, err := st.Patch([]byte(`{"games_to_watch":["Rust"]}`)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "pbkdf2") {
		t.Fatal("a fixed password must never be written to the settings file")
	}
	// The same password hashes the same way, so sign-ins survive restarts.
	other, _ := LoadStore(filepath.Join(t.TempDir(), "settings.json"))
	other.FixPassword("from the environment")
	if other.PasswordHash() != st.PasswordHash() {
		t.Fatal("a fixed password's hash should be stable")
	}
}

func TestProxyPasswordMasked(t *testing.T) {
	st, err := LoadStore(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	const proxy = "http://user:hunter22@proxy.example:3128"
	if _, err := st.Patch([]byte(`{"proxy":"` + proxy + `"}`)); err != nil {
		t.Fatal(err)
	}
	shown := st.Get().Public().Proxy
	if strings.Contains(shown, "hunter22") || !strings.Contains(shown, "user") {
		t.Fatalf("the dashboard should see the proxy without its password: %q", shown)
	}
	// Saving the form unchanged sends the masked URL back.
	s, err := st.Patch([]byte(`{"proxy":"` + shown + `"}`))
	if err != nil || s.Proxy != proxy {
		t.Fatalf("the masked proxy should keep the saved one: %q, %v", s.Proxy, err)
	}
}

func TestMiningHours(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 11, 27, h, m, 0, 0, time.UTC) }
	day := MiningHours{Enabled: true, Start: 8 * 60, End: 23 * 60}
	night := MiningHours{Enabled: true, Start: 22 * 60, End: 6 * 60}
	for _, c := range []struct {
		h    MiningHours
		t    time.Time
		want bool
	}{
		{day, at(7, 59), false},
		{day, at(8, 0), true},
		{day, at(22, 59), true},
		{day, at(23, 0), false},
		{night, at(23, 30), true},
		{night, at(5, 59), true},
		{night, at(12, 0), false},
		{MiningHours{Enabled: true, Start: 60, End: 60}, at(3, 0), true},
		{MiningHours{Start: 8 * 60, End: 9 * 60}, at(3, 0), true},
	} {
		if got := c.h.Allows(c.t); got != c.want {
			t.Errorf("%+v at %s: %v, want %v", c.h, c.t.Format("15:04"), got, c.want)
		}
	}
	if got := day.NextChange(at(12, 0)); !got.Equal(at(23, 0)) {
		t.Errorf("next change from noon = %v", got)
	}
	if got := day.NextChange(at(23, 30)); !got.Equal(at(8, 0).AddDate(0, 0, 1)) {
		t.Errorf("next change late at night = %v", got)
	}

	st, err := LoadStore(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Patch([]byte(`{"mining_hours_start":"25:00"}`)); err == nil {
		t.Fatal("an impossible time must be refused")
	}
	s, err := st.Patch([]byte(`{"mining_hours_enabled":true,"mining_hours_start":"22:00","mining_hours_end":"06:30"}`))
	if err != nil {
		t.Fatal(err)
	}
	if h := s.MiningHours(); !h.Enabled || h.Start != 22*60 || h.End != 6*60+30 {
		t.Fatalf("mining hours = %+v", h)
	}
}

func TestLoadStoreRepairsBadHours(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"mining_hours_enabled":true,"mining_hours_start":"noon"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := LoadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Get().MiningHoursEnabled {
		t.Fatal("unreadable mining hours should be switched off, not stop the miner")
	}
}

func TestPreferredChannelsNormalized(t *testing.T) {
	st, err := LoadStore(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Get().PreferredCheckMinutes != 30 {
		t.Fatalf("default preferred check = %d, want 30", st.Get().PreferredCheckMinutes)
	}
	s, err := st.Patch([]byte(`{"preferred_channels":[" Cooldee__ ","@cooldee__","https://www.twitch.tv/Other_One/videos",""],"preferred_check_minutes":0}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"cooldee__", "other_one"}; !slices.Equal(s.PreferredChannels, want) {
		t.Fatalf("preferred = %v, want %v", s.PreferredChannels, want)
	}
	if s.PreferredCheckMinutes != 1 {
		t.Fatalf("preferred check should clamp to 1, got %d", s.PreferredCheckMinutes)
	}
	if _, err := st.Patch([]byte(`{"preferred_channels":["not a name"]}`)); err == nil {
		t.Fatal("a name with spaces should be rejected")
	}
}

func TestBlockedChannels(t *testing.T) {
	st, err := LoadStore(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := st.Patch([]byte(`{"blocked_channels":["@Spammer","spammer","twitch.tv/other"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"spammer", "other"}; !slices.Equal(s.BlockedChannels, want) {
		t.Fatalf("blocked = %v, want %v", s.BlockedChannels, want)
	}
	_, err = st.Patch([]byte(`{"preferred_channels":["Other"]}`))
	if err == nil || !strings.Contains(err.Error(), "other") {
		t.Fatalf("a channel both preferred and blocked should be refused by name, got %v", err)
	}
}

func TestLoadStoreRepairsBadPreferredChannels(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"preferred_channels":["bad name!"],"proxy":"http://host:8080"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := LoadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if s := st.Get(); len(s.PreferredChannels) != 0 || s.Proxy == "" {
		t.Fatalf("bad preferred channels should be dropped and nothing else: %+v", s)
	}
}

func TestLoadStoreFillsMissingBenefits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"mining_benefits":{"BADGE":false,"BOGUS":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := LoadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	b := st.Get().MiningBenefits
	if b["BADGE"] || !b["EMOTE"] || len(b) != len(BenefitTypes) {
		t.Fatalf("benefits = %v", b)
	}
}
