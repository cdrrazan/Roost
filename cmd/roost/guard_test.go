package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cdrrazan/roost/internal/config"
)

func writeCompose(t *testing.T, dir string, services ...string) {
	t.Helper()
	var b strings.Builder
	b.WriteString("name: roost\nservices:\n")
	for _, s := range services {
		b.WriteString("  " + s + ":\n    image: x\n")
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.yml"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func missing(name, path string) config.SkippedApp {
	return config.SkippedApp{App: config.App{Path: path}, Name: name,
		Reason: "path does not exist: " + path, MissingPath: true}
}

func TestRefuseDroppingLiveAppsBlocksMovedApp(t *testing.T) {
	dir := t.TempDir()
	writeCompose(t, dir, "fizzy", "blog", "caddy")
	err := refuseDroppingLiveApps(dir, []config.SkippedApp{missing("fizzy", "/old/fizzy")})
	if err == nil {
		t.Fatal("regenerating without a live app's folder must be refused")
	}
	for _, want := range []string{`"fizzy"`, "/old/fizzy", "path:", "roost remove fizzy"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should mention %q", err, want)
		}
	}
}

func TestRefuseDroppingLiveAppsNamesEveryApp(t *testing.T) {
	dir := t.TempDir()
	writeCompose(t, dir, "fizzy", "memos")
	err := refuseDroppingLiveApps(dir, []config.SkippedApp{missing("fizzy", "/a"), missing("memos", "/b")})
	if err == nil || !strings.Contains(err.Error(), `"fizzy"`) || !strings.Contains(err.Error(), `"memos"`) {
		t.Fatalf("error should name both apps, got %v", err)
	}
}

func TestRefuseDroppingLiveAppsAllowsAppsNotInStack(t *testing.T) {
	dir := t.TempDir()
	writeCompose(t, dir, "blog")
	// Never built here (e.g. a folder only another machine has): nothing to drop.
	if err := refuseDroppingLiveApps(dir, []config.SkippedApp{missing("fizzy", "/a")}); err != nil {
		t.Fatalf("an app absent from the stack must not block: %v", err)
	}
}

func TestRefuseDroppingLiveAppsIgnoresNonPathSkips(t *testing.T) {
	dir := t.TempDir()
	writeCompose(t, dir, "legacy")
	nodomain := config.SkippedApp{Name: "legacy", Reason: "no domain configured"}
	if err := refuseDroppingLiveApps(dir, []config.SkippedApp{nodomain}); err != nil {
		t.Fatalf("only a missing path blocks: %v", err)
	}
}

func TestRefuseDroppingLiveAppsFirstRun(t *testing.T) {
	// No compose.yml yet: first generate on this machine.
	if err := refuseDroppingLiveApps(t.TempDir(), []config.SkippedApp{missing("fizzy", "/a")}); err != nil {
		t.Fatalf("first run must not block: %v", err)
	}
}
