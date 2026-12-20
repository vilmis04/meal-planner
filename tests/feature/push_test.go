package feature_test

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/push"
	"app/tests"
)

// withPush turns push on with a fresh VAPID key pair.
func withPush(t *testing.T) laraveltest.Option {
	t.Helper()
	publicKey, privateKey, err := push.GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}

	return laraveltest.Env(map[string]string{
		"VAPID_PUBLIC_KEY":  publicKey,
		"VAPID_PRIVATE_KEY": privateKey,
		"VAPID_SUBJECT":     "mailto:team@example.com",
	})
}

// device is a browser's push subscription, as the page posts it.
func device(t *testing.T, endpoint string) map[string]any {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	secret := make([]byte, 16)
	_, _ = rand.Read(secret)

	return map[string]any{
		"endpoint": endpoint,
		"keys": map[string]string{
			"p256dh": base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()),
			"auth":   base64.RawURLEncoding.EncodeToString(secret),
		},
	}
}

func TestPushIsOffWithoutVAPIDKeys(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"none set":    {},
		"partly set":  {"VAPID_PUBLIC_KEY": "BAAA", "VAPID_SUBJECT": "mailto:team@example.com"},
		"invalid set": {"VAPID_PUBLIC_KEY": "BAAA", "VAPID_PRIVATE_KEY": "AAAA", "VAPID_SUBJECT": "mailto:team@example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			client := tests.New(t, laraveltest.Env(env))
			client.PostJSON("/register", map[string]string{"email": "ada@example.com", "password": "correct horse"}).AssertOK()

			client.Get("/").AssertOK().AssertProp("features.push", false).AssertProp("push.publicKey", "")
			client.PostJSON("/api/push-subscriptions", device(t, "https://push.example.com/1")).AssertNotFound()
			client.DeleteJSON("/api/push-subscriptions", map[string]string{"endpoint": "https://push.example.com/1"}).AssertNotFound()
			client.AssertDatabaseEmpty("push_subscriptions")
		})
	}
}

func TestPushSubscriptionsAreSavedPerDevice(t *testing.T) {
	client := tests.New(t, withPush(t))
	client.PostJSON("/register", map[string]string{"email": "ada@example.com", "password": "correct horse"}).AssertOK()

	page := client.Get("/").AssertOK().AssertProp("features.push", true)
	if key := page.Prop[string]("push.publicKey"); len(key) < 80 {
		t.Fatalf("push.publicKey = %q, want the VAPID public key", key)
	}

	client.PostJSON("/api/push-subscriptions", device(t, "https://push.example.com/ada")).AssertNoContent()
	client.PostJSON("/api/push-subscriptions", device(t, "https://push.example.com/ada")).AssertNoContent()
	client.AssertDatabaseCount("push_subscriptions", 1)

	for name, body := range map[string]any{
		"plain http": device(t, "http://push.example.com/ada"),
		"not a url":  device(t, "push"),
		"no keys":    map[string]string{"endpoint": "https://push.example.com/ada"},
		"bad key":    map[string]any{"endpoint": "https://push.example.com/x", "keys": map[string]string{"p256dh": "<script>", "auth": "a"}},
	} {
		if status := client.PostJSON("/api/push-subscriptions", body).Status; status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, status)
		}
	}

	// Someone else signs in on the same browser: the device is theirs now, and Ada cannot remove it.
	grace := client.NewBrowser()
	grace.PostJSON("/register", map[string]string{"email": "grace@example.com", "password": "correct horse"}).AssertOK()
	grace.PostJSON("/api/push-subscriptions", device(t, "https://push.example.com/ada")).AssertNoContent()
	client.AssertDatabaseCount("push_subscriptions", 1)
	client.DeleteJSON("/api/push-subscriptions", map[string]string{"endpoint": "https://push.example.com/ada"}).AssertNoContent()
	client.AssertDatabaseCount("push_subscriptions", 1)
	grace.DeleteJSON("/api/push-subscriptions", map[string]string{"endpoint": "https://push.example.com/ada"}).AssertNoContent()
	client.AssertDatabaseEmpty("push_subscriptions")
}

func TestPushSubscriptionsNeedSignIn(t *testing.T) {
	client := tests.New(t, withPush(t))
	if status := client.PostJSON("/api/push-subscriptions", device(t, "https://push.example.com/1")).Status; status < 300 {
		t.Fatalf("a guest saved a device: status %d", status)
	}
	client.AssertDatabaseEmpty("push_subscriptions")
}

func TestScheduledPlanIsPushedToTheMembersDevices(t *testing.T) {
	var mu sync.Mutex
	received := map[string]int{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		received[r.URL.Path]++
		mu.Unlock()
		switch r.URL.Path {
		case "/gone":
			w.WriteHeader(http.StatusGone)
		case "/broken":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusCreated)
		}
	}))
	defer server.Close()
	previous := push.HTTPClient
	push.HTTPClient = server.Client()
	defer func() { push.HTTPClient = previous }()

	client := tests.New(t, withPush(t))
	ctx := client.Context()
	ada := tests.CreateUser(t, ctx, "ada@example.com")
	for _, path := range []string{"/phone", "/gone", "/broken"} {
		subscription := device(t, server.URL+path)
		keys := subscription["keys"].(map[string]string)
		if _, err := db.Exec(ctx, `insert into public.push_subscriptions (user_id, endpoint, p256dh, auth) values (?::uuid, ?, ?, ?)`,
			ada, subscription["endpoint"], keys["p256dh"], keys["auth"]); err != nil {
			t.Fatal(err)
		}
	}
	today := int(time.Now().UTC().Weekday())
	if today == 0 {
		today = 7
	}
	if _, err := db.Exec(ctx, `
		insert into public.plan_schedules (kind, user_id, is_enabled, create_weekday, start_weekday, day_count, time_zone)
		values ('individual', ?::uuid, true, ?, 1, 3, 'UTC')`, ada, today); err != nil {
		t.Fatal(err)
	}

	// A failing push service does not fail the schedule: the plan and the in-app notice are made all the same.
	client.Command("plans:create-scheduled").AssertSuccessful().AssertErrorOutputContains("1 plans created")

	if received["/phone"] != 1 || received["/gone"] != 1 || received["/broken"] != 1 {
		t.Fatalf("pushes received = %v, want one per device", received)
	}
	client.AssertDatabaseCount("push_subscriptions", 2)
	client.AssertDatabaseMissing("push_subscriptions", db.Values{"endpoint": server.URL + "/gone"})
	client.AssertDatabaseCount("notifications", 1)
}

func TestScheduledPlanIsNotPushedWhilePushIsOff(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	ada := tests.CreateUser(t, ctx, "ada@example.com")
	// A device saved while push was on: nothing is sent to it now.
	if _, err := db.Exec(ctx, `insert into public.push_subscriptions (user_id, endpoint, p256dh, auth) values (?::uuid, 'https://127.0.0.1:1/never', 'a', 'b')`, ada); err != nil {
		t.Fatal(err)
	}
	today := int(time.Now().UTC().Weekday())
	if today == 0 {
		today = 7
	}
	if _, err := db.Exec(ctx, `
		insert into public.plan_schedules (kind, user_id, is_enabled, create_weekday, start_weekday, day_count, time_zone)
		values ('individual', ?::uuid, true, ?, 1, 3, 'UTC')`, ada, today); err != nil {
		t.Fatal(err)
	}

	client.Command("plans:create-scheduled").AssertSuccessful().AssertErrorOutputContains("1 plans created")
	client.AssertDatabaseCount("notifications", 1)
	client.AssertDatabaseCount("push_subscriptions", 1)
}

func TestServiceWorkerIsServedUncachedWithTheBuildVersion(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	client := tests.New(t, laraveltest.Env(map[string]string{"APP_BASE_PATH": root}))

	worker := client.Get("/sw.js").AssertOK().
		AssertHeader("Cache-Control", "no-cache").
		AssertHeader("Service-Worker-Allowed", "/").
		AssertHeaderContains("Content-Type", "javascript")
	if body := worker.Body; strings.Contains(body, "__BUILD_VERSION__") || !strings.Contains(body, "addEventListener") {
		t.Fatal("/sw.js must be the worker with the build version filled in")
	}

	client.Get("/manifest.webmanifest").AssertOK().AssertHeaderContains("Content-Type", "application/manifest+json")
	client.Get("/offline.html").AssertOK()
	client.Get("/icons/icon-192.png").AssertOK()
	client.Get("/icons/icon-512.png").AssertOK()
	client.Get("/icons/icon-maskable-512.png").AssertOK()
	client.Get("/icons/apple-touch-icon.png").AssertOK()
}
