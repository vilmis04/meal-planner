// Package pushapi answers the endpoints that turn push notifications (X5) on and off for the signed-in person's
// device. While push is off (no VAPID keys) both answer 404 and store nothing.
package pushapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"go.laravel.com/web"

	"app/dataapi"
	"app/models"
	"app/services"
)

const (
	maxEndpointLength  = 2048
	maxKeyLength       = 200
	maxUserAgentLength = 500
)

type subscribeBody struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

type unsubscribeBody struct {
	Endpoint string `json:"endpoint"`
}

// Subscribe is POST /api/push-subscriptions with the browser's PushSubscription as JSON: saves this device for the
// signed-in person.
//
//	204                saved
//	400                not a push subscription
//	404                push notifications are off on this server
func Subscribe(r *web.Request) *web.Response {
	if !services.From(r).Push.IsConfigured() {
		return failure(http.StatusNotFound, "Push notifications are not available")
	}
	body, err := r.JSON[subscribeBody]()
	if err != nil || !isPushEndpoint(body.Endpoint) || !isKey(body.Keys.P256dh) || !isKey(body.Keys.Auth) {
		return failure(http.StatusBadRequest, "Invalid push subscription")
	}

	userAgent := r.Header.Get("User-Agent")
	if utf8.RuneCountInString(userAgent) > maxUserAgentLength {
		userAgent = string([]rune(userAgent)[:maxUserAgentLength])
	}
	arguments, _ := json.Marshal(map[string]string{
		"subscription_endpoint":   body.Endpoint,
		"subscription_p256dh":     body.Keys.P256dh,
		"subscription_auth":       body.Keys.Auth,
		"subscription_user_agent": userAgent,
	})

	return answer(r, arguments, "save_push_subscription")
}

// Unsubscribe is DELETE /api/push-subscriptions with { endpoint }: forgets this device for the signed-in person.
// A device that was not saved, or is someone else's, is left alone.
//
//	204                done
//	400                no endpoint
//	404                push notifications are off on this server
func Unsubscribe(r *web.Request) *web.Response {
	if !services.From(r).Push.IsConfigured() {
		return failure(http.StatusNotFound, "Push notifications are not available")
	}
	body, err := r.JSON[unsubscribeBody]()
	if err != nil || !isPushEndpoint(body.Endpoint) {
		return failure(http.StatusBadRequest, "Invalid push subscription")
	}
	arguments, _ := json.Marshal(map[string]string{"subscription_endpoint": body.Endpoint})

	return answer(r, arguments, "delete_push_subscription")
}

func answer(r *web.Request, arguments json.RawMessage, function string) *web.Response {
	result := dataapi.AsUser(r.Context(), models.CurrentUser(r).ID, func(ctx context.Context) dataapi.Result {
		return dataapi.Call(ctx, function, arguments)
	})
	if result.Error != nil {
		return failure(http.StatusInternalServerError, "Saving the push subscription failed")
	}

	return web.NoContent()
}

// isPushEndpoint accepts the HTTPS URLs browsers' push services hand out, and nothing else.
func isPushEndpoint(endpoint string) bool {
	if len(endpoint) == 0 || len(endpoint) > maxEndpointLength || !strings.HasPrefix(endpoint, "https://") {
		return false
	}
	parsed, err := url.Parse(endpoint)

	return err == nil && parsed.Host != "" && parsed.User == nil
}

func isKey(key string) bool {
	return key != "" && len(key) <= maxKeyLength && strings.Trim(key, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_=+/") == ""
}

// failure is an error as the other JSON endpoints answer it.
func failure(status int, message string) *web.Response {
	return web.JSON(map[string]any{"statusCode": status, "statusMessage": message, "message": message}).WithStatus(status)
}
