package main

import (
	"fmt"
	"os"
	"path/filepath"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/cdrrazan/roost/internal/generate"
	"github.com/cdrrazan/roost/internal/runner"
	"github.com/cdrrazan/roost/internal/state"
	"github.com/cdrrazan/roost/internal/tunnel"
)

// loadPlanned loads config, resolves hostnames, and plans generation,
// printing skip notices as it goes. It also returns the stack-wide generate
// options (control host, tunnel protocol) so callers that regenerate
// artifacts route the web panel and keep the tunnel transport override.
func loadPlanned(cmd *cobra.Command, flags *rootFlags) ([]generate.App, generate.Opts, error) {
	cfg, resolved, skipped, err := loadResolved(flags)
	if err != nil {
		return nil, generate.Opts{}, err
	}
	opts := generate.Opts{ControlHost: cfg.ControlHost, TunnelProtocol: cfg.Tunnel.Protocol}
	for _, app := range skipped {
		cmd.Printf("skipped: %s (%s)\n", app.Name, app.Reason)
	}
	if len(resolved) == 0 {
		return nil, opts, nil
	}
	apps, err := generate.Plan(cfg, resolved)
	return apps, opts, err
}

// newRunner builds the real-shell compose runner against the standard
// build directory.
func newRunner() (*runner.Runner, error) {
	dir, err := buildDir()
	if err != nil {
		return nil, err
	}
	return runner.New(dir), nil
}

// newUpCmd is the one-liner the tool exists for: regenerate artifacts,
// start shared infrastructure, then each app with a staggered pause.
// Boot-on-login and crash recovery come from Docker's restart policy,
// not a roost daemon.
func newUpCmd(flags *rootFlags) *cobra.Command {
	var profiles []string
	var reseed bool
	var noSeed bool
	cmd := &cobra.Command{
		Use:   "up",
		Short: "Generate artifacts and start every app, routed and live",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			apps, opts, err := loadPlanned(cmd, flags)
			if err != nil {
				return err
			}
			if len(apps) == 0 {
				cmd.Println("nothing to run: no app resolves to a hostname")
				return nil
			}
			dir, err := buildDir()
			if err != nil {
				return err
			}
			_, _, skipped, err := loadResolved(flags)
			if err != nil {
				return err
			}
			if err := refuseDroppingLiveApps(dir, skipped); err != nil {
				return err
			}
			if _, err := generate.Generate(dir, apps, opts); err != nil {
				return err
			}
			r := runner.New(dir)
			// Carry the disk-constrained batch-prune knob (config
			// `build_batch`) into the runner; a silent reload, no reprint.
			if cfg, _, _, cerr := loadResolved(flags); cerr == nil {
				r.BuildBatch = cfg.BuildBatch
			}
			cmd.Println("starting stack (first runs build images and can take several minutes)...")
			if err := r.Up(apps, profiles); err != nil {
				return err
			}
			for _, app := range apps {
				if !runner.AppSelected(app, profiles) {
					continue
				}
				if app.FQDN == "" {
					cmd.Printf("up: %s → worker\n", app.Name)
				} else {
					cmd.Printf("up: %s → https://%s\n", app.Name, app.FQDN)
				}
			}
			if err := prepareApps(cmd, r, apps, profiles, reseed, noSeed); err != nil {
				return err
			}
			if _, err := os.Stat(filepath.Join(dir, ".env")); err != nil {
				cmd.Println("note: no tunnel connector token found — run `roost tunnel setup` to create the tunnel and DNS records")
			}
			return nil
		},
	}
	cmd.Flags().StringSliceVar(&profiles, "profile", nil, "only start apps in these profiles (unprofiled apps always start)")
	cmd.Flags().BoolVar(&reseed, "reseed", false, "re-run seeds for apps already seeded (default: seed each app once)")
	cmd.Flags().BoolVar(&noSeed, "no-seed", false, "skip all seeding this run (migrations still run); useful for a clean start without demo data")
	cmd.MarkFlagsMutuallyExclusive("reseed", "no-seed")
	return cmd
}

// seedDecision returns the predicate prepareApps uses to decide whether an app
// should be seeded. --no-seed suppresses seeding entirely (it wins over
// --reseed, which the CLI also rejects as mutually exclusive); --reseed forces
// a re-seed; otherwise an app is seeded only if state has no record of it.
func seedDecision(noSeed, reseed bool, st *state.State) func(string) bool {
	if noSeed {
		return func(string) bool { return false }
	}
	return func(name string) bool { return reseed || !st.HasSeeded(name) }
}

// mysqlVolumeRecreatedNotice is the line printed when roost detects the MySQL
// data volume was recreated (Clean/Purge, volume rm, fresh machine) and clears
// its seeded set. Under --no-seed no re-seed follows, so the message must not
// promise one.
func mysqlVolumeRecreatedNotice(noSeed bool) string {
	if noSeed {
		return "mysql data volume was recreated — seeding skipped (--no-seed)"
	}
	return "mysql data volume was recreated — re-seeding all apps"
}

// prepareApps runs each app's idempotent DB setup and, for seed-enabled
// apps, its seed command — once per app unless --reseed is passed. Seeded
// apps are recorded in state.json so later ups skip them. A missing state
// file is fine (first run); seeding failures are surfaced but do not tear
// down the already-running stack.
func prepareApps(cmd *cobra.Command, r *runner.Runner, apps []generate.App, profiles []string, reseed, noSeed bool) error {
	needsPrepare := false
	for _, app := range apps {
		if app.SetupCommand != "" || app.SeedCommand != "" {
			needsPrepare = true
			break
		}
	}
	if !needsPrepare {
		return nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	statePath := state.Path(home)
	st, err := state.Load(statePath)
	if err != nil {
		return err
	}

	// If the MySQL data volume was recreated since we last seeded (a Docker
	// Desktop Clean/Purge, `docker volume rm`, or a fresh machine), the
	// recorded "seeded" set points at a database that no longer exists.
	// Detect the drift and clear the set so every app re-seeds against the
	// now-empty volume. An unknown identity (docker could not report it) is
	// left alone rather than risking a spurious wipe.
	if vid, verr := r.MysqlVolumeID(); verr == nil && vid != "" {
		if st.SyncMysqlVolume(vid) {
			cmd.Println(mysqlVolumeRecreatedNotice(noSeed))
		}
		if err := st.Save(statePath); err != nil {
			return err
		}
	}

	shouldSeed := seedDecision(noSeed, reseed, st)
	onSeeded := func(name string) error {
		cmd.Printf("seeded: %s\n", name)
		st.MarkSeeded(name)
		return st.Save(statePath)
	}
	cmd.Println("preparing databases (migrate + seed)...")
	return r.Prepare(apps, profiles, shouldSeed, onSeeded)
}

// newDownCmd stops and removes the whole stack. By default DNS and the
// tunnel stay for the next up; --remove-dns also deletes the DNS records
// roost created (from state.json).
func newDownCmd(flags *rootFlags) *cobra.Command {
	var removeDNS bool
	cmd := &cobra.Command{
		Use:   "down",
		Short: "Stop and remove the whole roost stack",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, err := newRunner()
			if err != nil {
				return err
			}
			if err := r.Down(); err != nil {
				return err
			}
			if !removeDNS {
				return nil
			}
			client, st, statePath, err := loadRemoteState()
			if err != nil {
				return err
			}
			before := len(st.Records)
			tErr := tunnel.Teardown(client, st, false)
			if err := st.Save(statePath); err != nil {
				return err
			}
			cmd.Printf("removed %d DNS record(s)\n", before-len(st.Records))
			return tErr
		},
	}
	cmd.Flags().BoolVar(&removeDNS, "remove-dns", false, "also delete the DNS records roost created (recorded in state.json)")
	return cmd
}

// newStatusCmd reports per-app container state, health, memory used
// against the cap, and the public URL.
func newStatusCmd(flags *rootFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Per-app state, health, memory, and public URL",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			apps, _, err := loadPlanned(cmd, flags)
			if err != nil {
				return err
			}
			if len(apps) == 0 {
				cmd.Println("no apps to report")
				return nil
			}
			r, err := newRunner()
			if err != nil {
				return err
			}
			statuses, err := r.Status(apps)
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 2, 4, 2, ' ', 0)
			fmt.Fprintln(w, "APP\tSTATE\tHEALTH\tMEMORY\tURL")
			for _, s := range statuses {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", s.Name, s.State, s.Health, s.Memory, s.URL)
			}
			if err := w.Flush(); err != nil {
				return err
			}
			// Advisory edge line: separates "the tunnel is reconnecting after
			// a wake" from "an app is down" so users don't chase a 502 that
			// resolves itself in seconds.
			switch r.TunnelStatus() {
			case runner.TunnelReconnecting:
				cmd.Println("\nedge: reconnecting — cloudflared is re-establishing after a wake; apps may 502 for ~5-10s (not an app fault)")
			case runner.TunnelDown:
				cmd.Println("\nedge: cloudflared is not running — run `roost up`")
			case runner.TunnelConnected:
				cmd.Println("\nedge: connected")
			}
			return nil
		},
	}
}

// newLogsCmd streams container logs, optionally following. With an app it
// tails that one; with no app it multiplexes every app's logs.
func newLogsCmd(flags *rootFlags) *cobra.Command {
	var follow bool
	cmd := &cobra.Command{
		Use:   "logs [app]",
		Short: "Show container logs (all apps if none named)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := newRunner()
			if err != nil {
				return err
			}
			app := ""
			if len(args) == 1 {
				app = args[0]
			}
			return r.Logs(app, follow)
		},
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "follow log output")
	return cmd
}

// newStartCmd builds (if needed) and starts a single app's container,
// for bringing one app up without touching the rest of the stack. It then
// runs that app's database setup and once-only seed, the same step
// `roost up` runs, so a freshly added app comes up migrated.
func newStartCmd(flags *rootFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "start <app>",
		Short: "Build and start one app's container, then run its DB setup",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			apps, _, err := loadPlanned(cmd, flags)
			if err != nil {
				return err
			}
			r, err := newRunner()
			if err != nil {
				return err
			}
			prepare := func(selected []generate.App) error {
				// No profiles: naming the app is an explicit selection, so its
				// profile must not filter it out of the prepare step.
				return prepareApps(cmd, r, selected, nil, false, false)
			}
			if err := startApp(r, apps, args[0], prepare); err != nil {
				return err
			}
			cmd.Printf("started %s\n", args[0])
			return nil
		},
	}
}

// startApp starts one app's container, then hands that app alone to prepare
// when it has database work (a setup command or a seed). Prepare only runs
// after a successful start, because setup executes inside the container. An
// app missing from the plan is still started, leaving any compose error to
// Start, as before this step existed.
func startApp(r appStarter, apps []generate.App, name string, prepare func([]generate.App) error) error {
	if err := r.Start(name); err != nil {
		return err
	}
	for _, app := range apps {
		if app.Name != name {
			continue
		}
		if app.SetupCommand == "" && app.SeedCommand == "" {
			return nil
		}
		if err := prepare([]generate.App{app}); err != nil {
			return fmt.Errorf("%s started, but %w", name, err)
		}
		return nil
	}
	return nil
}

// newStopCmd stops a single app's container, leaving it in place to
// start again quickly.
func newStopCmd(flags *rootFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "stop <app>",
		Short: "Stop one app's container (without removing it)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := newRunner()
			if err != nil {
				return err
			}
			if err := r.Stop(args[0]); err != nil {
				return err
			}
			cmd.Printf("stopped %s\n", args[0])
			return nil
		},
	}
}

// newRestartCmd restarts a single app's container.
func newRestartCmd(flags *rootFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "restart <app>",
		Short: "Restart one app's container",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := newRunner()
			if err != nil {
				return err
			}
			return r.Restart(args[0])
		},
	}
}
