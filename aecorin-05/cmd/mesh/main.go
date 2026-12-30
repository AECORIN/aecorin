package main

import (
	"context"
	"log"
	"time"

	meshexample "github.com/aecorin/aecorin/examples/mesh"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := meshexample.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
