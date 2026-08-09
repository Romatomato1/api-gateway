// Command mock-backend runs a single mockbackend instance as its own
// process, for the docker-compose demo stack where each replica is a
// separate container.
package main

import (
	"flag"
	"log"
	"net/http"
	"os"

	"github.com/Romatomato1/api-gateway/internal/mockbackend"
)

func main() {
	name := flag.String("name", envOr("BACKEND_NAME", "backend"), "identifier returned in responses")
	addr := flag.String("addr", envOr("BACKEND_ADDR", ":8081"), "address to listen on")
	flag.Parse()

	handler := mockbackend.NewHandler(*name, mockbackend.NewMode())

	log.Printf("mock-backend %q listening on %s", *name, *addr)
	if err := http.ListenAndServe(*addr, handler); err != nil {
		log.Fatal(err)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
