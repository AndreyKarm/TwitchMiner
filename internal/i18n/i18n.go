// Package i18n translates the dashboard and the miner's messages. The
// catalogs in locales/ are embedded here and also served to the browser, so
// both use the same text.
package i18n

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

//go:embed locales/*.json
var files embed.FS

// Language is a catalog the dashboard offers.
type Language struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// Languages lists the catalogs, English first. Name is the language's own
// name for itself.
var Languages = []Language{
	{"en", "English"},
	{"de", "Deutsch"},
	{"es", "Español"},
	{"fr", "Français"},
	{"pl", "Polski"},
	{"uk", "Українська"},
}

// Fallback is the language used for missing text and when no language is
// chosen.
const Fallback = "en"

// pluralForms are the CLDR categories a catalog value may be split into.
var pluralForms = []string{"zero", "one", "two", "few", "many", "other"}

var (
	raw      = map[string][]byte{}
	catalogs = map[string]map[string]any{}
)

func init() {
	for _, l := range Languages {
		data, err := files.ReadFile("locales/" + l.Code + ".json")
		if err != nil {
			panic(err)
		}
		var tree map[string]any
		if err := json.Unmarshal(data, &tree); err != nil {
			panic(fmt.Sprintf("i18n: %s.json: %v", l.Code, err))
		}
		flat := map[string]any{}
		flatten("", tree, flat)
		raw[l.Code] = data
		catalogs[l.Code] = flat
	}
}

// flatten turns nested objects into dotted keys. An object whose keys are
// all plural categories is a plural value, kept as a map.
func flatten(prefix string, tree map[string]any, out map[string]any) {
	for k, v := range tree {
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		switch v := v.(type) {
		case string:
			out[key] = v
		case map[string]any:
			if isPlural(v) {
				forms := map[string]string{}
				for form, text := range v {
					if s, ok := text.(string); ok {
						forms[form] = s
					}
				}
				out[key] = forms
			} else {
				flatten(key, v, out)
			}
		}
	}
}

func isPlural(m map[string]any) bool {
	if len(m) == 0 {
		return false
	}
	for k := range m {
		if !slices.Contains(pluralForms, k) {
			return false
		}
	}
	return true
}

// Known reports whether code names a catalog.
func Known(code string) bool {
	_, ok := catalogs[code]
	return ok
}

// Catalog returns a language's catalog as JSON, for the browser.
func Catalog(code string) ([]byte, bool) {
	data, ok := raw[code]
	return data, ok
}

// Keys returns every key of a catalog, plural values included once.
func Keys(code string) []string {
	keys := make([]string, 0, len(catalogs[code]))
	for k := range catalogs[code] {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// Value returns a catalog's raw value for key: a string, or a map of plural
// forms. It's for tests.
func Value(code, key string) (any, bool) {
	v, ok := catalogs[code][key]
	return v, ok
}

// T translates key into lang, falling back to English, then to the key
// itself. args are name/value pairs filling {name} placeholders. A plural
// value picks its form by the "n" argument.
func T(lang, key string, args ...any) string {
	v, ok := catalogs[lang][key]
	if !ok {
		lang = Fallback
		v, ok = catalogs[Fallback][key]
	}
	if !ok {
		return key
	}
	var text string
	switch v := v.(type) {
	case string:
		text = v
	case map[string]string:
		n := count(args)
		if text, ok = v[PluralForm(lang, n)]; !ok {
			if text, ok = v["other"]; !ok && lang != Fallback {
				return T(Fallback, key, args...)
			}
		}
	}
	return fill(text, args)
}

// count finds the "n" argument.
func count(args []any) int {
	for i := 0; i+1 < len(args); i += 2 {
		if args[i] == "n" {
			switch n := args[i+1].(type) {
			case int:
				return n
			case int64:
				return int(n)
			}
		}
	}
	return 0
}

func fill(text string, args []any) string {
	if len(args) < 2 || !strings.Contains(text, "{") {
		return text
	}
	pairs := make([]string, 0, len(args))
	for i := 0; i+1 < len(args); i += 2 {
		pairs = append(pairs, "{"+fmt.Sprint(args[i])+"}", fmt.Sprint(args[i+1]))
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

// PluralForm returns the CLDR plural category of the whole number n.
func PluralForm(lang string, n int) string {
	if n < 0 {
		n = -n
	}
	mod10, mod100 := n%10, n%100
	few := mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)
	switch lang {
	case "fr":
		if n == 0 || n == 1 {
			return "one"
		}
	case "uk":
		switch {
		case mod10 == 1 && mod100 != 11:
			return "one"
		case few:
			return "few"
		}
		return "many"
	case "pl":
		switch {
		case n == 1:
			return "one"
		case few:
			return "few"
		}
		return "many"
	default:
		if n == 1 {
			return "one"
		}
	}
	return "other"
}

// timeLayouts format a moment with its date, in each language's order.
// English names the weekday; the others use numbers, so no English names
// end up in translated text.
var timeLayouts = map[string]string{
	"en": "Mon 2 Jan 15:04",
	"de": "02.01. 15:04",
	"pl": "02.01 15:04",
	"uk": "02.01 15:04",
	"es": "02/01 15:04",
	"fr": "02/01 15:04",
}

// FormatTime shows t's date and time for lang.
func FormatTime(lang string, t time.Time) string {
	layout, ok := timeLayouts[lang]
	if !ok {
		layout = timeLayouts[Fallback]
	}
	return t.Format(layout)
}

// Error is an error whose message can be translated. Error() gives the
// English text.
type Error struct {
	Key  string
	Args []any
}

// E returns a translatable error.
func E(key string, args ...any) error { return &Error{Key: key, Args: args} }

func (e *Error) Error() string { return T(Fallback, e.Key, e.Args...) }

// Text translates err if it's an *Error, and otherwise returns its message.
func Text(lang string, err error) string {
	var e *Error
	if errors.As(err, &e) {
		return T(lang, e.Key, e.Args...)
	}
	return err.Error()
}
