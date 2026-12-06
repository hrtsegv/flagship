package httpapi

import (
	"embed"
	"net/http"
)

//go:embed dashboard/index.html dashboard/app.css dashboard/app.js dashboard/pennant.webp
var dashboardFiles embed.FS

func registerDashboard(mux *http.ServeMux) {
	files := http.FileServerFS(dashboardFiles)
	serve := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		files.ServeHTTP(w, r)
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/dashboard/", http.StatusFound)
	})
	mux.HandleFunc("GET /dashboard/{$}", serve)
	mux.HandleFunc("GET /dashboard/app.css", serve)
	mux.HandleFunc("GET /dashboard/app.js", serve)
	mux.HandleFunc("GET /dashboard/pennant.webp", serve)
}
