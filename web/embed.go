package web

import "embed"

// Dist is the production build of the admin dashboard. During development it
// can contain a placeholder; Docker and release builds replace it with Vite's
// output.
//
//go:embed all:dist
var Dist embed.FS
