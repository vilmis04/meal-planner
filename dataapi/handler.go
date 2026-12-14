package dataapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"go.laravel.com/web"

	"app/models"
	"app/rls"
)

// errRolledBack ends the transaction of a request whose answer is an error, so a failed change leaves nothing behind.
var errRolledBack = errors.New("data request failed")

// QueryHandler answers POST /data/query as the signed-in user, under their row level security.
func QueryHandler(r *web.Request) *web.Response {
	query, err := r.JSON[Query]()
	if err != nil {
		return respond(requestFailureOf(err))
	}

	return respond(runAsUser(r, func(ctx context.Context) Result { return Run(ctx, query) }))
}

// RPCHandler answers POST /data/rpc/{name} as the signed-in user, with the body as the named arguments.
func RPCHandler(r *web.Request) *web.Response {
	arguments, err := r.JSON[json.RawMessage]()
	if err != nil {
		return respond(requestFailureOf(err))
	}
	name := r.PathValue("name")

	return respond(runAsUser(r, func(ctx context.Context) Result { return Call(ctx, name, arguments) }))
}

func runAsUser(r *web.Request, answer func(context.Context) Result) Result {
	user := models.CurrentUser(r)
	if user == nil {
		return Result{Data: json.RawMessage("null"), Status: http.StatusUnauthorized, Error: &Error{Code: "not_authenticated", Message: "Sign in first"}}
	}

	return AsUser(r.Context(), user.ID, answer)
}

// AsUser answers in a transaction of its own as the given user, which an error answer rolls back, as one PostgREST
// request did.
func AsUser(ctx context.Context, userID string, answer func(context.Context) Result) Result {
	return answerIn(ctx, answer, func(ctx context.Context, fn func(context.Context) error) error {
		return rls.AsUser(ctx, userID, fn)
	})
}

// AsService answers as AsUser does, as the service role, which row level security does not limit.
func AsService(ctx context.Context, answer func(context.Context) Result) Result {
	return answerIn(ctx, answer, rls.AsService)
}

// As answers as the given user, or as the service role when userID is empty: the stores serve people and the
// scheduled plans command alike.
func As(ctx context.Context, userID string, answer func(context.Context) Result) Result {
	if userID == "" {
		return AsService(ctx, answer)
	}

	return AsUser(ctx, userID, answer)
}

func answerIn(
	ctx context.Context,
	answer func(context.Context) Result,
	transaction func(context.Context, func(context.Context) error) error,
) Result {
	var result Result
	err := transaction(ctx, func(ctx context.Context) error {
		result = answer(ctx)
		if result.Error != nil {
			return errRolledBack
		}

		return nil
	})
	if err != nil && !errors.Is(err, errRolledBack) {
		return failure(err)
	}

	return result
}

func respond(result Result) *web.Response {
	return web.JSON(result).WithStatus(http.StatusOK)
}
