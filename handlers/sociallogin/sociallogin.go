// Package sociallogin signs people in with Google. An invite link (?next=/join/...) survives the round trip, and a
// failed sign-in goes back to the sign-in screen with ?error=oauth.
package sociallogin

import (
	"context"
	"database/sql"
	"errors"
	"net/url"

	"go.laravel.com/auth"
	"go.laravel.com/auth/social"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/access"
	"app/models"
)

const nextPathSessionKey = "social.next"

func Redirect(r *web.Request) *web.Response {
	r.Session().Put(nextPathSessionKey, access.SafeNextPath(r.URL.Query().Get("next")))

	return social.Redirect(r, social.Provider(r.PathValue("provider")))
}

func Callback(r *web.Request) *web.Response {
	storedNextPath, _ := r.Session().Pull[string](nextPathSessionKey)
	nextPath := access.SafeNextPath(storedNextPath)

	profile, err := social.User(r, social.Provider(r.PathValue("provider")))
	if err != nil {
		var providerError *social.ProviderError
		isProviderFailure := errors.As(err, &providerError)
		if !errors.Is(err, social.ErrDenied) && !errors.Is(err, social.ErrInvalidState) && !isProviderFailure {
			return web.Fail(err)
		}

		return failedRedirect(nextPath)
	}

	user, err := findOrCreateUser(r, profile)
	if err != nil {
		return web.Fail(err)
	}
	if user == nil {
		return failedRedirect(nextPath)
	}

	if err := auth.Login(r, user, true); err != nil {
		return web.Fail(err)
	}

	return web.Redirect(nextPath)
}

// failedRedirect keeps an invite link, so the next try still returns to it.
func failedRedirect(nextPath string) *web.Response {
	query := url.Values{"error": {"oauth"}}
	if nextPath != "/" {
		query.Set("next", nextPath)
	}

	return web.Redirect("/login?" + query.Encode())
}

// findOrCreateUser finds a returning user by their Google ID, else links the account with Google's verified email,
// else creates one named after their Google profile. Without a verified email it returns no user.
func findOrCreateUser(ctx context.Context, profile *social.Profile) (*models.User, error) {
	linked, err := model.Query[models.User]().
		Where("provider", "=", profile.Provider).
		Where("provider_id", "=", profile.ID).
		First(ctx)
	if err == nil {
		return &linked, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	email := profile.VerifiedEmail()
	if email == "" {
		return nil, nil
	}

	user, err := model.Query[models.User]().Where("email", "=", email).First(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		now := date.Now(ctx)
		user = models.User{
			Email:           email,
			EmailVerifiedAt: &now,
			Provider:        &profile.Provider,
			ProviderID:      &profile.ID,
			RawUserMetaData: db.NewJSON(map[string]any{"full_name": profile.Name}),
		}

		return &user, model.Create(ctx, &user)
	}
	if err != nil {
		return nil, err
	}

	values := db.Values{"provider": profile.Provider, "provider_id": profile.ID}
	// Someone could have signed up with this address and a password of their own; the address's owner now proves
	// it, so that password stops working...
	if user.EmailVerifiedAt == nil {
		values["password"] = nil
		values["email_verified_at"] = date.Now(ctx)
	}
	if err := model.Update(ctx, &user, values); err != nil {
		return nil, err
	}

	return &user, nil
}
