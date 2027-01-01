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

Une création autorisée reste limitée à 4 communautés par adresse et par jour, avec une preuve de travail de 26 bits.

Sans `persist_indexes`, les index en mémoire peuvent occuper la moitié de la RAM encore disponible. À partir de 80 %, le serveur avertit le créateur.

La blocklist combine les bogons embarqués, un fichier local, et des listes distantes HTTPS facultatives. `auto_bluetack_level1` reste à `false` par défaut, y compris en air-gap.

`GET /v1/metrics`, `GET /v1/alert` et `POST /v1/blocklist/update` n’acceptent qu’une connexion locale.

## Variables

Les variables surchargent le fichier. Les principales sont `F2F_LISTEN`, `F2F_DB`, `F2F_MOD`, `F2F_MOD_PROMPT`, `F2F_ALLOW_CREATE`, `F2F_BLOCKLIST`, `F2F_IP_WHITELIST`, `F2F_PROXY_TOKEN`, `F2F_ALLOW_LOOPBACK`, `F2F_MAX_CLIENTS`, `F2F_INDEX_TTL_HOURS`, `F2F_METRICS_INTERVAL_MINUTES`, `OLLAMA_URL`, `OLLAMA_MODEL`, `OLLAMA_EXPERT_MODEL` et `OLLAMA_TRANSCRIBE_MODEL`.

`F2F_PROXY_TOKEN` vide : aucun en-tête d’adresse visiteur n’est lu. Le jeton n’est pas journalisé.

## Synchronisation

Au démarrage, le binaire ajoute les clés connues qui manquent, avec leur défaut. Les valeurs présentes restent. L’ancien fichier est recopié en `.prev`. Une clé disparue reste dans le fichier.

Si le fichier n’est pas inscriptible :

```bash
sudo f2f-server -config /etc/f2f/server.json config sync
```

La configuration est relue au démarrage. Redémarre le serveur après une modification.
