# Changelog

All notable changes to roost are documented here.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
No release has been tagged yet; the first tag will move the entries below into
a versioned section.

## [Unreleased]

### Added

- Contributor tooling: `.editorconfig`, `.gitattributes`, `CODEOWNERS`, a pull
  request template, and bug report / feature request issue forms.
- Dependabot for Go modules and GitHub Actions.
- `.env.example` listing every environment variable roost reads.
- `docs/architecture.md` and `docs/deployment.md`, linked from the README.
- Doc comments on the remaining undocumented exported identifiers.
- This changelog.

### Changed

- Code of Conduct and security reports now go to github@rajan.dev.
- `CONTRIBUTING.md` documents Conventional Commits and branch naming.

### Fixed

- `roost generate`, `roost up` and the panel's **Add app** refuse to
  regenerate when an app in the running stack has a missing folder (e.g. it
  was moved). Before, the app was skipped and its route silently dropped, so
  its hostname served an empty page while the container kept running. The
  error names each app, its old path, and the fix: point `path:` at the new
  folder, or `roost remove <app>`.
- `roost start <app>` now runs the app's database setup (`db:prepare` /
  `migrate`, or its `migrate:` override) and its once-only seed after starting
  it, like `roost up` does. Previously a freshly added app started with an
  empty database.
- `roost deploy <app>` and the panel's **Pull & redeploy** now run the app's
  database setup after rebuilding it, so migrations that arrive with the pull
  are applied instead of waiting for the next `roost up`.
- API-only Rails apps (`config.api_only = true`, no Propshaft, Sprockets or
  js/cssbundling gem) no longer fail to build: the generated Dockerfile skips
  `assets:precompile`, which those apps don't have.
- Ruby apps on Postgres get `postgresql-client` in their runtime image, so
  Rails can load `db/structure.sql` (`db:prepare`, and `db:migrate` on an
  empty database) instead of failing with "failed to execute: psql".

[Unreleased]: https://github.com/cdrrazan/roost/commits/develop
