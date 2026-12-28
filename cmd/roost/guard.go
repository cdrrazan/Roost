package main

import (
	"fmt"
	"strings"

	"github.com/cdrrazan/roost/internal/config"
	"github.com/cdrrazan/roost/internal/generate"
)

// refuseDroppingLiveApps stops a regenerate that would silently remove an app
// from the running stack because its folder moved. Such an app is skipped by
// config.Resolve, so a fresh compose.yml and Caddyfile would leave it out: its
// container keeps running from the old image, but its route disappears and
// the hostname serves an empty page. Only apps skipped for their path, and
// only those already in the existing compose.yml, block; a deliberate
// `roost remove`, a missing domain, or an app never built on this machine
// pass through.
func refuseDroppingLiveApps(buildDir string, skipped []config.SkippedApp) error {
	var candidates []config.SkippedApp
	for _, app := range skipped {
		if app.MissingPath {
			candidates = append(candidates, app)
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	live, err := generate.ExistingServices(buildDir)
	if err != nil {
		return err
	}
	var problems []string
	for _, app := range candidates {
		if !live[app.Name] {
			continue
		}
		problems = append(problems, fmt.Sprintf(
			"app %q: %s, but it is in the running stack; regenerating would drop its route. "+
				"Point its path: at the new folder, or run `roost remove %s` to take it out on purpose",
			app.Name, app.Reason, app.Name))
	}
	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("refusing to regenerate:\n  %s", strings.Join(problems, "\n  "))
}
