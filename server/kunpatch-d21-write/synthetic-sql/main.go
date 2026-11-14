// Local synthetic test utility; accepts only a local Unix-socket URL so it
// cannot be pointed at a networked (production) database.
package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"
)

func main() {
	ctx := context.Background()
	dsn := os.Getenv("MULTICA_SYNTHETIC_DATABASE_URL")
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme != "postgres" || u.Host != "" || !strings.HasPrefix(u.Query().Get("host"), "/") {
		fmt.Fprintln(os.Stderr, "MULTICA_SYNTHETIC_DATABASE_URL must be postgres://user@/db?host=/unix/socket/dir")
		os.Exit(2)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		panic(err)
	}
	defer conn.Close(ctx)
	for _, p := range os.Args[1:] {
		sql, err := os.ReadFile(p)
		if err != nil {
			panic(err)
		}
		if _, err = conn.Exec(ctx, string(sql)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	fmt.Println("synthetic SQL applied")
}
