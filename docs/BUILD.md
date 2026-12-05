# Build f2f

## Prérequis des runners

Les runners ForgeJo (self-hosted) doivent avoir :

- **Go** 1.21 ou supérieur (`go version`)
- Accès au code source (git)
- Aucune dépendance réseau au moment du build (compatible air-gap)
- `CGO_ENABLED=0` → pas besoin de gcc / libc de développement

Vérification rapide :
```bash
go version
which go
```

## Cibles par défaut

| Nom | GOOS | GOARCH | Alias | Usage |
|-----|------|--------|-------|-------|
| `linux-amd64` | linux | amd64 | x86_64 | Serveurs et postes Linux x86_64 |
| `linux-arm64` | linux | arm64 | aarch64 | DGX Spark, Raspberry Pi 4/5, serveurs ARM |
| `windows-amd64` | windows | amd64 | x86_64 | Windows 10/11 desktop |
| `freebsd-amd64` | freebsd | amd64 | x86_64 | FreeBSD x86_64 |
| `freebsd-arm64` | freebsd | arm64 | aarch64 | FreeBSD ARM64 |

## Ajouter une cible

Dans `.forgejo/workflows/build.yml`, section `matrix.include`, ajoute un bloc :

```yaml
- goos: darwin
  goarch: arm64
  name: darwin-arm64
```

Pour Windows, ajoute aussi `ext: .exe`.

Exemple complet pour macOS Apple Silicon :

```yaml
- goos: darwin
  goarch: arm64
  name: darwin-arm64
```

Puis commit. Le workflow produira automatiquement les nouveaux binaires.

## Build local (hors CI)

```bash
# Linux amd64
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o f2f-server ./cmd/server
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o f2f-client ./cmd/client

# FreeBSD
GOOS=freebsd GOARCH=amd64 CGO_ENABLED=0 go build -o f2f-server ./cmd/server
GOOS=freebsd GOARCH=amd64 CGO_ENABLED=0 go build -o f2f-client ./cmd/client
```

## Artifacts

Après un run réussi, les binaires sont disponibles dans l’interface ForgeJo :
- `f2f-linux-amd64`
- `f2f-linux-arm64`
- `f2f-windows-amd64`
- `f2f-freebsd-amd64`
- `f2f-freebsd-arm64`

Chaque archive contient `f2f-server-*` et `f2f-client-*`.
