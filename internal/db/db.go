package db

import (
	"database/sql"
	"log"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func ConnectDb(dsn string) (*sql.DB, error) {
	var db *sql.DB
	var err error
	maxRetries := 5
	backoff := 2 * time.Second

	for i := 0; i < maxRetries; i++ {
		log.Printf("Attempting to connect to db (attempt %d/%d)...", i+1, maxRetries)
		db, err = sql.Open("pgx", dsn)

		if err == nil {
			err = db.Ping()
			if err == nil {
				log.Printf("Connected to db successfully!")

				db.SetMaxOpenConns(25)
				db.SetMaxIdleConns(25)
				db.SetConnMaxLifetime(5 * time.Minute)
				return db, nil
			}
			db.Close()
		}
		
		if i == maxRetries-1 {
			break
		}
		log.Printf("Db connection failed: %v. Retrying in %v", err, backoff)
		time.Sleep(backoff)
		backoff *= 2
	}
	return nil, err
}
