package main

import (
	"github.com/ahmedtaha1029/tally/internal/config"
	"github.com/ahmedtaha1029/tally/internal/db"
	"log"
)

func main() {
	conf := config.LoadConfig()
	conn, err := db.ConnectDb(conf.DBDSN)
	if err != nil {
		log.Fatalf("Failed to connect to db: %v", err)
	}
	defer conn.Close()
	// Start the server or perform other operations
}
