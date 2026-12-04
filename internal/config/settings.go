package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/AndreyKarm/TwitchMiner/internal/i18n"
)

// Benefit distribution types Twitch reports for drop rewards.
var BenefitTypes = []string{"BADGE", "EMOTE", "DIRECT_ENTITLEMENT", "UNKNOWN"}

// Alert events a user can turn on or off.
const (
	AlertCampaignStarted   = "campaign_started"
	AlertDropClaimed       = "drop_claimed"
	AlertCampaignCompleted = "campaign_completed"
	AlertLoginRequired     = "login_required"
	AlertUpdateNeeded      = "update_needed"
)

// AlertEvents lists every alert event; all are on by default.
var AlertEvents = []string{AlertCampaignStarted, AlertDropClaimed, AlertCampaignCompleted, AlertLoginRequired, AlertUpdateNeeded}

// Settings are the user's persisted preferences.
type Settings struct {
	// GamesToWatch is the ordered priority list of game names.
	GamesToWatch []string `json:"games_to_watch"`
	// PriorityListOnly restricts mining to GamesToWatch. When false, other
	// eligible games are mined as fallback after the listed ones.
	PriorityListOnly bool `json:"priority_list_only"`
	// MiningBenefits selects which reward types are worth mining.
	MiningBenefits map[string]bool `json:"mining_benefits"`
	// DropNameBlacklist holds case-insensitive substrings of drop names to skip.
	DropNameBlacklist []string `json:"drop_name_blacklist"`
	// AllowUnlinkedCampaigns mines campaigns whose game account isn't linked.
	AllowUnlinkedCampaigns bool `json:"allow_unlinked_campaigns"`
	// SkipUnfinishableDrops skips drops that need more watching than the
	// time left before they end. When off they're mined anyway, with a
	// warning.
	SkipUnfinishableDrops bool `json:"skip_unfinishable_drops"`
	// ConnectionQuality (1-6) scales HTTP timeouts for slow connections.
	ConnectionQuality int `json:"connection_quality"`
	// RefreshIntervalMinutes is how often the inventory is reloaded.
	RefreshIntervalMinutes int `json:"minimum_refresh_interval_minutes"`
	// CampaignCheckMinutes is how often to look for new campaigns while a
	// listed game has nothing to mine and Twitch hides its campaign list.
	CampaignCheckMinutes int `json:"campaign_check_minutes"`
	// PreferredChannels is an ordered list of channel logins watched ahead
	// of other channels streaming the same game.
	PreferredChannels []string `json:"preferred_channels"`
	// PreferredCheckMinutes is how often to look for preferred channels
	// that went live since the channel list was last gathered.
	PreferredCheckMinutes int `json:"preferred_check_minutes"`
	// BlockedChannels lists channel logins that are never watched.
	BlockedChannels []string `json:"blocked_channels"`
	// HideExpiredAfterHours is how long an ended campaign stays in the
	// dashboard's inventory; 0 hides it as soon as it ends.
	HideExpiredAfterHours int `json:"hide_expired_after_hours"`
	// CheckUpdates looks for newer TwitchMiner releases on GitHub.
	CheckUpdates bool `json:"check_updates"`
	// Language is a catalog code from i18n.Languages, or "" to follow the
	// browser. Server messages use English when it's "".
	Language string `json:"language"`
	// Proxy is an optional http(s) or socks5 proxy URL.
	Proxy string `json:"proxy"`
	// PriorityEndingSoonest orders the listed games by their soonest-ending
	// campaign instead of by list position.
	PriorityEndingSoonest bool `json:"priority_ending_soonest"`
	// Telegram and Discord receive an alert when a campaign starts. The bot
	// token and webhook URL are secrets and never leave the server.
	TelegramBotToken  string `json:"telegram_bot_token"`
	TelegramChatID    string `json:"telegram_chat_id"`
	DiscordWebhookURL string `json:"discord_webhook_url"`
	// WebhookURL receives alerts in WebhookFormat ("json" or "text"). It's
	// a secret, since services often take their token in the URL.
	WebhookURL    string `json:"webhook_url"`
	WebhookFormat string `json:"webhook_format"`
	// AlertEvents chooses which events send an alert, keyed by the Alert*
	// constants.
	AlertEvents map[string]bool `json:"alert_events"`
	// MiningHoursEnabled limits watching to the daily window from
	// MiningHoursStart to MiningHoursEnd (HH:MM, local time).
	MiningHoursEnabled bool   `json:"mining_hours_enabled"`
	MiningHoursStart   string `json:"mining_hours_start"`
	MiningHoursEnd     string `json:"mining_hours_end"`
	// DashboardPasswordHash, when set, makes the dashboard ask for a
	// password. Patches set it through dashboard_password, never directly.
	DashboardPasswordHash string `json:"dashboard_password_hash"`
	// DashboardPasswordFixed means the password comes from the command line
	// or environment, which the dashboard can't change. It's never saved.
	DashboardPasswordFixed bool `json:"-"`
}

// PublicSettings is what the dashboard sees: secrets are blanked and
// replaced by flags saying whether they're set.
type PublicSettings struct {
	Settings
	TelegramTokenSet       bool `json:"telegram_token_set"`
	TelegramConfigured     bool `json:"telegram_configured"`
	DiscordConfigured      bool `json:"discord_configured"`
	WebhookConfigured      bool `json:"webhook_configured"`
	DashboardPasswordSet   bool `json:"dashboard_password_set"`
	DashboardPasswordFixed bool `json:"dashboard_password_fixed"`
}

// Public returns the settings with secrets removed. A proxy password is
// masked; sending the masked URL back keeps the saved one.
func (s Settings) Public() PublicSettings {
	p := PublicSettings{
		Settings:               s.Clone(),
		TelegramTokenSet:       s.TelegramBotToken != "",
		TelegramConfigured:     s.TelegramBotToken != "" && s.TelegramChatID != "",
		DiscordConfigured:      s.DiscordWebhookURL != "",
		WebhookConfigured:      s.WebhookURL != "",
		DashboardPasswordSet:   s.DashboardPasswordHash != "",
		DashboardPasswordFixed: s.DashboardPasswordFixed,
	}
	p.TelegramBotToken = ""
	p.DiscordWebhookURL = ""
	p.WebhookURL = ""
	p.DashboardPasswordHash = ""
	p.Proxy = redactProxy(s.Proxy)
	return p
}

// redactProxy masks the password in a proxy URL.
func redactProxy(proxy string) string {
	u, err := url.Parse(proxy)
	if err != nil || u.User == nil {
		return proxy
	}
	if _, ok := u.User.Password(); !ok {
		return proxy
	}
	return u.Redacted()
}

var (
	telegramTokenPattern  = regexp.MustCompile(`^\d+:[A-Za-z0-9_-]{20,}$`)
	telegramChatPattern   = regexp.MustCompile(`^(-?\d+|@[A-Za-z0-9_]{4,})$`)
	discordWebhookPattern = regexp.MustCompile(`^https://(?:(?:ptb|canary)\.)?discord(?:app)?\.com/api/webhooks/\d+/[A-Za-z0-9_-]+$`)
)

// Defaults returns the settings used for a fresh install.
func Defaults() Settings {
	benefits := make(map[string]bool, len(BenefitTypes))
	for _, t := range BenefitTypes {
		benefits[t] = true
	}
	events := make(map[string]bool, len(AlertEvents))
	for _, e := range AlertEvents {
		events[e] = true
	}
	return Settings{
		GamesToWatch:           []string{},
		PriorityListOnly:       true,
		MiningBenefits:         benefits,
		AlertEvents:            events,
		DropNameBlacklist:      []string{},
		ConnectionQuality:      1,
		RefreshIntervalMinutes: 30,
		CampaignCheckMinutes:   5,
		PreferredChannels:      []string{},
		PreferredCheckMinutes:  30,
		BlockedChannels:        []string{},
		WebhookFormat:          WebhookJSON,
		CheckUpdates:           true,
		HideExpiredAfterHours:  24,
		MiningHoursStart:       "08:00",
		MiningHoursEnd:         "23:00",
	}
}

// Clone returns a deep copy so callers can't mutate shared slices or maps.
func (s Settings) Clone() Settings {
	out := s
	out.GamesToWatch = append([]string{}, s.GamesToWatch...)
	out.DropNameBlacklist = append([]string{}, s.DropNameBlacklist...)
	out.PreferredChannels = append([]string{}, s.PreferredChannels...)
	out.BlockedChannels = append([]string{}, s.BlockedChannels...)
	out.MiningBenefits = make(map[string]bool, len(s.MiningBenefits))
	maps.Copy(out.MiningBenefits, s.MiningBenefits)
	out.AlertEvents = make(map[string]bool, len(s.AlertEvents))
	maps.Copy(out.AlertEvents, s.AlertEvents)
	return out
}

// AlertOn reports whether alerts for event are enabled.
func (s Settings) AlertOn(event string) bool { return s.AlertEvents[event] }

// Normalize trims and deduplicates lists and clamps numbers into range. It
// returns an error only for values it can't repair, such as a bad proxy URL.
func (s *Settings) Normalize() error {
	s.GamesToWatch = UniqueFold(s.GamesToWatch)
	s.DropNameBlacklist = UniqueFold(s.DropNameBlacklist)
	preferred, err := channelLogins(s.PreferredChannels)
	if err != nil {
		return err
	}
	s.PreferredChannels = preferred
	blocked, err := channelLogins(s.BlockedChannels)
	if err != nil {
		return err
	}
	s.BlockedChannels = blocked
	for _, login := range blocked {
		if slices.Contains(preferred, login) {
			return i18n.E("server.error.both_lists", "channel", login)
		}
	}
	if s.MiningBenefits == nil {
		s.MiningBenefits = map[string]bool{}
	}
	for k := range s.MiningBenefits {
		if !isBenefitType(k) {
			delete(s.MiningBenefits, k)
		}
	}
	for _, t := range BenefitTypes {
		if _, ok := s.MiningBenefits[t]; !ok {
			s.MiningBenefits[t] = true
		}
	}
	s.AlertEvents = normalizeFlags(s.AlertEvents, AlertEvents)
	s.ConnectionQuality = min(max(s.ConnectionQuality, 1), 6)
	s.RefreshIntervalMinutes = min(max(s.RefreshIntervalMinutes, 5), 24*60)
	s.CampaignCheckMinutes = min(max(s.CampaignCheckMinutes, 1), 24*60)
	s.PreferredCheckMinutes = min(max(s.PreferredCheckMinutes, 1), 24*60)
	s.HideExpiredAfterHours = min(max(s.HideExpiredAfterHours, 0), 90*24)
	s.Proxy = strings.TrimSpace(s.Proxy)
	if s.Proxy != "" {
		u, err := url.Parse(s.Proxy)
		if err != nil || u.Host == "" {
			return i18n.E("server.error.proxy_url")
		}
		switch u.Scheme {
		case "http", "https", "socks5", "socks5h":
		default:
			return i18n.E("server.error.proxy_scheme", "scheme", u.Scheme)
		}
	}
	// Errors below never repeat the submitted values, which may be secrets.
	s.TelegramBotToken = strings.TrimSpace(s.TelegramBotToken)
	s.TelegramChatID = strings.TrimSpace(s.TelegramChatID)
	s.DiscordWebhookURL = strings.TrimSpace(s.DiscordWebhookURL)
	if s.TelegramBotToken != "" && !telegramTokenPattern.MatchString(s.TelegramBotToken) {
		return i18n.E("server.error.telegram_token")
	}
	if s.TelegramChatID != "" && !telegramChatPattern.MatchString(s.TelegramChatID) {
		return i18n.E("server.error.telegram_chat")
	}
	if s.DiscordWebhookURL != "" && !discordWebhookPattern.MatchString(s.DiscordWebhookURL) {
		return i18n.E("server.error.discord_webhook")
	}
	s.WebhookURL = strings.TrimSpace(s.WebhookURL)
	if s.WebhookURL != "" {
		u, err := url.Parse(s.WebhookURL)
		if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
			return i18n.E("server.error.webhook_url")
		}
	}
	if s.WebhookFormat != WebhookText {
		s.WebhookFormat = WebhookJSON
	}
	s.MiningHoursStart = strings.TrimSpace(s.MiningHoursStart)
	s.MiningHoursEnd = strings.TrimSpace(s.MiningHoursEnd)
	if _, err := parseClock(s.MiningHoursStart); err != nil {
		return i18n.E("server.error.hours_start", "value", s.MiningHoursStart)
	}
	if _, err := parseClock(s.MiningHoursEnd); err != nil {
		return i18n.E("server.error.hours_end", "value", s.MiningHoursEnd)
	}
	s.Language = strings.TrimSpace(s.Language)
	if s.Language != "" && !i18n.Known(s.Language) {
		return i18n.E("server.error.language", "value", s.Language)
	}
	if s.DashboardPasswordHash != "" && !validPasswordHash(s.DashboardPasswordHash) {
		return errors.New("the saved dashboard password is unreadable")
	}
	return nil
}

// secretFields are kept as they are when a patch sends them blank, so the
// dashboard can save other fields without knowing the secrets.
var secretFields = []string{"telegram_bot_token", "discord_webhook_url", "webhook_url"}

// Webhook body formats.
const (
	WebhookJSON = "json"
	WebhookText = "text"
)

var errNotObject = errors.New("invalid settings: expected a JSON object")

// preparePatch drops blank secrets from a patch, expands the clear_*
// actions and turns a new dashboard_password into its hash. fixedPassword
// refuses password changes. Its errors are meant for the user.
func preparePatch(patch []byte, fixedPassword bool) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(patch, &fields); err != nil || fields == nil {
		return nil, errNotObject
	}
	for _, key := range secretFields {
		if v, ok := fields[key]; ok && (string(v) == `""` || string(v) == "null") {
			delete(fields, key)
		}
	}
	if string(fields["clear_telegram"]) == "true" {
		fields["telegram_bot_token"] = json.RawMessage(`""`)
		fields["telegram_chat_id"] = json.RawMessage(`""`)
	}
	if string(fields["clear_discord"]) == "true" {
		fields["discord_webhook_url"] = json.RawMessage(`""`)
	}
	if string(fields["clear_webhook"]) == "true" {
		fields["webhook_url"] = json.RawMessage(`""`)
	}

	// The hash is only ever computed here, never taken from a patch.
	delete(fields, "dashboard_password_hash")
	var password string
	if raw, ok := fields["dashboard_password"]; ok {
		if err := json.Unmarshal(raw, &password); err != nil {
			return nil, errors.New("invalid settings: the dashboard password must be text")
		}
	}
	clearPassword := string(fields["clear_dashboard_password"]) == "true"
	if (password != "" || clearPassword) && fixedPassword {
		return nil, i18n.E("server.error.password_fixed")
	}
	switch {
	case clearPassword:
		fields["dashboard_password_hash"] = json.RawMessage(`""`)
	case password != "":
		if err := checkNewPassword(password); err != nil {
			return nil, err
		}
		hash, err := HashPassword(password)
		if err != nil {
			return nil, err
		}
		fields["dashboard_password_hash"], _ = json.Marshal(hash)
	}
	for _, action := range []string{"clear_telegram", "clear_discord", "clear_webhook", "clear_dashboard_password", "dashboard_password"} {
		delete(fields, action)
	}
	return json.Marshal(fields)
}

// normalizeFlags drops unknown keys and turns missing known keys on.
func normalizeFlags(flags map[string]bool, known []string) map[string]bool {
	out := make(map[string]bool, len(known))
	for _, k := range known {
		v, ok := flags[k]
		out[k] = !ok || v
	}
	return out
}

func isBenefitType(t string) bool { return slices.Contains(BenefitTypes, t) }

var channelLoginPattern = regexp.MustCompile(`^[a-z0-9_]{1,25}$`)

// channelLogins turns channel names, @names and channel page URLs into
// lowercase logins, dropping blanks and duplicates.
func channelLogins(values []string) ([]string, error) {
	out := make([]string, 0, len(values))
	for _, v := range values {
		login := strings.ToLower(strings.TrimSpace(v))
		if i := strings.Index(login, "twitch.tv/"); i >= 0 {
			login = login[i+len("twitch.tv/"):]
			login, _, _ = strings.Cut(login, "/")
			login, _, _ = strings.Cut(login, "?")
		}
		login = strings.TrimPrefix(login, "@")
		if login == "" || slices.Contains(out, login) {
			continue
		}
		if !channelLoginPattern.MatchString(login) {
			return nil, i18n.E("server.error.channel_name", "value", strings.TrimSpace(v))
		}
		out = append(out, login)
	}
	return out, nil
}

// UniqueFold trims entries, drops blanks and removes case-insensitive
// duplicates while keeping the first spelling and the original order.
func UniqueFold(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, v := range values {
		v = strings.TrimSpace(v)
		key := strings.ToLower(v)
		if v == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, v)
	}
	return out
}

// Store persists Settings as JSON and guards concurrent access.
type Store struct {
	mu   sync.Mutex
	path string
	s    Settings
	// fixedHash is a password set by FixPassword; it's never saved.
	fixedHash string
}

// LoadStore reads settings from path, falling back to defaults for missing
// files or fields.
func LoadStore(path string) (*Store, error) {
	s := Defaults()
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &s); err != nil {
			return nil, fmt.Errorf("reading %s: %w", path, err)
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	}
	// A hand-edited bad value shouldn't stop the miner from starting; drop
	// the optional fields that can fail validation, one group at a time.
	// The dashboard password is never dropped: that would leave the
	// dashboard open.
	repairs := []func(){
		func() { s.PreferredChannels, s.BlockedChannels = nil, nil },
		func() { s.Proxy = "" },
		func() { s.TelegramBotToken, s.TelegramChatID, s.DiscordWebhookURL, s.WebhookURL = "", "", "", "" },
		func() {
			d := Defaults()
			s.MiningHoursEnabled, s.MiningHoursStart, s.MiningHoursEnd = false, d.MiningHoursStart, d.MiningHoursEnd
		},
	}
	err = s.Normalize()
	for _, repair := range repairs {
		if err == nil {
			break
		}
		repair()
		err = s.Normalize()
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	return &Store{path: path, s: s}, nil
}

// FixPassword makes the dashboard ask for pw regardless of the saved
// password, which then can't be changed from the dashboard. It's for
// passwords given on the command line or in the environment.
func (st *Store) FixPassword(pw string) error {
	if err := checkNewPassword(pw); err != nil {
		return err
	}
	hash, err := fixedPasswordHash(pw)
	if err != nil {
		return err
	}
	st.mu.Lock()
	st.fixedHash = hash
	st.mu.Unlock()
	return nil
}

// overlayLocked returns a copy of s with the fixed password applied.
func (st *Store) overlayLocked(s Settings) Settings {
	out := s.Clone()
	if st.fixedHash != "" {
		out.DashboardPasswordHash = st.fixedHash
		out.DashboardPasswordFixed = true
	}
	return out
}

// Get returns a copy of the current settings.
func (st *Store) Get() Settings {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.overlayLocked(st.s)
}

// PasswordHash returns the dashboard password hash, "" when there's none.
func (st *Store) PasswordHash() string {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.fixedHash != "" {
		return st.fixedHash
	}
	return st.s.DashboardPasswordHash
}

// Patch applies a partial JSON object on top of the current settings,
// validates the result and saves it. The previous settings are kept if
// anything fails.
func (st *Store) Patch(patch []byte) (Settings, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	next := st.s.Clone()
	patch, err := preparePatch(patch, st.fixedHash != "")
	if err != nil {
		return st.overlayLocked(st.s), err
	}
	if err := json.Unmarshal(patch, &next); err != nil {
		return st.overlayLocked(st.s), errors.New("invalid settings: a value has the wrong type")
	}
	// The dashboard shows the proxy with its password masked; getting that
	// back means the proxy wasn't changed.
	if next.Proxy != st.s.Proxy && next.Proxy == redactProxy(st.s.Proxy) {
		next.Proxy = st.s.Proxy
	}
	if err := next.Normalize(); err != nil {
		return st.overlayLocked(st.s), err
	}
	if err := writeJSONAtomic(st.path, next); err != nil {
		return st.overlayLocked(st.s), err
	}
	st.s = next
	return st.overlayLocked(next), nil
}

// Save writes the current settings to disk.
func (st *Store) Save() error {
	st.mu.Lock()
	defer st.mu.Unlock()
	return writeJSONAtomic(st.path, st.s)
}

// writeJSONAtomic writes v as indented JSON through a temp file and rename,
// so a crash never leaves a half-written file behind.
func writeJSONAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// WriteJSONAtomic is exported for other packages that persist small files.
func WriteJSONAtomic(path string, v any) error { return writeJSONAtomic(path, v) }
