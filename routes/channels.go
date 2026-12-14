package routes

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/models"
	"app/rls"
)

func Channels(channel *routing.Channels) {
	channel.Private("shopping-list.{list}", shoppingList)
}

// shoppingList lets a member of the list's plan household listen, as the database's own access rule decides.
func shoppingList(r *web.Request, user *models.User) (bool, error) {
	return rls.UserValue(r, user.ID, func(ctx context.Context) (bool, error) {
		return db.SelectOne[bool](ctx, "select public.can_access_shopping_list(?::uuid)", r.PathValue("list"))
	})
}
