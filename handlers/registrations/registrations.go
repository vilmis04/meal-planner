// Package registrations creates an account with an email and a password and signs it in at once (the app never asked
// new users to confirm their email). A database trigger gives the account its profile.
package registrations

import (
	"net/mail"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/authjson"
	"app/models"
)

// MinPasswordLength matches resources/js/composables/useAuthFieldRules.ts.
const MinPasswordLength = 8

type Registration struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func Store(r *web.Request) *web.Response {
	form, err := r.Bind[Registration]()
	if err != nil {
		return authjson.Fail(authjson.InvalidEmail)
	}
	email := strings.ToLower(strings.TrimSpace(form.Email))

	if !isEmail(email) {
		return authjson.Fail(authjson.InvalidEmail)
	}
	if len([]rune(form.Password)) < MinPasswordLength {
		return authjson.Fail(authjson.WeakPassword)
	}

	hashed, err := hash.Make(r, form.Password)
	if err != nil {
		return web.Fail(err)
	}

	user := models.User{Email: email, Password: &hashed}
	if err := model.Create(r, &user); err != nil {
		if db.IsUniqueViolation(err) {
			return authjson.Fail(authjson.UserAlreadyExists)
		}

		return web.Fail(err)
	}

	if err := auth.Login(r, &user, true); err != nil {
		return web.Fail(err)
	}

	return authjson.OK()
}

func isEmail(value string) bool {
	address, err := mail.ParseAddress(value)

	return err == nil && address.Address == value && strings.Contains(value[strings.LastIndex(value, "@"):], ".")
}
