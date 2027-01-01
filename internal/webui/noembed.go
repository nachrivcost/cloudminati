//go:build !webui

package webui

import "io/fs"

// assets is empty without the webui tag, so Go builds and tests do not need the frontend.
func assets() (fs.FS, bool) { return nil, false }
