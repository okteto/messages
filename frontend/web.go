// Package frontend embeds the web page of the Messages app.
package frontend

import "embed"

// Web has the static files of the page.
//
//go:embed web
var Web embed.FS
