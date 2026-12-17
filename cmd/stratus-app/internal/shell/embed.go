package shell

import (
	"embed"
	"io/fs"
)

// dist holds the built shell page (make install-app builds it); only its
// .gitignore is tracked.
//
//go:embed all:dist
var distFS embed.FS

// Assets returns the embedded dist directory: app.html, assets/ and logo.png.
func Assets() fs.FS {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic("shell: embedded dist directory: " + err.Error()) // "dist" is a valid directory name
	}
	return sub
}
