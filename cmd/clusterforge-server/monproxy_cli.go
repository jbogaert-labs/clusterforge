package main

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// monproxyBootstrap writes the NATS certificate and, when needed, a
// one-time enrollment code into the state directory of the monitoring proxy
// on this node. It does not migrate: the server does that.
func monproxyBootstrap(dir string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// Only the database: the master key is not mounted here and not needed.
	url := os.Getenv("CF_DATABASE_URL")
	if url == "" {
		return errors.New("CF_DATABASE_URL is niet gezet")
	}
	log := newLogger(os.Getenv("CF_LOG_LEVEL"))
	pool, err := store.Open(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	mon := monitor.NewService(pool, events.NewWriter(store.New(pool), log), log)
	return mon.BootstrapOnce(ctx, dir)
}
