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
	flag.Parse()
	log.Printf("fake Docker engine on unix://%s", *socket)
	log.Fatal(fakedocker.New().Serve(*socket))
}
