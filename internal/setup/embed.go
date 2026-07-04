//go:build !noembed

package setup

import "embed"

//go:embed all:web
var webFS embed.FS
