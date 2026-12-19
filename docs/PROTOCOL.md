# Protocole f2f

## Identité

### Communauté
- **Nom** : chaîne lisible
- **Secret** : partagé hors-bande
- **CommunityID** = `SHA-256(nom || "\0" || secret)` (hex)
  - Clé de partition. Sans le secret, impossible de calculer un CommunityID valide.
  - Toutes les opérations serveur sont scopées par CommunityID.

### Pair
- **PeerID** = empreinte de la clé publique Ed25519
- Chaque pair signe ses messages avec sa clé privée.

## Authentification serveur

Toute requête authentifiée contient :
- `community_id`, `peer_id`, `timestamp`, `signature` (Ed25519)
- Payload signé selon l’endpoint

Le serveur vérifie la signature et le timestamp (±5 min).  
Il ne stocke jamais le secret.

**Protection anti-bruteforce** : 8 échecs de signature → lockout progressif  
(5 min → 15 min → 1 h → 6 h → 24 h) par IP + communauté.

## Endpoints principaux

| Méthode | Chemin | Fonction |
|---------|--------|----------|
| POST | `/v1/presence` | Inscription et renouvellement de présence |
| GET | `/v1/peers` | Membres présents dans une communauté |
| GET | `/v1/peer-events` | Changements récents de présence |
| POST/GET | `/v1/signal` | Signalisation P2P et interrogation des signaux |
| POST | `/v1/relay` | Relais des messages quand le P2P échoue |
| POST | `/v1/mod` | Silence, kick, ban et unban (créateur uniquement) |
| POST | `/v1/community/leave` | Départ d’un membre |
| POST | `/v1/community/transfer` | Transfert du rôle de créateur |
| GET | `/v1/role` | Rôle du pair dans la communauté. Signature `role` ; l’identifiant annoncé doit être l’empreinte de la clé |
| GET/POST | `/v1/index` | Lecture et stockage d’index chiffrés |
| GET/POST | `/v1/wall` | Lecture et ajouts au mur chiffré |
| GET/POST | `/v1/community/mod` | Règle de modération d’une communauté |
| GET/POST | `/v1/community/wall-post` | Réglage des droits de publication du mur |
| GET/POST | `/v1/community/word-filter` | Réglage du filtre de mots |
| POST | `/v1/community/hook` | Configuration du webhook de forge |
| POST | `/v1/hook/{token}` | Réception publique d’un avis de forge |
| POST | `/v1/bot` | Commandes et assistant optionnel |
| POST | `/v1/moderate-text` | Évaluation d’un message du mur |
| GET | `/v1/info`, `/v1/terms` | Informations publiques du serveur |
| GET/POST | `/v1/templates` | Liste, historique (25 lignes : id, date, add ou update), identifiants signalés, et dépôt de templates UI |
| POST | `/v1/templates/drop` | Suppression des copies plus anciennes d’un même nom |
| POST | `/v1/templates/report` | Signalement d’un thème envoyé. Signature `template-report\|id`, portée `templates` |
| POST | `/v1/templates/reports` | Liste des signalements de thèmes, réservée à un modérateur |
| POST | `/v1/templates/ignore` | Effacement des signalements d’un thème, demandé par un modérateur. Le thème reste |
| POST | `/v1/templates/remove` | Suppression d’un thème signalé, demandée par un modérateur |
| GET | `/v1/template` | Téléchargement d’un template |
| GET | `/v1/template/preview?id=` | Aperçu d’un thème envoyé : couleurs, JPEG, largeur et hauteur. Pas la feuille de style |
| POST | `/v1/blocklist/update` | Rechargement des blocklists, uniquement depuis une connexion locale |
| GET | `/v1/metrics`, `/v1/alert` | Métriques et dernière alerte, uniquement depuis une connexion locale |

Un thème envoyé peut être signalé avec `POST /v1/templates/report`. La signature couvre `template-report|id` sous la portée `templates`. `light` et `dark` sont refusés. Un même pair ne compte qu’une fois, et 32 signalements au plus sont conservés par thème. `GET /v1/templates` ajoute `reported`, la liste des identifiants signalés, et `created_at`, la date du dernier enregistrement de chaque thème. Le client lit ces dates seulement lorsque `themes_rev` ou `X-F2f-Themes` a changé. Un thème déjà récupéré est appliqué depuis la copie locale. `GET /v1/template` n’est demandé que si cette copie manque, ou si la date du thème actif a changé. `POST /v1/templates/remove` ne retire le thème que si l’appelant est modérateur d’une communauté et que ce thème a été signalé. Sans signalement, le thème reste. `POST /v1/templates/ignore` efface ces signalements et conserve le thème. La signature couvre `template-ignore|id`. Un nouveau signalement le rend de nouveau supprimable. `POST /v1/templates/reports` ajoute `uploader` : le pair qui a signé le dépôt. `author` de `POST /v1/templates` reste un libellé libre. Une signature `template-upload|id` sous la portée `templates`, avec `peer_id`, `timestamp`, `signature` et `public_key`, enregistre ce pair. Le premier pair signé est conservé. Sans ces champs, le dépôt est accepté et cet utilisateur reste vide. Une signature invalide refuse l’enregistrement. `GET /v1/template/preview?id=` renvoie l’aperçu stocké (`color`, `ink`, `image`, `width`, `height`). L’image est un JPEG d’au plus 480 pixels sur son plus grand côté, aux proportions d’origine. Le serveur le crée au dépôt. Toutes les 24 heures, il crée ceux qui manquent encore. `light` et `dark` sont refusés. L’adresse est limitée. Le nettoyage des doublons (`POST /v1/templates/drop`) continue de retirer une copie plus ancienne du même nom.

### Présence et authentification

Les requêtes authentifiées portent `community_id`, `peer_id`, `timestamp` et une signature Ed25519 propre à la route. Le serveur vérifie l’horodatage (±5 minutes) et que `peer_id` est l’empreinte de la clé publique. Seule `POST /v1/presence` inscrit un pair ; les routes de mur, signal, relais et index exigent une présence préalable. Les lockouts après échec de signature sont décrits plus haut. Le verrouillage utilise la même adresse que l’échec, y compris l’adresse visiteur transmise par le proxy local et une adresse IPv6 complète.

Pour la présence, la signature couvre `endpoint|public_key`, avec `|pseudonyme` ajouté si le pseudonyme n’est pas vide. Le corps est limité à 16 Kio. Lorsque `client_ports` n’est pas vide, le port de `endpoint` (`hôte:port` ou `[ipv6]:port`) doit appartenir à une plage ; sinon la réponse est `403` et le texte `port not allowed`, et le pair n’est pas inscrit. Le champ `version` n’est pas signé. Une réponse acceptée est 204 et porte `X-F2f-Version`. Elle peut aussi porter `X-F2f-Index-Refresh` (`1` près de l’échéance, `2` si aucun index n’est déposé) quand le serveur veut l’index de ce client pour cette communauté. `X-F2f-Index-Held: 1` signifie que le serveur a encore une copie. Elle peut être plus ancienne que l’index local : au démarrage, le client renvoie si l’empreinte actuelle diffère du dernier dépôt accepté. `X-F2f-Wall-Rev` est le compteur du mur, et `X-F2f-Signal` vaut `1` ou `0` selon qu’un signal attend ce pair. `X-F2f-Themes` est la révision des thèmes envoyés. Elle change à l’ajout, à un nouvel enregistrement, à un renommage ou à un retrait. Les feuilles de style n’y figurent pas. Ces en-têtes ne contiennent ni noms de fichiers, ni texte du mur, ni message.

`GET /v1/peer-events` attend jusqu’à 20 secondes sur un serveur dédié. Derrière le proxy d’hébergement mutualisé, la réponse est immédiate. Le client fournit le dernier numéro `seq` dans `since` ; `reset` lui demande de relire `/v1/peers`. Sur cet hébergement, un même pair qui redemande la même communauté avant 2 secondes reçoit `429` et le texte `rate limit`.

### Signalisation et relais

`POST /v1/signal` accepte des corps de 256 Kio au plus et conserve jusqu’à 32 signaux par destinataire. `GET` interroge la file avec une signature `signal-poll`. Une communauté inconnue n’est pas créée.

`POST /v1/relay` accepte des corps de 2 Mio au plus. Le destinataire doit être présent ; la file partagée avec les signaux est limitée à 32 messages. Les messages restent chiffrés avec le secret de communauté. Le relais ne transporte pas les fichiers. Un message `PROFILE` sur le lien direct, ou dans ce relais, porte le pseudonyme et, s'il y en a une, une image JPEG ou PNG d'au plus 96 pixels et 32 Ko. Le serveur ne voit pas cette image. Un client n'accepte qu'une mise à jour de ce profil toutes les 30 secondes. Une image qui n'est pas un JPEG ou un PNG est ignorée ; le pseudonyme est quand même retenu.

### Mur

Le mur est une chaîne d’ajouts chiffrés (AES-GCM), pas un blob remplaçable. Un avis `WALL` sur un lien direct ne part que vers un membre de cette communauté, et seulement si ce lien a été ouvert pour elle. Le texte affiché vient de la chaîne du serveur. Les types `kind` sont `msg`, `react`, `report`, `delete`, `ignore` et `drop`. Un ajout signe `wall|prev|kind|` suivi du base64 du texte chiffré ; un retrait signe `wall-drop|hash`. Le texte chiffré d'un `msg` contient le pseudonyme choisi au moment de la publication. Le serveur ne le lit pas. Un ancien message sans ce champ affiche le dernier pseudonyme reçu de ce membre, sinon l'identifiant court. `GET /v1/wall` ne crée pas de communauté en mémoire. Il ajoute `at` sur chaque enregistrement visible : l’heure Unix de son enregistrement. Le client modérateur s’en sert pour dater un signalement. Ce champ n’est pas dans le texte chiffré. Un `ignore` n’est enregistré que si le signataire est le modérateur de cette communauté. Son texte chiffré porte l’horodatage du message. Les clients qui le relisent retirent les signalements déjà vus pour cet horodatage et laissent le message. Un signalement plus récent réapparaît. Un `delete` appliqué par l’auteur ou le modérateur retire aussi ces signalements.

Le champ `prev` doit correspondre au dernier hash. Sinon le serveur répond 409 `conflict` avec le hash attendu. Un retrait ne change pas la tête de chaîne ; les enregistrements retirés comptent toujours dans `seq`. Un ancien POST sans `kind` répond 400.

Le modérateur ou l’auteur peut retirer un enregistrement. Si le mur est réservé au modérateur, seuls ses messages `msg` sont acceptés ; les réactions et avis de forge restent possibles. Plafonds : corps HTTP 1 Mio, enregistrement 700 Kio, chaîne 48 Mio et 4 096 enregistrements (retraits compris). Le POST est limité à 5 requêtes/s par adresse (rafale 40) et 2 requêtes/s par clé (rafale 30).

### Modération et bot

`POST /v1/moderate-text` reçoit le texte, la communauté, l’identité et une signature couvrant `moderate\nSHA-256(texte)`. Le texte est limité à 4 096 caractères et n’est pas journalisé. La réponse contient `action`, `reason`, `level`, `admin` et `community`. Le modèle n’est évalué que sur son premier mot : YES autorise, NO ou NON refuse. Une adresse est limitée à une requête toutes les 2 secondes, rafale de 4.

Dans `POST /v1/bot`, `language` choisit la langue des commandes et `profile` vaut `default` ou `expert`. Le client ne transmet pas de nom de modèle. Le modèle standard accepte deux générations simultanées, avec une limite d’une demande par membre toutes les 5 secondes ; si les deux places sont prises, une demande attend au plus 30 secondes. Le profil expert nécessite `ollama_expert_model`, est limité à une génération par pair toutes les 4 secondes et à quatre générations simultanées pour tout le serveur. Si les quatre places sont prises, une demande attend au plus 30 secondes. Ollama alloue la fenêtre de contexte au chargement du modèle. Le serveur lit cette fenêtre, compacte l’historique puis la documentation si le prompt ne tient pas, et refuse la coupe silencieuse. Si le contexte a été réduit ou si la réponse a été coupée, le texte de réponse l’indique. Ollama met en file les générations admises. Avec `Accept: application/x-ndjson`, le serveur transmet chaque fragment sous la forme `{"chunk":"…"}` et termine par `{"done":true}`. Le client garde le formulaire verrouillé jusqu’à cet événement final. Sans cet en-tête, la réponse reste le JSON complet historique.

Les commandes `/status`, `/peers`, `/diag`, `/clear`, `/claim` et les commandes `/info` sont documentées dans l’interface et les guides utilisateur et administrateur. `/info api` reprend le tableau des endpoints principaux ci-dessus et reste disponible à tout membre. Les lectures système détaillées sont réservées au créateur.

## Chiffrement P2P

1. Handshake : échange d’identités + nonces
2. Clé de session = `HKDF(community_secret, nonces)`
3. Messages chiffrés en AES-256-GCM

Le serveur ne participe pas au chiffrement P2P.

Les messages CHAT et PM sont envoyés avec un identifiant aléatoire de livraison. Le destinataire les déduplique pendant une heure et accuse réception ; sans accusé, l’expéditeur les renvoie sur le lien direct ou par relais. Un message, et son accusé, ne partent sur un lien direct que si ce lien a été ouvert pour la même communauté. Sinon ils passent par le relais chiffré de cette communauté. Le destinataire range le message dans la communauté de la session. Chaque client conserve au plus 1 024 livraisons en attente et 8 Mio, avec expiration après une heure. Le relais transporte les enveloppes chiffrées avec le secret de communauté. L’option locale persist_chat_outbox (désactivée par défaut) chiffre la file sur disque avec AES-GCM et une clé dérivée de la clé privée d’identité. Elle restaure les messages à remettre après un redémarrage, pas l’historique des conversations.

## Création de communauté

- `GET /v1/community/challenge` renvoie `{challenge, difficulty, expires_in}`. `challenge` est 16 octets aléatoires en hexadécimal, valable 3 minutes, et retiré dès le premier usage.
- `POST /v1/community/create` avec les en-têtes `X-PoW-Challenge` et `X-PoW-Nonce`. Le serveur n’accepte que son propre défi, et vérifie `SHA-256(défi || nonce)` avec **26 bits** de zéros en tête (`protocol.PowDifficulty`). Un défi inventé par le client, déjà utilisé, ou expiré est refusé. Le corps peut aussi porter `peer_id`, `timestamp`, `signature` et `public_key` : le pair signataire devient le créateur tout de suite. Sans cette signature, le premier passage en présence prend le rôle si personne ne l’a encore.
- L’admin peut interdire les créations (`allow_create: false`) : le défi et la création répondent alors 403.

## État serveur, configuration du mur et conditions

Le client sonde `GET /v1/info` et attend jusqu’à 16 secondes cette réponse, ainsi que les autres lectures courtes vers le serveur. Au-delà, il considère le serveur injoignable. La réponse contient notamment :

- `index_memory` (`ok`, `high` à partir de 80 % du budget RAM des index, `full` à 100 %) et `index_memory_percent` ; ces valeurs ne sont visibles que du créateur.
- `ollama`, `ollama_up` et `filter_words`. L’adresse Ollama n’est jamais renvoyée.
- `terms_sha256`, empreinte du texte normalisé des conditions, ou chaîne vide.
- `client_ports`, liste de paires `[début, fin]` des ports pair-à-pair autorisés. Une liste vide laisse tous les ports.
- `themes_rev`, révision des thèmes envoyés. Elle change lorsqu’un thème est ajouté, enregistré à nouveau, renommé ou retiré. Le client la compare à la dernière révision déjà lue. Tant qu’elle ne change pas, il ne relit pas `GET /v1/templates`. Lorsqu’elle change, il compare les versions et met à jour le thème actif si besoin. `light` et `dark` n’entrent pas dans cette révision.
- `peer_events_hold`, vrai lorsque le serveur garde `GET /v1/peer-events` ouvert. Le client n’ouvre cette attente que si le champ est vrai. Un champ absent, ou faux, laisse le battement relire `GET /v1/peers`.

Sans endpoint Ollama, `POST /v1/community/mod` est refusé. `GET` et `POST /v1/community/wall-post` indiquent si le mur est réservé (`mod_only`) et les restrictions individuelles de publication. L’écriture est signée `wallpost|mod` ou `wallpost|all` par le modérateur ; la lecture est signée `wallpost-read`. Un résultat de modération `ban` sur une publication révoque le droit d’écriture du pair dans SQLite. Le modérateur le rétablit avec une requête signée `wallpost-restore|<peer_id>`. Le serveur refuse ensuite les ajouts `msg` de ce pair ; cette sanction ne bloque ni les réactions ni l’accès à la communauté.

Les enregistrements du mur restent opaques pour le serveur, qui ne peut donc pas filtrer leur texte. Il refuse les écritures d’un pair absent ou banni, et celles d’un membre quand le mur est réservé. Les clients refusent aussi ces publications locales et ignorent les messages P2P non autorisés. Les réactions et les publications du modérateur, dont les avis de forge, restent permises.

`GET /v1/terms` renvoie `{"text":"..."}` sans authentification. Le texte est public, plafonné à 8 192 caractères et n’est pas journalisé. Le client livré bloque l’interface tant que `terms_accepted` ne correspond pas à `terms_sha256`, puis redemande l’acceptation si le texte change. Le serveur n’impose pas cette acceptation sur les autres routes.

## Index de fichiers (confidentiel)

- Le client chiffre son index avec une clé dérivée du secret de communauté (`AES-GCM`).
- Compression gzip avant chiffrement.
- Le serveur ne stocke que le blob opaque.
- Expiration automatique côté serveur des index qu’il héberge (défaut **128 h**, paramétrable `index_ttl_hours` ou `F2F_INDEX_TTL_HOURS`). L’horodatage est renouvelé à chaque `POST`. Cette purge concerne les copies serveur, en mémoire comme persistées dans SQLite ; elle ne supprime rien sur les clients et ne limite pas la durée de conservation des fichiers sources partagés.
- Un envoi au démarrage du processus, même si l’empreinte des noms publiés est déjà connue : le serveur peut avoir perdu la copie tenue en mémoire. Ensuite, à l’ajout d’un répertoire et à l’arrêt de son partage, seulement si cette empreinte diffère du dernier envoi accepté. Une liste inchangée n’est pas renvoyée de l’initiative du client. Le serveur la redemande sur la présence acceptée, en-tête `X-F2f-Index-Refresh`. La valeur `1` couvre les 8 dernières heures de la durée de vie (moins si `index_ttl_hours` est plus court) : le client répond au plus une fois toutes les 8 minutes. La valeur `2` concerne un client présent sans index : la première demande attend 2 heures, plus un décalage stable de moins d’une heure tiré de l’identifiant du pair, puis se répète au plus toutes les 8 heures, sur les présences d’une fenêtre de 8 minutes. Un pair absent pendant cette fenêtre est redemandé une fois à son retour. Le client répond à cette demande au plus une fois toutes les 8 heures, même si les noms n’ont pas changé. Tant que la mémoire des index est haute ou pleine, ni `1` ni `2` n’est envoyé ; `X-F2f-Index-Held` reste posé si la copie est là. Au démarrage, le client saute l’envoi d’une communauté lorsque cet en-tête est présent et que l’empreinte locale est celle du dernier dépôt accepté. Une empreinte différente est envoyée : la copie détenue peut être l’ancienne liste. Le mur n’est retéléchargé que si `X-F2f-Wall-Rev` a changé ou qu’une écriture locale est en attente. Les signaux ne sont lus que lorsque `X-F2f-Signal` vaut `1`, avec une relecture de rattrapage toutes les 8 heures. Les quotas du `POST` restent en vigueur. Un refus n’est pas mémorisé : l’envoi suivant est retenté. Un client qui ignore l’en-tête laisse la copie expirer selon `index_ttl_hours` (128 h par défaut).
- Une communauté garde **un index par client autorisé** (`max_clients`, défaut 32). Il n’y a pas de taille fixe par blob : photos et musique produisent de gros index. Sans `persist_indexes`, l’ensemble des index du processus peut occuper **la moitié de la RAM encore disponible** (le chiffre est relu à chaque envoi). Au-delà, le `POST` est refusé. Avec `persist_indexes`, les blobs restent dans SQLite et ne sont pas conservés en mémoire.
- `GET /v1/index` exige la même signature Ed25519 que le POST (peer_id, timestamp, signature, public_key). Il ne crée pas de communauté vide : une communauté inconnue répond un objet vide. Le GET est limité à **2 requêtes par seconde** et par adresse (rafale de 8). Le POST est limité à part : **une requête toutes les 30 secondes** et par adresse (rafale de 4, avant lecture du corps). Un blob différent de celui déjà stocké est en plus limité à **un remplacement par minute** et par membre dans une communauté (rafale de 2). Un blob identique ne compte pas comme un remplacement : il ne fait que renouveler l’horodatage.
- Les clients surveillent leurs répertoires toutes les 8 minutes (ou `index_poll_seconds` s'il est fixé). Cette passe compare les noms, tailles et dates ; elle ne hache rien. L'indexation incrémentale ne démarre que si un écart est vu, et pas si une indexation est déjà en cours.
- Un nom ou un chemin qui contient, hors d’un mot plus long, `secret`, `credential`, `token`, `password` ou `passwd` (un `s` final facultatif) n’est pas indexé et n’entre pas dans le blob. `secretary` et `tokenizer` restent. Le journal ne compte que le nombre d’écarts, sans les chemins.
- Dédoublonnage par hash (hash partiel pour les fichiers > 2 Mo).
- Même en cas de compromission du serveur, les noms de fichiers restent illisibles.

## Images dans un message

Un message de chat ou de mur contient au plus une image, sous la forme `[[img:data:image/jpeg;base64,…]]` ou `[[img:data:image/png;base64,…]]`. Le client émetteur décode un JPEG ou un PNG, ramène le plus grand côté à 1 280 pixels et le fichier à 200 Ko, puis réencode dans le même format. Un PNG garde sa transparence. Le GIF et le SVG sont refusés. Chaque client qui reçoit le message refait cette opération avant de l’afficher : un fichier illisible, trop grand, ou d’un autre format, est retiré. Le mur reste chiffré : le serveur ne voit pas l’image.

Une réaction de mur est un code d’emoji (`lol`, `smile`, …) associé aux identifiants des membres qui l’ont choisie. Le nombre affiché est la taille de cette liste. Un second choix du même membre retire son identifiant. Seuls les codes connus sont gardés, et une réaction compte au plus 200 membres. Tout cela est dans le mur chiffré : le serveur ne voit ni l’emoji ni le compte.

## Avis de workflow (GitHub, Forgejo)

Le guide pas à pas (Actions, webhook natif, secret) est dans `docs/WEBHOOKS.md`. Le créateur active une adresse dans les paramètres du client. Le serveur répond une fois avec le jeton (`enable` ou `rotate`). `rotate` remplace l’empreinte : l’ancienne adresse ne marche plus, les avis déjà en file restent. `disable` retire l’empreinte et la file. `status` dit seulement si une adresse existe. `pull` renvoie les avis et les efface. Un pair qui n’est pas le créateur, ou qui est banni, reçoit 403.

`POST /v1/hook/{token}` ne demande pas le secret de communauté. Le chemin est de l’hexadécimal minuscule (64 caractères). Le corps fait au plus 64 Ko.

- `{"text":"…"}` est mis en file (500 caractères au plus). C’est l’appel à utiliser dans GitHub Actions et dans Forgejo.
- Un objet `workflow_run` dont `conclusion` vaut `failure` devient `Échec du workflow {nom} sur {branche}`, plus une URL `https` si elle est courte, sans espace et sans identifiant. Les autres conclusions répondent 204 et ne sont pas mises en file, pour que la forge ne recommence pas.
- Un objet `release` avec `action` `published` ou `created` devient `Nouvelle version {tag}`, avec la même règle d’URL. Les autres actions répondent 204.
- Un autre objet JSON répond 204. Un corps qui n’est pas du JSON répond 400.

Le serveur journalise `hook {id} queued` ou `hook rejected`, jamais le jeton ni le texte. Au plus 16 avis acceptés par communauté et par heure (compteur en mémoire, remis à zéro au redémarrage). Au-delà : 429, rien n’est ajouté. Une adresse qui se trompe de jeton est limitée à environ 30 essais par minute et par IP. La file garde 24 avis ; les plus anciens sont écartés. Le texte reste lisible par le serveur tant que le client du créateur ne l’a pas publié sur le mur chiffré. S’il s’arrête entre le `pull` et cette publication, l’avis est perdu.

## Recherche

- La requête fait entre **2 et 64** caractères. Une requête vide est refusée : elle renvoyait auparavant toute la bibliothèque.
- Au plus **256** fichiers par réponse.
- Un pair ne répond pas à plus d’une recherche toutes les **4 secondes**. L’interface locale applique le même intervalle.
- Index trigrammes local activé seulement au-delà de 20 480 fichiers.
- Priorité aux pairs rapides ; les pairs lents ne sont interrogés que s’il y a peu de résultats chez les pairs. Les fichiers de l’ordinateur qui cherche, et ceux seulement recopiés depuis l’index serveur, sont affichés à part et ne comptent pas.
- Lors d’une recherche, le client télécharge les index chiffrés (`GET /v1/index`), les déchiffre et affiche une troisième liste : les fichiers vus récemment sur le réseau. Le texte cherché n’est pas envoyé. Un téléchargement n’est proposé que si le membre qui a publié cet index est en ligne et que le partage direct n’est pas basculé en relais. La copie est réutilisée une minute. Le serveur n’a rien à journaliser sur la requête.
- Un résultat dont le nom contient `secret`, `credential`, `token`, `password` ou `passwd` (même règle qu’à l’indexation) est écarté, y compris s’il vient d’un client plus ancien. Un `GET` pour un tel nom ne reçoit pas le fichier.
- La recherche n’écarte pas un fichier partagé à cause de sa taille. Un fichier volumineux, par exemple une image ISO, reste proposé aux autres membres et peut être téléchargé.

## Mode fallback (relay)

Si la connexion directe entre pairs échoue :
- Le client bascule en mode relay.
- Chat, messages privés et mur sont chiffrés avec le secret de communauté, transitent par `/v1/relay`, puis sont récupérés lors du prochain sondage des signaux.
- **Le partage de fichiers est désactivé**.
- L’UI affiche un avertissement.

Une adresse d’écoute wildcard (`0.0.0.0` ou `[::]`) est remplacée dans la présence par une adresse IPv4 d’interface locale, car une adresse wildcard ne peut pas servir de destination TCP.

## Téléchargement multi-sources

- Un fichier peut être téléchargé en parallèle depuis plusieurs pairs.
- Découpage en ranges.
- Score de pairs (moyenne mobile de la vitesse) : les pairs rapides sont privilégiés.
- Bascule automatique : si un pair devient injoignable, le range restant est réassigné à un autre pair connecté.

## Isolation

- Un serveur / un client peuvent gérer N communautés.
- Aucune donnée n’est partagée entre CommunityID différents.
- Les clés de session P2P sont dérivées par communauté.
- Un message reçu sur un lien direct appartient à la communauté de cette session. Un fichier n’est proposé et envoyé que s’il est visible dans cette communauté.

## Stockage serveur

- Présence : mémoire (TTL 96 s). Le client la renouvelle toutes les 4 secondes. Le journal du serveur note l’arrivée, le départ (timeout, quit, kick) et la réception d’un index. Un simple renouvellement de présence n’est pas journalisé. L’arrivée, un changement et un refus incluent la version annoncée par le client. Ce n’est pas une preuve du binaire : le champ n’est pas signé. Le journal du client note le passage à `connected to <adresse>` ou `disconnected from <adresse>` selon cette sonde `GET /v1/info`. Un changement d’adresse écrit aussi cette ligne, même si le lien reste joignable. Après une présence acceptée, le client écrit une ligne `server version` (une fois, puis seulement si elle change). Une présence refusée ne contient pas la version du serveur. Le pseudonyme éventuel voyage dans cette présence, dans `GET /v1/peers`, et dans `GET /v1/peer-events`. `GET /v1/peers` ne renvoie pas la version. La commande `/peers` de l’assistant l’ajoute sur chaque ligne (ou `unknown` si le pair n’en a pas annoncé).
- Recherche de fichiers : entre pairs seulement. Le message `SEARCH` peut porter `kind` : `image`, `audio`, `video`, `doc` ou `archive`. Absent, tous les types répondent. Un type inconnu est refusé. La réponse et un `GET` ne portent que les fichiers visibles dans la communauté de la session. Un dossier limité à une autre communauté reste hors de cette session.
- Créateur + bans : SQLite (`f2f.db`)
- Index de fichiers : blobs chiffrés en mémoire
- Le serveur ne voit pas le contenu des chats, des fichiers, du mur ou les secrets de communauté.
- Exception : le texte d’un avis de workflow en attente reste lisible par le serveur jusqu’à sa publication sur le mur chiffré.
