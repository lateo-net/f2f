# Installation du serveur f2f

Serveur de découverte, signaling, rôles, bot optionnel et blocklist. f2f signifie friend to friend (d’ami à ami).

## Prérequis

- Linux + systemd (recommandé)
- Go 1.21+ pour compiler
- Optionnel : Ollama (bot LLM)

## Compilation

```bash
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o f2f-server ./cmd/server
sudo cp f2f-server /usr/local/bin/
```

`scripts/build.sh` et l’intégration continue gravent la même version. Un `go build` ou un `go run` lancé dans le dépôt la lit dans git au démarrage. Un binaire copié hors du dépôt sans ces options journalise `unknown unknown unknown`.

## Utilisateur et répertoires

```bash
sudo useradd -r -s /usr/sbin/nologin f2f
sudo mkdir -p /etc/f2f /var/lib/f2f
sudo chown f2f:f2f /var/lib/f2f
```

## Configuration

```bash
sudo cp examples/f2f-server.json /etc/f2f/server.json
sudo nano /etc/f2f/server.json
```

Principaux champs :
- `listen` : adresse d’écoute (défaut `:8080`)
- `db` : chemin SQLite
- `ollama_url` : vide = bot sans génération LLM
- `ollama_model` : nom du modèle connu d’Ollama. Sans cette clé, le serveur prend `ministral-3:3b`. En production, l’administrateur peut choisir `gemma4:e4b` ou un modèle plus grand (jusqu’à environ 20 milliards de paramètres) dont la fenêtre de contexte couvre le prompt.
- `ollama_expert_model` : tag de modèle présent dans Ollama, défini par l’administrateur et sélectionnable par un membre dans le chat privé du bot. Vide ou identique à `ollama_model`, le choix expert est désactivé.
- `ollama_decision_model` : tag réservé à un futur modèle décisionnel. Il est affiché par `/info llm`, mais n’est pas encore chargé ni utilisé.
- `mod_level` : `off` | `warn` | `censor` | `ban`
- `filter_words` : masquage des grossièretés dans les chats. Absent ou `true` l’active. `false` le coupe, sauf si le modérateur d’une communauté le rallume
- `blocklist` : fichier local (format PeerGuardian ou texte)
- `auto_bluetack_level1` : `false` par défaut (air-gap friendly)
- `blocklists` : URLs supplémentaires (optionnel)
- `ip_whitelist` : plages CIDR IPv4/IPv6 autorisées uniquement ; vide ou absent désactive la restriction

Les variables d’environnement (surchargent le fichier) :
- `F2F_CONFIG` — chemin du fichier JSON
- `F2F_LISTEN`
- `F2F_DB`
- `F2F_MOD` (off|warn|censor|ban)
- `F2F_MOD_PROMPT` — prompt de politique personnalisé
- `F2F_BLOCKLIST`
- `F2F_IP_WHITELIST` — plages CIDR séparées par des virgules ; `none` désactive la whitelist
- `F2F_AUTO_BLUETACK=1`
- `OLLAMA_URL`, `OLLAMA_MODEL`, `OLLAMA_EXPERT_MODEL`

Aucune option en ligne de commande n’est nécessaire (sauf `-config`).

## Service systemd (Linux)

```bash
sudo cp examples/f2f-server.service.example.txt /etc/systemd/system/f2f-server.service
sudo systemctl daemon-reload
sudo systemctl enable --now f2f-server
```

## Service rc.d (FreeBSD)

```bash
sudo cp examples/f2f-server.rc.example.txt /usr/local/etc/rc.d/f2f
sudo chmod +x /usr/local/etc/rc.d/f2f
sudo pw useradd f2f -s /usr/sbin/nologin -d /nonexistent
sudo mkdir -p /usr/local/etc/f2f /var/lib/f2f
sudo chown f2f:f2f /var/lib/f2f
sudo sysrc f2f_enable=YES
sudo service f2f start
```

Vérification :

```bash
sudo service f2f status
curl http://127.0.0.1:8080/health
```

## Sécurité

- Filtrage IP : bogons intégrés et blocklists configurées ; whitelist CIDR facultative, décrite dans le [guide administrateur](ADMIN-GUIDE.md#whitelist-dadresses-ip)
- Limitation progressive des échecs de signature
- Index de fichiers et mur conservés chiffrés
- Les avis de workflow en attente sont temporairement lisibles par le serveur jusqu’à leur publication sur le mur ; voir le [guide des webhooks](WEBHOOKS.md)

## Mise à jour

```bash
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o f2f-server ./cmd/server
sudo systemctl stop f2f-server
sudo cp f2f-server /usr/local/bin/
sudo systemctl start f2f-server
```

La base SQLite conserve créateurs et bans.
