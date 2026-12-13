# Installation du client f2f

Client f2f (friend to friend, d’ami à ami, et non face to face), multi-communautés.  
Tourne en arrière-plan, UI web sur localhost.

## Prérequis

- Go 1.21+ pour compiler
- Aucune dépendance système particulière

## Compilation

```bash
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o f2f-client ./cmd/client
```

`scripts/build.sh` et l’intégration continue gravent la même version (commit, date, `clean` ou `dirty`). Un `go build` ou un `go run` lancé dans le dépôt la lit dans git au démarrage. Un binaire copié hors du dépôt sans ces options journalise `unknown unknown unknown`. Après une présence acceptée, le client écrit une fois la version du serveur (`server version`).

La mise à jour depuis un dépôt git déclaré est expérimentale et désactivée dans les paramètres. Le détail est dans le guide utilisateur.

## Lancement

```bash
# Terminal
./f2f-client

# Daemon. Sous Windows et macOS, une icône apparaît dans la zone de notification.
./f2f-client -daemon

# Rejoindre une communauté au démarrage
./f2f-client -daemon "amis" "supersecret"
```

- UI : http://127.0.0.1:1337/?token=...
- L’URL complète est affichée dans les logs et écrite dans `f2f-ui.url`
- Sous Windows et macOS, `-daemon` place une icône dans la zone de notification. Le clic ouvre un menu ; **Open UI** lance la page locale dans le navigateur. Le journal indique seulement `open UI`, sans le jeton.
- Sous Linux et FreeBSD, `-daemon` laisse le client tourner sans icône. La page s’ouvre par l’URL des logs ou par `f2f-ui.url`.
- Au démarrage, la configuration effective forme un bloc entre deux rangées de `=`. Chaque ligne commence par `[config]` : dossier, serveur, écoute pair-à-pair, identité, langue, apparence, communautés (nom et identifiant court, sans le secret), partages, téléchargements, limites, index, dépôt Git. Le secret, la clé privée, le jeton de l’interface et l’image d’avatar n’y figurent pas.
- Config : `f2f-config.json` dans le dossier de configuration du compte, créé au premier lancement

`go run` place son binaire dans un dossier temporaire différent à chaque démarrage. La configuration n’y est plus écrite : un redémarrage conserverait sinon ni les communautés, ni les partages, ni l’identité du pair.

| Système | Dossier |
| --- | --- |
| Linux | `~/.config/f2f/` (ou `$XDG_CONFIG_HOME/f2f`) |
| macOS | `~/Library/Application Support/f2f/` |
| Windows | `%AppData%\f2f\` |

Ce dossier contient `f2f-config.json` (communautés, partages, clé du pair), `f2f-ui.url`, `f2f-index.json` et `walls/`. Au premier lancement, un fichier déjà présent à côté d’un binaire installé, dans le répertoire courant, ou à côté d’un ancien `go run` encore sur le disque, est repris s’il contient au moins une communauté ou un partage. `F2F_CLIENT_DIR` force un autre dossier.

## Fonctionnalités

- Découverte via serveur centralisé
- Connexions P2P chiffrées + fallback DIAL / relay
- Interface en onglets : Mur, Chat privé, Chat room, Transferts, Paramètres, Documentation. Avec une communauté déjà connue, l’accueil est le Mur. L’onglet Documentation lit les fichiers Markdown du dépôt quand ils sont à côté du programme, et sinon la copie compilée dans le client.
- Le bandeau indique si le serveur répond. Sans serveur, la découverte des membres et le mur sont indisponibles. Si l’administrateur a publié des conditions d’utilisation, elles s’affichent une fois avant d’utiliser l’interface, et un bouton à droite du titre permet de les relire.
- Live chat + mur permanent
- Recherche et téléchargement de fichiers
  - Reprise automatique
  - Multi-sources parallèle
  - Score de pairs (préférence aux pairs rapides)
  - Bascule automatique de source
- Assistant bot (si le serveur a Ollama, sinon mode basique)
- Modération (modérateur : kick / ban)
- Invitation (bouton → presse-papier)
- Mode relay avec avertissement (fichiers désactivés)

## Configuration

Dans `f2f-config.json` :
- `server_url`
- `communities` (nom + secret)
- `shared_dirs`
- `recent_peers` (mémorisés automatiquement)

## Démarrage automatique

### Linux (systemd user)

`~/.config/systemd/user/f2f-client.service` :

```ini
[Unit]
Description=f2f client

[Service]
ExecStart=%h/bin/f2f-client -daemon
Restart=on-failure

[Install]
WantedBy=default.target
```

```bash
systemctl --user enable --now f2f-client
```

### FreeBSD

```bash
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o f2f-client ./cmd/client
sudo cp f2f-client /usr/local/bin/
# Notifications : pkg install libnotify (optionnel, notify-send)
```

## Windows

Raccourci vers `f2f-client.exe -daemon` dans le dossier Démarrage. L’icône de la zone de notification propose **Open UI** pour rouvrir l’interface.

## Mise à jour

Remplacer le binaire et redémarrer.  
Le dossier de configuration (`~/.config/f2f/` sous Linux) est conservé : communautés, partages, identité et murs locaux.
