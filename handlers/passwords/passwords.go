// Package passwords resets a forgotten password: an emailed link opens the reset page, which saves the new password
// and signs the user in.
package passwords

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/mail"
	"go.laravel.com/web"

	"app/handlers/authjson"
	"app/handlers/registrations"
	"app/models"
)

type ForgotPassword struct {
	Email string `json:"email"`
}

type NewPassword struct {
	Token    string `json:"token"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

// SendResetLink answers the same whether or not the email has an account, so the form reveals nothing. The mail is
// sent before the answer rather than queued, so the app needs no queue worker.
func SendResetLink(r *web.Request) *web.Response {
	form, err := r.Bind[ForgotPassword]()
	email := strings.ToLower(strings.TrimSpace(form.Email))
	if err != nil || email == "" {
		return authjson.Fail(authjson.InvalidEmail)
	}

	err = auth.SendResetLinkWith(r, email, func(ctx context.Context, user *models.User, link string) error {
		return mail.To(user).Send(ctx, auth.ResetPasswordEmail{URL: link})
	})
	if err != nil {
		return web.Fail(err)
	}

	return authjson.OK()
}

// Edit shows the new-password form for a live link; an expired or used one goes back to the forgot-password page,
// which says so.
func Edit(r *web.Request) *web.Response {
	token, email := r.PathValue("token"), r.URL.Query().Get("email")

	user, err := auth.ValidateResetToken[models.User](r, email, token)
	if err != nil {
		return web.Fail(err)
	}
	if user == nil {
		return web.Redirect("/forgot-password?" + url.Values{"error": {"link"}, "email": {email}}.Encode())
	}

	return inertia.Render("reset-password", inertia.Props{"token": token, "email": email})
}

func Update(r *web.Request) *web.Response {
	form, err := r.Bind[NewPassword]()
	if err != nil {
		return authjson.Fail(authjson.ResetLinkExpired)
	}
	if len([]rune(form.Password)) < registrations.MinPasswordLength {
		return authjson.Fail(authjson.WeakPassword)
	}

	user, err := auth.ResetPassword[models.User](r, form.Email, form.Token, form.Password)
	if err != nil {
		if _, isInvalid := errors.AsType[*web.InputError](err); isInvalid {
			return authjson.Fail(authjson.ResetLinkExpired)
		}

		return web.Fail(err)
	}

	if err := auth.Login(r, user, true); err != nil {
		return web.Fail(err)
	}

	return authjson.OK()
}
