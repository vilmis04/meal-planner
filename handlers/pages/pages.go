// Package pages renders the app's screens. Each loads its own data through the data gateway once it starts, as the
// Nuxt pages did, so a page needs only its route's parameters.
package pages

import (
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

// Show renders the page component (its path under resources/js/pages, as Nuxt named it) with the route's parameters.
func Show(component string, parameters ...string) web.Handler {
	return func(r *web.Request) *web.Response {
		routeParams := make(map[string]string, len(parameters))
		for _, parameter := range parameters {
			routeParams[parameter] = r.PathValue(parameter)
		}

		return inertia.Render(component, inertia.Props{"routeParams": routeParams})
	}
}
