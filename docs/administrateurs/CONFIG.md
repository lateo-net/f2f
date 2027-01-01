# Configuration du serveur

La configuration se fait par fichier JSON et variables d’environnement. Le seul argument habituel est `-config`, ou `F2F_CONFIG`.

> **Pages liées :** [guide administrateur](ADMIN-GUIDE.md) · [installation](INSTALL-SERVER.md) · [mises à jour](UPDATES.md) · [bot](BOT.md)

## Fichier

Exemple : `examples/self-hosted/f2f-server.json`. Les clés utiles :

| Clé | Rôle |
| --- | --- |
| `listen` | Écoute, défaut `:8080`. `unix:/chemin` ouvre une socket. |
| `db` | Base SQLite. |
| `allow_create` | `false` interdit les créations. |
| `allow_private` | `true` autorise les plages RFC1918. Défaut `false`. |
| `allow_loopback` | `true` autorise seulement IPv4 `127.0.0.0/8`, pour un test local. Défaut `false`. |
| `allow_hooks` | `false` désactive les webhooks de forge. Défaut `true`. |
| `allow_transcribe` | `false` désactive la transcription, même si un modèle audio est nommé. Défaut `true`. |
| `allow_files` | `false` désactive la recherche et le partage de fichiers. Défaut `true`. |
| `ip_whitelist` | Plages CIDR autorisées. Vide : pas de liste. |
| `client_ports` | Ports pair-à-pair autorisés, de 1025 à 65535. |
| `max_clients` | Membres d’une communauté, défaut 32. |
| `max_index_kib` | Taille d’un index, défaut 32 768. |
| `max_wall_record_kib`, `max_wall_chain_kib`, `max_wall_records` | Plafonds du mur. |
| `persist_indexes` | `true` garde les index dans SQLite, plus en mémoire. |
| `index_ttl_hours` | Durée des copies serveur, défaut 128. |
| `community_items` | Sondages et idées, activés par défaut. |
| `filter_words` | Filtre des chats, activé si la clé est absente. |
| `theme_moderators` | Pairs autorisés à retirer un thème signalé. |
| `voice_room_metadata` | `client`, `hybrid` ou `server`. Défaut `hybrid`. |
| `terms` | Texte public, 8 192 caractères au plus. Une chaîne vide le désactive. |
| `metrics_interval_minutes` | Multiple de 8, défaut 16. |

`allow_loopback` ne change ni `listen`, ni les autres contrôles d’adresse. Ne l’utilise pas pour exposer un serveur.

`allow_files` à `false` fait refuser `GET` et `POST /v1/index`. `GET /v1/info` publie `files`. Le client livré cesse alors de chercher, de partager et de télécharger. Un client modifié peut encore échanger des fichiers en pair-à-pair : le serveur ne voit pas ces trames.

Le modérateur ouvre **Avertissements** dans la barre supérieure. Tant qu’il reste des avertissements, le bouton se distingue et pulse jusqu’à l’ouverture de la fenêtre. La fenêtre classe par gravité l’écoute hors boucle locale, l’absence de jeton de proxy, un port d’écoute non bloqué, un contrôle du pare-feu impossible, `allow_loopback`, `allow_private`, une `ip_whitelist` vide, des `client_ports` libres, `allow_create`, une transcription sans proxy, une source de mise à jour HTTP, un endpoint Ollama hors de la machine, et `review_reported`. Les autres membres ne voient pas cette fenêtre. Le contrôle du pare-feu est une lecture : il ne modifie aucune règle. Un réglage attendu sur un LAN fermé reste indiqué, sans être présenté comme une faute.

Une création autorisée reste limitée à 4 communautés par adresse et par jour, avec une preuve de travail de 26 bits.

Sans `persist_indexes`, les index en mémoire peuvent occuper la moitié de la RAM encore disponible. À partir de 80 %, le serveur avertit le créateur.

La blocklist combine les bogons embarqués, un fichier local, et des listes distantes HTTPS facultatives. `auto_bluetack_level1` reste à `false` par défaut, y compris en air-gap.

`GET /v1/metrics`, `GET /v1/alert` et `POST /v1/blocklist/update` n’acceptent qu’une connexion locale.

## Variables

Les variables surchargent le fichier. Les principales sont `F2F_LISTEN`, `F2F_DB`, `F2F_MOD`, `F2F_MOD_PROMPT`, `F2F_ALLOW_CREATE`, `F2F_BLOCKLIST`, `F2F_IP_WHITELIST`, `F2F_PROXY_TOKEN`, `F2F_ALLOW_LOOPBACK`, `F2F_MAX_CLIENTS`, `F2F_INDEX_TTL_HOURS`, `F2F_METRICS_INTERVAL_MINUTES`, `OLLAMA_URL`, `OLLAMA_MODEL`, `OLLAMA_EXPERT_MODEL` et `OLLAMA_TRANSCRIBE_MODEL`.

`ollama_url` et `OLLAMA_URL` désignent l’endpoint compatible Ollama. En local, l’exemple est `http://127.0.0.1:11434`. Sur Internet, l’exemple est `https://ollama.example`.

`F2F_PROXY_TOKEN` vide : aucun en-tête d’adresse visiteur n’est lu. Le jeton n’est pas journalisé.

## Lecture

```bash
f2f-server -config /etc/f2f/server.json config show
f2f-server -config /etc/f2f/server.json config safety
```

`config show` imprime un tableau ASCII des valeurs actives : fichier, variables d’environnement, puis normalisations. Le jeton de proxy n’est pas recopié. `config safety` imprime un tableau ASCII des mêmes avertissements que la fenêtre **Avertissements** du modérateur, classés par gravité. Le contrôle du pare-feu dépend des privilèges du processus qui lance la commande. Ces lectures ne modifient pas le fichier.

## Synchronisation

Au démarrage, le binaire ajoute les clés connues qui manquent, avec leur défaut. Les valeurs présentes restent. L’ancien fichier est recopié en `.prev`. Une clé disparue reste dans le fichier.

Si le fichier n’est pas inscriptible :

```bash
sudo f2f-server -config /etc/f2f/server.json config sync
```

La configuration est relue au démarrage. Redémarre le serveur après une modification.
