// Command cluster-update-dev-setup serves a web wizard that installs the
// Lightspeed agentic stack on the cluster it runs in.
package main

import (
	"embed"
	"encoding/json"
	"flag"
	"io/fs"
	"log"
	"net/http"
)

//go:embed web
var webFS embed.FS

// App holds shared dependencies for the HTTP handlers.
type App struct {
	kube   *Kube
	runner Runner
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	flag.Parse()

	kube, err := newKube()
	if err != nil {
		log.Fatalf("kube client: %v", err)
	}
	app := &App{kube: kube}

	web, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	assets, err := fs.Sub(docsFS, "docs/assets")
	if err != nil {
		log.Fatal(err)
	}
	mux.Handle("GET /", noCache(http.FileServerFS(web)))
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", noCache(http.FileServerFS(assets))))
	mux.HandleFunc("GET /api/guide", app.handleGuide)
	mux.HandleFunc("GET /api/status", app.handleStatus)
	mux.HandleFunc("GET /api/run", app.handleRun)
	mux.HandleFunc("GET /api/run/logs", app.handleRunLogs)
	mux.HandleFunc("POST /api/steps/operator", app.handleOperator)
	mux.HandleFunc("POST /api/steps/llm", app.handleLLM)
	mux.HandleFunc("GET /api/graph/current", app.handleGraphCurrent)
	mux.HandleFunc("GET /api/graph/versions", app.handleGraphVersions)
	mux.HandleFunc("POST /api/graph/preview", app.handleGraphPreview)
	mux.HandleFunc("POST /api/graph/deploy", app.handleGraphDeploy)
	mux.HandleFunc("DELETE /api/graph", app.handleGraphDelete)
	mux.HandleFunc("GET /api/cvo", app.handleCVOCheck)
	mux.HandleFunc("POST /api/cvo/restart", app.handleCVORestart)
	mux.HandleFunc("POST /api/steps/build", app.handleBuild)

	log.Printf("listening on http://%s", *addr)
	log.Fatal(http.ListenAndServe(*addr, mux))
}

// noCache stops browsers from serving stale embedded assets after a redeploy.
func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

// writeJSON writes v as a JSON response.
func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
