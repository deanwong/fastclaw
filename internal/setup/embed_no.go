//go:build noembed

package setup

import "embed"

// webFS is empty when built with -tags noembed
var webFS embed.FS
