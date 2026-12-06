// Command fakedocker serves a fake Docker Engine API seeded with the design boards'
// sample data on a Unix socket, for `make dev-fake`.
package main

import (
	"flag"
	"log"

	"docklet/internal/docker/fakedocker"
)

func main() {
	socket := flag.String("socket", "./fake-docker.sock", "Unix socket to listen on")
	files := flag.String("files", "", "seed this folder with the Files board's sample tree if it doesn't exist")
	name := flag.String("name", "", "the engine's host name (default homelab-01); a second engine plays a second machine")
	flag.Parse()
	if *files != "" {
		if err := seedFiles(*files); err != nil {
			log.Fatal(err)
		}
	}
	log.Printf("fake Docker engine on unix://%s", *socket)
	e := fakedocker.New()
	e.Name = *name
	log.Fatal(e.Serve(*socket))
}
