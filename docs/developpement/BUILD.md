# Build f2f

> **Pages liées :** [index de la documentation](../../README.md) · [installation du serveur](../administrateurs/INSTALL-SERVER.md) · [installation du client](../utilisateurs/INSTALL-CLIENT.md)

## Prérequis des runners

Les workflows GitHub sont `.github/workflows/build.yml` et `.github/workflows/release.yml`. Ils tournent sur `ubuntu-latest`, installent Go d’après `go.mod`, lancent `go vet` et `go test`, puis `scripts/build.sh`.

Les workflows ForgeJo sont `.forgejo/workflows/build.yml` et `.forgejo/workflows/release.yml`. Ils tournent sur un runner `self-hosted` qui a déjà Go, sans `setup-go`. Le build n’a pas besoin du réseau. La publication parle seulement à l’API de la forge locale.

Les runners ForgeJo (self-hosted) doivent avoir :

- **Go** 1.26.0 ou supérieur (`go version`)
- Accès au code source (git)
- Aucune dépendance réseau au moment du build (compatible air-gap)
- `CGO_ENABLED=0` → pas besoin de gcc / libc de développement
- Pour publier une release : le secret du dépôt `F2F_RELEASE_KEY`, et un accès à l’API ForgeJo de l’instance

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
| `windows-amd64` | windows | amd64 | x86_64 | Client Windows 10/11 |
| `freebsd-amd64` | freebsd | amd64 | x86_64 | Client FreeBSD x86_64 |
| `freebsd-arm64` | freebsd | arm64 | aarch64 | Client FreeBSD ARM64 |
| `darwin-amd64` | darwin | amd64 | x86_64 | Client macOS Intel |
| `darwin-arm64` | darwin | arm64 | aarch64 | Client macOS Apple Silicon |

> **Serveur :** le serveur est prévu pour Linux. Les workflows de forge construisent uniquement les serveurs Linux. Les clients Windows, FreeBSD et macOS restent des cibles distinctes.

> **Client macOS :** les workflows compilent sans CGO, donc le binaire publié tourne sans icône dans la barre de menus. Une compilation sur Mac avec CGO conserve cette icône.

## Ajouter une cible

Dans `scripts/build.sh`, ajoute une ligne `GOOS GOARCH nom-du-dossier`. Les workflows GitHub et ForgeJo appellent ce script, donc la nouvelle cible est construite sans autre liste.

```bash
"linux 386 linux-386"
```

Puis commit. Les workflows produiront automatiquement les nouveaux binaires.

## Build local (hors CI)

`scripts/build.sh` compile le client pour les cibles du tableau, et le serveur seulement pour Linux, avec `CGO_ENABLED=0`, comme le workflow. Les options `-ldflags` combinent `-s -w` et `scripts/version-ldflags.sh` (commit court, date du commit, `clean` ou `dirty`). Chaque plateforme a son dossier :

```text
builds/linux-amd64/f2f-client
builds/linux-amd64/f2f-server
builds/windows-amd64/f2f-client.exe
builds/freebsd-amd64/f2f-client
builds/darwin-arm64/f2f-client
builds/SHA256SUMS
```

```bash
scripts/build.sh
scripts/build.sh linux-amd64 darwin-arm64
```

Sans argument, les sept cibles sont construites. Un nom limite la construction à cette plateforme. Le dossier de la plateforme est recréé à chaque fois. `builds/` est ignoré par git.

## Manifeste de mise à jour

Les canaux `stable` et `unstable` lisent `manifest.json` et `manifest.json.sig`. La signature Ed25519 couvre les octets exacts du manifeste. Le manifeste porte un numéro `seq` strictement positif, l’heure Unix de la signature. Un client ou un serveur qui a déjà accepté un numéro plus élevé refuse ce manifeste. La clé publique est dans le client. La clé privée reste hors du dépôt, par défaut `~/.config/f2f/release-ed25519.key`, ou `F2F_RELEASE_KEY`.

```bash
scripts/build.sh
go run scripts/sign-release.go -channel stable -dir builds
go run scripts/sign-release.go -channel unstable -dir builds
```

Le script écrit `builds/release-<canal>/` : `manifest.json`, `manifest.json.sig`, les binaires client sous les noms plats `f2f-client-linux-amd64`, `f2f-client-windows-amd64.exe`, `f2f-client-freebsd-amd64`, `f2f-client-darwin-arm64`, etc., et les serveurs Linux `f2f-server-linux-amd64` et `f2f-server-linux-arm64`. Le manifeste ne contient que les serveurs Linux. Une forge publie ces fichiers comme pièces jointes de release. Le canal `stable` utilise la dernière release. Le canal `unstable` utilise la release étiquetée `unstable`. Une source personnalisée sert `{url}/stable/` et `{url}/unstable/`.

Sur GitHub, le canal `stable` lit `/releases/latest/download/manifest.json`. Sur ForgeJo, il lit `/releases/download/latest/manifest.json`. Les deux forges servent `unstable` sous `/releases/download/unstable/manifest.json`. GitHub répond par une redirection vers une adresse signée ; le client et le serveur la suivent. Un binaire publié peut atteindre 64 Mio.

Sur GitHub, un push vers `main` republie la préversion `unstable` avec le manifeste signé. Sur ForgeJo, ce push peut viser `main` ou `master`. Une pull request venue d’un autre dépôt ne s’exécute pas sur le runner `self-hosted` qui détient ensuite la clé de release. La clé privée hexadécimale doit être le secret du dépôt `F2F_RELEASE_KEY`. Cette préversion ne devient pas la dernière release.

Une release `stable` part d’un tag `v*`, par exemple `v0.1.0`, poussé à la main :

```bash
git tag v0.1.0
git push origin v0.1.0
```

Le workflow de release teste, compile, signe le manifeste `stable`, puis crée la release de ce tag. Elle n’est pas une préversion. Les pièces jointes sont le manifeste, sa signature, les clients, les serveurs Linux déjà couverts par le manifeste, et `SHA256SUMS`. Une release déjà publiée n’est pas remplacée. Le tag doit pointer vers un commit qui contient déjà ce workflow. La préversion `unstable` publie le même manifeste signé, donc aussi les serveurs Linux. Les workflows ne construisent pas de serveur hors Linux.

## Artifacts

Après un run GitHub ou ForgeJo de `build.yml` réussi, l’artefact `f2f-builds` contient `builds/`. Une release `stable` est sur la page Releases du dépôt.
