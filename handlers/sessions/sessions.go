// Package sessions signs people in with a password and out again. The sign-in screens post JSON and read back
// {"error": {"code": ...}} with the codes resources/js/utils/getAuthErrorKey.ts turns into messages.
package sessions

import (
	"errors"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/rate"
	"go.laravel.com/web"

	"app/handlers/authjson"
)

var loginLimit = rate.PerMinute(5)

type Login struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func Store(r *web.Request) *web.Response {
	form, err := r.Bind[Login]()
	if err != nil || form.Email == "" || form.Password == "" {
		return authjson.Fail(authjson.InvalidCredentials)
	}
	email := strings.ToLower(strings.TrimSpace(form.Email))
	key := "login:" + email + "|" + r.IP()

	if _, err := rate.Check(r, key, loginLimit); err != nil {
		if _, isTooMany := errors.AsType[*rate.TooManyAttemptsError](err); isTooMany {
			return authjson.Fail(authjson.RateLimited)
		}

		return web.Fail(err)
	}

	if err := auth.Attempt(r, email, form.Password, true); err != nil {
		if _, isInvalid := errors.AsType[*web.InputError](err); !isInvalid {
			return web.Fail(err)
		}
		if err := rate.Hit(r, key, loginLimit); err != nil {
			return web.Fail(err)
		}

		return authjson.Fail(authjson.InvalidCredentials)
	}

	if err := rate.Clear(r, key); err != nil {
		return web.Fail(err)
	}

	return authjson.OK()
}

func Destroy(r *web.Request) *web.Response {
	if err := auth.Logout(r); err != nil {
		return web.Fail(err)
	}

	inertia.ClearHistory(r)

	return authjson.OK()
}
