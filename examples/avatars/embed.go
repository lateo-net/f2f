// Package avatars holds the 4×4 portrait sheets compiled into the client.
// The pictures stay in this folder so a checkout and the binary share one copy.
package avatars

import "embed"

// Sheets is the set of PNG grids compiled into the client.
// Each file is a square sheet of 16 portraits.
//
//go:embed *.png
var Sheets embed.FS
