package main

import (
	"errors"
	"testing"

	"github.com/cdrrazan/roost/internal/generate"
)

// recordPrepare captures the apps startApp hands to its prepare step.
type recordPrepare struct {
	got   [][]string
	err   error
	calls int
}

func (p *recordPrepare) fn(apps []generate.App) error {
	p.calls++
	var names []string
	for _, a := range apps {
		names = append(names, a.Name)
	}
	p.got = append(p.got, names)
	return p.err
}

func TestStartAppPreparesOnlyThatAppAfterStarting(t *testing.T) {
	apps := []generate.App{
		{Name: "blog", SetupCommand: "bin/rails db:prepare"},
		{Name: "api", SetupCommand: "bin/rails db:prepare"},
	}
	s := &fakeStarter{}
	p := &recordPrepare{}
	if err := startApp(s, apps, "api", p.fn); err != nil {
		t.Fatalf("startApp: %v", err)
	}
	if len(s.started) != 1 || s.started[0] != "api" {
		t.Fatalf("started %v, want [api]", s.started)
	}
	if p.calls != 1 || len(p.got[0]) != 1 || p.got[0][0] != "api" {
		t.Fatalf("prepared %v, want exactly [api]", p.got)
	}
}

func TestStartAppPreparesSeedOnlyApp(t *testing.T) {
	// An app with migrate: false but a seed still goes through prepare, so
	// `start` seeds it once just like `up` would.
	apps := []generate.App{{Name: "blog", SeedCommand: "bin/rails db:seed"}}
	p := &recordPrepare{}
	if err := startApp(&fakeStarter{}, apps, "blog", p.fn); err != nil {
		t.Fatalf("startApp: %v", err)
	}
	if p.calls != 1 {
		t.Fatalf("prepare called %d times, want 1", p.calls)
	}
}

func TestStartAppSkipsPrepareWithoutDBWork(t *testing.T) {
	apps := []generate.App{{Name: "site"}}
	p := &recordPrepare{}
	if err := startApp(&fakeStarter{}, apps, "site", p.fn); err != nil {
		t.Fatalf("startApp: %v", err)
	}
	if p.calls != 0 {
		t.Fatalf("prepare called %d times for an app with no setup or seed", p.calls)
	}
}

func TestStartAppSkipsPrepareWhenStartFails(t *testing.T) {
	apps := []generate.App{{Name: "api", SetupCommand: "bin/rails db:prepare"}}
	s := &fakeStarter{err: errors.New("build failed")}
	p := &recordPrepare{}
	if err := startApp(s, apps, "api", p.fn); err == nil {
		t.Fatal("startApp should return the start error")
	}
	if p.calls != 0 {
		t.Fatal("prepare must not run when the container failed to start")
	}
}

func TestStartAppReturnsPrepareError(t *testing.T) {
	apps := []generate.App{{Name: "api", SetupCommand: "bin/rails db:prepare"}}
	p := &recordPrepare{err: errors.New("migration failed")}
	err := startApp(&fakeStarter{}, apps, "api", p.fn)
	if err == nil || !errors.Is(err, p.err) {
		t.Fatalf("startApp error = %v, want it to wrap the prepare error", err)
	}
}

func TestStartAppUnknownToPlanStillStarts(t *testing.T) {
	// The plan can lack the app (e.g. a skipped path); start keeps its old
	// behaviour and leaves the compose error, if any, to Start.
	s := &fakeStarter{}
	p := &recordPrepare{}
	if err := startApp(s, nil, "ghost", p.fn); err != nil {
		t.Fatalf("startApp: %v", err)
	}
	if len(s.started) != 1 || p.calls != 0 {
		t.Fatalf("started %v, prepare calls %d; want start only", s.started, p.calls)
	}
}
