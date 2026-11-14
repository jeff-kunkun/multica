// Local synthetic test utility; deliberately cannot connect to production.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5"
)

func main() {
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, "postgres://openbot@/postgres?host=/srv/ai/projects/pg-game/work/multica-d21-write-gate/.cache/pg-socket&port=56328&sslmode=disable")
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
