package dataapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// Call runs a function of the public schema with named arguments, as supabase.rpc did, on ctx's transaction.
func Call(ctx context.Context, name string, arguments json.RawMessage) Result {
	loaded, err := schemaOf(ctx)
	if err != nil {
		return failure(err)
	}
	called, ok := loaded.functions[name]
	if !ok {
		return Result{
			Data:   json.RawMessage("null"),
			Status: http.StatusNotFound,
			Error:  &Error{Code: "PGRST202", Message: fmt.Sprintf("unknown function %q", name)},
		}
	}

	values := make(map[string]json.RawMessage)
	if len(arguments) > 0 && strings.TrimSpace(string(arguments)) != "null" {
		if err := json.Unmarshal(arguments, &values); err != nil {
			return requestFailure("arguments must be an object")
		}
	}

	b := &builder{schema: loaded}
	named := make([]string, 0, len(values))
	for _, argument := range sortedKeys(values) {
		index := slices.Index(called.argNames, argument)
		if index < 0 {
			return requestFailure("function %q has no argument %q", name, argument)
		}
		named = append(named, quoteIdentifier(argument)+" => "+b.value(called.argTypes[index], values[argument]))
	}
	invocation := fmt.Sprintf("public.%s(%s)", quoteIdentifier(name), strings.Join(named, ", "))

	var statement string
	switch {
	case called.returnsVoid:
		if err := b.exec(ctx, "select "+invocation); err != nil {
			return failure(err)
		}

		return Result{Data: json.RawMessage("null"), Status: http.StatusOK}
	case called.returnsSet:
		statement = "select coalesce(json_agg(x), '[]'::json)::text from " + invocation + " x"
	case called.returnsRow:
		statement = "select to_json(x)::text from " + invocation + " x"
	default:
		statement = "select to_json(" + invocation + ")::text"
	}

	return b.jsonResult(ctx, statement)
}
