package main

import (
	"embed"
	"io/fs"
	"log"
	"net/http"

	"dist-systs/hashring"
)

//go:embed web
var webFS embed.FS

const vnodeCount = 100

func main() {
	ring := hashring.New(vnodeCount)
	srv := &server{ring: ring, vnodeCount: vnodeCount, hub: NewHub(), sim: &simulation{}}

	staticFS, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/ring", srv.handleGetRing)
	mux.HandleFunc("POST /api/nodes", srv.handlePostNode)
	mux.HandleFunc("DELETE /api/nodes/{nodeID}", srv.handleDeleteNode)
	mux.HandleFunc("GET /api/lookup", srv.handleLookup)
	mux.HandleFunc("POST /api/simulate/start", srv.handleSimulateStart)
	mux.HandleFunc("POST /api/simulate/stop", srv.handleSimulateStop)
	mux.HandleFunc("GET /events", srv.handleEvents)
	mux.Handle("/", http.FileServer(http.FS(staticFS)))

	const addr = ":8080"
	log.Printf("hashring dashboard listening on http://localhost%s", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}
