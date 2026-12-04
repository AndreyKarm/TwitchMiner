package i18n

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// usedKeys scans the dashboard and the Go code for catalog keys.
func usedKeys(t *testing.T) map[string][]string {
	t.Helper()
	namespaces := map[string]bool{}
	for _, k := range Keys(Fallback) {
		ns, _, _ := strings.Cut(k, ".")
		namespaces[ns] = true
	}
	used := map[string][]string{}
	add := func(file, key string) {
		ns, _, _ := strings.Cut(key, ".")
		if namespaces[ns] && !slices.Contains(used[key], file) {
			used[key] = append(used[key], file)
		}
	}
	jsKey := regexp.MustCompile(`'([a-z]+(?:\.[a-z0-9_]+)+)'`)
	htmlKey := regexp.MustCompile(`data-i18n(?:-[a-z-]+)?="([^"]+)"`)
	static := filepath.Join("..", "web", "static")
	for _, name := range []string{"app.js", "login.js", "index.html", "login.html"} {
		data, err := os.ReadFile(filepath.Join(static, name))
		if err != nil {
			t.Fatal(err)
		}
		pattern := jsKey
		if strings.HasSuffix(name, ".html") {
			pattern = htmlKey
		}
		for _, m := range pattern.FindAllStringSubmatch(string(data), -1) {
			add(name, m[1])
		}
	}
	goKey := regexp.MustCompile(`"((?:server|time)\.[a-z0-9_.]+)"`)
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range goKey.FindAllStringSubmatch(string(data), -1) {
			add(path, m[1])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return used
}

func TestUsedKeysExist(t *testing.T) {
	used := usedKeys(t)
	if len(used) < 100 {
		t.Fatalf("found only %d keys; is the scan broken?", len(used))
	}
	for key, files := range used {
		if _, ok := Value(Fallback, key); !ok {
			t.Errorf("%s uses %q, which en.json doesn't have", strings.Join(files, ", "), key)
		}
	}
}

func TestNoUnusedKeys(t *testing.T) {
	used := usedKeys(t)
	for _, key := range Keys(Fallback) {
		if _, ok := used[key]; !ok {
			t.Errorf("en.json has %q, but nothing uses it", key)
		}
	}
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

func placeholders(v any) []string {
	var texts []string
	switch v := v.(type) {
	case string:
		texts = []string{v}
	case map[string]string:
		for _, s := range v {
			texts = append(texts, s)
		}
	}
	var out []string
	for _, s := range texts {
		for _, m := range placeholder.FindAllStringSubmatch(s, -1) {
			if !slices.Contains(out, m[1]) {
				out = append(out, m[1])
			}
		}
	}
	slices.Sort(out)
	return out
}

// requiredForms are the plural forms a language's whole numbers use.
var requiredForms = map[string][]string{
	"en": {"one", "other"},
	"de": {"one", "other"},
	"es": {"one", "other"},
	"fr": {"one", "other"},
	"pl": {"one", "few", "many"},
	"uk": {"one", "few", "many"},
}

func TestCatalogsMatchEnglish(t *testing.T) {
	english := Keys(Fallback)
	for _, l := range Languages {
		if l.Code == Fallback {
			continue
		}
		keys := Keys(l.Code)
		for _, key := range keys {
			want, ok := Value(Fallback, key)
			if !ok {
				t.Errorf("%s.json has %q, which en.json doesn't", l.Code, key)
				continue
			}
			got, _ := Value(l.Code, key)
			gotPH, wantPH := placeholders(got), placeholders(want)
			if _, plural := want.(map[string]string); plural {
				forms, ok := got.(map[string]string)
				if !ok {
					t.Errorf("%s.json: %q should have plural forms", l.Code, key)
					continue
				}
				for _, form := range requiredForms[l.Code] {
					if _, ok := forms[form]; !ok {
						t.Errorf("%s.json: %q lacks the %q form", l.Code, key, form)
					}
				}
				for _, p := range gotPH {
					if !slices.Contains(wantPH, p) {
						t.Errorf("%s.json: %q has {%s}, which English doesn't", l.Code, key, p)
					}
				}
				continue
			}
			if !slices.Equal(gotPH, wantPH) {
				t.Errorf("%s.json: %q has placeholders %v, English has %v", l.Code, key, gotPH, wantPH)
			}
		}
		t.Logf("%s: %d of %d keys translated", l.Code, len(keys), len(english))
	}
}

func TestEnglishPluralForms(t *testing.T) {
	for _, key := range Keys(Fallback) {
		v, _ := Value(Fallback, key)
		if forms, ok := v.(map[string]string); ok {
			for _, form := range requiredForms[Fallback] {
				if _, ok := forms[form]; !ok {
					t.Errorf("en.json: %q lacks the %q form", key, form)
				}
			}
		}
	}
}

func TestT(t *testing.T) {
	if got := T("en", "server.console.logged_in", "login", "dima"); got != "Logged in as dima" {
		t.Errorf("placeholder: %q", got)
	}
	if got := T("xx", "server.console.logged_in", "login", "dima"); got != "Logged in as dima" {
		t.Errorf("an unknown language should fall back to English: %q", got)
	}
	if got := T("en", "no.such.key"); got != "no.such.key" {
		t.Errorf("a missing key should come back as itself: %q", got)
	}
	if got := T("en", "common.games", "n", 1); got != "1 game" {
		t.Errorf("singular: %q", got)
	}
	if got := T("en", "common.games", "n", 3); got != "3 games" {
		t.Errorf("plural: %q", got)
	}
}

func TestTFallsBackPerKey(t *testing.T) {
	saved := catalogs["de"]
	t.Cleanup(func() { catalogs["de"] = saved })
	catalogs["de"] = map[string]any{}
	if got := T("de", "server.console.logged_in", "login", "x"); got != "Logged in as x" {
		t.Errorf("text missing from a catalog should be English: %q", got)
	}
}

func TestPluralForm(t *testing.T) {
	cases := []struct {
		lang string
		n    int
		want string
	}{
		{"en", 0, "other"}, {"en", 1, "one"}, {"en", 2, "other"},
		{"fr", 0, "one"}, {"fr", 1, "one"}, {"fr", 2, "other"},
		{"uk", 1, "one"}, {"uk", 21, "one"}, {"uk", 11, "many"}, {"uk", 2, "few"}, {"uk", 24, "few"},
		{"uk", 12, "many"}, {"uk", 5, "many"}, {"uk", 0, "many"},
		{"pl", 1, "one"}, {"pl", 21, "many"}, {"pl", 2, "few"}, {"pl", 22, "few"}, {"pl", 12, "many"}, {"pl", 5, "many"},
	}
	for _, c := range cases {
		if got := PluralForm(c.lang, c.n); got != c.want {
			t.Errorf("PluralForm(%s, %d) = %s, want %s", c.lang, c.n, got, c.want)
		}
	}
}

func TestErrorText(t *testing.T) {
	err := E("server.error.both_lists", "channel", "fav")
	if err.Error() != "fav can't be both preferred and blocked" {
		t.Errorf("Error() should be English: %q", err.Error())
	}
	if got := Text("en", err); got != err.Error() {
		t.Errorf("Text: %q", got)
	}
}

func TestFormatTime(t *testing.T) {
	at := time.Date(2026, 3, 9, 14, 5, 0, 0, time.UTC)
	if got := FormatTime("en", at); got != "Mon 9 Mar 14:05" {
		t.Errorf("en: %q", got)
	}
	if got := FormatTime("uk", at); got != "09.03 14:05" {
		t.Errorf("uk: %q", got)
	}
}
