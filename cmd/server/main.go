package main

import (
	"log"
	"os"

	"github.com/great-magician-01/bard/internal/app"
)

func main() {
	if err := app.Run(); err != nil {
		log.Printf("bard server stopped: %v", err)
		os.Exit(1)
	}
}
