// Package pwa serves what makes the app installable (X5): the service worker, stamped with the build it belongs to and
// never cached, so a deploy reaches installed apps at their next update check. The manifest, icons and offline page
// are plain files in public/.
package pwa

import (
	"mime"
	"net/http"
	"os"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/vite"
	"go.laravel.com/web"
)

// BuildVersionPlaceholder is replaced in public/sw.js by the build's manifest hash, so every deploy changes the
// worker's bytes and browsers install the new one.
const BuildVersionPlaceholder = "__BUILD_VERSION__"

// developmentVersion stands in for the hash when there is no build (npm run dev), where the worker caches nothing new.
const developmentVersion = "development"

func init() {
	// Not in every system's MIME table (Alpine has none); browsers expect this type for the manifest.
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

// ServiceWorker is GET /sw.js: public/sw.js with the build version in it. It is served from the site root, so its
// scope is the whole app, and with no-cache, so the browser asks for it again at every update check.
func ServiceWorker(r *web.Request) *web.Response {
	source, err := os.ReadFile(config.From(r).App.PublicPath("sw.js"))
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}

	return web.Text(strings.ReplaceAll(string(source), BuildVersionPlaceholder, BuildVersion(r))).
		WithHeader("Content-Type", "text/javascript; charset=utf-8").
		WithHeader("Cache-Control", "no-cache").
		WithHeader("Service-Worker-Allowed", "/")
}

// BuildVersion is the hash of the Vite build's manifest: the same version Inertia compares to reload pages.
func BuildVersion(r *web.Request) string {
	hash, err := vite.From(r).ManifestHash()
	if err != nil || hash == "" {
		return developmentVersion
	}

	return hash
}
