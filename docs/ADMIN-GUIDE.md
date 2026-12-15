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
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o f2f-server ./cmd/server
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
  "ollama_model": "ministral-3:3b",
  "ollama_expert_model": "",
  "mod_level": "warn",
  "index_ttl_hours": 48,
  "max_clients": 32,
  "allow_create": true,
  "filter_words": true,
  "blocklist": "/etc/f2f/blocklist.txt",
  "auto_bluetack_level1": false,
  "blocklists": []
}
```

### Conditions d’utilisation

Le champ `terms` est un texte public (8000 caractères au plus). S’il est absent, le serveur publie un texte court : f2f sert à échanger entre personnes qui se connaissent, le mur et les fichiers sont chiffrés, chacun choisit ce qu’il partage, on reste respectueux et on n’essaie pas de casser le service, et accepter signifie que le texte a été lu. Le même texte est dans `examples/f2f-server.json`. `"terms": ""` retire les conditions : ni fenêtre, ni bouton. Un autre texte les remplace. Le client mémorise l’empreinte SHA-256 : modifier le texte demande une nouvelle acceptation. Un texte trop long est ignoré ; le journal de démarrage dit `terms too long, ignored`, sans recopier le texte. Le texte n’est pas journalisé. Il est servi par `GET /v1/terms` sans authentification : n’y mets pas de secret.

Le serveur ne refuse pas les autres actions si le client n’a pas accepté. Un client modifié peut passer la fenêtre. Le contrôle porte sur le client livré avec f2f.

Le fichier n’est relu qu’au démarrage : redémarre le serveur après une modification, puis le client pour afficher la fenêtre.

### Variables d’environnement (surchargent le fichier)

| Variable | Description |
|----------|-------------|
| `F2F_CONFIG` | Chemin du fichier JSON |
| `F2F_LISTEN` | Adresse d’écoute |
| `F2F_DB` | Chemin SQLite |
| `F2F_MOD` | `off` \| `warn` \| `censor` \| `ban` |
| `F2F_MOD_PROMPT` | Prompt de politique personnalisé |
| `F2F_INDEX_TTL_HOURS` | Durée de vie des index en heures (défaut 48) |
| `F2F_MAX_CLIENTS` | Clients autorisés dans une communauté (défaut 32). Un index de fichiers par client. |
| `F2F_ALLOW_CREATE` | `0` ou `false` pour interdire la création de communautés |
| `F2F_BLOCKLIST` | Fichier blocklist local |
| `F2F_AUTO_BLUETACK` | `1` ou `true` pour activer Level1 |
| `OLLAMA_URL` | URL Ollama (vide = bot sans LLM) |
| `OLLAMA_MODEL` | Modèle Ollama |
| `OLLAMA_EXPERT_MODEL` | Modèle expert optionnel, proposé aux membres dans le chat privé du bot |

Les métriques sont historisées dans un fichier séparé (`*.metrics`).  
Les échantillons de plus de **30 jours** sont purgés automatiquement (toutes les 6 h).

### Persistance des index chiffrés

Par défaut les index de fichiers chiffrés restent **en mémoire** (meilleures performances si le serveur a assez de RAM).

Pour les conserver sur disque et **ne plus les garder en mémoire vive** (redémarrage nécessaire) :
```json
"persist_indexes": true
```
Le fichier SQLite porte alors les blobs. Une lecture les charge le temps de la réponse, puis les relâche. Quand la mémoire des index en RAM approche de la limite, le bot le rappelle au créateur de la communauté (`/status`).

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

Les utilisateurs choisissent une apparence dans la liste renvoyée par `GET /v1/templates`. Deux modèles sont toujours présents : `light` (l’apparence d’origine du client) et `dark` (un thème sombre simple). Ils peuvent aussi en soumettre (`POST /v1/templates`).  
Ils sont **globaux** (non liés à une communauté) et **strictement filtrés** à l’ingestion (pas de script, pas d’événements, whitelist de balises). Les images d’habillage sont des PNG, JPEG ou GIF fournis dans l’archive, pas des adresses distantes.

Voir `TEMPLATE-GUIDE.md`.

### Bloquer la création de communautés

```json
"allow_create": false
```
Ou : `F2F_ALLOW_CREATE=0`

Les clients affichent alors « Création de communautés interdite par l’admin ».

Quand la création est autorisée, une même adresse IP peut créer au plus **5 communautés par jour**. Chaque création exige en plus un proof-of-work de 26 bits, sur un défi émis par le serveur, à usage unique et valable 3 minutes. Le calcul est fait par le client (souvent de l’ordre de quelques secondes à une vingtaine de secondes). Un client qui réenvoie un vieux résultat est refusé.

### Index de recherche

La recherche elle-même ne passe pas par le serveur : le texte cherché reste entre les clients. Le serveur ne stocke que l’index chiffré qui sert d’accélérateur.

`POST` et `GET /v1/index` sont limités à **2 requêtes par seconde** et par adresse (rafale de 8).

`max_clients` (défaut **32**, ou `F2F_MAX_CLIENTS`) est le nombre de clients autorisés dans une communauté. Le serveur conserve au plus un index par client autorisé, et refuse un client de plus à la présence.

Il n’y a pas de plafond fixe en octets par index : une bibliothèque de photos ou de musique en produit un gros. La somme de tous les index peut atteindre **la moitié de la RAM encore disponible** sur la machine. Ce chiffre est recalculé à chaque envoi. Au-delà, l’envoi est refusé.

Dès **80 %** de ce budget, le serveur l’écrit dans ses logs (puis au plus toutes les 10 minutes tant que ça dure, et à chaque refus). Le créateur d’une communauté, qui est le modérateur, voit le même avertissement dans son client. Il peut aussi interroger le bot : `/status` ajoute ces lignes pour lui seul. La réponse donne l’utilisation de la RAM de la machine, puis, à la ligne, l’espace pris par les index quand ils sont en mémoire. Les autres membres ne reçoivent pas le chiffre. La même commande commence par la version du serveur, puis indique à tout membre la charge sur une minute et le disque, chacun en `ok`, `warn` ou `crit`. La mémoire vive du créateur suit les mêmes trois niveaux et est écrite avant les services. Ollama a sa propre ligne. Le modérateur peut aussi demander `/info part`, `/info mem`, `/info gpu`, `/info load`, `/info temp` et `/info ollama` : partitions, mémoire, cartes, charge, température du processeur, modèle et état. Les arguments des processus graphiques et l’adresse du service ne sont pas inclus. Un membre ne reçoit pas ces lectures. Pour le disque et la mémoire vive, `warn` est en dessous de 20 % libre ou de 2 Gio, et `crit` en dessous de 10 % libre ou d’1 Gio. Pour la charge, `warn` commence à un point par cœur et `crit` à deux. Le chiffre n’est écrit qu’en `crit`. Les services en échec (Ollama s’il est configuré, base SQLite, listes de blocage demandées) sont aussi indiqués. Le chemin du disque et le texte brut de l’erreur ne sont pas donnés. `GET /v1/info` expose `index_memory` (`ok`, `high` ou `full`) et `index_memory_percent`.

### Relecture des messages signalés

```json
"review_reported": true
```

Désactivé par défaut. Si c’est activé, un message du mur qu’un membre signale est envoyé à l’assistant du serveur (Ollama, si configuré). Le client n’a pas ce réglage : le mur est chiffré, donc seul le client qui signale peut transmettre le texte, et il le fait uniquement parce que le serveur l’exige.

### Filtre de mots dans les chats

```json
"filter_words": false
```

Activé si la clé est absente. `false` demande aux clients de ne pas masquer les grossièretés du salon, du chat privé et de l’assistant. Le modérateur d’une communauté peut imposer l’inverse depuis sa liste de communautés : sa case l’emporte, dans les deux sens. Le journal de démarrage dit `[config] word filter on` ou `off`. `GET /v1/info` publie `filter_words`. Le texte des messages n’est pas journalisé : le masquage se fait dans le client. Quand un mot est remplacé, le client ajoute une ligne en italique qui le dit.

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

Un membre peut quitter (`POST /v1/community/leave`, payload signé `leave`). S’il était le créateur, la colonne `creator` est vidée et le serveur journalise que le rôle est ouvert. La communauté reste. Un autre membre la reprend avec `/claim` auprès du bot. Le créateur peut aussi donner le rôle tout de suite (`POST /v1/community/transfer`, payload `transfer|{peer}`) à un pair présent et non banni. Le départ retire l’index de fichiers de ce pair. Un pair banni peut quand même quitter : l’exclusion reste enregistrée, il ne peut ni reprendre le rôle ni le recevoir.

## Bot Ollama (expérimental)

L’intégration Ollama est **expérimentale**. Elle est entièrement optionnelle : sans `ollama_url`, le bot reste présent mais sans capacités LLM. `ollama_model` est le nom que connaît Ollama. Sans cette clé, le serveur demande `gemma4:e4b`. `ollama_expert_model` est facultatif : il définit le seul modèle alternatif que les membres peuvent choisir, dans le chat privé avec le bot. La sélection est un profil, jamais un nom de modèle fourni par le client. Laisser cette clé vide désactive le choix expert. Si le tag est identique au modèle standard, l’alternative est aussi désactivée. Le modèle standard reste utilisé pour la modération, les commandes, les relectures et par défaut pour le bot. Ollama peut charger le modèle expert lors de sa première requête. Une requête expert peut durer jusqu’à cinq minutes ; le serveur n’en exécute qu’une à la fois et limite chaque membre à une toutes les 30 secondes. Au démarrage, dans le bloc de configuration, le journal dit `[config] ollama not configured` s’il n’y a pas d’adresse, `[config] ollama ok` avec l’adresse et le modèle si le service répond, ou `[config] ollama not responding` si l’adresse est là mais le service ne répond pas. La ligne `[config] text moderation` est le filtrage des textes (`off`, `warn`, `censor`, `ban`). `off` n’évalue rien. Avec un endpoint, l’évaluation passe par Ollama (`via ollama`). Sans endpoint, elle utilise une courte liste de mots-clés (`via keywords`). Quand le service répondait au démarrage, le serveur le revérifie chaque minute. Il écrit `ollama: unreachable` quand il cesse de répondre, puis `ollama: reachable again` quand il répond de nouveau. `/status` suit le même état (`Ollama : en échec` ou l’adresse).

Quand elle est activée :
- Assistance conversationnelle. Le modèle reçoit, en entier, au plus deux sections des guides compilés dans le serveur qui correspondent à la question (guide utilisateur, installation du client, webhooks ; guide du modérateur si l’auteur est modérateur). Le guide administrateur n’est pas envoyé au modèle. Ces sections servent aux questions sur f2f. Une autre question reçoit une réponse normale, sans être ramenée vers les guides. Pour f2f, une commande absente du passage n’est pas inventée.
- Évaluation de contenu (selon le prompt)
- Analyse périodique des anomalies (échecs d’auth + métriques)

Configuration :

- `off` : le mur n’est pas évalué
- `warn` : le message du mur est publié, l’auteur est prévenu
- `censor` : le message du mur n’est pas publié
- `ban` : le message du mur n’est pas publié. Le membre n’est pas exclu. L’exclusion reste `POST /v1/mod`

Cette évaluation a lieu quand le service Ollama répond (`ollama_up`). Le salon et le chat privé ne l’utilisent pas : le client y masque `filters/badwords-fr` ou `filters/badwords-en`, selon la langue de son interface, si `filter_words` est actif et si le modérateur ne l’a pas coupé. Son choix explicite l’emporte aussi quand le serveur a mis `filter_words` à `false`.

### Prompt personnalisé (`mod_prompt`)

L’admin décrit la politique attendue. Le LLM (si activé) utilise ce texte pour évaluer les messages. La consigne ajoutée ensuite précise que YES signifie « autorisé », que le modèle ne doit pas inventer d’autre interdiction, et qu’un doute laisse passer le message. Sans `mod_prompt`, la règle par défaut refuse le sexe explicite, la violence, les menaces et la haine, et laisse passer le reste, y compris une annonce.  
Exemples dans `MODERATOR-GUIDE.md`.

### Règle la plus stricte

Si le créateur d’une communauté définit son propre niveau / prompt, **le plus strict des deux l’emporte**.

### Endpoint utile

- `POST /v1/moderate-text` — évaluation d’un texte, signée sur l’empreinte SHA-256 de ce texte. 4 000 caractères au plus. Une adresse : 1 requête / 2 s, rafale de 4. Le texte et la règle ne sont pas journalisés. Si le service est configuré mais ne répond pas, l’action est `unavailable` et le client ne publie pas le message du mur. Sans `ollama_url`, la route retombe sur une courte liste de mots-clés.
- `GET` et `POST /v1/community/mod` — le modérateur lit ou remplace le niveau et la règle de sa communauté. La signature couvre les deux. Le texte de la règle n’est pas journalisé. Le client l’édite dans **Paramètres**. Sans `ollama_url`, le formulaire de règle est inactif et le POST est refusé. `GET` et `POST /v1/community/wall-post` règlent qui publie sur le mur : `wallpost|mod` réserve la publication au modérateur, `wallpost|all` la rouvre. La lecture est signée par n’importe quel pair (`wallpost-read`) et renvoie aussi l’identifiant du modérateur. Le serveur ne voit toujours pas le texte du mur. Il refuse l’écriture d’un pair qui n’est pas présent, et, quand le mur est réservé, un message qui n’est pas du modérateur. Les clients honnêtes n’affichent pas non plus ce message. Les réactions et les avis relayés par le modérateur restent. `GET` et `POST /v1/community/word-filter` règlent le masquage des grossièretés dans le salon et le chat privé. La lecture est signée `wordfilter-read`. L’écriture, réservée au modérateur, est signée `wordfilter|on` ou `wordfilter|off`. Sans réglage de communauté, les clients suivent `filter_words` (vrai par défaut). Un `on` ou un `off` explicite l’emporte sur le serveur. `GET /v1/info` indique `ollama` (adresse renseignée) et `ollama_up` (endpoint qui a répondu), sans publier l’adresse. Il indique aussi `filter_words`. Dans la liste des participants, **LLM** à côté du bot est vert seulement dans ce second cas.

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
- Configuration effective au démarrage, dans un bloc entre deux rangées de `=`. Chaque ligne commence par `[config]` : écoute, base, métriques, filtrage des textes (`text moderation`, `off` ou un niveau `via ollama` / `via keywords`), création de communautés, relecture des signalements, plages privées, index (mémoire ou disque, nombre par communauté), blocklist locale, nombre de listes distantes, Bluetack Level1, et l’endpoint Ollama (`not configured`, `ok`, `not responding`). Le prompt de modération n’est pas écrit.

## Journal

Le serveur écrit une ligne quand un pair apparaît dans une communauté, quand son adresse, son pseudonyme ou sa version change, quand il part (quitter, exclusion, ou plus aucune présence depuis ~90 s), et quand un index de fichiers chiffré est reçu (pair, communauté, taille). Un renouvellement de présence identique ne produit pas de ligne. La version est le commit court, la date, puis `clean` ou `dirty`. Elle figure aussi sur un refus (signature, bannissement, communauté pleine), au plus une fois par minute pour le même pair, la même raison et la même annonce. La version du serveur n’est envoyée qu’après acceptation, dans l’en-tête `X-F2f-Version`. Un binaire compilé hors du dépôt sans `scripts/version-ldflags.sh` annonce `unknown unknown unknown`.

## Maintenance

### Sauvegarde
```bash
sudo cp /var/lib/f2f/f2f.db /var/lib/f2f/f2f.db.bak
```

### Mise à jour
```bash
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o f2f-server ./cmd/server
sudo systemctl stop f2f-server
sudo cp f2f-server /usr/local/bin/
sudo systemctl start f2f-server
```

La base SQLite (créateurs, bans, settings, templates, mur chiffré, webhooks de workflow) est conservée. Au démarrage, le serveur applique les mises à niveau manquantes et l’écrit dans les logs (`database migration N applied`). Une base ancienne reçoit ainsi les tables `templates`, `walls`, `hooks`, `hook_events` et `wall_records` sans être recréée. Le mur n’est plus seulement en mémoire : il survit à un redémarrage. La migration 4 ajoute la file d’avis GitHub / Forgejo. La migration 5 ajoute la chaîne d’enregistrements du mur. L’ancien blob de la table `walls` est conservé et renvoyé comme préfixe. Le serveur n’y stocke que l’empreinte du jeton, mais le texte de l’avis reste lisible jusqu’à ce que le client du modérateur le publie sur le mur chiffré. Un rechargement (`GET /v1/wall`, environ deux fois par minute) écrit une ligne `wall reload` au plus une fois par minute : adresse, communauté, nombre de lectures sur la minute. Si une adresse en demande plus de 12 en une minute pour la même communauté, la ligne devient `wall reload spam`. Elle n’est répétée qu’une fois par minute. Le contenu chiffré n’y figure pas. Les avis de workflow s’écrivent `hook {communauté} queued` ou `hook rejected`, sans le jeton ni le texte.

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
- `MODERATOR-GUIDE.md` — guide du modérateur de communauté
- `BUILD.md` — build et CI
- `f2f-server.json.example` — exemple de configuration
