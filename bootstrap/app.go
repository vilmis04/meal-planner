package bootstrap

import (
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/appearance"
	"app/commands"
	"app/database/migrations"
	"app/jobs"
	"app/models"
	"app/resources"
	"app/routes"
	"app/services"
)

func Options() laravel.Options {
	return laravel.Options{
		Routes: laravel.Routes{
			Web:      routes.Web,
			Channels: routes.Channels,
			Health:   "/up",
		},
		Middleware: func(m *laravel.Middleware, cfg *config.Config) {
			// Coolify's proxy (Traefik) terminates HTTPS in front of the container, the only way in.
			m.Proxies = []string{"*"}

			m.Web.Append(auth.Session[models.User]{})

			m.Web.Append(inertia.Middleware{
				Share:     share,
				ErrorPage: "error",
			})
			m.Web.Append(appearance.RootView{})
		},
		Views: resources.Views,

		Drivers:    []db.Driver{postgres.Driver},
		Migrations: migrations.All,

		Commands: commands.All,
		Schedule: commands.Schedule,
		Jobs:     jobs.All,

		Services: laravel.BuildServices(services.New),
	}
}

// share gives every page the signed-in user (null for a guest), what the browser needs to reach the websocket server
// for live updates, whether plans can be adjusted by text (which needs the AI key), and whether push notifications
// are on, with the key browsers subscribe with (which needs the VAPID keys).
func share(r *web.Request) (inertia.Props, error) {
	pushSender := services.From(r).Push

	return inertia.Props{
		"auth.user":               models.CurrentUser(r),
		"features.planAdjustment": services.From(r).Gemini.IsConfigured(),
		"features.push":           pushSender.IsConfigured(),
		"push.publicKey":          pushSender.PublicKey(),
		"broadcasting":            services.From(r).Broadcasting,
	}, nil
}
