package generate

// The command that starts the app. The wiring is in "server", so tests share it.
var mainSource = replaceTildes(`
{{define "main"}}// Command app serves the scenarios. "app migrate" updates the database.
package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"{{.Module}}/db/migrations"
	"{{.Module}}/internal/server"
)

func main() {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		log.Fatal("set DATABASE_URL to your PostgreSQL connection string")
	}
	if len(os.Args) > 1 {
		if os.Args[1] != "migrate" {
			log.Fatalf("unknown command %q", os.Args[1])
		}
		if err := migrate(url); err != nil {
			log.Fatal(err)
		}
		return
	}

	db, err := pgxpool.New(context.Background(), url)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	routes, run, _ := server.New(db)
	go run(context.Background())

	address := os.Getenv("ADDR")
	if address == "" {
		address = "localhost:8080"
	}
	web := &http.Server{Addr: address, Handler: routes, ReadHeaderTimeout: 5 * time.Second}
	log.Print("listening on ", address)
	log.Fatal(web.ListenAndServe())
}

// migrate applies the SQL files that are built into the program.
func migrate(url string) error {
	db, err := sql.Open("pgx", url)
	if err != nil {
		return err
	}
	defer db.Close()

	goose.SetBaseFS(migrations.Files)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	return goose.Up(db, ".")
}
{{end}}
`)
