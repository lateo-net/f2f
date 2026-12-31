package avatars

import "embed"

// Sheets is the set of PNG grids compiled into the client.
// Each file is a square sheet of 16 portraits.
//
//go:embed *.png
var Sheets embed.FS
