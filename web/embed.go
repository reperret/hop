// Package web embeds the static frontend assets served by the hop binary.
package web

import "embed"

//go:embed index.html share.html drop.html api.html sw.js manifest.webmanifest assets
var FS embed.FS
