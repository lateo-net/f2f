# Repository Guidelines

## Project Structure

This repository is a Go module (`f2f`). The client and server entry points are in `cmd/client` and `cmd/server`; shared packages are in `internal/`. User interface templates, translations, filters, and example configuration live in `internal/templates`, `internal/i18n`, `filters/`, and `examples/`. Project guides are in `docs/`; Go tests are colocated with the packages they cover.

## Build, Test, and Development

- `go build ./cmd/client ./cmd/server` builds both applications for the current platform.
- `go test ./...` runs the full Go test suite.
- `go run ./cmd/server -config examples/self-hosted/f2f-server.json` starts a configured server.
- `go run ./cmd/client -daemon` starts the client; its local UI is at `http://127.0.0.1:1337`.
- `scripts/build.sh [target ...]` builds release binaries for all supported targets, or only the named targets (for example, `linux-amd64`). See `docs/developpement/BUILD.md` before changing release builds.

## Code and Documentation Style

Format Go changes with `gofmt`. Follow standard Go naming: exported identifiers use `PascalCase`, unexported identifiers use `camelCase`, and tests use `*_test.go` with `TestXxx` functions. Document every function with a Go doc comment. Explain non-obvious logic in comments, especially security and abuse-prevention decisions. Update the relevant guide when a code change materially affects behavior, configuration, or operation; keep translations in sync when changing user-facing text.

## Testing

Use Go's standard `testing` package and keep tests beside the code they exercise. Name test files `<area>_test.go` and test functions `Test<Behavior>`. Run `go test ./...` after changes that affect code; for narrower iterations, run `go test ./internal/protocol` or the affected package. No coverage threshold or separate linter is configured.

## Commits and Pull Requests

Recent commits use short, direct summaries, usually describing the change (for example, `fix doc` or `Improve peer networking...`). Keep commits focused and summaries specific. A pull request should explain user-visible and operational effects, list relevant checks, link an issue when applicable, and include screenshots for UI changes. Call out configuration or security implications.

## Security and Configuration

Never commit real secrets, private community data, or production configuration. Use `examples/` for safe sample settings. Consider abuse limits and input validation when adding endpoints or peer-facing behavior, and document any new configuration in the installation or admin guides.

## Additional directives in french

- La protection contre les abus à l'encontre des clients et du serveur est toujours considérée - fais des propositions en ce sens le cas échéant.
- Chaque fonction doit avoir sa docstring. Toute portion obscure du code (difficilement lisible) doit être explicitée
- Utilise de préférence la bibliothèque standard quand possible
- Pour les constantes numériques définies en dur dans le code, tu proposeras des valeurs saines en puissances de 2 et multiples de 8.
