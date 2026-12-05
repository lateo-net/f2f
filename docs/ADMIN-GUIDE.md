# Guide administrateur f2f

Ce document s’adresse à la personne qui déploie et administre le serveur f2f.

## Rôle de l’admin

- Déployer et maintenir le serveur de découverte / signaling
- Définir la politique de modération globale
- Gérer la blocklist
- Surveiller les logs
- L’admin **ne voit jamais** les secrets de communauté, le contenu des fichiers, ni le mur en clair

## Installation

Voir `INSTALL-SERVER.md` pour la procédure complète (compilation, utilisateur, systemd).

Résumé :
```bash
go build -o f2f-server ./cmd/server
sudo cp f2f-server /usr/local/bin/
sudo cp examples/f2f-server.service.example.txt /etc/systemd/system/f2f-server.service
sudo systemctl enable --now f2f-server
```

## Configuration

Toute la configuration se fait par **fichier JSON** et/ou **variables d’environnement**.  
Aucun flag métier n’est nécessaire (seul `-config` ou `F2F_CONFIG`).

### Fichier (`/etc/f2f/server.json`)

```json
{
  "listen": ":8080",
  "db": "/var/lib/f2f/f2f.db",
  "ollama_url": "http://127.0.0.1:11434",
  "ollama_model": "llama3.2",
  "mod_level": "warn",
  "index_ttl_hours": 48,
  "allow_create": true,
  "blocklist": "/etc/f2f/blocklist.txt",
  "auto_bluetack_level1": false,
  "blocklists": []
}
```

### Variables d’environnement (surchargent le fichier)

| Variable | Description |
|----------|-------------|
| `F2F_CONFIG` | Chemin du fichier JSON |
| `F2F_LISTEN` | Adresse d’écoute |
| `F2F_DB` | Chemin SQLite |
| `F2F_MOD` | `off` \| `warn` \| `censor` \| `ban` |
| `F2F_MOD_PROMPT` | Prompt de politique personnalisé |
| `F2F_INDEX_TTL_HOURS` | Durée de vie des index en heures (défaut 48) |
| `F2F_ALLOW_CREATE` | `0` ou `false` pour interdire la création de communautés |
| `F2F_BLOCKLIST` | Fichier blocklist local |
| `F2F_AUTO_BLUETACK` | `1` ou `true` pour activer Level1 |
| `OLLAMA_URL` | URL Ollama (vide = bot sans LLM) |
| `OLLAMA_MODEL` | Modèle Ollama |

Les métriques sont historisées dans un fichier séparé (`*.metrics`).  
Les échantillons de plus de **30 jours** sont purgés automatiquement (toutes les 6 h).

### Persistance des index chiffrés

Par défaut les index de fichiers chiffrés restent **en mémoire** (meilleures performances si le serveur a assez de RAM).

Pour les conserver sur disque (redémarrages, serveurs avec peu de RAM) :
```json
"persist_indexes": true
```

### Ranges IP privés (air-gap)

Par défaut les ranges privés (RFC1918 : 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16) sont **autorisés**.  
Indispensable en LAN / air-gap.

Pour les bloquer (serveur exposé sur Internet uniquement) :
```json
"allow_private": false
```

Les exemples de configuration sont dans le dossier `examples/` :
- `examples/f2f-server.json`
- `examples/nginx.conf` (air-gap / mTLS)
- `examples/Caddyfile` (Internet)
- `examples/f2f-server.service.example.txt`

Les utilisateurs peuvent soumettre des templates d’interface (`POST /v1/templates`).  
Ils sont **globaux** (non liés à une communauté) et **strictement filtrés** à l’ingestion (pas de script, pas d’événements, whitelist de balises).

Voir `TEMPLATE-GUIDE.md`.

### Bloquer la création de communautés

```json
"allow_create": false
```
Ou : `F2F_ALLOW_CREATE=0`

Les clients affichent alors « Création de communautés interdite par l’admin ».

## Modération

### Actions de modération (créateur)

Le créateur d’une communauté peut, via `POST /v1/mod` :

| Action | Effet |
|--------|--------|
| `silence` | Empêche le pair d’envoyer des messages jusqu’à une date (`until`) |
| `unsilence` | Lève le silence |
| `kick` | Force la déconnexion |
| `ban` | Exclusion permanente (persistée en SQLite) |

Le silence est stocké en mémoire (`silenced` map) et expiré automatiquement.

## Bot Ollama (expérimental)

L’intégration Ollama est **expérimentale**. Elle est entièrement optionnelle : sans `ollama_url`, le bot reste présent mais sans capacités LLM.

Quand elle est activée :
- Assistance conversationnelle
- Évaluation de contenu (selon le prompt)
- Analyse périodique des anomalies (échecs d’auth + métriques)

Configuration :

- `off` : aucune modération
- `warn` : avertissement
- `censor` : message bloqué
- `ban` : action plus sévère

### Prompt personnalisé (`mod_prompt`)

L’admin décrit la politique attendue. Le LLM (si activé) utilise ce texte pour évaluer les messages.  
Exemples dans `USER-GUIDE.md`.

### Règle la plus stricte

Si le créateur d’une communauté définit son propre niveau / prompt, **le plus strict des deux l’emporte**.

### Endpoint utile

- `POST /v1/moderate-text` — évaluation d’un texte (utilisé par les clients et le bot)
- `POST /v1/community/mod` — le créateur définit le niveau et le prompt de sa communauté

## Blocklist

- Bogons embarqués (toujours actifs)
- Fichier local (format PeerGuardian ou texte)
- Listes distantes optionnelles
- `auto_bluetack_level1` : **désactivé par défaut** (compatible air-gap)
- Mise à jour manuelle : `POST /v1/blocklist/update`

## Sécurité

- Anti-bruteforce : 10 échecs de signature → lockout progressif (5 min → 24 h)
- Index de fichiers et mur stockés **chiffrés** (AES-GCM dérivé du secret)
- Aucun secret de communauté n’est conservé
- Bind recommandé sur une interface contrôlée

## Reverse proxy

Le serveur f2f écoute par défaut sur `:8080`.  
En production, place-le derrière un reverse proxy.

### Recommandation

| Environnement | Reverse proxy | Raison |
|---------------|---------------|--------|
| **Internet** | **Caddy** | TLS automatique (Let’s Encrypt), configuration minimale |
| **Air-gap / LAN fermé** | **Nginx** | Certificats gérés par l’entité, pas de dépendance externe |

Caddy peut techniquement utiliser des certificats internes, mais Nginx reste le choix le plus simple et le plus répandu dans les environnements air-gap avec une CA d’entreprise.

### Nginx (air-gap / CA interne + mTLS)

Chemins typiques sur RHEL / CentOS / Fedora :
- Certificats serveur : `/etc/pki/srv-certs/`
- CA de confiance : `/etc/pki/ca-trust/source/anchors/`

`/etc/nginx/conf.d/f2f.conf` :

```nginx
server {
    listen 443 ssl;
    server_name f2f.internal.example;

    ssl_certificate     /etc/pki/srv-certs/f2f.crt;
    ssl_certificate_key /etc/pki/srv-certs/f2f.key;

    # mTLS : exige un certificat client signé par la CA interne
    ssl_client_certificate /etc/pki/ca-trust/source/anchors/internal-ca.crt;
    ssl_verify_client on;
    ssl_verify_depth 2;

    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_prefer_server_ciphers on;

    location / {
        if ($ssl_client_verify != SUCCESS) {
            return 403;
        }

        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Client-DN $ssl_client_s_dn;

        proxy_read_timeout 60s;
        proxy_send_timeout 60s;
    }
}
```

```bash
# Certificats serveur
sudo mkdir -p /etc/pki/srv-certs
sudo cp f2f.crt f2f.key /etc/pki/srv-certs/
sudo chmod 600 /etc/pki/srv-certs/f2f.key

# CA interne (pour vérifier les certificats clients)
sudo cp internal-ca.crt /etc/pki/ca-trust/source/anchors/
sudo update-ca-trust

sudo nginx -t && sudo systemctl reload nginx
```

### SELinux (RHEL / CentOS / Fedora / Rocky / Alma)

Sur un système Red Hat avec SELinux en mode enforcing, Nginx (type `httpd_t`) ne peut pas lire des certificats dans un contexte arbitraire.

#### Contexte des certificats serveur

```bash
# Contexte adapté aux certificats utilisés par httpd/nginx
sudo semanage fcontext -a -t cert_t "/etc/pki/srv-certs(/.*)?"
sudo restorecon -Rv /etc/pki/srv-certs

# Vérification
ls -lZ /etc/pki/srv-certs/
# Attendu : unconfined_u:object_r:cert_t:s0  (ou system_u)
```

#### Autoriser Nginx à se connecter au backend local

```bash
# Nginx → 127.0.0.1:8080
sudo setsebool -P httpd_can_network_connect on
```

#### Ports

Si f2f écoute sur un port non standard côté proxy :

```bash
sudo semanage port -a -t http_port_t -p tcp 8080
# ou, si déjà défini :
sudo semanage port -m -t http_port_t -p tcp 8080
```

#### Vérification

```bash
# Mode
getenforce

# Alertes récentes
sudo ausearch -m avc -ts recent | grep nginx
# ou
sudo journalctl -t setroubleshoot --since "5 min ago"
```

Si une alerte apparaît, `sealert -l <id>` propose souvent la commande `restorecon` ou le booléen manquant.

#### Résumé SELinux

| Élément | Contexte / booléen |
|---------|-------------------|
| Certificats serveur | `cert_t` |
| Clé privée | `cert_t` + mode `600` |
| Connexion Nginx → backend | `httpd_can_network_connect` |
| Port 8080 (si exposé) | `http_port_t` |

Les clients doivent présenter un certificat signé par `internal-ca.crt`.  
Nginx refuse la connexion (`403`) si le certificat est absent ou invalide.

### Caddy (Internet)

`Caddyfile` :

```caddy
f2f.example.com {
    encode gzip
    reverse_proxy 127.0.0.1:8080 {
        header_up X-Real-IP {remote_host}
    }
    header {
        -Server
    }
}
```

Caddy obtient et renouvelle automatiquement le certificat Let’s Encrypt.

```bash
caddy reload
```

### Recommandations communes

- Termine le TLS au reverse proxy
- Fais écouter f2f uniquement sur `127.0.0.1:8080`
- N’expose pas le port 8080 directement
- En air-gap : pas de `auto_bluetack_level1`, utilise un fichier blocklist local

## Logs

```bash
journalctl -u f2f-server -f
```

Messages importants :
- Création de communauté approuvée
- Lockouts
- Chargement de blocklists
- Erreurs Ollama

## Maintenance

### Sauvegarde
```bash
sudo cp /var/lib/f2f/f2f.db /var/lib/f2f/f2f.db.bak
```

### Mise à jour
```bash
go build -o f2f-server ./cmd/server
sudo systemctl stop f2f-server
sudo cp f2f-server /usr/local/bin/
sudo systemctl start f2f-server
```

La base SQLite (créateurs, bans, settings) est conservée.

## Dépannage

| Problème | Piste |
|----------|-------|
| Clients ne voient pas les pairs | Vérifier `curl http://127.0.0.1:8080/health` |
| Bot ne répond pas | Vérifier `OLLAMA_URL` et que Ollama tourne |
| Trop de lockouts | Vérifier les horloges (timestamp ±5 min) |
| Air-gap | Laisser `auto_bluetack_level1: false` et utiliser un fichier local |

## Références

- `INSTALL-SERVER.md` — installation
- `PROTOCOL.md` — protocole et isolation
- `USER-GUIDE.md` — guide utilisateurs
- `BUILD.md` — build et CI
- `f2f-server.json.example` — exemple de configuration
