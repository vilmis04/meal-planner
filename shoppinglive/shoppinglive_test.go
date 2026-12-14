package shoppinglive

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestBuildMessagesKeepsTheOrderAndRefreshesBusyLists(t *testing.T) {
	changes := []recordedChange{{List: "quiet", Event: "item", Payload: json.RawMessage(`{"n":1}`)}}
	for range changesPerListLimit + 1 {
		changes = append(changes, recordedChange{List: "busy", Event: "item", Payload: json.RawMessage(`{}`)})
	}
	changes = append(changes,
		recordedChange{List: "quiet", Event: "purchase", Payload: json.RawMessage(`{"n":2}`)},
		recordedChange{List: "stopped", Event: "item", Payload: json.RawMessage(`{}`)},
		recordedChange{List: "stopped", Event: RefreshEvent, Payload: json.RawMessage(`{}`)},
	)

	var sent []string
	for _, built := range buildMessages(changes) {
		sent = append(sent, built.ListID+":"+built.Event+":"+string(built.Payload))
	}

	want := []string{`quiet:item:{"n":1}`, "busy:refresh:{}", `quiet:purchase:{"n":2}`, "stopped:refresh:{}"}
	if !slices.Equal(sent, want) {
		t.Fatalf("messages = %v, want %v", sent, want)
	}
}
