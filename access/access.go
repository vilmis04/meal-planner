// Package access decides who may open which page, as the Nuxt app's auth guard did: guests only reach the sign-in
// screens, and an invite link survives signing in.
package access

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"go.laravel.com/web"

	"app/models"
)

const (
	loginPath      = "/login"
	joinPathPrefix = "/join/"
)

// unsafeNextPathRegex matches paths a browser would treat as another origin: "//evil.example" and "/\evil.example".
var unsafeNextPathRegex = regexp.MustCompile(`^/[/\\]`)

// RequireUser lets only signed-in users through. A guest opening a page goes to the sign-in screen (keeping an invite
// link in ?next=, so they come back to it); a guest's data request gets a 401.
type RequireUser struct{}

func (RequireUser) Handle(r *web.Request, next web.Next) *web.Response {
	if models.CurrentUser(r) != nil {
		return next(r)
	}

	if r.Method != http.MethodGet || r.ExpectsJSON() {
		return web.JSON(map[string]any{"error": map[string]string{"code": "not_authenticated", "message": "Sign in first"}}).
			WithStatus(http.StatusUnauthorized)
	}
	if strings.HasPrefix(r.URL.Path, joinPathPrefix) {
		return web.Redirect(loginPath + "?" + url.Values{"next": {r.URL.Path}}.Encode())
	}

	return web.Redirect(loginPath)
}

// GuestOnly sends a signed-in user on to where they were going (?next=), or home.
type GuestOnly struct{}

func (GuestOnly) Handle(r *web.Request, next web.Next) *web.Response {
	if models.CurrentUser(r) == nil {
		return next(r)
	}

	if r.Method != http.MethodGet {
		return web.JSON(map[string]any{"error": nil}).WithStatus(http.StatusConflict)
	}

	return web.Redirect(SafeNextPath(r.URL.Query().Get("next")))
}

// SafeNextPath keeps only same-origin paths: "/reset-password" and "/join/abc" pass; "https://evil.example",
// "//evil.example" and "/\evil.example" become "/".
func SafeNextPath(next string) string {
	if !strings.HasPrefix(next, "/") || unsafeNextPathRegex.MatchString(next) {
		return "/"
	}

	return next
}
