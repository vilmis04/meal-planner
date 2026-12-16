package services

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/config"

	"app/ai"
)

type Services struct {
	Gemini       *ai.Gemini
	Broadcasting Broadcasting
}

// Broadcasting is what the browser needs to reach the websocket server. The app secret stays on the server.
type Broadcasting struct {
	Key    string `json:"key"`
	Host   string `json:"host"`
	Port   int    `json:"port"`
	Scheme string `json:"scheme"`
}

func New(env *config.Env, app *laravel.App) Services {
	return Services{
		Gemini: ai.NewGemini(
			env.String("GEMINI_API_KEY", ""),
			// "gemini-flash-latest" follows Google's current Flash model; pin a version if answers drift...
			env.String("GEMINI_MODEL", "gemini-flash-latest"),
			env.String("GEMINI_BASE_URL", ""),
		),
		Broadcasting: Broadcasting{
			Key:    env.String("REVERB_APP_KEY", ""),
			Host:   env.String("REVERB_PUBLIC_HOST", env.String("REVERB_HOST", "localhost")),
			Port:   env.Int("REVERB_PUBLIC_PORT", env.Int("REVERB_PORT", 8080)),
			Scheme: env.String("REVERB_PUBLIC_SCHEME", env.String("REVERB_SCHEME", "http")),
		},
	}
}

func From(ctx context.Context) *Services {
	return laravel.ServicesOf[*Services](ctx)
}
