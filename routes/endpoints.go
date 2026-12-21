package routes

import (
	"go.laravel.com/routing"

	"app/handlers/planapi"
	"app/handlers/pushapi"
)

// JSONEndpoints are the endpoints the pages call besides the data gateway, at the Nuxt server's paths. They are
// registered inside the signed-in group.
func JSONEndpoints(route *routing.Router) {
	route.Post("/api/plans/{id}/generate", planapi.Generate).Where("id", routing.UUID)
	route.Post("/api/plans/{id}/slots/{slotId}/swap", planapi.Swap).Where("id", routing.UUID).Where("slotId", routing.UUID)
	route.Post("/api/plans/{id}/shopping-list", planapi.RefreshShoppingList).Where("id", routing.UUID)
	route.Post("/api/plans/{id}/adjustment", planapi.Adjust).Where("id", routing.UUID)
	route.Get("/api/recipes/{id}/swaps/{diet}", planapi.ProteinSwap).Where("id", routing.UUID)
	route.Post("/api/push-subscriptions", pushapi.Subscribe)
	route.Delete("/api/push-subscriptions", pushapi.Unsubscribe)
}
