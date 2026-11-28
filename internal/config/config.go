package config

import (
	"github.com/joho/godotenv"
	"log"
	"os"
)

type Config struct {
	DBDSN string
}

func LoadConfig() *Config {
	if err := godotenv.Load(); err != nil {
		log.Println("Error: .env file not found!")
	}

	dsn := "host=" + os.Getenv("DB_HOST") +
		" port=" + os.Getenv("DB_PORT") +
		" user=" + os.Getenv("DB_USER") +
		" password=" + os.Getenv("DB_PASSWORD") +
		" dbname=" + os.Getenv("DB_NAME") +
		" sslmode=disable"

	return &Config{
		DBDSN: dsn,
	}
}
