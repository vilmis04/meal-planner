// Package planapi answers the JSON endpoints the plan, list and recipe pages call, with the Nuxt server's paths,
// bodies and status codes, so the composables that call them are unchanged.
package planapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"unicode/utf8"

	"go.laravel.com/web"

	"app/adjustment"
	"app/generation"
	"app/models"
	"app/planning"
	"app/services"
	"app/shopping"
	"app/swaps"
)

type generateBody struct {
	Seed        *int64                    `json:"seed"`
	Mode        *generation.Mode          `json:"mode"`
	Constraints *planning.PlanConstraints `json:"constraints"`
}

type swapBody struct {
	Seed *int64 `json:"seed"`
}

type adjustmentBody struct {
	Text *string `json:"text"`
}

// Generate is POST /api/plans/{id}/generate: fills the plan by the generator's rules. No AI is called.
//
//	200 { status: "generated", filledCount, emptyCount, compromisedCount, seed }
//	409 { status: "nothing-to-fill" | "all-locked" | "no-participants" | "plan-changed" }
//	404 no such plan, or the user cannot open it
func Generate(r *web.Request) *web.Response {
	body, ok := optionalBody[generateBody](r)
	mode := generation.ModeFillEmpty
	if ok && body.Mode != nil {
		mode = *body.Mode
	}
	seed, isSeedValid := seedOf(body.Seed)
	if !ok || !isSeedValid || !slices.Contains([]generation.Mode{generation.ModeFillEmpty, generation.ModeRegenerateUnlocked}, mode) ||
		(body.Constraints != nil && planning.ValidateConstraints(*body.Constraints) != nil) {
		return failure(http.StatusBadRequest, "Unknown plan or invalid request")
	}

	result, err := generation.ForUser(models.CurrentUser(r).ID).Generate(r.Context(), r.PathValue("id"), seed, mode, body.Constraints)

	return answer(r, result.Status, result, err, generation.StatusGenerated, "Plan not found")
}

// Swap is POST /api/plans/{id}/slots/{slotId}/swap: replaces one slot's recipe, and its batch's other days.
//
//	200 { status: "swapped", filledCount, emptyCount, compromisedCount, seed }
//	409 { status: "slot-locked" | "no-alternative" | "no-participants" | "plan-changed" }
//	404 no such plan or slot, or the user cannot open the plan
func Swap(r *web.Request) *web.Response {
	body, ok := optionalBody[swapBody](r)
	seed, isSeedValid := seedOf(body.Seed)
	if !ok || !isSeedValid {
		return failure(http.StatusBadRequest, "Unknown slot or invalid request")
	}

	result, err := generation.ForUser(models.CurrentUser(r).ID).Swap(r.Context(), r.PathValue("id"), r.PathValue("slotId"), seed)

	return answer(r, result.Status, result, err, generation.StatusSwapped, "Slot not found")
}

// RefreshShoppingList is POST /api/plans/{id}/shopping-list: brings the plan's list up to date when the plan changed.
//
//	200 { status: "up-to-date" } | { status: "refreshed", itemCount, missingSwapCount }
//	409 { status: "list-changed" }
//	404 no such plan, or the user cannot open it
func RefreshShoppingList(r *web.Request) *web.Response {
	result, err := shopping.ForUser(models.CurrentUser(r).ID).Refresh(r.Context(), r.PathValue("id"))
	if err == nil && result.Status == shopping.StatusUpToDate {
		return web.JSON(result)
	}

	return answer(r, result.Status, result, err, shopping.StatusRefreshed, "Plan not found")
}

// Adjust is POST /api/plans/{id}/adjustment: interprets a free-text request into constraints for the user to
// confirm. Nothing is changed.
//
//	200 { status: "interpreted", adjustment: { constraints, unsupported } }
//	503 { status: "unavailable" }   no AI key, or the AI could not answer
//	429                             too many new requests from this user
//	404                             no such plan, or the user cannot open it
func Adjust(r *web.Request) *web.Response {
	body, ok := optionalBody[adjustmentBody](r)
	var text string
	if ok && body.Text != nil && utf8.RuneCountInString(*body.Text) <= planning.PlanAdjustmentTextMaxLength {
		text = planning.NormalizeAdjustmentText(*body.Text)
	}
	if text == "" {
		return failure(http.StatusBadRequest, "Unknown plan or invalid request")
	}

	gemini := services.From(r).Gemini
	if !gemini.IsConfigured() {
		return web.JSON(adjustment.Result{Status: adjustment.StatusUnavailable}).WithStatus(http.StatusServiceUnavailable)
	}

	result, err := adjustment.Interpret(r.Context(), gemini, models.CurrentUser(r).ID, r.PathValue("id"), text)
	switch {
	case err != nil:
		slog.ErrorContext(r.Context(), "interpreting a plan adjustment failed", "error", err.Error())
		return web.JSON(adjustment.Result{Status: adjustment.StatusUnavailable}).WithStatus(http.StatusServiceUnavailable)
	case result.Status == adjustment.StatusNotFound:
		return failure(http.StatusNotFound, "Plan not found")
	case result.Status == adjustment.StatusLimited:
		return failure(http.StatusTooManyRequests, "Too many adjustment requests; try again later")
	case result.Status == adjustment.StatusUnavailable:
		return web.JSON(result).WithStatus(http.StatusServiceUnavailable)
	}

	return web.JSON(result)
}

// AdjustmentAvailability is GET /api/plan-adjustment/availability: whether plans can be adjusted by text, which
// needs the AI key. It says nothing but yes or no, so it needs no sign-in.
func AdjustmentAvailability(r *web.Request) *web.Response {
	return web.JSON(map[string]bool{"isAvailable": services.From(r).Gemini.IsConfigured()})
}

// ProteinSwap is GET /api/recipes/{id}/swaps/{diet}: the stored swap that makes a recipe fit a diet. No AI is called.
//
//	200 { status: "ready", swap }
//	404 { status: "missing" }      not generated yet, or made from ingredients that changed since
//	404 { status: "not-needed" }   the recipe already fits the diet
func ProteinSwap(r *web.Request) *web.Response {
	diet := planning.Diet(r.PathValue("diet"))
	if !slices.Contains(planning.Diets, diet) {
		return failure(http.StatusBadRequest, "Unknown recipe or diet")
	}

	status, view, err := swaps.Read(r.Context(), r.PathValue("id"), diet)
	switch {
	case err != nil:
		slog.ErrorContext(r.Context(), "reading a protein swap failed", "error", err.Error())
		return failure(http.StatusInternalServerError, "Server Error")
	case status == swaps.StatusReady:
		return web.JSON(map[string]any{"status": status, "swap": view})
	case status == swaps.StatusNotFound:
		return failure(http.StatusNotFound, "Recipe not found")
	}

	return web.JSON(map[string]any{"status": status}).WithStatus(http.StatusNotFound)
}

// answer maps a service's status to the route's response: success as 200, not-found as 404, the rest as 409 with
// the status, and an error as 500 (logged).
func answer[S ~string](r *web.Request, status S, result any, err error, success S, notFoundMessage string) *web.Response {
	switch {
	case err != nil:
		slog.ErrorContext(r.Context(), "a plan request failed", "path", r.URL.Path, "error", err.Error())
		return failure(http.StatusInternalServerError, "Server Error")
	case status == success:
		return web.JSON(result)
	case string(status) == "not-found":
		return failure(http.StatusNotFound, notFoundMessage)
	}

	return web.JSON(map[string]S{"status": status}).WithStatus(http.StatusConflict)
}

// failure is an error as the Nuxt server's createError() answered it.
func failure(status int, message string) *web.Response {
	return web.JSON(map[string]any{"statusCode": status, "statusMessage": message, "message": message}).WithStatus(status)
}

// optionalBody decodes a JSON body; no body is the zero value, and a malformed one is not ok.
func optionalBody[T any](r *web.Request) (T, bool) {
	var body T
	if r.Body == nil || r.Body == http.NoBody || r.ContentLength == 0 {
		return body, true
	}
	if err := r.JSONInto(&body); err != nil {
		var empty T
		return empty, isNullBody(r)
	}

	return body, true
}

// isNullBody accepts the literal null, which the Nuxt routes took as "no options".
func isNullBody(r *web.Request) bool {
	var raw json.RawMessage
	return r.JSONInto(&raw) == nil && string(raw) == "null"
}

// seedOf validates a requested seed, or picks one.
func seedOf(requested *int64) (uint32, bool) {
	if requested == nil {
		return generation.NewSeed(), true
	}
	if *requested < 0 || *requested >= planning.SeedLimit {
		return 0, false
	}

	return uint32(*requested), true
}
