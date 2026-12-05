# Protocole f2f

## 1. Identité

### Communauté
- **Nom** : chaîne lisible
- **Secret** : partagé hors-bande
- **CommunityID** = `SHA-256(nom || "\0" || secret)` (hex)
  - Clé de partition. Sans le secret, impossible de calculer un CommunityID valide.
  - Toutes les opérations serveur sont scopées par CommunityID.

### Pair
- **PeerID** = empreinte de la clé publique Ed25519
- Chaque pair signe ses messages avec sa clé privée.

## 2. Authentification serveur

Toute requête authentifiée contient :
- `community_id`, `peer_id`, `timestamp`, `signature` (Ed25519)
- Payload signé selon l’endpoint

Le serveur vérifie la signature et le timestamp (±5 min).  
Il ne stocke jamais le secret.

**Protection anti-bruteforce** : 10 échecs de signature → lockout progressif  
(5 min → 15 min → 1 h → 6 h → 24 h) par IP + communauté.

## 3. Endpoints principaux

| Méthode | Chemin | Rôle |
|---------|--------|------|
| POST | `/v1/presence` | Heartbeat / enregistrement |
| GET | `/v1/peers` | Liste des pairs de la communauté |
| POST/GET | `/v1/signal` | Signaling (DIAL, messages opaques) |
| POST | `/v1/relay` | Mode fallback (chat/mur uniquement) |
| POST | `/v1/mod` | Silence / kick / ban (créateur uniquement) |
| GET | `/v1/role` | Rôle du pair (`creator` / `member`) |
| POST | `/v1/index` | Stockage d’un index de fichiers **chiffré** |
| POST/GET | `/v1/wall` | Mur permanent chiffré (AES-GCM, opaque pour le serveur) |
| POST | `/v1/bot` | Assistant (Ollama **expérimental**, optionnel) |
| POST | `/v1/moderate-text` | Filtrage selon niveau de modération |
| POST | `/v1/blocklist/update` | Déclenchement manuel de mise à jour de blocklist |

## 4. Chiffrement P2P

1. Handshake : échange d’identités + nonces
2. Clé de session = `HKDF(community_secret, nonces)`
3. Messages chiffrés en AES-256-GCM

Le serveur ne participe pas au chiffrement P2P.

### Création de communauté

- `POST /v1/community/create` avec PoW (`X-PoW-Challenge`, `X-PoW-Nonce`)
- L’admin peut interdire les créations (`allow_create: false`)
- Les clients consultent `GET /v1/info` pour connaître l’état

## 5. Index de fichiers (confidentiel)

- Le client chiffre son index avec une clé dérivée du secret de communauté (`AES-GCM`).
- Compression gzip avant chiffrement.
- Le serveur ne stocke que le blob opaque.
- Expiration automatique des index (défaut **48 h**, paramétrable `index_ttl_hours`).
- Push uniquement au démarrage du client et à l’ajout explicite d’un répertoire.
- `GET /v1/index` exige la même signature Ed25519 que le POST (peer_id, timestamp, signature, public_key).
- Les clients surveillent leurs répertoires (poll défaut 5 min) et réindexent localement.
- Dédoublonnage par hash (hash partiel pour les fichiers > 2 Mo).
- Même en cas de compromission du serveur, les noms de fichiers restent illisibles.

## 6. Recherche

- Index trigrammes local activé seulement au-delà de 20 000 fichiers.
- Priorité aux pairs rapides ; les pairs lents ne sont interrogés que si peu de résultats.
- L’index serveur sert d’accélérateur, les pairs restent toujours interrogés.

## 7. Mode fallback (relay)

Si la connexion directe échoue :
- Le client bascule en mode relay.
- Chat et mur transitent par `/v1/relay`.
- **Le partage de fichiers est désactivé**.
- L’UI affiche un avertissement.

## 7. Téléchargement multi-sources

- Un fichier peut être téléchargé en parallèle depuis plusieurs pairs.
- Découpage en ranges.
- Score de pairs (moyenne mobile de la vitesse) : les pairs rapides sont privilégiés.
- Bascule automatique : si un pair devient injoignable, le range restant est réassigné à un autre pair connecté.

## 8. Isolation

- Un serveur / un client peuvent gérer N communautés.
- Aucune donnée n’est partagée entre CommunityID différents.
- Les clés de session P2P sont dérivées par communauté.

## 9. Stockage serveur

- Présence : mémoire (TTL ~90 s)
- Créateur + bans : SQLite (`f2f.db`)
- Index de fichiers : blobs chiffrés en mémoire
- Aucun message, aucun fichier, aucun secret en clair
