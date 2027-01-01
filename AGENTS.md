# Repository Guidelines

## Project Structure

This repository is a Go module (`f2f`). The client and server entry points are in `cmd/client` and `cmd/server`; shared packages are in `internal/`. User interface templates, translations, filters, and example configuration live in `internal/templates`, `internal/i18n`, `filters/`, and `examples/`. Go tests are colocated with the packages they cover.

## Documentation

`README.md` is the documentation index. Guides live in audience folders under `docs/`:

- `docs/utilisateurs/`: member use. `USER-GUIDE.md` is the short hub; communities, files, chat, voice, client install, polls and ideas, templates, and screenshots have their own files.
- `docs/moderateurs/`: community moderation, reports, wall rules, and forge webhooks.
- `docs/administrateurs/`: server install, commands, configuration, updates, reverse proxy, and the bot.
- `docs/architecture/`: protocol chapters. `PROTOCOL.md` keeps identity, authentication, and the main endpoint table.
- `docs/developpement/`: build and TODO.
- `docs/archives/`: historical notes, including shared hosting. Leave this folder out of `README.md`, the Documentation menu, and the embedded guides.

The project marker is `docs/utilisateurs/USER-GUIDE.md`. The client and the server embed the audience folders, the three READMEs, and `LICENSE`. A guide edit beside the process is visible without a rebuild. The member assistant may quote the user guides and `WEBHOOKS.md`; moderator guides are added only for the community moderator. Administrator and architecture guides stay out of those excerpts.

`docs/architecture/ANALYSE-RISQUE.md`, `ANALYSE-SCENARIOS.md`, and `ANALYSE-TRAITEMENT.md` are the formal risk analysis. They stay gitignored and out of the public index.

## Build, Test, and Development

- `go build ./cmd/client ./cmd/server` builds both applications for the current platform.
- `go test ./...` runs the full Go test suite.
- `go run ./cmd/server -config examples/self-hosted/f2f-server.json` starts a configured server.
- `go run ./cmd/client -daemon` starts the client; its local UI is at `http://127.0.0.1:1337`.
- `scripts/build.sh [target ...]` builds release binaries for all supported targets, or only the named targets (for example, `linux-amd64`). See `docs/developpement/BUILD.md` before changing release builds.

## Code and Documentation Style

Format Go changes with `gofmt`. Follow standard Go naming: exported identifiers use `PascalCase`, unexported identifiers use `camelCase`, and tests use `*_test.go` with `TestXxx` functions. Document every function with a Go doc comment. Explain non-obvious logic in comments, especially security and abuse-prevention decisions. Prefer the standard library when it is enough. Hard-coded numeric constants should be powers of 2 and multiples of 8. Update the guide that owns the changed behavior: the matching audience file, not a neighboring hub. Keep `README.md` in sync when a guide is added, renamed, or moved. Keep translations in sync when changing user-facing text.

## Testing

Use Go's standard `testing` package and keep tests beside the code they exercise. Name test files `<area>_test.go` and test functions `Test<Behavior>`. Run `go test ./...` after changes that affect code; for narrower iterations, run `go test ./internal/protocol` or the affected package. No coverage threshold or separate linter is configured.

## Commits and Pull Requests

Recent commits use short, direct summaries, usually describing the change (for example, `fix doc` or `Improve peer networking...`). Keep commits focused and summaries specific. A pull request should explain user-visible and operational effects, list relevant checks, link an issue when applicable, and include screenshots for UI changes. Call out configuration or security implications.

## Security and Configuration

Never commit real secrets, private community data, or production configuration. Use `examples/` for safe sample settings. Always consider abuse against clients and the server, and propose protections when a change needs them. Add abuse limits and input validation when adding endpoints or peer-facing behavior. Document a new server setting in `docs/administrateurs/CONFIG.md`, and in `docs/administrateurs/BOT.md` when it belongs to the bot or wall review. Document a client install or server deploy change in the matching installation guide.
