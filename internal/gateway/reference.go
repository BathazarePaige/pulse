package gateway

import (
	"embed"
	"io/fs"
	"net/http"
)

// The API reference page: our contract, drawn for people by Redoc. Its files
// are in this binary, so the page asks nobody else for anything.
//
//go:embed reference
var reference embed.FS

// strict is what the page may load, and from where: our own address, and
// nowhere else. Redoc writes its styles as it draws, and searches in a worker.
const strict = "default-src 'none'; script-src 'self'; connect-src 'self'; img-src 'self' data:; " +
	"style-src 'self' 'unsafe-inline'; font-src 'self'; worker-src blob:; base-uri 'none'; form-action 'none'"

// docs serves the page and its files, each with the policy that keeps it ours.
func docs() http.Handler {
	files, err := fs.Sub(reference, "reference")
	if err != nil {
		panic(err)
	}
	serve := http.StripPrefix("/v1/reference/", http.FileServerFS(files))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", strict)
		serve.ServeHTTP(w, r)
	})
}
