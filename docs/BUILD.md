# Build f2f

> **Pages liées :** [index de la documentation](../README.md) · [installation du serveur](INSTALL-SERVER.md) · [installation du client](INSTALL-CLIENT.md) · [hébergement mutualisé](SHARED-HOSTING.md)

## Prérequis des runners

Les runners ForgeJo (self-hosted) doivent avoir :

- **Go** 1.26.0 ou supérieur (`go version`)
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
| `windows-amd64` | windows | amd64 | x86_64 | Client Windows 10/11 ; le serveur Windows est seulement compilé, sans support ni tests |
| `freebsd-amd64` | freebsd | amd64 | x86_64 | FreeBSD x86_64 |
| `freebsd-arm64` | freebsd | arm64 | aarch64 | FreeBSD ARM64 |

> **Serveur Windows :** la compilation de `f2f-server.exe` est possible, mais elle ne valide pas son exécution. Le serveur est prévu pour les systèmes de type UNIX/Linux, pas pour Windows ; le support du serveur sous Windows n’est pas un objectif du projet et le binaire serveur Windows n’est jamais testé. La partie client Windows reste une cible distincte.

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

`scripts/build.sh` compile le client et le serveur pour les cibles du tableau, avec `CGO_ENABLED=0`, comme le workflow. Les options `-ldflags` combinent `-s -w` et `scripts/version-ldflags.sh` (commit court, date du commit, `clean` ou `dirty`). Chaque plateforme a son dossier :

```text
builds/linux-amd64/f2f-client
builds/linux-amd64/f2f-server
builds/windows-amd64/f2f-client.exe
builds/windows-amd64/f2f-server.exe
builds/SHA256SUMS
```

```bash
scripts/build.sh
scripts/build.sh linux-amd64 freebsd-arm64
```

Sans argument, les cinq cibles sont construites. Un nom limite la construction à cette plateforme. Le dossier de la plateforme est recréé à chaque fois. `builds/` est ignoré par git.

## Artifacts

Après un run réussi, les binaires sont disponibles dans l’interface ForgeJo :
- `f2f-linux-amd64`
- `f2f-linux-arm64`
- `f2f-windows-amd64`
- `f2f-freebsd-amd64`
- `f2f-freebsd-arm64`

Chaque archive contient `f2f-server-*` et `f2f-client-*`.
