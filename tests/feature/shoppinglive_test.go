package feature_test

import (
	"fmt"
	"testing"

	"go.laravel.com/broadcasttest"
	"go.laravel.com/db"

	"app/tests"
)

type itemChange struct {
	EventType string `json:"eventType"`
	New       struct {
		ID     string `json:"id"`
		ListID string `json:"list_id"`
		State  string `json:"state"`
	} `json:"new"`
}

type purchaseChange struct {
	EventType string `json:"eventType"`
	New       struct {
		ItemID string `json:"item_id"`
		ListID string `json:"list_id"`
	} `json:"new"`
	Old struct {
		ItemID string `json:"item_id"`
	} `json:"old"`
}

func TestChangesToAShoppingListAreSentOnItsChannelOnceCommitted(t *testing.T) {
	client := tests.New(t)
	broadcasts := broadcasttest.New(client)
	client.PostJSON("/register", map[string]string{"email": "ada@example.com", "password": "correct horse"}).AssertOK()
	userID, err := db.SelectOne[string](client.Context(), "select id::text from auth.users where email = ?", "ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	planID := createPlan(t, client)
	client.PostJSON("/api/plans/"+planID+"/generate", map[string]any{"mode": "fill_empty", "seed": 42}).AssertOK()

	client.PostJSON("/api/plans/"+planID+"/shopping-list", nil).AssertOK()
	listID, err := db.SelectOne[string](client.Context(), "select id::text from public.shopping_lists where plan_id = ?::uuid", planID)
	if err != nil {
		t.Fatal(err)
	}
	channel := "private-shopping-list." + listID
	// Building the list adds every line at once: one refresh instead of a message per line.
	refreshes := broadcasts.Named("refresh")
	if len(refreshes) != 1 || refreshes[0].Channels[0].String() != channel {
		t.Fatalf("refreshes after building the list = %+v, want one on %s", refreshes, channel)
	}
	if items := broadcasts.Named("item"); len(items) != 0 {
		t.Fatalf("a rebuilt list also sent %d line changes", len(items))
	}

	itemID, err := db.SelectOne[string](client.Context(), "select id::text from public.shopping_items where list_id = ?::uuid limit 1", listID)
	if err != nil {
		t.Fatal(err)
	}
	callAs(t, client.Context(), userID, "set_shopping_item_state", fmt.Sprintf(`{"target_item_id": %q, "new_state": "bought"}`, itemID))

	itemChanges := broadcasts.Named("item")
	if len(itemChanges) != 1 || itemChanges[0].Channels[0].String() != channel {
		t.Fatalf("line changes after ticking = %+v, want one on %s", itemChanges, channel)
	}
	changed, err := itemChanges[0].JSON[itemChange]()
	if err != nil || changed.EventType != "UPDATE" || changed.New.ID != itemID || changed.New.ListID != listID || changed.New.State != "bought" {
		t.Fatalf("line change = %+v (%v)", changed, err)
	}
	purchases := broadcasts.Named("purchase")
	if len(purchases) != 1 {
		t.Fatalf("purchase changes after ticking = %d, want 1", len(purchases))
	}
	bought, err := purchases[0].JSON[purchaseChange]()
	if err != nil || bought.EventType != "INSERT" || bought.New.ItemID != itemID || bought.New.ListID != listID {
		t.Fatalf("purchase change = %+v (%v)", bought, err)
	}

	callAs(t, client.Context(), userID, "set_shopping_item_state", fmt.Sprintf(`{"target_item_id": %q, "new_state": "to_buy"}`, itemID))
	purchases = broadcasts.Named("purchase")
	unbought, err := purchases[len(purchases)-1].JSON[purchaseChange]()
	if err != nil || unbought.EventType != "DELETE" || unbought.Old.ItemID != itemID {
		t.Fatalf("purchase change after unticking = %+v (%v)", unbought, err)
	}

	// A change that fails is rolled back, and nothing is sent for it.
	sentBefore := len(broadcasts.Broadcasts())
	failed := rpcAs(t, client.Context(), userID, "set_shopping_item_state", fmt.Sprintf(`{"target_item_id": %q, "new_state": "eaten"}`, itemID))
	if failed.Error == nil {
		t.Fatal("an unknown state was accepted")
	}
	if sent := len(broadcasts.Broadcasts()); sent != sentBefore {
		t.Fatalf("a failed change sent %d messages", sent-sentBefore)
	}
}

func TestPeopleCannotRecordChangesThemselves(t *testing.T) {
	client := tests.New(t)
	userID := tests.CreateUser(t, client.Context(), "ada@example.com")

	result := rpcAs(t, client.Context(), userID, "record_shopping_list_change",
		`{"list_id": "00000000-0000-0000-0000-000000000000", "event": "item", "payload": {}}`)
	if result.Error == nil {
		t.Fatal("a person recorded a change through the gateway")
	}
}
