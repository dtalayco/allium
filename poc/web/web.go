// Package web holds the static link heat map (doc/poc.md, M3, G-6):
// one page and plain modules, no build step. The controller embeds
// the files, so the binary serves the map from anywhere with no
// extra mount. The one library the page pulls is a CDN script pinned
// to an exact version in index.html.
package web

import "embed"

// Files is the heat map's static content, rooted at this package's
// directory.
//
//go:embed index.html style.css app.js util.js
var Files embed.FS
