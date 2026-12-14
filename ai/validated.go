package ai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const validatedAttempts = 3

var backoffDelays = []time.Duration{time.Second, 2 * time.Second}

// ValidatedRequest asks for one structured answer: the prompt (with the last answer's validation errors, on a retry),
// the answer's schema, and the check that turns a raw answer into a value or the errors to send back.
type ValidatedRequest[T any] struct {
	BuildPrompt func(previousErrors []string) string
	Schema      any
	Validate    func(raw json.RawMessage) (T, []string)
	// OnAttemptFailed, when set, hears about each failed attempt.
	OnAttemptFailed func(attempt int, message string)
}

// ValidatedResult is the validated answer, or the last error, and how many attempts it took.
type ValidatedResult[T any] struct {
	Value    T
	Attempts int
	Err      error
}

// GenerateValidated asks until an answer passes validation: a retryable failure (rate limit, server error, timeout)
// waits and tries again; an answer that fails validation is asked again with its errors.
func GenerateValidated[T any](ctx context.Context, client Client, request ValidatedRequest[T]) ValidatedResult[T] {
	var previousErrors []string
	lastError := errors.New("no attempt made")

	for attempt := 1; attempt <= validatedAttempts; attempt++ {
		raw, err := client.GenerateJSON(ctx, request.BuildPrompt(previousErrors), request.Schema)
		if err == nil {
			value, validationErrors := request.Validate(raw)
			if len(validationErrors) == 0 {
				return ValidatedResult[T]{Value: value, Attempts: attempt}
			}
			previousErrors = validationErrors
			lastError = errors.New("invalid answer: " + strings.Join(validationErrors, "; "))
		} else {
			var aiError *Error
			if errors.As(err, &aiError) && !aiError.IsRetryable {
				notifyFailure(request, attempt, err)

				return ValidatedResult[T]{Attempts: attempt, Err: err}
			}
			lastError = err
			if attempt < validatedAttempts {
				if sleepErr := sleep(ctx, backoffDelays[min(attempt-1, len(backoffDelays)-1)]); sleepErr != nil {
					return ValidatedResult[T]{Attempts: attempt, Err: sleepErr}
				}
			}
		}
		notifyFailure(request, attempt, lastError)
	}

	return ValidatedResult[T]{Attempts: validatedAttempts, Err: lastError}
}

func notifyFailure[T any](request ValidatedRequest[T], attempt int, err error) {
	if request.OnAttemptFailed != nil {
		request.OnAttemptFailed(attempt, err.Error())
	}
}

func sleep(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
