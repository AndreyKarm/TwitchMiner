package twitch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AndreyKarm/TwitchMiner/internal/config"
)

// fakeID is a stand-in for Twitch's OAuth server. Token requests answer
// authorization_pending until pending runs out.
type fakeID struct {
	client      config.ClientInfo
	pending     atomic.Int32
	validTokens sync.Map // token -> true
	refreshes   atomic.Int32
}

func (f *fakeID) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	switch r.URL.Path {
	case "/device":
		json.NewEncoder(w).Encode(map[string]any{
			"device_code": "dev", "user_code": "ABCD1234", "verification_uri": "https://www.twitch.tv/activate",
			"expires_in": 60, "interval": 1,
		})
	case "/token":
		if r.Form.Get("grant_type") == "refresh_token" {
			f.refreshes.Add(1)
			if r.Form.Get("refresh_token") != "good-refresh" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			f.validTokens.Store("refreshed", true)
			json.NewEncoder(w).Encode(map[string]string{"access_token": "refreshed"})
			return
		}
		if f.pending.Add(-1) >= 0 {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"message": "authorization_pending"})
			return
		}
		f.validTokens.Store("fresh", true)
		json.NewEncoder(w).Encode(map[string]string{"access_token": "fresh", "refresh_token": "good-refresh"})
	case "/validate":
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "OAuth ")
		if _, ok := f.validTokens.Load(token); !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"client_id": f.client.ClientID, "login": "viewer", "user_id": "42"})
	default:
		http.NotFound(w, r)
	}
}

func testAuth(t *testing.T, f *fakeID) (*Auth, string) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	old := idURL
	idURL = srv.URL
	t.Cleanup(func() { idURL = old })
	h, err := NewHTTP("test", 1, "", func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "auth.json")
	return NewAuth(path, h, f.client), path
}

func TestDeviceLogin(t *testing.T) {
	f := &fakeID{client: config.SmartTV()}
	f.pending.Store(1)
	a, path := testAuth(t, f)
	var states []LoginState
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := a.EnsureLogin(ctx, func(s LoginState) { states = append(states, s) }); err != nil {
		t.Fatal(err)
	}
	if len(states) != 2 || states[0].State != "code" || states[0].UserCode != "ABCD1234" || states[1].State != "logged_in" {
		t.Fatalf("login states = %+v", states)
	}
	if a.Token() != "fresh" || a.UserID() != "42" || a.Login() != "viewer" {
		t.Fatalf("after login: token %q, user %q (%q)", a.Token(), a.UserID(), a.Login())
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "good-refresh") {
		t.Fatalf("the login should be saved: %v", err)
	}
}

// A saved token Twitch no longer accepts is renewed with the refresh token,
// without a new device code.
func TestSavedLoginRefreshes(t *testing.T) {
	f := &fakeID{client: config.SmartTV()}
	a, _ := testAuth(t, f)
	a.s.AccessToken, a.s.RefreshToken = "expired", "good-refresh"
	var states []string
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := a.EnsureLogin(ctx, func(s LoginState) { states = append(states, s.State) }); err != nil {
		t.Fatal(err)
	}
	if strings.Join(states, ",") != "checking,logged_in" || a.Token() != "refreshed" || f.refreshes.Load() != 1 {
		t.Fatalf("states %v, token %q, refreshes %d", states, a.Token(), f.refreshes.Load())
	}
}

func TestRecheckDropsRejectedToken(t *testing.T) {
	f := &fakeID{client: config.SmartTV()}
	a, _ := testAuth(t, f)
	a.s.AccessToken = "revoked"
	fired := false
	a.OnInvalid(func() { fired = true })
	a.Recheck(t.Context())
	if a.Token() != "" || !fired {
		t.Fatal("a token the validate endpoint rejects should be dropped")
	}
}
