package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/cdrrazan/roost/internal/generate"
	"github.com/cdrrazan/roost/internal/shell"
)

type fakeStarter struct {
	started []string
	err     error
}

func (f *fakeStarter) Start(app string) error {
	f.started = append(f.started, app)
	return f.err
}

func calls(sh *shell.Fake) string {
	var b strings.Builder
	for _, c := range sh.Calls {
		b.WriteString(c.String())
		b.WriteString("\n")
	}
	return b.String()
}

func TestDeployAppPullsThenStarts(t *testing.T) {
	sh := &shell.Fake{}
	st := &fakeStarter{}

	if err := deployApp(sh, st, nil, "/apps/keeparu", "keeparu", nil); err != nil {
		t.Fatalf("deployApp: %v", err)
	}

	got := calls(sh)
	for _, want := range []string{"git", "-C /apps/keeparu", "pull", "--ff-only"} {
		if !strings.Contains(got, want) {
			t.Errorf("git call missing %q; got:\n%s", want, got)
		}
	}
	if len(st.started) != 1 || st.started[0] != "keeparu" {
		t.Errorf("Start not called for keeparu: %v", st.started)
	}
}

func TestDeployAppSkipsStartWhenPullFails(t *testing.T) {
	sh := &shell.Fake{RunFunc: func(string, ...string) (shell.Result, error) {
		return shell.Result{}, errors.New("not a fast-forward")
	}}
	st := &fakeStarter{}

	if err := deployApp(sh, st, nil, "/apps/x", "x", nil); err == nil {
		t.Fatal("expected an error when pull fails")
	}
	if len(st.started) != 0 {
		t.Errorf("Start must not run after a failed pull; started=%v", st.started)
	}
}

func TestDeployAppMigratesAfterPullAndStart(t *testing.T) {
	// A deploy that pulls new migrations must apply them: pull, then start,
	// then the app's DB setup — in that order, for that app only.
	var order []string
	sh := &shell.Fake{RunFunc: func(name string, args ...string) (shell.Result, error) {
		order = append(order, "pull")
		return shell.Result{}, nil
	}}
	st := &orderedStarter{order: &order}
	apps := []generate.App{
		{Name: "keeparu", SetupCommand: "bin/rails db:prepare"},
		{Name: "other", SetupCommand: "bin/rails db:prepare"},
	}
	var prepared []string
	prepare := func(selected []generate.App) error {
		for _, a := range selected {
			order = append(order, "prepare")
			prepared = append(prepared, a.Name)
		}
		return nil
	}
	if err := deployApp(sh, st, apps, "/apps/keeparu", "keeparu", prepare); err != nil {
		t.Fatalf("deployApp: %v", err)
	}
	if got := strings.Join(order, ","); got != "pull,start,prepare" {
		t.Errorf("order = %s, want pull,start,prepare", got)
	}
	if len(prepared) != 1 || prepared[0] != "keeparu" {
		t.Errorf("prepared %v, want [keeparu]", prepared)
	}
}

func TestDeployAppSkipsMigrateWhenPullFails(t *testing.T) {
	sh := &shell.Fake{RunFunc: func(string, ...string) (shell.Result, error) {
		return shell.Result{}, errors.New("not a fast-forward")
	}}
	apps := []generate.App{{Name: "x", SetupCommand: "bin/rails db:prepare"}}
	called := false
	prepare := func([]generate.App) error { called = true; return nil }
	if err := deployApp(sh, &fakeStarter{}, apps, "/apps/x", "x", prepare); err == nil {
		t.Fatal("expected an error when pull fails")
	}
	if called {
		t.Error("migrations must not run after a failed pull")
	}
}

func TestDeployAppSurfacesMigrateError(t *testing.T) {
	apps := []generate.App{{Name: "x", SetupCommand: "bin/rails db:prepare"}}
	boom := errors.New("migration failed")
	err := deployApp(&shell.Fake{}, &fakeStarter{}, apps, "/apps/x", "x", func([]generate.App) error { return boom })
	if !errors.Is(err, boom) {
		t.Fatalf("deployApp error = %v, want it to wrap the migration error", err)
	}
}

// orderedStarter records its Start into a shared call log.
type orderedStarter struct{ order *[]string }

func (o *orderedStarter) Start(string) error {
	*o.order = append(*o.order, "start")
	return nil
}
