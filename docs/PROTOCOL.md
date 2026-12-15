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
| POST | `/v1/presence` | Heartbeat / enregistrement. Le payload signé est `endpoint\|public_key`, ou `endpoint\|public_key\|pseudonyme` si le nom n’est pas vide (32 caractères au plus, sans caractère de contrôle). Le champ `version` (commit, date, `clean` ou `dirty`) n’est pas signé. Le serveur l’écrit dans le journal à l’arrivée et, au plus une fois par minute, en cas de refus. La réponse 204 porte l’en-tête `X-F2f-Version` seulement si le pair est accepté. Corps limité à 16 Kio. Seule cette route inscrit un pair dans la communauté. |
| GET | `/v1/peers` | Liste des pairs de la communauté |
| GET | `/v1/peer-events` | Attente (20 s au plus) des changements de présence : arrivée, départ, timeout, changement de pseudonyme ou d’adresse. `since` est le dernier `seq` reçu. `reset` demande de relire `/v1/peers`. Signature sur le payload `events`. |
| POST/GET | `/v1/signal` | Signaling (DIAL, messages opaques). POST : corps 256 Kio au plus, file de 20 par destinataire. GET signé sur `signal-poll`. Une communauté inconnue renvoie une liste vide et n’est pas créée. |
| POST | `/v1/relay` | Mode fallback pour chat, messages privés et mur. Le destinataire doit être présent. Corps 2 Mio au plus. Même file de 20. |
| POST | `/v1/mod` | Silence / kick / ban (créateur uniquement) |
| POST | `/v1/community/leave` | Le pair signé quitte la communauté. S’il en est le créateur, le rôle est libéré. Son index de fichiers est retiré. |
| POST | `/v1/community/transfer` | Le créateur signe `transfer\|{peer}` pour donner le rôle à un pair présent et non banni. |
| GET | `/v1/role` | Rôle du pair (`creator` / `member`) |
| POST | `/v1/index` | Stockage d’un index de fichiers **chiffré** |
| POST/GET | `/v1/wall` | Mur chiffré en chaîne d’ajouts (AES-GCM, opaque). `kind` vaut `msg`, `react`, `report`, `delete` ou `drop`. La signature d’un ajout est `wall\|prev\|kind\|` suivi du base64 du chiffré. Un retrait est `wall-drop\|hash`. Un POST sans `kind` (ancien blob entier) répond 400. `prev` doit être le dernier hash, sinon 409 `conflict` et ce hash. Retirer un enregistrement ne change pas ce hash : le GET l’omet, le bout de chaîne reste le dernier `seq`, y compris s’il est caché. Le modérateur ou l’auteur peut retirer. Si le mur est réservé (`wallpost` = `mod`), `msg` n’est accepté que du modérateur. Plafonds généreux : corps HTTP 1 Mio, enregistrement 700 Kio, chaîne 48 Mio et 4 000 enregistrements (les retirés comptent). Au-delà : 413. GET renvoie `tip`, `legacy` (ancien blob, parfois vide) et `records`. Il n’est pas limité en débit. Le journal `wall reload` / `wall reload spam` est inchangé (plus de 12 GET par minute). POST : 5 req/s par adresse (rafale 40) et 2 req/s par clé (rafale 30). |
| POST | `/v1/community/hook` | Réglage du webhook de mur, signé par le créateur. Le payload est `hook\|enable`, `hook\|rotate`, `hook\|disable`, `hook\|status` ou `hook\|pull`. |
| POST | `/v1/hook/{token}` | Dépôt public d’un avis de workflow. Le jeton est secret ; le serveur n’en garde que l’empreinte SHA-256. |
| POST | `/v1/bot` | Assistant (Ollama **expérimental**, optionnel). Le champ optionnel `language` (`fr_FR` ou `en_US`, non signé) choisit le texte de `/help`. `/status` commence par la version du serveur. Il indique ensuite à tout membre la charge (`ok`, `warn` dès 1 par cœur, `crit` dès 2) et le disque (`warn` sous 20 % ou 2 Gio, `crit` sous 10 % ou 1 Gio). La mémoire vive suit ces mêmes niveaux et ne répond qu’au créateur, avant les services, puis la place des index s’ils sont en mémoire. Ollama est sur sa propre ligne. Les autres services en échec suivent, sans chemin ni texte d’erreur. `/info part`, `/info mem`, `/info gpu`, `/info load`, `/info temp` et `/info ollama` ne répondent qu’au modérateur (partitions, mémoire, cartes, charge et durée de fonctionnement, température du processeur, modèle). Les arguments des processus et l’adresse du service ne sont pas renvoyés. Une lecture par pair toutes les 2 secondes. Le chiffre n’est écrit qu’en `crit`. `/diag` décrit la présence et l’âge des signaux ; le client y ajoute la latence mesurée et les liaisons directes ou en relais. Seule cette commande déclenche le diagnostic. `/clear` vide la conversation locale avec l’assistant et, pour ce pair seulement, retire les échanges récents qui formeraient le contexte du prochain appel au modèle. Une réponse déjà en cours ne réécrit pas ce contexte. La réponse est vide. Le client local répond `context` (502) s’il n’obtient pas cette confirmation ; le message n’est pas journalisé. Une question libre, quand Ollama répond, est accompagnée des sections entières qui correspondent dans les guides compilés dans le serveur (guide utilisateur, installation du client, webhooks ; guide du modérateur si l’auteur est le créateur). Au plus deux sections partent. Le guide administrateur n’entre pas dans le prompt. `/claim` donne le rôle de créateur au pair signé lorsque ce rôle est libre. Le nom après `/claim` est ignoré : la requête est déjà liée à `community_id`. |
| POST | `/v1/moderate-text` | Évaluation d’un texte. Le corps porte `text`, `community_id`, `peer_id`, `timestamp`, `public_key` et `signature`. La signature couvre `moderate`, un saut de ligne, et le SHA-256 hexadécimal du texte. Le texte fait au plus 4 000 caractères, n’est pas journalisé, et n’entre pas dans les octets signés. Une adresse est limitée à une requête toutes les 2 secondes, rafale de 4. La réponse est `action` (`allow`, `warn`, `censor`, `ban` ou `unavailable`), `reason`, `level`, `admin`, `community`. Le modèle, s’il répond, est lu sur le premier mot seulement : YES autorise, NO ou NON refuse. Une réponse floue autorise. La consigne ajoutée après la règle demande de ne pas inventer d’interdiction et de préférer YES en cas de doute. Sans `ollama_url`, une courte liste de mots-clés s’applique. Le client n’appelle cette route pour une publication de mur que lorsque `ollama_up` est vrai. |
| GET/POST | `/v1/community/word-filter` | Filtre de mots du salon, du chat privé et de l’assistant. `GET /v1/info` publie `filter_words` (vrai si la clé est absente de la configuration, faux si `"filter_words": false`). La lecture est signée `wordfilter-read` par n’importe quel pair et renvoie `enabled` et `override` (`""`, `on` ou `off`). L’écriture est signée `wordfilter|on` ou `wordfilter|off`, par le modérateur. Un réglage explicite l’emporte sur le serveur, dans les deux sens. Sans réglage, les clients suivent `filter_words`. Le serveur ne voit pas le texte. |
| POST | `/v1/blocklist/update` | Déclenchement manuel de mise à jour de blocklist |

Mur, relais, signal et index n’inscrivent pas un pair. Sans présence préalable la réponse est 403 `not a member`. Une clé bannie reçoit 403 `banned`. Une communauté déjà au plafond de clients reçoit 429 `community is full` pour un pair qui n’y est pas. L’identifiant annoncé doit être le SHA-256 de la clé publique, sinon 401. Les POST mur, relais et signal partagent un budget de 5 requêtes par seconde et par adresse, rafale de 40. Le budget de l’index (2/s, rafale 8) est un autre compteur. Le serveur ne lit pas le texte clair.

`POST /v1/bot` accepte `profile` égal à `default` ou `expert`. Le profil expert n’est utilisable que si l’administrateur a configuré `ollama_expert_model` ; le client ne transmet jamais de nom de modèle. Une requête est limitée à 8 000 caractères. Le profil expert est limité à une génération par pair toutes les 30 secondes et une seule génération experte peut tourner à la fois sur le serveur. Les commandes bot ne consomment pas cette limite.

## 4. Chiffrement P2P

1. Handshake : échange d’identités + nonces
2. Clé de session = `HKDF(community_secret, nonces)`
3. Messages chiffrés en AES-256-GCM

Le serveur ne participe pas au chiffrement P2P.

Les messages CHAT et PM sont envoyés avec un identifiant aléatoire de livraison. Le destinataire les déduplique pendant une heure et accuse réception ; sans accusé, l’expéditeur les renvoie sur le lien direct ou par relais. Chaque client conserve au plus 1 000 livraisons en attente et 8 Mio, avec expiration après une heure. Le relais transporte les enveloppes chiffrées avec le secret de communauté. L’option locale persist_chat_outbox (désactivée par défaut) chiffre la file sur disque avec AES-GCM et une clé dérivée de la clé privée d’identité. Elle restaure les messages à remettre après un redémarrage, pas l’historique des conversations.

### Création de communauté

- `GET /v1/community/challenge` renvoie `{challenge, difficulty, expires_in}`. `challenge` est 16 octets aléatoires en hexadécimal, valable 3 minutes, et retiré dès le premier usage.
- `POST /v1/community/create` avec les en-têtes `X-PoW-Challenge` et `X-PoW-Nonce`. Le serveur n’accepte que son propre défi, et vérifie `SHA-256(défi || nonce)` avec **26 bits** de zéros en tête (`protocol.PowDifficulty`). Un défi inventé par le client, déjà utilisé, ou expiré est refusé. Le corps peut aussi porter `peer_id`, `timestamp`, `signature` et `public_key` : le pair signataire devient le créateur tout de suite. Sans cette signature, le premier passage en présence prend le rôle si personne ne l’a encore.
- L’admin peut interdire les créations (`allow_create: false`) : le défi et la création répondent alors 403.
- Les clients consultent `GET /v1/info` pour connaître l’état. La réponse contient aussi `index_memory` (`ok`, `high` à partir de 80 % du budget RAM des index, `full` à 100 %), `index_memory_percent`, `ollama` (`true` seulement si `ollama_url` est renseigné) et `ollama_up` (`true` seulement si cet endpoint a répondu à un contrôle ou à une génération), et `filter_words` (vrai si la clé est absente de la configuration). L’adresse n’est pas renvoyée. Le serveur journalise ces paliers. Le client ne l’affiche qu’au créateur de la communauté. Sans endpoint, `POST /v1/community/mod` est refusé. `GET` et `POST /v1/community/wall-post` indiquent si seuls les messages du modérateur sont acceptés sur le mur (`mod_only`). L’écriture est signée `wallpost|mod` ou `wallpost|all`, par le modérateur. La lecture est signée `wallpost-read` et donne aussi l’identifiant du modérateur. Chaque ajout reste opaque : le serveur ne filtre pas le texte à l’intérieur. Il refuse l’écriture d’un pair absent ou banni, et, quand le mur est réservé, un message qui n’est pas du modérateur. Les clients refusent une publication locale d’un membre, ignorent un message pair-à-pair qui n’est pas du modérateur, et laissent les messages déjà connus ainsi que les réactions. Une publication du modérateur, y compris un avis de forge qu’il recopie, passe. `GET /v1/info` ajoute `terms_sha256` (SHA-256 hexadécimal du texte normalisé, ou chaîne vide). Sans clé `terms` dans la configuration, le serveur publie un texte court par défaut. `"terms": ""` n’en publie aucun. `GET /v1/terms` renvoie `{"text":"..."}` sans authentification. Le texte est public, plafonné à 8000 caractères, et n’est pas journalisé. Le client honnête bloque l’interface tant que `terms_accepted` ne correspond pas à ce hash, et redemande l’acceptation si le texte change. Le serveur n’exige pas cette acceptation sur les autres routes.

## 5. Index de fichiers (confidentiel)

- Le client chiffre son index avec une clé dérivée du secret de communauté (`AES-GCM`).
- Compression gzip avant chiffrement.
- Le serveur ne stocke que le blob opaque.
- Expiration automatique des index (défaut **48 h**, paramétrable `index_ttl_hours`). L’horodatage est posé à chaque `POST` : sans lui, un index ne partait jamais.
- Push uniquement au démarrage du client et à l’ajout explicite d’un répertoire.
- Une communauté garde **un index par client autorisé** (`max_clients`, défaut 32). Il n’y a pas de taille fixe par blob : photos et musique produisent de gros index. Sans `persist_indexes`, l’ensemble des index du processus peut occuper **la moitié de la RAM encore disponible** (le chiffre est relu à chaque envoi). Au-delà, le `POST` est refusé. Avec `persist_indexes`, les blobs restent dans SQLite et ne sont pas conservés en mémoire.
- `GET /v1/index` exige la même signature Ed25519 que le POST (peer_id, timestamp, signature, public_key). Il ne crée pas de communauté vide : une communauté inconnue répond un objet vide.
- Les clients surveillent leurs répertoires (poll défaut 5 min) et réindexent localement.
- Dédoublonnage par hash (hash partiel pour les fichiers > 2 Mo).
- Même en cas de compromission du serveur, les noms de fichiers restent illisibles.

## Images dans un message

Un message de chat ou de mur contient au plus une image, sous la forme `[[img:data:image/jpeg;base64,…]]` ou `[[img:data:image/png;base64,…]]`. Le client émetteur décode un JPEG ou un PNG, ramène le plus grand côté à 1 280 pixels et le fichier à 200 Ko, puis réencode dans le même format. Un PNG garde sa transparence. Le GIF et le SVG sont refusés. Chaque client qui reçoit le message refait cette opération avant de l’afficher : un fichier illisible, trop grand, ou d’un autre format, est retiré. Le mur reste chiffré : le serveur ne voit pas l’image.

Une réaction de mur est un code d’emoji (`lol`, `smile`, …) associé aux identifiants des membres qui l’ont choisie. Le nombre affiché est la taille de cette liste. Un second choix du même membre retire son identifiant. Seuls les codes connus sont gardés, et une réaction compte au plus 200 membres. Tout cela est dans le mur chiffré : le serveur ne voit ni l’emoji ni le compte.

### Avis de workflow (GitHub, Forgejo)

Le guide pas à pas (Actions, webhook natif, secret) est dans `docs/WEBHOOKS.md`. Le créateur active une adresse dans les paramètres du client. Le serveur répond une fois avec le jeton (`enable` ou `rotate`). `rotate` remplace l’empreinte : l’ancienne adresse ne marche plus, les avis déjà en file restent. `disable` retire l’empreinte et la file. `status` dit seulement si une adresse existe. `pull` renvoie les avis et les efface. Un pair qui n’est pas le créateur, ou qui est banni, reçoit 403.

`POST /v1/hook/{token}` ne demande pas le secret de communauté. Le chemin est de l’hexadécimal minuscule (64 caractères). Le corps fait au plus 64 Ko.

- `{"text":"…"}` est mis en file (500 caractères au plus). C’est l’appel à utiliser dans GitHub Actions et dans Forgejo.
- Un objet `workflow_run` dont `conclusion` vaut `failure` devient `Échec du workflow {nom} sur {branche}`, plus une URL `https` si elle est courte, sans espace et sans identifiant. Les autres conclusions répondent 204 et ne sont pas mises en file, pour que la forge ne recommence pas.
- Un objet `release` avec `action` `published` ou `created` devient `Nouvelle version {tag}`, avec la même règle d’URL. Les autres actions répondent 204.
- Un autre objet JSON répond 204. Un corps qui n’est pas du JSON répond 400.

Le serveur journalise `hook {id} queued` ou `hook rejected`, jamais le jeton ni le texte. Au plus 12 avis acceptés par communauté et par heure (compteur en mémoire, remis à zéro au redémarrage). Au-delà : 429, rien n’est ajouté. Une adresse qui se trompe de jeton est limitée à environ 30 essais par minute et par IP. La file garde 20 avis ; les plus anciens sont écartés. Le texte reste lisible par le serveur tant que le client du créateur ne l’a pas publié sur le mur chiffré. S’il s’arrête entre le `pull` et cette publication, l’avis est perdu.

## 6. Recherche

- La requête fait entre **2 et 64** caractères. Une requête vide est refusée : elle renvoyait auparavant toute la bibliothèque.
- Au plus **100** fichiers par réponse.
- Un pair ne répond pas à plus d’une recherche toutes les **5 secondes**. L’interface locale applique le même intervalle.
- Index trigrammes local activé seulement au-delà de 20 000 fichiers.
- Priorité aux pairs rapides ; les pairs lents ne sont interrogés que si peu de résultats.
- L’index serveur sert d’accélérateur (blobs opaques). La requête elle-même ne quitte pas les pairs : le serveur n’a rien à en journaliser.

## 7. Mode fallback (relay)

Si la connexion directe entre pairs échoue :
- Le client bascule en mode relay.
- Chat, messages privés et mur sont chiffrés avec le secret de communauté, transitent par `/v1/relay`, puis sont récupérés lors du prochain sondage des signaux.
- **Le partage de fichiers est désactivé**.
- L’UI affiche un avertissement.

Une adresse d’écoute wildcard (`0.0.0.0` ou `[::]`) est remplacée dans la présence par une adresse IPv4 d’interface locale, car une adresse wildcard ne peut pas servir de destination TCP.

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

- Présence : mémoire (TTL ~90 s). Le client la renouvelle toutes les 5 secondes. Le journal du serveur note l’arrivée, le départ (timeout, quit, kick) et la réception d’un index. Un simple renouvellement de présence n’est pas journalisé. L’arrivée, un changement et un refus incluent la version annoncée par le client. Ce n’est pas une preuve du binaire : le champ n’est pas signé. Le journal du client note le passage à `connected` ou `disconnected`, et, après une présence acceptée, une ligne `server version` (une fois, puis seulement si elle change). Une présence refusée ne contient pas la version du serveur. Le pseudonyme éventuel voyage dans cette présence, dans `GET /v1/peers`, et dans `GET /v1/peer-events`. `GET /v1/peers` ne renvoie pas la version. La commande `/peers` de l’assistant l’ajoute sur chaque ligne (ou `unknown` si le pair n’en a pas annoncé).
- Recherche de fichiers : entre pairs seulement. Le message `SEARCH` peut porter `kind` : `image`, `audio`, `video`, `doc` ou `archive`. Absent, tous les types répondent. Un type inconnu est refusé.
- Créateur + bans : SQLite (`f2f.db`)
- Index de fichiers : blobs chiffrés en mémoire
- Aucun message, aucun fichier, aucun secret en clair
