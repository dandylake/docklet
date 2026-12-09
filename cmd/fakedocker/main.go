// Command fakedocker serves a fake Docker Engine API seeded with the design boards'
// sample data on a Unix socket, for `make dev-fake`.
package main

import (
	"flag"
	"log"
	"net/http"

	"docklet/internal/docker/fakedocker"
	"docklet/internal/registry/fakeregistry"
)

func main() {
	socket := flag.String("socket", "./fake-docker.sock", "Unix socket to listen on")
	files := flag.String("files", "", "seed this folder with the Files board's sample tree if it doesn't exist")
	name := flag.String("name", "", "the engine's host name (default homelab-01); a second engine plays a second machine")
	stacks := flag.String("stacks", "", "write the sample projects' compose.yaml files into this stacks folder, where missing")
	reg := flag.String("registry", "", "also serve a fake registry (and GitHub release notes) with the Image updates board's sample on this address")
	flag.Parse()
	if *files != "" {
		if err := seedFiles(*files); err != nil {
			log.Fatal(err)
		}
	}
	if *stacks != "" {
		if err := seedStacks(*stacks); err != nil {
			log.Fatal(err)
		}
	}
	log.Printf("fake Docker engine on unix://%s", *socket)
	e := fakedocker.New()
	e.Name = *name
	if *reg != "" {
		g := fakeregistry.New()
		e.UseRegistry(g)
		log.Printf("fake registry on http://%s", *reg)
		go func() { log.Fatal(http.ListenAndServe(*reg, g)) }()
	}
	log.Fatal(e.Serve(*socket))
}
