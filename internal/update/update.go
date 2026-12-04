// Package update looks for newer TwitchMiner releases on GitHub.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"
)

// latestURL is GitHub's latest-release endpoint for this app. It leaves out
// drafts and pre-releases. Tests point it elsewhere.
var latestURL = "https://api.github.com/repos/AndreyKarm/TwitchMiner/releases/latest"

// Timing of the checks; tests shorten them.
var (
	firstCheck = time.Minute
	tick       = time.Minute
	every      = 12 * time.Hour
	retryAfter = time.Hour
)

// Release is a published version.
type Release struct {
	Version   string    `json:"version"`
	URL       string    `json:"url"`
	Published time.Time `json:"published,omitzero"`
}

var (
	// releaseTag is a release's tag: v1.2.3.
	releaseTag = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)$`)
	// buildVersion is what release builds and builds from later commits
	// carry: v1.2.3, or v1.2.3-4-gabc1234 from git describe.
	buildVersion = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-\d+-g[0-9a-f]+)?$`)
)

func parse(re *regexp.Regexp, v string) ([3]int, bool) {
	m := re.FindStringSubmatch(v)
	if m == nil {
		return [3]int{}, false
	}
	var out [3]int
	for i := range out {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

// Checkable reports whether a build's version can be compared with
// releases. Development builds (0.1.0-dev, a bare commit, -dirty) can't.
func Checkable(current string) bool {
	_, ok := parse(buildVersion, current)
	return ok
}

// Newer reports whether the release tag latest is newer than the build
// version current. A build made after a tag counts as that tag.
func Newer(current, latest string) bool {
	cur, ok := parse(buildVersion, current)
	if !ok {
		return false
	}
	rel, ok := parse(releaseTag, latest)
	if !ok {
		return false
	}
	for i := range cur {
		if rel[i] != cur[i] {
			return rel[i] > cur[i]
		}
	}
	return false
}

// Latest asks GitHub for the newest release, through proxy when it's set.
func Latest(ctx context.Context, proxy, userAgent string) (Release, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if u, err := url.Parse(proxy); proxy != "" && err == nil {
		transport.Proxy = http.ProxyURL(u)
	}
	client := &http.Client{Transport: transport, Timeout: 20 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		return Release{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return Release{}, errors.New("could not reach GitHub")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return Release{}, errors.New("no release published yet")
	case http.StatusForbidden, http.StatusTooManyRequests:
		return Release{}, errors.New("GitHub is rate limiting requests")
	default:
		return Release{}, fmt.Errorf("GitHub answered HTTP %d", resp.StatusCode)
	}
	var raw struct {
		TagName     string    `json:"tag_name"`
		HTMLURL     string    `json:"html_url"`
		PublishedAt time.Time `json:"published_at"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&raw); err != nil || raw.TagName == "" {
		return Release{}, errors.New("unreadable reply from GitHub")
	}
	return Release{Version: raw.TagName, URL: raw.HTMLURL, Published: raw.PublishedAt}, nil
}

// Checker looks for a newer release a minute after starting and then every
// 12 hours, while Enabled says so.
type Checker struct {
	Current   string
	UserAgent string
	// Enabled and Proxy read the current settings.
	Enabled func() bool
	Proxy   func() string
	// Publish receives the newer release, or nil when there's none or
	// checks are off.
	Publish func(*Release)
	// Print reports a newly found release in the console.
	Print func(string)
}

// Run checks until ctx ends. It does nothing for development builds.
func (c *Checker) Run(ctx context.Context) {
	if !Checkable(c.Current) {
		slog.Debug("not checking for updates in a development build", "version", c.Current)
		return
	}
	var (
		next      = time.Now().Add(firstCheck)
		found     *Release
		announced string
	)
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if !c.Enabled() {
			// Turning checks back on checks at the next tick.
			next = time.Now()
			if found != nil {
				found = nil
				c.Publish(nil)
			}
			continue
		}
		if time.Now().Before(next) {
			continue
		}
		rel, err := Latest(ctx, c.Proxy(), c.UserAgent)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Info("checking for a new version failed", "err", err)
			next = time.Now().Add(retryAfter)
			continue
		}
		next = time.Now().Add(every)
		if !Newer(c.Current, rel.Version) {
			if found != nil {
				found = nil
				c.Publish(nil)
			}
			continue
		}
		found = &rel
		c.Publish(found)
		if announced != rel.Version {
			announced = rel.Version
			c.Print(fmt.Sprintf("TwitchMiner %s is available: %s", rel.Version, rel.URL))
		}
	}
}
