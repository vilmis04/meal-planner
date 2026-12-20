package commands

import (
	"context"

	"go.laravel.com/console"

	"app/push"
)

// GenerateVAPIDKeys prints a new key pair for push notifications (X5). Put both in the environment with VAPID_SUBJECT
// to turn push on; changing them later makes every saved device subscribe again (see README, "Installable app and
// notifications"). Nothing is written anywhere.
type GenerateVAPIDKeys struct{}

func (*GenerateVAPIDKeys) Name() string { return "push:vapid" }
func (*GenerateVAPIDKeys) Description() string {
	return "Generate the VAPID key pair that turns on push notifications"
}

func (*GenerateVAPIDKeys) Run(_ context.Context, c *console.Console) error {
	publicKey, privateKey, err := push.GenerateKeys()
	if err != nil {
		return err
	}

	c.Line("VAPID_PUBLIC_KEY=" + publicKey)
	c.Line("VAPID_PRIVATE_KEY=" + privateKey)
	c.Line("VAPID_SUBJECT=mailto:you@example.com")

	return nil
}
