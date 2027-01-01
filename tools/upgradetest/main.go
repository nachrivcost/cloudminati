// Command upgradetest checks that upgrading an instance keeps its data. It is a
// test tool and is not shipped.
//
// It starts PostgreSQL and the old image in Docker, fills the instance through its API with the
// synthetic provider, takes a snapshot of every table, migrates with the new image and checks
// that every row is still there. Then it checks that the old image refuses the newer schema and
// that the new one serves the same data.
//
//	upgradetest -from ghcr.io/nachrivcost/cloudminati:0.1.2 -to cloudminati:dev
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
)

func main() {
	from := flag.String("from", "", "image of the old version")
	to := flag.String("to", "", "image of the new version")
	keep := flag.Bool("keep", false, "leave the containers running after the test")
	flag.Parse()
	if *from == "" || *to == "" {
		fmt.Fprintln(os.Stderr, "usage: upgradetest -from IMAGE -to IMAGE [-keep]")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(ctx, log, *from, *to, *keep); err != nil {
		log.Error("upgrade test failed", "err", err)
		os.Exit(1)
	}
	log.Info("upgrade test passed", "from", *from, "to", *to)
}
