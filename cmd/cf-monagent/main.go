// cf-monagent is the lightweight monitoring agent of ClusterForge for
// machines without the ClusterForge agent, such as Windows servers and
// desktops. It reads the monitoring items of its host and sends the values
// to ClusterForge over HTTPS.
package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/Jonasz1996/clusterforge/internal/monagent"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `cf-monagent: the ClusterForge monitoring agent

Usage:
  cf-monagent install -server https://clusterforge.example -key cfm_... [-pin <sha256>] [-account system]
                 saves the configuration and installs and starts the Windows
                 service "ClusterForge Monitoring Agent" (as administrator).
                 The service has its own account without administrator rights;
                 -account system is only for scripts approved with the rights
                 of SYSTEM
  cf-monagent uninstall
                 stops and removes the service and its configuration
  cf-monagent run
                 runs in the foreground with the saved configuration
  cf-monagent check <key>
                 reads one key once and prints the value, such as
                 cf-monagent check windows.fs.discovery
  cf-monagent version

The configuration is kept in %ProgramData%\ClusterForge\monagent
(CF_MONAGENT_DIR overrides it).
`

func main() {
	monagent.Version = version
	if monagent.IsService() {
		if err := runService(); err != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	dir := monagent.DefaultDir()
	var err error
	switch os.Args[1] {
	case "install":
		err = install(dir, os.Args[2:])
	case "uninstall":
		err = monagent.Uninstall(dir)
		if err == nil {
			fmt.Println("cf-monagent removed")
		}
	case "run":
		err = run(dir, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	case "service":
		err = runService()
	case "check":
		err = check(os.Args[2:])
	case "version", "-v", "--version":
		fmt.Printf("cf-monagent %s (protocol %d)\n", version, protocol.Version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "cf-monagent:", err)
		os.Exit(1)
	}
}

func install(dir string, args []string) error {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	var cfg monagent.Config
	fs.StringVar(&cfg.Server, "server", os.Getenv("CF_MON_SERVER"), "address of ClusterForge")
	fs.StringVar(&cfg.Key, "key", os.Getenv("CF_MON_KEY"), "key of this host (cfm_...); CF_MON_KEY keeps it out of the command line")
	fs.StringVar(&cfg.Pin, "pin", os.Getenv("CF_MON_PIN"), "SHA-256 of the public key of a self-signed server certificate")
	account := fs.String("account", cmp.Or(os.Getenv("CF_MON_ACCOUNT"), monagent.AccountService), "account of the service: service (its own account) or system")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	if *account != monagent.AccountService && *account != monagent.AccountSystem {
		return fmt.Errorf("account: service or system, not %q", *account)
	}
	if err := monagent.Install(dir, cfg, *account); err != nil {
		return err
	}
	fmt.Println("cf-monagent installed and started; the host shows its values in ClusterForge within a minute")
	return nil
}

func run(dir string, log *slog.Logger) error {
	cfg, err := monagent.LoadConfig(dir)
	if err != nil {
		return fmt.Errorf("configuration: %w (install first)", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return monagent.New(cfg, log).Run(ctx)
}

func runService() error {
	dir := monagent.DefaultDir()
	w := &logFile{path: filepath.Join(dir, "monagent.log")}
	defer w.close()
	log := slog.New(slog.NewTextHandler(w, nil))
	return monagent.RunService(func(ctx context.Context) error {
		cfg, err := monagent.LoadConfig(dir)
		if err != nil {
			log.Error("no configuration; install again", "err", err)
			return err
		}
		return monagent.New(cfg, log).Run(ctx)
	})
}

func check(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("give one key, such as windows.cpu.util")
	}
	key := strings.TrimSpace(args[0])
	if name, _ := protocol.ParseItemKey(key); name == protocol.ScriptItemKey {
		return fmt.Errorf("scripts come approved from ClusterForge; test them there (Monitoring → Scripts)")
	}
	v, err := monagent.ReadOnce(context.Background(), key)
	if err != nil {
		return err
	}
	fmt.Println(v)
	return nil
}

// logFile is the log of the service, kept under 5 MB with one old copy.
type logFile struct {
	path string
	mu   sync.Mutex
	f    *os.File
	size int64
}

const logMax = 5 << 20

func (l *logFile) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil || l.size+int64(len(p)) > logMax {
		if l.f != nil {
			_ = l.f.Close()
			_ = os.Rename(l.path, l.path+".1")
		}
		f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return io.Discard.Write(p)
		}
		st, _ := f.Stat()
		l.f, l.size = f, 0
		if st != nil {
			l.size = st.Size()
		}
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	return n, err
}

func (l *logFile) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		_ = l.f.Close()
	}
}
