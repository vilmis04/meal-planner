// Package push sends Web Push notifications (X5) to the devices people turned them on for, signed with the app's VAPID
// keys. Push is optional: without all three VAPID variables the Sender is off, IsConfigured says so, and the app runs
// as before, with in-app notices only.
package push

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

const (
	// A push the device does not pick up within a day is not worth showing: the plan is on the home screen anyway.
	messageTTL     = 24 * 60 * 60
	requestTimeout = 10 * time.Second
)

var (
	// ErrNotConfigured is returned by Send when the VAPID keys are missing or invalid.
	ErrNotConfigured = errors.New("push notifications are not configured")
	// ErrGone means the push service no longer delivers to this subscription: it expired, the person turned
	// notifications off in the browser, or it was made for other VAPID keys. The subscription should be deleted.
	ErrGone = errors.New("push subscription is gone")
)

// HTTPClient sends the requests to the push services. Tests replace it to answer from a local server.
var HTTPClient webpush.HTTPClient = &http.Client{Timeout: requestTimeout}

// Subscription is one device, as the browser's PushSubscription gives it.
type Subscription struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

// Message is what the service worker shows: a title, a line of text and the page a tap opens. Tag replaces an
// earlier notification with the same tag instead of stacking them.
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
	Tag   string `json:"tag,omitempty"`
}

// Sender holds the VAPID keys. The zero value and a Sender with missing or invalid keys are off.
type Sender struct {
	publicKey  string
	privateKey string
	subject    string
	problem    string
}

// New makes a Sender from the three VAPID variables. All three empty is plainly off; some set, or keys that are not a
// P-256 key pair, is off with a Problem to log, so a half-done setup is noticed and never breaks the app.
func New(publicKey, privateKey, subject string) *Sender {
	sender := &Sender{publicKey: publicKey, privateKey: privateKey, subject: subject}
	missing := []string{}
	for name, value := range map[string]string{"VAPID_PUBLIC_KEY": publicKey, "VAPID_PRIVATE_KEY": privateKey, "VAPID_SUBJECT": subject} {
		if value == "" {
			missing = append(missing, name)
		}
	}
	switch {
	case len(missing) == 3:
		return &Sender{}
	case len(missing) > 0:
		sender.problem = fmt.Sprintf("push notifications are off: %d of the 3 VAPID variables are missing (VAPID_PUBLIC_KEY, VAPID_PRIVATE_KEY, VAPID_SUBJECT)", len(missing))
	default:
		if err := validateKeys(publicKey, privateKey); err != nil {
			sender.problem = "push notifications are off: " + err.Error()
		}
	}
	if sender.problem != "" {
		sender.publicKey, sender.privateKey = "", ""
	}

	return sender
}

// IsConfigured reports whether pushes can be sent: all three VAPID variables are set and the keys are a pair.
func (s *Sender) IsConfigured() bool {
	return s != nil && s.problem == "" && s.publicKey != ""
}

// Problem says why a partly configured Sender is off, for the log; empty when push is on or simply not set up.
func (s *Sender) Problem() string {
	if s == nil {
		return ""
	}

	return s.problem
}

// PublicKey is the key browsers subscribe with (applicationServerKey); empty when push is off.
func (s *Sender) PublicKey() string {
	if !s.IsConfigured() {
		return ""
	}

	return s.publicKey
}

// Send encrypts the message for the device and hands it to its push service. It returns ErrGone when the push service
// says the subscription is no longer valid, and ErrNotConfigured when push is off.
func (s *Sender) Send(ctx context.Context, subscription Subscription, message Message) error {
	if !s.IsConfigured() {
		return ErrNotConfigured
	}
	payload, err := json.Marshal(message)
	if err != nil {
		return err
	}

	response, err := webpush.SendNotificationWithContext(ctx, payload, &webpush.Subscription{
		Endpoint: subscription.Endpoint,
		Keys:     webpush.Keys{P256dh: subscription.P256dh, Auth: subscription.Auth},
	}, &webpush.Options{
		HTTPClient:      HTTPClient,
		Subscriber:      s.subject,
		VAPIDPublicKey:  s.publicKey,
		VAPIDPrivateKey: s.privateKey,
		TTL:             messageTTL,
		Urgency:         webpush.UrgencyNormal,
	})
	if err != nil {
		return fmt.Errorf("sending a push: %w", err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))

	switch {
	case response.StatusCode >= 200 && response.StatusCode < 300:
		return nil
	// 404 and 410: expired or unsubscribed. 401 and 403: the subscription was made for other VAPID keys (rotated).
	case response.StatusCode == http.StatusNotFound, response.StatusCode == http.StatusGone,
		response.StatusCode == http.StatusUnauthorized, response.StatusCode == http.StatusForbidden:
		return ErrGone
	default:
		return fmt.Errorf("push service answered %d", response.StatusCode)
	}
}

// GenerateKeys makes a new VAPID key pair, URL-safe base64 as the variables take them.
func GenerateKeys() (publicKey, privateKey string, err error) {
	privateKey, publicKey, err = webpush.GenerateVAPIDKeys()
	return publicKey, privateKey, err
}

// validateKeys checks that the private key is a P-256 key and the public key is its own, so a key pasted wrong turns
// push off at start instead of failing every send.
func validateKeys(publicKey, privateKey string) error {
	private, err := decodeKey(privateKey)
	if err != nil {
		return fmt.Errorf("VAPID_PRIVATE_KEY is not base64: %w", err)
	}
	public, err := decodeKey(publicKey)
	if err != nil {
		return fmt.Errorf("VAPID_PUBLIC_KEY is not base64: %w", err)
	}
	key, err := ecdh.P256().NewPrivateKey(private)
	if err != nil {
		return errors.New("VAPID_PRIVATE_KEY is not a P-256 private key")
	}
	if !bytes.Equal(key.PublicKey().Bytes(), public) {
		return errors.New("VAPID_PUBLIC_KEY does not belong to VAPID_PRIVATE_KEY")
	}

	return nil
}

func decodeKey(key string) ([]byte, error) {
	for _, encoding := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if decoded, err := encoding.DecodeString(key); err == nil {
			return decoded, nil
		}
	}

	return nil, errors.New("not base64")
}
