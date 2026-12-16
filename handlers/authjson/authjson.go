// Package authjson is the answer the sign-in screens read: {"error": null} on success, or an error code from
// resources/js/utils/getAuthErrorKey.ts, the codes Supabase Auth used, so the screens show the same messages.
package authjson

import (
	"net/http"

	"go.laravel.com/web"
)

type Code string

const (
	InvalidCredentials Code = "invalid_credentials"
	UserAlreadyExists  Code = "user_already_exists"
	WeakPassword       Code = "weak_password"
	InvalidEmail       Code = "email_address_invalid"
	RateLimited        Code = "over_request_rate_limit"
	ResetLinkExpired   Code = "session_expired"
)

var statusByCode = map[Code]int{
	InvalidCredentials: http.StatusBadRequest,
	UserAlreadyExists:  http.StatusUnprocessableEntity,
	WeakPassword:       http.StatusUnprocessableEntity,
	InvalidEmail:       http.StatusBadRequest,
	RateLimited:        http.StatusTooManyRequests,
	ResetLinkExpired:   http.StatusUnprocessableEntity,
}

func OK() *web.Response {
	return web.JSON(map[string]any{"error": nil})
}

func Fail(code Code) *web.Response {
	return web.JSON(map[string]any{"error": map[string]string{"code": string(code)}}).WithStatus(statusByCode[code])
}
