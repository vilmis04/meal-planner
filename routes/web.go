package routes

import (
	"net/http"

	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/access"
	"app/dataapi"
	"app/handlers/pages"
	"app/handlers/passwords"
	"app/handlers/planapi"
	"app/handlers/pwa"
	"app/handlers/registrations"
	"app/handlers/sessions"
	"app/handlers/sociallogin"
)

// Web keeps the Nuxt app's paths, so bookmarks, invite links and the reset links already sent keep working. The
// browser's JSON endpoints stay under /api, on the session like the pages.
func Web(route *routing.Router, cfg *config.Config) {
	route.Middleware(access.GuestOnly{}).Group(func(route *routing.Router) {
		route.Get("/login", pages.Show("login")).Name("login")
		route.Get("/forgot-password", pages.Show("forgot-password"))
		route.Post("/login", sessions.Store)
		route.Post("/register", registrations.Store)
		route.Post("/forgot-password", passwords.SendResetLink)
		route.Get("/auth/{provider}/redirect", sociallogin.Redirect).Where("provider", routing.In("google"))
		route.Get("/auth/{provider}/callback", sociallogin.Callback).Where("provider", routing.In("google"))
	})

	route.Get("/api/plan-adjustment/availability", planapi.AdjustmentAvailability)

	// The service worker (X5), for guests too: the app is installed from any page.
	route.Get("/sw.js", pwa.ServiceWorker)

	// A reset link works signed in or not: the person may have signed in on this browser since asking for it.
	route.Get("/reset-password/{token}", passwords.Edit).Name("password.reset")
	route.Post("/reset-password", passwords.Update)

	route.Middleware(access.RequireUser{}).Group(func(route *routing.Router) {
		route.Post("/logout", sessions.Destroy)

		route.Get("/", pages.Show("index")).Name("home")
		route.Get("/household", pages.Show("household"))
		route.Get("/join/{token}", pages.Show("join/[token]", "token"))
		route.Get("/list", pages.Show("list"))
		route.Get("/me", pages.Show("me/index"))
		route.Get("/me/meals", pages.Show("me/meals"))
		route.Get("/me/preferences", pages.Show("me/preferences"))
		route.Get("/me/shops", pages.Show("me/shops"))
		route.Get("/plans", pages.Show("plans/index"))
		route.Get("/plans/new", pages.Show("plans/new"))
		route.Get("/plans/schedule", pages.Show("plans/schedule"))
		route.Get("/plans/{id}", pages.Show("plans/[id]/index", "id")).Where("id", routing.UUID)
		route.Get("/plans/{id}/list", pages.Show("plans/[id]/list", "id")).Where("id", routing.UUID)
		route.Get("/recipes", pages.Show("recipes/index"))
		route.Get("/recipes/{id}", pages.Show("recipes/[id]", "id")).Where("id", routing.UUID)

		route.Post("/data/query", dataapi.QueryHandler)
		route.Post("/data/rpc/{name}", dataapi.RPCHandler)

		JSONEndpoints(route)
	})

	route.Fallback(func(*web.Request) *web.Response {
		return web.Abort(http.StatusNotFound)
	})
}
