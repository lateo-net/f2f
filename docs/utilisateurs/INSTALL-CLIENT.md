# Installation du client f2f

> **Pages liées :** [index de la documentation](../../README.md) · [guide utilisateur](USER-GUIDE.md) · [appels vocaux](VOICE.md) · [installation du serveur](../administrateurs/INSTALL-SERVER.md)

## Prérequis

- Facultatif : `notify-send` sous Linux pour les notifications, et `xdg-open` pour ouvrir l’interface ou un dossier
- Facultatif, pour le canal `dev` : `git`, et `go` si le client doit être recompilé

## Binaire signé

Il est recommandé d'utiliser le binaire de la release signée. La signature Ed25519 couvre `manifest.json`. Le manifeste donne l’empreinte SHA-256 de chaque fichier.

La dernière release `stable` sera servie sous `https://github.com/lateo-net/f2f/releases/latest/download/`.
> Aucune release stable n’a été publiée à ce jour, utilise la préversion.

La préversion signée `unstable` est disponible sous `https://github.com/lateo-net/f2f/releases/download/unstable/`.
> Elle correspond à la toute dernière version du code, peut présenter diverses régressions et briser la compatibilité avec les précédentes versions.

| Système | Fichier |
| --- | --- |
| Linux amd64 | `f2f-client-linux-amd64` |
| Linux arm64 | `f2f-client-linux-arm64` |
| Windows amd64 | `f2f-client-windows-amd64.exe` |
| FreeBSD amd64 | `f2f-client-freebsd-amd64` |
| FreeBSD arm64 | `f2f-client-freebsd-arm64` |
| macOS Intel | `f2f-client-darwin-amd64` |
| macOS Apple Silicon | `f2f-client-darwin-arm64` |

Télécharge `manifest.json`, `manifest.json.sig` et le fichier de ta plateforme. Vérifie la signature, puis l’empreinte, avant de lancer le fichier.

Clé publique de release :

```text
-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEANwjDtQKfjjtDscdX1yLEK30fnwR1TaU3iTuku8o5ynk=
-----END PUBLIC KEY-----
```

Sous Linux, avec la préversion `unstable` et un client amd64 :

```bash
base=https://github.com/lateo-net/f2f/releases/download/unstable
curl -fsSLO "$base/manifest.json"
curl -fsSLO "$base/manifest.json.sig"
curl -fsSLO "$base/f2f-client-linux-amd64"
cat > f2f-release.pub <<'EOF'
-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEANwjDtQKfjjtDscdX1yLEK30fnwR1TaU3iTuku8o5ynk=
-----END PUBLIC KEY-----
EOF
openssl pkeyutl -verify -pubin -inkey f2f-release.pub -rawin -in manifest.json -sigfile manifest.json.sig
sha256sum f2f-client-linux-amd64
chmod +x f2f-client-linux-amd64
mv f2f-client-linux-amd64 f2f-client
```

`openssl` doit afficher que la signature est vérifiée. L’empreinte doit être celle de `f2f-client-linux-amd64` dans `manifest.json`. Sous macOS, `shasum -a 256` remplace `sha256sum`. Sous Windows, `Get-FileHash -Algorithm SHA256` donne la même empreinte, en majuscules.

Une empreinte ou une signature qui ne correspond pas : n’exécute pas le fichier.

## Lancer

```bash
./f2f-client -daemon
```

Sous Windows, renomme le fichier en `f2f-client.exe`, puis lance `f2f-client.exe -daemon`.

L’interface est `http://127.0.0.1:1337/`. L’URL avec le jeton est dans `f2f-ui.url`. `-debug` ajoute les durées HTTP et le détail des messages. Hors debug, le journal n’écrit ni le texte des messages ni le nom des fichiers. Il écrit `connected to` ou `disconnected from` selon la sonde `GET /v1/info`.

| Système | Dossier |
| --- | --- |
| Linux | `~/.config/f2f/` |
| macOS | `~/Library/Application Support/f2f/` |
| Windows | `%AppData%\f2f\` |

`F2F_CLIENT_DIR` force un autre dossier. Ce dossier contient la configuration, l’index, les murs locaux et les thèmes déjà récupérés.

Sous Windows, `-daemon` ajoute une icône et **Open UI**. Sous macOS, seule une compilation locale avec CGO affiche l’icône de la barre de menus. Le binaire publié, compilé sans CGO, se lance sans cette icône.

## Compilation locale

La compilation locale reste possible. Elle sort de la chaîne signée : le fichier obtenu n’est pas celui du manifeste, et un arbre modifié peut marquer la version `dirty`. Réserve-la au développement et autres tests, ou à une machine où tu acceptes ce risque. Go 1.26.0 ou plus récent est alors requis.

```bash
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o f2f-client ./cmd/client
./f2f-client -daemon
```

## Réseau

Le navigateur ne parle qu’au client local. Le client parle au serveur. Les fichiers et le chat direct passent ensuite d’un client à l’autre.

| Port | Règle |
| --- | --- |
| `1337/tcp` | Local seulement. Ne pas l’ouvrir ni le rediriger. |
| port du serveur | Sortie vers `443` avec un proxy TLS, ou `8080` sur un réseau fermé. |
| port pair-à-pair | Entrée et sortie TCP. |
| `37888/udp` | Réseau local seulement. Ne pas le rediriger. |

Si l’administrateur a fixé `client_ports`, ouvre ces ports. Sur la box, redirige le port pair-à-pair et fixe `listen_addr`, par exemple `0.0.0.0:40000`. `public_endpoint` indique l’adresse publique réellement redirigée.

Deux clients du même réseau local se joignent en général sans redirection, si le pare-feu accepte le port pair-à-pair et `37888/udp`. L’annonce locale est signée et ne contient ni secret ni identifiant de communauté. Elle n’admet pas une nouvelle connexion à elle seule.

Le client attend jusqu’à 16 secondes `GET /v1/info` et les autres lectures courtes. Au-delà, le serveur est marqué injoignable.

## Reconnexion

Tant que le serveur répond, une nouvelle session directe exige sa liste fraîche. `known-peers.enc` n’est pas une liste d’admission. `known-members.enc` expire après 24 heures.

Une coupure courte n’ouvre pas le secours : le client attend 64 secondes. Ensuite, pendant au plus 48 heures, l’annuaire de pairs peut encore présenter les membres déjà connus. Le mur attend le serveur.

Si une session se ferme alors que la dernière liste est encore fraîche et contient le pair, le client recompose tout de suite. Une seconde fermeture du même lien dans les 8 secondes reprend le délai de 8 secondes. Le keepalive TCP attend 8 secondes, sonde toutes les 8 secondes, et ferme après 4 sondes sans réponse. Un pair incompatible n’est pas recomposé tant que son numéro de compatibilité n’a pas changé ou que le pair n’a pas quitté.

Si une action reçoit `403` `not a member`, le client renvoie la présence et rejoue l’action une fois. Un bannissement ou un silence n’est pas rejoué.

## Configuration

Dans `f2f-config.json` :

- `server_url` : `http` ou `https`, avec un hôte.
- `communities` : nom, secret, identifiant figé.
- `shared_dirs`, `listen_addr`, `public_endpoint`.
- `voice_ice_servers` : serveurs STUN ou TURN facultatifs. Le détail est dans le [guide des appels vocaux](VOICE.md).

## Démarrage automatique

Sous Linux, un service utilisateur peut lancer `f2f-client -daemon` :

```ini
[Unit]
Description=f2f client

[Service]
ExecStart=%h/bin/f2f-client -daemon
Restart=on-failure
UMask=0077
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectKernelLogs=true
ProtectControlGroups=true
ProtectClock=true
ProtectHostname=true
ProtectProc=invisible
RestrictNamespaces=true
RestrictRealtime=true
RestrictSUIDSGID=true
LockPersonality=true
SystemCallArchitectures=native
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK

[Install]
WantedBy=default.target
```

Le dossier personnel reste accessible : la configuration, les partages et les téléchargements y sont. `ProtectHome` n’est donc pas activé.

```bash
systemctl --user enable --now f2f-client
```

Sous Windows, un raccourci vers `f2f-client.exe -daemon` dans le dossier Démarrage suffit.

## Mise à jour

Le serveur publie la source et l’adresse. Tu ne les changes pas. Si le canal n’est pas fixé, tu peux le choisir. Sur un serveur en LAN, le client n’utilise une source que lorsque l’administrateur l’a fournie. **Vérifier automatiquement** compare la source au plus toutes les huit heures. **Installer automatiquement** dépend de cette case. Quand la vérification automatique est cochée, changer le canal relance tout de suite la comparaison.

Les canaux `stable` et `unstable` téléchargent un manifeste signé, puis le binaire si l’empreinte correspond. Le canal `dev` avance le dépôt git en avance rapide seulement. Une adresse `http` affiche un avertissement. Si le serveur ne répond pas, le client garde la dernière politique connue pour cette adresse.

Remplacer le binaire et redémarrer conserve le dossier de configuration.
