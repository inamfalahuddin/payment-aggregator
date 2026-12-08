// Command curlexport prints a stored request as a curl command, so a request
// recorded by the API can be sent again.
//
//	DB_PRIMARY_DSN=... go run ./cmd/curlexport -request-id req_... -host http://localhost:8080
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"payment-aggregator/internal/repository/postgres"

	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	requestID := flag.String("request-id", "", "request_id to export (required)")
	host := flag.String("host", "http://localhost:8080", "base URL the curl command targets")
	flag.Parse()

	if *requestID == "" {
		fmt.Fprintln(os.Stderr, "-request-id is required")
		os.Exit(2)
	}
	dsn := os.Getenv("DB_PRIMARY_DSN")
	if dsn == "" {
		fmt.Fprintln(os.Stderr, "DB_PRIMARY_DSN is not set")
		os.Exit(2)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "connect:", err)
		os.Exit(1)
	}
	defer pool.Close()

	exchanges, err := postgres.NewExchangeRepository(pool).GetExchangesByRequestID(ctx, *requestID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "query:", err)
		os.Exit(1)
	}
	if len(exchanges) == 0 {
		fmt.Fprintf(os.Stderr, "no exchange stored for request_id %s\n", *requestID)
		os.Exit(1)
	}
	for _, ex := range exchanges {
		fmt.Print(ex.CurlCommand(*host))
	}
}
