// Package shoppinglive sends the changes of shopping lists (G6) to the people who have them open. The database records
// each change in the transaction that makes it (database/migrations/sql/20261202000000_record_shopping_list_changes.sql);
// SendRecorded takes that record and sends it on each list's private channel once the transaction commits, so a
// rolled back change is never sent.
package shoppinglive

import (
	"context"
	"encoding/json"

	"go.laravel.com/broadcast"
	"go.laravel.com/db"
)

// RefreshEvent tells a list's page to read the list again instead of applying changes one by one.
const RefreshEvent = "refresh"

const (
	changesSetting = "app.shopping_list_changes"
	// Past this many changes of one list in one transaction (a rebuilt list), its page reads the list again: one
	// message instead of one request to the websocket server per change, while the person waits for the answer.
	changesPerListLimit = 20
)

// message is one broadcast on a list's channel.
type message struct {
	ListID  string
	Event   string
	Payload json.RawMessage
}

type recordedChange struct {
	List    string          `json:"list"`
	Event   string          `json:"event"`
	Payload json.RawMessage `json:"payload"`
}

// SendRecorded takes the changes ctx's transaction has recorded so far and sends them once it commits.
func SendRecorded(ctx context.Context) error {
	recorded, err := db.SelectOne[string](ctx, "select coalesce(current_setting(?, true), '')", changesSetting)
	if err != nil || recorded == "" {
		return err
	}
	// Taken, so a later call in the same transaction does not send them twice.
	if _, err := db.Exec(ctx, "select set_config(?, '', true)", changesSetting); err != nil {
		return err
	}

	var changes []recordedChange
	if err := json.Unmarshal([]byte(recorded), &changes); err != nil {
		return err
	}
	messages := buildMessages(changes)

	return db.AfterCommit(ctx, func(ctx context.Context) error {
		for _, sent := range messages {
			channel := broadcast.Private("shopping-list." + sent.ListID)
			if err := broadcast.SendNow(ctx, channel, sent.Event, sent.Payload); err != nil {
				return err
			}
		}

		return nil
	})
}

// buildMessages turns the recorded changes into messages, in the order they were made. A list with more changes than
// changesPerListLimit, or that the database stopped recording (its "refresh" entry), gets one refresh message instead.
func buildMessages(changes []recordedChange) []message {
	changeCounts := map[string]int{}
	needsRefresh := map[string]bool{}
	for _, change := range changes {
		changeCounts[change.List]++
		if change.Event == RefreshEvent || changeCounts[change.List] > changesPerListLimit {
			needsRefresh[change.List] = true
		}
	}

	messages := make([]message, 0, len(changes))
	refreshSent := map[string]bool{}
	for _, change := range changes {
		if !needsRefresh[change.List] {
			messages = append(messages, message{ListID: change.List, Event: change.Event, Payload: change.Payload})
			continue
		}
		if !refreshSent[change.List] {
			refreshSent[change.List] = true
			messages = append(messages, message{ListID: change.List, Event: RefreshEvent, Payload: json.RawMessage("{}")})
		}
	}

	return messages
}
