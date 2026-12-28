package generate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/cdrrazan/roost/internal/config"
)

// sampleApps is a spread that exercises every generator path: a Rails
// app on MySQL with overrides, a Django app on Postgres, a plain
// static site, and a Node app that ships its own Dockerfile.
func sampleApps() []App {
	return []App{
		{
			Name:           "blog",
			FQDN:           "blog.demo.example.com",
			Path:           "/apps/blog",
			Framework:      "rails",
			Port:           3000,
			StartCommand:   "bundle exec puma -b tcp://0.0.0.0:3000",
			Database:       "mysql",
			Memory:         "768m",
			Profile:        "extras",
			Env:            map[string]string{"SOME_KEY": "value"},
			RuntimeVersion: "3.2.2",
		},
		{
			Name:         "crm",
			FQDN:         "crm.other.org",
			Path:         "/apps/crm",
			Framework:    "django",
			Port:         8000,
			StartCommand: "gunicorn -b 0.0.0.0:8000",
			Database:     "postgres",
			Memory:       "512m",
		},
		{
			Name:      "site",
			FQDN:      "site.demo.example.com",
			Path:      "/apps/site",
			Framework: "static",
			Port:      80,
			Memory:    "512m",
		},
		{
			Name:             "api",
			FQDN:             "api.demo.example.com",
			Path:             "/apps/api",
			Framework:        "node",
			Port:             3000,
			StartCommand:     "npm run start",
			Memory:           "512m",
			HasOwnDockerfile: true,
		},
	}
}

func TestPlanRemoteDisablesSourceMount(t *testing.T) {
	fixtures, err := filepath.Abs(filepath.Join("..", "detect", "testdata"))
	if err != nil {
		t.Fatal(err)
	}
	// Rails normally bind-mounts its source; remote mode must not.
	resolved := []config.ResolvedApp{{
		App: config.App{Path: filepath.Join(fixtures, "rails-app")}, Name: "blog", FQDN: "blog.example.com",
	}}
	apps, err := Plan(&config.Config{Remote: "ssh://ubuntu@box"}, resolved)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if !apps[0].NoSourceMount {
		t.Error("remote mode should set NoSourceMount on a rails app")
	}
	out, err := RenderCompose("/build", apps, Opts{})
	if err != nil {
		t.Fatalf("RenderCompose: %v", err)
	}
	if strings.Contains(string(out), ":/app:ro") {
		t.Errorf("remote compose must not bind-mount source:\n%s", out)
	}
}

func TestPlanAPIOnlyRailsSkipsAssetPrecompile(t *testing.T) {
	fixtures, err := filepath.Abs(filepath.Join("..", "detect", "testdata"))
	if err != nil {
		t.Fatal(err)
	}
	resolved := []config.ResolvedApp{
		{App: config.App{Path: filepath.Join(fixtures, "rails-api-app")}, Name: "api", FQDN: "api.example.com"},
		{App: config.App{Path: filepath.Join(fixtures, "rails-app")}, Name: "blog", FQDN: "blog.example.com"},
	}
	apps, err := Plan(&config.Config{}, resolved)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if !apps[0].NoAssets || apps[1].NoAssets {
		t.Fatalf("NoAssets = %v (api), %v (blog); want true, false", apps[0].NoAssets, apps[1].NoAssets)
	}

	api, err := RenderDockerfile(apps[0])
	if err != nil {
		t.Fatalf("RenderDockerfile(api): %v", err)
	}
	if strings.Contains(string(api), "assets:precompile") {
		t.Errorf("API-only Rails Dockerfile must not precompile assets:\n%s", api)
	}
	blog, err := RenderDockerfile(apps[1])
	if err != nil {
		t.Fatalf("RenderDockerfile(blog): %v", err)
	}
	if !strings.Contains(string(blog), "assets:precompile") {
		t.Errorf("full-stack Rails Dockerfile should still precompile assets:\n%s", blog)
	}
}

func TestRenderDockerfilePostgresRubyAppsGetPsql(t *testing.T) {
	// Rails loads db/structure.sql with psql (db:prepare, and db:migrate on an
	// empty database), so a postgres app's runtime image must ship it.
	runtimeStage := func(t *testing.T, app App) string {
		t.Helper()
		out, err := RenderDockerfile(app)
		if err != nil {
			t.Fatalf("RenderDockerfile: %v", err)
		}
		s := string(out)
		return s[strings.LastIndex(s, "FROM "):]
	}
	pg := App{Name: "api", Framework: "rails", Port: 3000, StartCommand: "bundle exec puma", Database: "postgres"}
	if got := runtimeStage(t, pg); !strings.Contains(got, "postgresql-client") {
		t.Errorf("postgres rails runtime stage missing postgresql-client:\n%s", got)
	}
	sinatra := App{Name: "svc", Framework: "sinatra", Port: 4567, StartCommand: "bundle exec rackup", Database: "postgres"}
	if got := runtimeStage(t, sinatra); !strings.Contains(got, "postgresql-client") {
		t.Errorf("postgres sinatra runtime stage missing postgresql-client:\n%s", got)
	}
	mysql := App{Name: "blog", Framework: "rails", Port: 3000, StartCommand: "bundle exec puma", Database: "mysql"}
	if got := runtimeStage(t, mysql); strings.Contains(got, "postgresql-client") {
		t.Errorf("mysql rails runtime stage should not install postgresql-client:\n%s", got)
	}
}

func TestHealthCommand(t *testing.T) {
	cases := []struct{ fw, want string }{
		{"rails", "ruby -rsocket"}, {"sinatra", "ruby -rsocket"},
		{"node", "require(\"net\")"}, {"next", "require(\"net\")"},
		{"django", "socket"}, {"flask", "socket"},
		{"laravel", "fsockopen"}, {"static", "wget"},
	}
	for _, c := range cases {
		got := healthCommand(c.fw, 3000)
		if got == "" || !strings.Contains(got, c.want) || !strings.Contains(got, "3000") {
			t.Errorf("healthCommand(%q,3000) = %q, want it to contain %q and the port", c.fw, got, c.want)
		}
	}
	if got := healthCommand("mystery", 3000); got != "" {
		t.Errorf("unknown framework should have no healthcheck, got %q", got)
	}
}

func TestRenderComposeHealthcheck(t *testing.T) {
	apps := []App{
		{Name: "web", FQDN: "web.example.com", Path: "/apps/web", Framework: "rails", Port: 3000, Memory: "512m", HealthCheck: `ruby -rsocket -e 'TCPSocket.new("127.0.0.1",3000).close'`},
		{Name: "worker", Path: "/apps/web", Framework: "rails", Memory: "512m", Worker: true, Command: "bundle exec sidekiq"},
	}
	out, err := RenderCompose("/build", apps, Opts{})
	if err != nil {
		t.Fatalf("RenderCompose: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatalf("not valid YAML: %v\n%s", err, out)
	}
	services := doc["services"].(map[string]any)
	web := services["web"].(map[string]any)
	if _, ok := web["healthcheck"]; !ok {
		t.Errorf("web service missing healthcheck:\n%s", out)
	}
	worker := services["worker"].(map[string]any)
	if _, ok := worker["healthcheck"]; ok {
		t.Errorf("worker must have no healthcheck (no HTTP port):\n%s", out)
	}
}

func TestRenderCompose(t *testing.T) {
	out, err := RenderCompose("/home/u/.roost/build", sampleApps(), Opts{})
	if err != nil {
		t.Fatalf("RenderCompose: %v", err)
	}
	s := string(out)

	// Must be valid YAML.
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatalf("compose.yml is not valid YAML: %v\n%s", err, s)
	}

	t.Run("project name pinned to roost", func(t *testing.T) {
		if doc["name"] != "roost" {
			t.Errorf("name = %v, want roost", doc["name"])
		}
	})

	services, _ := doc["services"].(map[string]any)
	if services == nil {
		t.Fatalf("no services map in compose.yml:\n%s", s)
	}

	t.Run("one service per app plus shared services", func(t *testing.T) {
		for _, name := range []string{"blog", "crm", "site", "api", "caddy", "cloudflared", "mysql", "postgres"} {
			if _, ok := services[name]; !ok {
				t.Errorf("service %q missing", name)
			}
		}
	})

	t.Run("no service ever publishes ports", func(t *testing.T) {
		for name, raw := range services {
			svc, _ := raw.(map[string]any)
			if _, has := svc["ports"]; has {
				t.Errorf("service %q publishes ports; nothing may", name)
			}
		}
	})

	t.Run("restart unless-stopped everywhere", func(t *testing.T) {
		for name, raw := range services {
			svc, _ := raw.(map[string]any)
			if svc["restart"] != "unless-stopped" {
				t.Errorf("service %q restart = %v, want unless-stopped", name, svc["restart"])
			}
		}
	})

	t.Run("mem_limit on every app", func(t *testing.T) {
		if !strings.Contains(s, "mem_limit: 768m") {
			t.Error("missing mem_limit: 768m for blog")
		}
		if !strings.Contains(s, "mem_limit: 512m") {
			t.Error("missing mem_limit: 512m")
		}
	})

	t.Run("profiles preserved", func(t *testing.T) {
		blog, _ := services["blog"].(map[string]any)
		profiles, _ := blog["profiles"].([]any)
		if len(profiles) != 1 || profiles[0] != "extras" {
			t.Errorf("blog profiles = %v, want [extras]", profiles)
		}
		crm, _ := services["crm"].(map[string]any)
		if _, has := crm["profiles"]; has {
			t.Errorf("crm should have no profiles key")
		}
	})

	t.Run("rails tuning env", func(t *testing.T) {
		for _, want := range []string{"RAILS_ASSUME_SSL", "WEB_CONCURRENCY", "RAILS_MAX_THREADS"} {
			if !strings.Contains(s, want) {
				t.Errorf("compose missing %s for the rails app", want)
			}
		}
	})

	t.Run("user env preserved", func(t *testing.T) {
		if !strings.Contains(s, "SOME_KEY") {
			t.Error("compose missing user env SOME_KEY")
		}
	})

	t.Run("source mounted read-only", func(t *testing.T) {
		if !strings.Contains(s, "/apps/blog:/app:ro") {
			t.Error("blog source not bind-mounted read-only")
		}
	})

	t.Run("db init scripts mounted", func(t *testing.T) {
		if !strings.Contains(s, "mysql-init.sql") {
			t.Error("mysql init script not mounted")
		}
		if !strings.Contains(s, "postgres-init.sql") {
			t.Error("postgres init script not mounted")
		}
	})

	t.Run("explains why db ports stay private", func(t *testing.T) {
		if !strings.Contains(s, "never published") {
			t.Error("compose should carry the comment explaining unpublished database ports")
		}
	})

	t.Run("own dockerfile respected", func(t *testing.T) {
		api, _ := services["api"].(map[string]any)
		build, _ := api["build"].(map[string]any)
		df, _ := build["dockerfile"].(string)
		if strings.Contains(df, ".roost/build") {
			t.Errorf("api dockerfile = %q, want the app's own Dockerfile, not a generated one", df)
		}
	})
}

func TestPlanSeedAndSetupCommands(t *testing.T) {
	cfg := &config.Config{}
	resolved := []config.ResolvedApp{
		// Rails app, seed: true → framework-default seed + db setup.
		{App: config.App{Framework: "rails", Database: "mysql", Seed: config.SeedSpec{Enabled: true}}, Name: "blog", FQDN: "blog.example.com"},
		// Rails app, explicit command wins over the default.
		{App: config.App{Framework: "rails", Database: "mysql", Seed: config.SeedSpec{Enabled: true, Command: "bin/rails custom:seed"}}, Name: "shop", FQDN: "shop.example.com"},
		// Rails app with no seed directive: setup only, no seed.
		{App: config.App{Framework: "rails", Database: "mysql"}, Name: "wiki", FQDN: "wiki.example.com"},
		// Static app: no db setup, no seed.
		{App: config.App{Framework: "static"}, Name: "site", FQDN: "site.example.com"},
	}
	apps, err := Plan(cfg, resolved)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	by := map[string]App{}
	for _, a := range apps {
		by[a.Name] = a
	}

	if by["blog"].SeedCommand != "bin/rails db:seed" {
		t.Errorf("blog SeedCommand = %q, want the rails default", by["blog"].SeedCommand)
	}
	if by["blog"].SetupCommand == "" {
		t.Error("blog should have a db setup command")
	}
	if by["shop"].SeedCommand != "bin/rails custom:seed" {
		t.Errorf("shop SeedCommand = %q, want the explicit command", by["shop"].SeedCommand)
	}
	if by["wiki"].SeedCommand != "" {
		t.Errorf("wiki SeedCommand = %q, want empty (no seed directive)", by["wiki"].SeedCommand)
	}
	if by["wiki"].SetupCommand == "" {
		t.Error("wiki (rails+db) should still get a setup command")
	}
	if by["site"].SetupCommand != "" || by["site"].SeedCommand != "" {
		t.Errorf("static site should have no setup/seed commands, got setup=%q seed=%q", by["site"].SetupCommand, by["site"].SeedCommand)
	}
}

func TestPlanMigrateOptOutAndOverride(t *testing.T) {
	cfg := &config.Config{}
	resolved := []config.ResolvedApp{
		// migrate: false → app self-migrates at boot; roost runs no setup.
		{App: config.App{Framework: "rails", Database: "mysql", Migrate: config.MigrateSpec{Set: true, Enabled: false}}, Name: "self", FQDN: "self.example.com"},
		// migrate: "<cmd>" → explicit setup command wins over db:prepare.
		{App: config.App{Framework: "rails", Database: "mysql", Migrate: config.MigrateSpec{Set: true, Enabled: true, Command: "bin/rails db:migrate"}}, Name: "custom", FQDN: "custom.example.com"},
		// migrate: true → framework default (db:prepare), same as absent.
		{App: config.App{Framework: "rails", Database: "mysql", Migrate: config.MigrateSpec{Set: true, Enabled: true}}, Name: "explicit", FQDN: "explicit.example.com"},
		// absent → framework default.
		{App: config.App{Framework: "rails", Database: "mysql"}, Name: "default", FQDN: "default.example.com"},
		// Opting out must not disable seeding — the app still gets its seed
		// command; only the redundant setup step is skipped.
		{App: config.App{Framework: "rails", Database: "mysql", Migrate: config.MigrateSpec{Set: true, Enabled: false}, Seed: config.SeedSpec{Enabled: true}}, Name: "seedonly", FQDN: "seedonly.example.com"},
	}
	apps, err := Plan(cfg, resolved)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	by := map[string]App{}
	for _, a := range apps {
		by[a.Name] = a
	}

	if by["self"].SetupCommand != "" {
		t.Errorf("migrate: false must skip the setup command, got %q", by["self"].SetupCommand)
	}
	if by["custom"].SetupCommand != "bin/rails db:migrate" {
		t.Errorf("custom migrate command = %q, want the override", by["custom"].SetupCommand)
	}
	if by["explicit"].SetupCommand != "bin/rails db:prepare" {
		t.Errorf("migrate: true = %q, want the rails default db:prepare", by["explicit"].SetupCommand)
	}
	if by["default"].SetupCommand != "bin/rails db:prepare" {
		t.Errorf("absent migrate = %q, want the rails default db:prepare", by["default"].SetupCommand)
	}
	if by["seedonly"].SetupCommand != "" {
		t.Errorf("seedonly setup = %q, want empty (opted out)", by["seedonly"].SetupCommand)
	}
	if by["seedonly"].SeedCommand != "bin/rails db:seed" {
		t.Errorf("seedonly seed = %q, want the seed still to run", by["seedonly"].SeedCommand)
	}
}

func TestPlanSeedTrueNeedsDefaultOrError(t *testing.T) {
	cfg := &config.Config{}
	// A static app cannot infer a seed command; seed: true must error.
	resolved := []config.ResolvedApp{
		{App: config.App{Framework: "static", Seed: config.SeedSpec{Enabled: true}}, Name: "site", FQDN: "site.example.com"},
	}
	if _, err := Plan(cfg, resolved); err == nil {
		t.Fatal("expected an error: seed: true with no framework default and no command")
	}
}

func TestRenderComposeInjectsSeedEnv(t *testing.T) {
	// ~/.roost/seed.env holds the shared demo super-admin credentials so
	// every app seeds the same login. RenderCompose reads it relative to
	// the build dir's parent and injects the pairs into each app's env.
	home := t.TempDir()
	buildDir := filepath.Join(home, "build")
	seed := "# demo super-admin, shared across apps\n" +
		"SEED_EMAIL=rajan@rsynk.com\n" +
		"SEED_PASSWORD=s3cr3t-shared\n"
	if err := os.WriteFile(filepath.Join(home, "seed.env"), []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}

	apps := []App{
		{Name: "blog", FQDN: "blog.example.com", Path: "/apps/blog", Framework: "rails", Port: 3000, StartCommand: "puma", Database: "mysql", Memory: "512m"},
		// A per-app override must still win over the shared default.
		{Name: "crm", FQDN: "crm.example.com", Path: "/apps/crm", Framework: "django", Port: 8000, StartCommand: "gunicorn", Memory: "512m", Env: map[string]string{"SEED_PASSWORD": "crm-only"}},
		// Static apps carry no env at all; nothing to seed.
		{Name: "site", FQDN: "site.example.com", Path: "/apps/site", Framework: "static", Port: 80, Memory: "512m"},
	}
	out, err := RenderCompose(buildDir, apps, Opts{})
	if err != nil {
		t.Fatalf("RenderCompose: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatalf("compose.yml is not valid YAML: %v\n%s", err, out)
	}
	services, _ := doc["services"].(map[string]any)
	env := func(name string) map[string]any {
		svc, _ := services[name].(map[string]any)
		e, _ := svc["environment"].(map[string]any)
		return e
	}

	if got := env("blog")["SEED_EMAIL"]; got != "rajan@rsynk.com" {
		t.Errorf("blog SEED_EMAIL = %v, want rajan@rsynk.com", got)
	}
	if got := env("blog")["SEED_PASSWORD"]; got != "s3cr3t-shared" {
		t.Errorf("blog SEED_PASSWORD = %v, want s3cr3t-shared", got)
	}
	if got := env("crm")["SEED_EMAIL"]; got != "rajan@rsynk.com" {
		t.Errorf("crm SEED_EMAIL = %v, want the shared value", got)
	}
	if got := env("crm")["SEED_PASSWORD"]; got != "crm-only" {
		t.Errorf("crm SEED_PASSWORD = %v, want the per-app override crm-only", got)
	}
	if e := env("site"); len(e) != 0 {
		t.Errorf("static app should carry no environment, got %v", e)
	}
}

func TestRenderComposeNoSeedFileIsClean(t *testing.T) {
	// Missing ~/.roost/seed.env is not an error and injects nothing.
	home := t.TempDir()
	apps := []App{{Name: "blog", FQDN: "blog.example.com", Path: "/apps/blog", Framework: "rails", Port: 3000, StartCommand: "puma", Memory: "512m"}}
	out, err := RenderCompose(filepath.Join(home, "build"), apps, Opts{})
	if err != nil {
		t.Fatalf("RenderCompose: %v", err)
	}
	if strings.Contains(string(out), "SEED_") {
		t.Errorf("no seed.env present, yet SEED_ vars appeared:\n%s", out)
	}
}

func TestRenderComposeNoMountForCompiledApps(t *testing.T) {
	apps := []App{
		{Name: "web", FQDN: "web.example.com", Path: "/apps/web", Framework: "next", Port: 3000, StartCommand: "npm run start", Memory: "512m"},
		{Name: "svc", FQDN: "svc.example.com", Path: "/apps/svc", Framework: "node", Port: 3000, StartCommand: "npm run start", Memory: "512m"},
		{Name: "blog", FQDN: "blog.example.com", Path: "/apps/blog", Framework: "rails", Port: 3000, StartCommand: "puma", Memory: "512m"},
	}
	out, err := RenderCompose("/b", apps, Opts{})
	if err != nil {
		t.Fatalf("RenderCompose: %v", err)
	}
	s := string(out)
	// Compiled/bundled apps build into the image; mounting host source over
	// /app would shadow the built .next / node_modules and break startup.
	if strings.Contains(s, "/apps/web:/app:ro") {
		t.Errorf("next app source must not be bind-mounted:\n%s", s)
	}
	if strings.Contains(s, "/apps/svc:/app:ro") {
		t.Errorf("node app source must not be bind-mounted:\n%s", s)
	}
	// Interpreted frameworks stay mounted so restart picks up edits.
	if !strings.Contains(s, "/apps/blog:/app:ro") {
		t.Errorf("rails app source should be bind-mounted:\n%s", s)
	}
}

func TestRenderComposeOwnDockerfileSkipsSourceMount(t *testing.T) {
	// An own-Dockerfile app builds everything into its image and defines
	// its own filesystem layout — roost must never bind-mount host source
	// over /app, even for an interpreted framework like django. The near-
	// empty wrapper dir would otherwise shadow /app in the image.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	apps, err := Plan(&config.Config{}, []config.ResolvedApp{{
		App:  config.App{Path: dir, Framework: "django", Domain: "docs.example.com"},
		Name: "paperless", FQDN: "docs.example.com",
	}})
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	out, err := RenderCompose("/b", apps, Opts{})
	if err != nil {
		t.Fatalf("RenderCompose: %v", err)
	}
	if strings.Contains(string(out), ":/app:ro") {
		t.Errorf("own-Dockerfile app must not get a source mount:\n%s", out)
	}
}

func TestRenderComposePersistentVolumes(t *testing.T) {
	// A stateful app (e.g. paperless) declares persistent mounts via
	// config volumes:. A named source (no slash) becomes a namespaced
	// named volume, declared at the top level and prefixed with the app
	// name so two apps' "data" volumes never collide. A path source
	// (starts with /, ~ or .) is a host bind mount, passed through
	// verbatim and never declared.
	apps := []App{{
		Name: "paperless", FQDN: "docs.example.com", Path: "/apps/paperless",
		Framework: "django", Port: 8000, StartCommand: "gunicorn", Memory: "1g",
		Volumes: []string{
			"data:/usr/src/paperless/data",
			"media:/usr/src/paperless/media",
			"/srv/consume:/usr/src/paperless/consume",
		},
	}}
	out, err := RenderCompose("/b", apps, Opts{})
	if err != nil {
		t.Fatalf("RenderCompose: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatalf("compose.yml is not valid YAML: %v\n%s", err, out)
	}
	services, _ := doc["services"].(map[string]any)
	svc, _ := services["paperless"].(map[string]any)
	vols, _ := svc["volumes"].([]any)
	got := make(map[string]bool)
	for _, v := range vols {
		got[v.(string)] = true
	}
	// Named sources are namespaced with the app name.
	if !got["paperless-data:/usr/src/paperless/data"] {
		t.Errorf("named volume not namespaced/mounted:\n%v", vols)
	}
	if !got["paperless-media:/usr/src/paperless/media"] {
		t.Errorf("named volume not namespaced/mounted:\n%v", vols)
	}
	// Host bind mounts pass through untouched.
	if !got["/srv/consume:/usr/src/paperless/consume"] {
		t.Errorf("host bind mount not passed through:\n%v", vols)
	}
	// Named volumes are declared at the top level; bind mounts are not.
	topVols, _ := doc["volumes"].(map[string]any)
	if _, has := topVols["paperless-data"]; !has {
		t.Errorf("named volume paperless-data not declared at top level:\n%v", topVols)
	}
	if _, has := topVols["paperless-media"]; !has {
		t.Errorf("named volume paperless-media not declared at top level:\n%v", topVols)
	}
	if _, has := topVols["consume"]; has {
		t.Errorf("host bind mount must not be declared as a named volume:\n%v", topVols)
	}
}

func TestRenderComposeVolumesCoexistWithSourceMount(t *testing.T) {
	// An interpreted app keeps its :ro source mount AND gets its
	// persistent volumes — both under the one service volumes: key.
	apps := []App{{
		Name: "blog", FQDN: "blog.example.com", Path: "/apps/blog",
		Framework: "rails", Port: 3000, StartCommand: "puma", Memory: "512m",
		Volumes: []string{"uploads:/rails/storage"},
	}}
	out, err := RenderCompose("/b", apps, Opts{})
	if err != nil {
		t.Fatalf("RenderCompose: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "/apps/blog:/app:ro") {
		t.Errorf("source mount lost when volumes present:\n%s", s)
	}
	if !strings.Contains(s, "blog-uploads:/rails/storage") {
		t.Errorf("persistent volume missing alongside source mount:\n%s", s)
	}
}

func TestRenderErrorPage(t *testing.T) {
	out, err := RenderErrorPage()
	if err != nil {
		t.Fatalf("RenderErrorPage: %v", err)
	}
	s := string(out)
	if !strings.HasPrefix(s, "<!doctype html>") {
		t.Errorf("error page is not HTML:\n%s", s[:min(120, len(s))])
	}
	// No externally *loaded* assets — the page must render standalone (it is
	// also embedded into the edge Worker where the origin is unreachable).
	// Plain <a href> links are fine: they navigate on click, they aren't
	// fetched to render the page.
	for _, bad := range []string{"src=", "<link", "@import", "url(http", "//cdn", "fonts.googleapis"} {
		if strings.Contains(s, bad) {
			t.Errorf("error page loads an external asset (%q); must be self-contained:\n%s", bad, s)
		}
	}
	// The only outbound references are the credit/repo links.
	if !strings.Contains(s, "github.com/cdrrazan/roost") {
		t.Errorf("error page missing the roost repo link:\n%s", s)
	}
}

func TestRenderCaddyfileServesMaintenancePage(t *testing.T) {
	apps := []App{{Name: "blog", FQDN: "blog.example.com", Port: 3000}}
	out, err := RenderCaddyfile(apps, "")
	if err != nil {
		t.Fatalf("RenderCaddyfile: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "handle_errors") {
		t.Errorf("Caddyfile has no handle_errors block:\n%s", s)
	}
	if !strings.Contains(s, "import roost_maintenance") {
		t.Errorf("app site does not import the maintenance snippet:\n%s", s)
	}
	if !strings.Contains(s, "/etc/caddy/error.html") && !strings.Contains(s, "rewrite * /error.html") {
		t.Errorf("maintenance snippet does not serve error.html:\n%s", s)
	}
}

func TestGenerateWritesErrorPage(t *testing.T) {
	dir := t.TempDir()
	apps := []App{{
		Name: "blog", FQDN: "blog.example.com", Path: "/apps/blog",
		Framework: "rails", Port: 3000, StartCommand: "puma", Memory: "512m",
	}}
	if _, err := Generate(dir, apps, Opts{}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "error.html")); err != nil {
		t.Errorf("error.html not generated: %v", err)
	}
	// compose must mount it into caddy.
	compose, err := os.ReadFile(filepath.Join(dir, "compose.yml"))
	if err != nil {
		t.Fatalf("read compose: %v", err)
	}
	if !strings.Contains(string(compose), "error.html:/etc/caddy/error.html:ro") {
		t.Errorf("compose does not mount error.html into caddy:\n%s", compose)
	}
}

func TestRenderComposeOmitsUnusedDatabases(t *testing.T) {
	apps := []App{{
		Name: "site", FQDN: "site.example.com", Path: "/apps/site",
		Framework: "static", Port: 80, Memory: "512m",
	}}
	out, err := RenderCompose("/b", apps, Opts{})
	if err != nil {
		t.Fatalf("RenderCompose: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	services, _ := doc["services"].(map[string]any)
	if _, has := services["mysql"]; has {
		t.Error("mysql service present with no mysql apps")
	}
	if _, has := services["postgres"]; has {
		t.Error("postgres service present with no postgres apps")
	}
}

func TestRenderCaddyfile(t *testing.T) {
	out, err := RenderCaddyfile(sampleApps(), "")
	if err != nil {
		t.Fatalf("RenderCaddyfile: %v", err)
	}
	s := string(out)

	if !strings.Contains(s, "auto_https off") {
		t.Error("Caddyfile must disable automatic HTTPS; Cloudflare terminates TLS")
	}
	for _, want := range []string{
		"http://blog.demo.example.com",
		"reverse_proxy blog:3000",
		"http://crm.other.org",
		"reverse_proxy crm:8000",
		"reverse_proxy site:80",
		"reverse_proxy api:3000",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("Caddyfile missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "tls ") {
		t.Error("Caddyfile must not configure TLS")
	}
	// Cloudflare terminates TLS at the edge, so the request reaches the app
	// over http internally. Without telling the app the public scheme is
	// https, Rails computes an http base_url and rejects the browser's https
	// Origin (CSRF InvalidAuthenticityToken → 422). Force it upstream.
	if !strings.Contains(s, "header_up X-Forwarded-Proto https") {
		t.Errorf("Caddyfile must set X-Forwarded-Proto https upstream:\n%s", s)
	}
}

func TestRenderMySQLInit(t *testing.T) {
	out, err := RenderMySQLInit(sampleApps())
	if err != nil {
		t.Fatalf("RenderMySQLInit: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "CREATE DATABASE IF NOT EXISTS `blog`") {
		t.Errorf("mysql-init.sql missing blog database:\n%s", s)
	}
	if strings.Contains(s, "crm") {
		t.Errorf("mysql-init.sql must not include the postgres app crm:\n%s", s)
	}
	// A per-app mysql user (matching the app name) so apps whose database.yml
	// connects as their own username — including Rails multi-database setups —
	// work, with a grant spanning the app's database family.
	if !strings.Contains(s, "CREATE USER IF NOT EXISTS 'blog'@'%'") {
		t.Errorf("mysql-init.sql missing per-app user for blog:\n%s", s)
	}
	if !strings.Contains(s, "GRANT ALL PRIVILEGES ON `blog%`.* TO 'blog'@'%'") {
		t.Errorf("mysql-init.sql missing per-app grant for blog:\n%s", s)
	}
}

func TestRenderPostgresInit(t *testing.T) {
	out, err := RenderPostgresInit(sampleApps())
	if err != nil {
		t.Fatalf("RenderPostgresInit: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, `CREATE ROLE crm LOGIN CREATEDB PASSWORD '`) {
		t.Errorf("postgres-init.sql missing per-app crm role:\n%s", s)
	}
	if !strings.Contains(s, `CREATE DATABASE "crm" OWNER crm`) {
		t.Errorf("postgres-init.sql: crm database should be owned by the crm role:\n%s", s)
	}
	if strings.Contains(s, "OWNER roost") {
		t.Errorf("postgres-init.sql must not fall back to the shared roost owner:\n%s", s)
	}
	if strings.Contains(s, "blog") {
		t.Errorf("postgres-init.sql must not include the mysql app blog:\n%s", s)
	}
}

func TestDBPasswordDeterministicAndDistinct(t *testing.T) {
	if first, again := dbPassword("crm"), dbPassword("crm"); first != again {
		t.Error("dbPassword must be stable for the same app across regenerations")
	}
	if dbPassword("crm") == dbPassword("shop") {
		t.Error("dbPassword must differ per app")
	}
	if dbPassword("crm") == "roost" {
		t.Error("dbPassword must not be the shared roost credential")
	}
}

func TestAppEnvPostgresUsesPerAppCreds(t *testing.T) {
	app := App{Name: "crm", Framework: "django", Port: 8000, Database: "postgres"}
	env := map[string]string{}
	for _, p := range appEnv(app, nil) {
		env[p.Key] = p.Value
	}
	got := env["DATABASE_URL"]
	want := "postgres://crm:" + dbPassword("crm") + "@postgres:5432/crm"
	if got != want {
		t.Errorf("DATABASE_URL = %q, want %q", got, want)
	}
	if strings.Contains(got, "roost:roost") {
		t.Errorf("DATABASE_URL still uses the shared roost credential: %q", got)
	}
}

func TestRenderDockerfile(t *testing.T) {
	apps := map[string]App{}
	for _, a := range sampleApps() {
		apps[a.Name] = a
	}

	t.Run("rails is multi-stage, versioned, non-root", func(t *testing.T) {
		out, err := RenderDockerfile(apps["blog"])
		if err != nil {
			t.Fatalf("RenderDockerfile: %v", err)
		}
		s := string(out)
		if got := strings.Count(s, "FROM "); got < 2 {
			t.Errorf("rails Dockerfile has %d FROM lines, want multi-stage (>= 2)", got)
		}
		for _, want := range []string{"ruby:3.2.2", "USER", "assets:precompile", "bundle exec puma -b tcp://0.0.0.0:3000"} {
			if !strings.Contains(s, want) {
				t.Errorf("rails Dockerfile missing %q:\n%s", want, s)
			}
		}
	})

	t.Run("static builds into a caddy image", func(t *testing.T) {
		out, err := RenderDockerfile(apps["site"])
		if err != nil {
			t.Fatalf("RenderDockerfile: %v", err)
		}
		if !strings.Contains(string(out), "FROM caddy") {
			t.Errorf("static Dockerfile should serve via caddy:\n%s", out)
		}
	})

	t.Run("node is multi-stage and non-root", func(t *testing.T) {
		out, err := RenderDockerfile(apps["api"])
		if err != nil {
			t.Fatalf("RenderDockerfile: %v", err)
		}
		s := string(out)
		if got := strings.Count(s, "FROM "); got < 2 {
			t.Errorf("node Dockerfile has %d FROM lines, want >= 2", got)
		}
		for _, want := range []string{"FROM node:", "USER", "npm run start"} {
			if !strings.Contains(s, want) {
				t.Errorf("node Dockerfile missing %q:\n%s", want, s)
			}
		}
	})

	t.Run("runtime tags default to the current matrix (ruby 3.4, node 24)", func(t *testing.T) {
		ruby := apps["blog"]
		ruby.RuntimeVersion = "" // no declared version -> fall back to the default
		rout, err := RenderDockerfile(ruby)
		if err != nil {
			t.Fatalf("RenderDockerfile ruby: %v", err)
		}
		if !strings.Contains(string(rout), "ruby:3.4-slim") {
			t.Errorf("default ruby tag: want ruby:3.4-slim in:\n%s", rout)
		}

		node := apps["api"]
		node.RuntimeVersion = ""
		nout, err := RenderDockerfile(node)
		if err != nil {
			t.Fatalf("RenderDockerfile node: %v", err)
		}
		if !strings.Contains(string(nout), "node:24-slim") {
			t.Errorf("default node tag: want node:24-slim in:\n%s", nout)
		}
	})

	t.Run("laravel builds via the php image with artisan serve", func(t *testing.T) {
		out, err := RenderDockerfile(App{
			Name: "shop", Framework: "laravel", Port: 8000,
			StartCommand: "php artisan serve --host=0.0.0.0 --port=8000",
		})
		if err != nil {
			t.Fatalf("RenderDockerfile: %v", err)
		}
		s := string(out)
		for _, want := range []string{"FROM composer", "FROM php:8.3-cli", "docker-php-ext-install", "php artisan serve"} {
			if !strings.Contains(s, want) {
				t.Errorf("laravel Dockerfile missing %q:\n%s", want, s)
			}
		}
	})

	t.Run("build_env is injected into the builder stage, sorted", func(t *testing.T) {
		app := apps["api"]
		app.BuildEnv = map[string]string{
			"SKIP_ENV_VALIDATION":     "1",
			"NEXT_TELEMETRY_DISABLED": "1",
		}
		out, err := RenderDockerfile(app)
		if err != nil {
			t.Fatalf("RenderDockerfile: %v", err)
		}
		s := string(out)
		if !strings.Contains(s, `ENV SKIP_ENV_VALIDATION="1"`) {
			t.Errorf("node Dockerfile missing build_env ENV line:\n%s", s)
		}
		// Deterministic (sorted) order: NEXT_* before SKIP_*.
		if strings.Index(s, "NEXT_TELEMETRY_DISABLED") > strings.Index(s, "SKIP_ENV_VALIDATION") {
			t.Errorf("build_env keys not sorted:\n%s", s)
		}
		// Must land in the builder stage, before the runtime FROM, so it
		// is present during `npm run build`.
		env := strings.Index(s, `ENV SKIP_ENV_VALIDATION`)
		build := strings.Index(s, "npm run build")
		if env < 0 || build < 0 || env > build {
			t.Errorf("build_env ENV must precede the build step:\n%s", s)
		}
	})

	t.Run("no build_env leaves the Dockerfile unchanged", func(t *testing.T) {
		out, err := RenderDockerfile(apps["api"])
		if err != nil {
			t.Fatalf("RenderDockerfile: %v", err)
		}
		if strings.Contains(string(out), "ENV SKIP_ENV_VALIDATION") {
			t.Errorf("unexpected build_env output when none set:\n%s", out)
		}
	})
}

func TestGenerateWritesArtifacts(t *testing.T) {
	buildDir := filepath.Join(t.TempDir(), "build")
	written, err := Generate(buildDir, sampleApps(), Opts{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	for _, rel := range []string{
		"compose.yml",
		"Caddyfile",
		"mysql-init.sql",
		"postgres-init.sql",
		filepath.Join("dockerfiles", "blog.Dockerfile"),
		filepath.Join("dockerfiles", "crm.Dockerfile"),
		filepath.Join("dockerfiles", "site.Dockerfile"),
	} {
		path := filepath.Join(buildDir, rel)
		if _, err := os.Stat(path); err != nil {
			t.Errorf("expected artifact %s: %v", rel, err)
		}
	}

	// api ships its own Dockerfile: roost must not generate one.
	if _, err := os.Stat(filepath.Join(buildDir, "dockerfiles", "api.Dockerfile")); err == nil {
		t.Error("api.Dockerfile generated despite the app having its own Dockerfile")
	}

	if len(written) == 0 {
		t.Error("Generate should report the paths it wrote")
	}
}

func TestGenerateOmitsUnusedInitScripts(t *testing.T) {
	buildDir := t.TempDir()
	apps := []App{{
		Name: "site", FQDN: "site.example.com", Path: "/apps/site",
		Framework: "static", Port: 80, Memory: "512m",
	}}
	if _, err := Generate(buildDir, apps, Opts{}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if _, err := os.Stat(filepath.Join(buildDir, "mysql-init.sql")); err == nil {
		t.Error("mysql-init.sql written with no mysql apps")
	}
	if _, err := os.Stat(filepath.Join(buildDir, "postgres-init.sql")); err == nil {
		t.Error("postgres-init.sql written with no postgres apps")
	}
}

func TestComposeArgsPinsProjectName(t *testing.T) {
	args := strings.Join(ComposeArgs("/home/u/.roost/build"), " ")
	if !strings.Contains(args, "-p roost") {
		t.Errorf("compose args %q must pin the project name with -p roost", args)
	}
	if !strings.Contains(args, filepath.Join("/home/u/.roost/build", "compose.yml")) {
		t.Errorf("compose args %q must reference the generated compose.yml", args)
	}
}

func TestPlan(t *testing.T) {
	fixtures, err := filepath.Abs(filepath.Join("..", "detect", "testdata"))
	if err != nil {
		t.Fatal(err)
	}

	t.Run("detection fills the gaps", func(t *testing.T) {
		cfg := &config.Config{Defaults: config.Defaults{Memory: "640m", Profile: "core"}}
		resolved := []config.ResolvedApp{{
			App:  config.App{Path: filepath.Join(fixtures, "rails-app")},
			Name: "rails-app", FQDN: "rails-app.example.com",
		}}
		apps, err := Plan(cfg, resolved)
		if err != nil {
			t.Fatalf("Plan: %v", err)
		}
		a := apps[0]
		if a.Framework != "rails" || a.Port != 3000 || a.Database != "mysql" {
			t.Errorf("planned = %+v, want rails/3000/mysql", a)
		}
		if a.Memory != "640m" || a.Profile != "core" {
			t.Errorf("defaults not applied: memory=%q profile=%q", a.Memory, a.Profile)
		}
	})

	t.Run("explicit framework skips detection", func(t *testing.T) {
		empty := t.TempDir() // nothing detectable inside
		cfg := &config.Config{}
		resolved := []config.ResolvedApp{{
			App:  config.App{Path: empty, Framework: "node", Port: 4000},
			Name: "custom", FQDN: "custom.example.com",
		}}
		apps, err := Plan(cfg, resolved)
		if err != nil {
			t.Fatalf("Plan: %v", err)
		}
		a := apps[0]
		if a.Framework != "node" || a.Port != 4000 {
			t.Errorf("planned = %+v, want node with overridden port 4000", a)
		}
		if a.StartCommand == "" {
			t.Error("explicit framework should still get the framework default start command")
		}
	})

	t.Run("memory falls back to 512m", func(t *testing.T) {
		cfg := &config.Config{}
		resolved := []config.ResolvedApp{{
			App:  config.App{Path: filepath.Join(fixtures, "static-app")},
			Name: "static-app", FQDN: "static-app.example.com",
		}}
		apps, err := Plan(cfg, resolved)
		if err != nil {
			t.Fatalf("Plan: %v", err)
		}
		if apps[0].Memory != "512m" {
			t.Errorf("Memory = %q, want 512m", apps[0].Memory)
		}
	})

	t.Run("own dockerfile detected", func(t *testing.T) {
		dir := t.TempDir()
		for name, content := range map[string]string{
			"package.json": `{"dependencies":{"express":"^4"}}`,
			"Dockerfile":   "FROM node:22-slim\n",
		} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		apps, err := Plan(&config.Config{}, []config.ResolvedApp{{
			App: config.App{Path: dir}, Name: "own", FQDN: "own.example.com",
		}})
		if err != nil {
			t.Fatalf("Plan: %v", err)
		}
		if !apps[0].HasOwnDockerfile {
			t.Error("HasOwnDockerfile = false, want true")
		}
	})

	t.Run("undetectable app is an error naming the app", func(t *testing.T) {
		apps, err := Plan(&config.Config{}, []config.ResolvedApp{{
			App: config.App{Path: filepath.Join(fixtures, "unknown-app")}, Name: "mystery", FQDN: "mystery.example.com",
		}})
		if err == nil {
			t.Fatalf("Plan = %+v, want error", apps)
		}
		if !strings.Contains(err.Error(), "mystery") {
			t.Errorf("error %q should name the app", err)
		}
	})
}

func TestControlHostRoute(t *testing.T) {
	apps := sampleApps()

	// With a control host set, the Caddyfile routes it to the host-run panel
	// and compose gives Caddy a host-gateway extra_host to reach it.
	caddy, err := RenderCaddyfile(apps, "roost.rsynk.com")
	if err != nil {
		t.Fatalf("RenderCaddyfile: %v", err)
	}
	cs := string(caddy)
	if !strings.Contains(cs, "http://roost.rsynk.com") {
		t.Error("Caddyfile missing control host route")
	}
	if !strings.Contains(cs, "reverse_proxy host.docker.internal:4600") {
		t.Error("Caddyfile control route not pointed at the host panel")
	}
	compose, err := RenderCompose("/b", apps, Opts{ControlHost: "roost.rsynk.com"})
	if err != nil {
		t.Fatalf("RenderCompose: %v", err)
	}
	if !strings.Contains(string(compose), "host.docker.internal:host-gateway") {
		t.Error("compose missing host-gateway extra_host for control panel")
	}

	// With no control host, neither the route nor the extra_host appears.
	caddy2, _ := RenderCaddyfile(apps, "")
	if strings.Contains(string(caddy2), "host.docker.internal") {
		t.Error("control route leaked when control host unset")
	}
	compose2, _ := RenderCompose("/b", apps, Opts{})
	if strings.Contains(string(compose2), "host-gateway") {
		t.Error("extra_host leaked when control host unset")
	}
}

func TestTunnelProtocol(t *testing.T) {
	apps := sampleApps()

	// http2 forces the cloudflared --protocol flag (TCP on UDP-hostile links).
	compose, err := RenderCompose("/b", apps, Opts{TunnelProtocol: "http2"})
	if err != nil {
		t.Fatalf("RenderCompose: %v", err)
	}
	if !strings.Contains(string(compose), "tunnel run --protocol http2 --token") {
		t.Error("compose missing --protocol http2 on the cloudflared command")
	}

	// Empty leaves cloudflared on its QUIC default — no --protocol flag.
	plain, _ := RenderCompose("/b", apps, Opts{})
	if strings.Contains(string(plain), "--protocol") {
		t.Error("--protocol leaked when tunnel protocol unset")
	}
}

func TestRenderComposeLabels(t *testing.T) {
	// An app's labels: are rendered as compose service labels. They exist so
	// tools that read the Docker API — glance's docker-containers widget being
	// the motivating case — can name, group and link a container, which is
	// otherwise only identifiable by its raw compose service name.
	apps := []App{{
		Name: "paperless", FQDN: "docs.example.com", Path: "/apps/paperless",
		Framework: "django", Port: 8000, StartCommand: "gunicorn", Memory: "1g",
		Labels: map[string]string{
			"glance.name":     "Paperless",
			"glance.category": "documents",
			"glance.url":      "https://docs.example.com",
		},
	}}
	out, err := RenderCompose("/b", apps, Opts{})
	if err != nil {
		t.Fatalf("RenderCompose: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatalf("compose.yml is not valid YAML: %v\n%s", err, out)
	}
	services, _ := doc["services"].(map[string]any)
	svc, _ := services["paperless"].(map[string]any)
	labels, ok := svc["labels"].(map[string]any)
	if !ok {
		t.Fatalf("paperless has no labels: mapping\n%s", out)
	}
	for k, want := range map[string]string{
		"glance.name":     "Paperless",
		"glance.category": "documents",
		"glance.url":      "https://docs.example.com",
	} {
		if got, _ := labels[k].(string); got != want {
			t.Errorf("label %s = %q, want %q", k, got, want)
		}
	}
}

func TestRenderComposeNoLabelsKeyWhenUnset(t *testing.T) {
	// Apps without labels: must not grow an empty labels: key — every app in
	// an existing config would otherwise churn in the generated compose.yml.
	apps := []App{{
		Name: "blog", FQDN: "blog.example.com", Path: "/apps/blog",
		Framework: "rails", Port: 3000, StartCommand: "puma", Memory: "512m",
	}}
	out, err := RenderCompose("/b", apps, Opts{})
	if err != nil {
		t.Fatalf("RenderCompose: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatalf("compose.yml is not valid YAML: %v\n%s", err, out)
	}
	services, _ := doc["services"].(map[string]any)
	svc, _ := services["blog"].(map[string]any)
	// Scoped to the app's own service: roost's shared services (caddy,
	// cloudflared, the databases) always carry identifying labels, so
	// asserting on the whole document would be testing the wrong thing.
	if _, ok := svc["labels"]; ok {
		t.Errorf("app service grew a labels: key with none configured\n%s", out)
	}
}

func TestRenderComposeSharedServicesAreLabelled(t *testing.T) {
	// The shared services roost owns (proxy, tunnel, databases, cache) carry
	// identifying labels too, so a dashboard reading the Docker API can name
	// and group them alongside the app containers instead of showing raw
	// image names. Without this they are the only containers in the stack
	// with nothing but a compose service name to go on.
	apps := []App{{
		Name: "blog", FQDN: "blog.example.com", Path: "/apps/blog",
		Framework: "rails", Port: 3000, StartCommand: "puma", Memory: "512m",
		Database: "mysql",
	}}
	out, err := RenderCompose("/b", apps, Opts{})
	if err != nil {
		t.Fatalf("RenderCompose: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatalf("compose.yml is not valid YAML: %v\n%s", err, out)
	}
	services, _ := doc["services"].(map[string]any)
	for svc, wantName := range map[string]string{
		"caddy":       "Caddy",
		"cloudflared": "Cloudflare Tunnel",
		"mysql":       "MySQL",
	} {
		s, ok := services[svc].(map[string]any)
		if !ok {
			t.Fatalf("service %s missing\n%s", svc, out)
		}
		labels, ok := s["labels"].(map[string]any)
		if !ok {
			t.Errorf("service %s has no labels:", svc)
			continue
		}
		if got, _ := labels["glance.name"].(string); got != wantName {
			t.Errorf("%s glance.name = %q, want %q", svc, got, wantName)
		}
		if got, _ := labels["glance.category"].(string); got != "Stack" {
			t.Errorf("%s glance.category = %q, want %q", svc, got, "Stack")
		}
	}
}

func TestExistingServicesReadsPreviousCompose(t *testing.T) {
	dir := t.TempDir()
	got, err := ExistingServices(dir)
	if err != nil || len(got) != 0 {
		t.Fatalf("no compose.yml: got %v, %v; want empty, nil", got, err)
	}

	compose := "name: roost\nservices:\n  blog:\n    image: x\n  caddy:\n    image: caddy\n"
	if err := os.WriteFile(filepath.Join(dir, "compose.yml"), []byte(compose), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = ExistingServices(dir)
	if err != nil {
		t.Fatalf("ExistingServices: %v", err)
	}
	if !got["blog"] || !got["caddy"] || len(got) != 2 {
		t.Errorf("services = %v, want blog and caddy", got)
	}

	if err := os.WriteFile(filepath.Join(dir, "compose.yml"), []byte("services: [unclosed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ExistingServices(dir); err == nil {
		t.Error("an unparseable compose.yml must be an error, not an empty stack")
	}
}
