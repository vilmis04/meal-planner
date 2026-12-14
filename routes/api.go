package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"
)

// API has no routes: the browser talks to the session-authenticated web routes, and scheduled work runs as commands.
func API(route *routing.Router, cfg *config.Config) {}
