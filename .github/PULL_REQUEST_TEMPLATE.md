<!-- Open PRs against `develop`. `main` is the deploy branch. -->

## Summary

<!-- What changes, and why. Link the issue if there is one: "Closes #123". -->

## Type of change

- [ ] `feat`: new feature or framework detection
- [ ] `fix`: bug fix
- [ ] `refactor`: no behaviour change
- [ ] `docs`: README, `docs/`, comments
- [ ] `test`, `ci`, `build` or `chore`

## Checklist

- [ ] Failing test written first (TDD), and no test touches real Docker or the network
- [ ] `gofmt -l .` is empty and `go vet ./...` is clean
- [ ] `golangci-lint run ./...` reports zero issues
- [ ] `go test -race ./...` passes
- [ ] No new dependency beyond `cobra` and `yaml.v3`
- [ ] Nothing is written into the user's app directories (artifacts stay under `~/.roost/build/`)
- [ ] README / `docs/` / `examples/` updated if config keys, commands or flags changed
- [ ] `CHANGELOG.md` `Unreleased` entry added for user-facing changes
