package main

import (
	"context"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/Jonasz1996/clusterforge/internal/config"
	"github.com/Jonasz1996/clusterforge/internal/databases"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// dbSelfHeal (backlog 363): de stand van het MariaDB-zelfherstel tonen en
// zetten zonder webinterface.
//
//	db selfheal                      alle clusters met MariaDB en hun stand
//	db selfheal <cluster> auto|notify|off
func dbSelfHeal(args []string) error {
	ctx := context.Background()
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	log := newLogger(cfg.LogLevel)
	pool, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := store.Migrate(ctx, pool); err != nil {
		return err
	}
	svc := databases.NewService(pool, nil, log)
	svc.Events = events.NewWriter(store.New(pool), log)
	return dbSelfHealRun(ctx, svc, args)
}

func dbSelfHealRun(ctx context.Context, svc *databases.Service, args []string) error {
	switch len(args) {
	case 0:
		rows, err := svc.SelfHealList(ctx)
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, "CLUSTER\tSLUG\tNODES\tMODE")
		for _, r := range rows {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%s\n", r.Name, r.Slug, r.Nodes, selfHealWord(r.Mode))
		}
		return w.Flush()
	case 2:
		id, err := svc.ClusterBySlug(ctx, args[0])
		if err != nil {
			return err
		}
		if err := svc.SetSelfHealMode(ctx, events.System(), id, args[1]); err != nil {
			return err
		}
		fmt.Printf("Stuck MariaDB on %s: %s\n", args[0], selfHealWord(args[1]))
		return nil
	}
	return usage()
}

func selfHealWord(mode string) string {
	switch mode {
	case databases.SelfHealAuto:
		return "heal automatically (auto)"
	case databases.SelfHealNotify:
		return "notify only (notify)"
	case databases.SelfHealOff:
		return "off (off)"
	}
	return mode
}
