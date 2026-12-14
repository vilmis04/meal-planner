// Package appearance gives the root view the visitor's language and theme, read from their cookies, so the first
// paint is in the right language and colours before the frontend starts.
package appearance

import (
	"strings"

	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

const (
	LocaleCookie          = "locale"
	ThemeCookie           = "theme"
	SystemThemeCookie     = "theme-system"
	defaultLocale         = "en"
	colorSchemeHintHeader = "Sec-CH-Prefers-Color-Scheme"
)

var (
	locales          = map[string]string{"en": "en-US", "lt": "lt-LT"}
	themePreferences = map[string]bool{"light": true, "dark": true, "system": true}
)

// RootView puts lang, theme and themePreference into the root view's data. It must run after inertia.Middleware.
type RootView struct{}

func (RootView) Handle(r *web.Request, next web.Next) *web.Response {
	preference := ThemePreference(r)

	inertia.ViewData(r, "lang", locales[Locale(r)])
	inertia.ViewData(r, "themePreference", preference)
	inertia.ViewData(r, "theme", resolveTheme(r, preference))

	// Chromium then sends the OS colour scheme with later requests, so "system" is right before the script runs...
	return next(r).
		WithHeader("Accept-CH", colorSchemeHintHeader).
		WithHeader("Vary", colorSchemeHintHeader)
}

// Locale is the language cookie, else the browser's first supported language, else English.
func Locale(r *web.Request) string {
	if cookie, err := r.Cookie(LocaleCookie); err == nil {
		if _, isSupported := locales[cookie.Value]; isSupported {
			return cookie.Value
		}
	}

	for _, language := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		code, _, _ := strings.Cut(strings.TrimSpace(language), ";")
		code, _, _ = strings.Cut(strings.ToLower(code), "-")
		if _, isSupported := locales[code]; isSupported {
			return code
		}
	}

	return defaultLocale
}

func ThemePreference(r *web.Request) string {
	if cookie, err := r.Cookie(ThemeCookie); err == nil && themePreferences[cookie.Value] {
		return cookie.Value
	}

	return "system"
}

func resolveTheme(r *web.Request, preference string) string {
	if preference != "system" {
		return preference
	}

	if hint := strings.Trim(r.Header.Get(colorSchemeHintHeader), `"`); hint == "dark" || hint == "light" {
		return hint
	}
	if cookie, err := r.Cookie(SystemThemeCookie); err == nil && (cookie.Value == "dark" || cookie.Value == "light") {
		return cookie.Value
	}

	return "light"
}
