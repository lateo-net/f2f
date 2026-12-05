# Installation du client f2f

Client friend-to-friend multi-communautés.  
Tourne en arrière-plan, UI web sur localhost.

## Prérequis

- Go 1.21+ pour compiler
- Aucune dépendance système particulière

## Compilation

```bash
go build -o f2f-client ./cmd/client
```

## Lancement

```bash
# Terminal
./f2f-client

# Daemon / tray
./f2f-client -daemon

# Rejoindre une communauté au démarrage
./f2f-client -daemon "amis" "supersecret"
```

- UI : http://127.0.0.1:1337/?token=...
- Token affiché dans les logs au démarrage (ou dans `f2f-config.json`)
- Config : `f2f-config.json` (créé automatiquement)

## Fonctionnalités

- Découverte via serveur centralisé
- Connexions P2P chiffrées + fallback DIAL / relay
- Live chat + mur permanent
- Recherche et téléchargement de fichiers
  - Reprise automatique
  - Multi-sources parallèle
  - Score de pairs (préférence aux pairs rapides)
  - Bascule automatique de source
- Assistant bot (si le serveur a Ollama, sinon mode basique)
- Modération (créateur : kick / ban)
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
go build -o f2f-client ./cmd/client
sudo cp f2f-client /usr/local/bin/
# Notifications : pkg install libnotify (optionnel, notify-send)
```

## Windows

Raccourci vers `f2f-client.exe -daemon` dans le dossier Démarrage.

## Mise à jour

Remplacer le binaire et redémarrer.  
`f2f-config.json` et le dossier `walls/` sont conservés.
