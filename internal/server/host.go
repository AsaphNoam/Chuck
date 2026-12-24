package server

import (
	"bytes"
	"io/fs"
	"net/http"
	goruntime "runtime"
	"time"
)

// hostNoun names the computer Chuck runs on in messages a phone or another
// browser shows, where "this computer" would be the wrong one.
var hostNoun = hostNounFor(goruntime.GOOS)

func hostNounFor(goos string) string {
	if goos == "darwin" {
		return "Mac"
	}
	return "computer"
}

// serveEntry serves a built HTML entry stamped with the server's OS. The page
// reads its host-only controls and wording from that stamp because the browser
// may be running on a different computer (TS-06.R43).
func serveEntry(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) {
	page, err := fs.ReadFile(fsys, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	page = bytes.Replace(page, []byte("<html"), []byte(`<html data-host-os="`+goruntime.GOOS+`"`), 1)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(page))
}
