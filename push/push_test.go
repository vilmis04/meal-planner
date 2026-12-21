package push

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newKeys(t *testing.T) (string, string) {
	t.Helper()
	publicKey, privateKey, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}

	return publicKey, privateKey
}

// deviceKeys are a browser's subscription keys: its P-256 public key and a 16-byte auth secret.
func deviceKeys(t *testing.T) (string, string) {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	secret := make([]byte, 16)
	_, _ = rand.Read(secret)

	return base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), base64.RawURLEncoding.EncodeToString(secret)
}

func TestNewIsOffWithoutVariables(t *testing.T) {
	sender := New("", "", "")
	if sender.IsConfigured() || sender.Problem() != "" || sender.PublicKey() != "" {
		t.Fatalf("no variables: configured=%v problem=%q", sender.IsConfigured(), sender.Problem())
	}
	if err := sender.Send(context.Background(), Subscription{}, Message{}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Send while off = %v, want ErrNotConfigured", err)
	}
	var none *Sender
	if none.IsConfigured() || none.Problem() != "" || none.PublicKey() != "" {
		t.Fatal("a nil Sender must be off")
	}
}

func TestNewIsOffWithAProblemWhenPartlySet(t *testing.T) {
	publicKey, _ := newKeys(t)
	sender := New(publicKey, "", "mailto:team@example.com")
	if sender.IsConfigured() || sender.PublicKey() != "" {
		t.Fatal("a partial setup must be off")
	}
	if !strings.Contains(sender.Problem(), "1 of the 3 VAPID variables are missing") {
		t.Fatalf("problem = %q", sender.Problem())
	}
}

func TestNewIsOffWhenKeysAreNotAPair(t *testing.T) {
	publicKey, _ := newKeys(t)
	_, otherPrivateKey := newKeys(t)
	for name, keys := range map[string][2]string{
		"mismatched": {publicKey, otherPrivateKey},
		"not base64": {publicKey, "%%%"},
		"too short":  {publicKey, "AAAA"},
	} {
		sender := New(keys[0], keys[1], "mailto:team@example.com")
		if sender.IsConfigured() || sender.Problem() == "" {
			t.Errorf("%s: configured=%v problem=%q, want off with a problem", name, sender.IsConfigured(), sender.Problem())
		}
	}
}

func TestSendAnswersByStatus(t *testing.T) {
	publicKey, privateKey := newKeys(t)
	sender := New(publicKey, privateKey, "mailto:team@example.com")
	if !sender.IsConfigured() || sender.PublicKey() != publicKey {
		t.Fatalf("a full setup must be on: problem %q", sender.Problem())
	}
	p256dh, auth := deviceKeys(t)

	for status, want := range map[int]error{201: nil, 404: ErrGone, 410: ErrGone, 403: ErrGone, 500: errors.New("any")} {
		var request *http.Request
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			request = r
			w.WriteHeader(status)
		}))
		HTTPClient = server.Client()

		err := sender.Send(context.Background(), Subscription{Endpoint: server.URL + "/push/1", P256dh: p256dh, Auth: auth}, PlanCreated("lt", "p1"))
		server.Close()

		switch {
		case want == nil && err != nil, want != nil && err == nil:
			t.Errorf("status %d: err = %v, want %v", status, err, want)
		case errors.Is(want, ErrGone) && !errors.Is(err, ErrGone):
			t.Errorf("status %d: err = %v, want ErrGone", status, err)
		}
		if request == nil || !strings.HasPrefix(request.Header.Get("Authorization"), "vapid t=") || request.Header.Get("Content-Encoding") != "aes128gcm" {
			t.Errorf("status %d: the push request was not a signed, encrypted Web Push request", status)
		}
	}
}

func TestPlanCreatedIsInThePersonsLanguage(t *testing.T) {
	if message := PlanCreated("lt", "abc"); !strings.HasPrefix(message.Title, "Kitas") || message.URL != "/plans/abc" || message.Tag != "plan-created-abc" {
		t.Fatalf("lt message = %+v", message)
	}
	if message := PlanCreated("de", "abc"); message.Title != planCreatedTexts["en"].title {
		t.Fatalf("an unknown language must fall back to English, got %q", message.Title)
	}
}
