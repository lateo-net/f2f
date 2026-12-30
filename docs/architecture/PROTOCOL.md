# Protocole f2f

> **Pages liées :** [index de la documentation](../../README.md) · [guide administrateur](../administrateurs/ADMIN-GUIDE.md) · [guide utilisateur](../utilisateurs/USER-GUIDE.md) · [webhooks](../moderateurs/WEBHOOKS.md)

## Identité

### Communauté
- **Nom** : chaîne lisible
- **Secret** : partagé hors-bande
- **CommunityID** = `SHA-256(nom || "\0" || secret)` (hex), calculé à la création puis figé
  - Clé de partition. Un renouvellement du secret ne change pas cet identifiant.
  - Toutes les opérations serveur sont scopées par CommunityID.
  - Le serveur conserve la clé publique courante, la clé publique précédente, le numéro de génération, la date de renouvellement et un blob de re-clé opaque. Il ne reçoit jamais le secret.

### Pair
- **PeerID** = empreinte de la clé publique Ed25519
- Chaque pair signe ses messages avec sa clé privée.

## Authentification serveur

Les requêtes authentifiées de communauté contiennent :
- `community_id`, `peer_id`, `timestamp`, `signature` (Ed25519)
- Payload signé selon l’endpoint

Les lectures sensibles exigent aussi `community_signature`, produite par la clé privée dérivée localement. Le serveur vérifie les signatures, la fraîcheur du timestamp (au plus 300 secondes dans le passé et 60 secondes dans le futur) et la liaison entre `peer_id` et la clé publique. Il stocke seulement la clé publique de communauté, jamais le secret.

**Protection anti-bruteforce** : 8 échecs de signature → lockout progressif  
(5 min → 15 min → 1 h → 6 h → 24 h) par IP + communauté.

## Endpoints principaux

| Méthode | Chemin | Fonction |
|---------|--------|----------|
| POST | `/v1/presence` | Inscription et renouvellement de présence |
| GET | `/v1/peers` | Membres présents dans une communauté |
| GET | `/v1/peer-events` | Changements récents de présence |
| POST/GET | `/v1/signal` | Signalisation P2P et interrogation des signaux |
| POST/GET | `/v1/voice/signal` | Signalisation vocale chiffrée et interrogation de sa file |
| GET/POST | `/v1/voice/room` | Roster vocal optionnel selon `voice_room_metadata` |
| POST | `/v1/relay` | Relais des messages quand le P2P échoue |
| POST | `/v1/mod` | Silence, kick, ban et unban (créateur uniquement) |
| POST | `/v1/community/leave` | Départ d’un membre |
| POST | `/v1/community/transfer` | Transfert du rôle de créateur |
| POST | `/v1/community/rotate` | Renouvellement du secret, réservé au modérateur, au plus une fois tous les 32 jours |
| GET | `/v1/community/rekey` | Blob opaque permettant à un membre encore muni de l’ancien secret de récupérer le secret courant |
| GET/POST | `/v1/community/wall-rekey` | Relecture et réécriture du mur par le modérateur après un renouvellement |
| GET/POST | `/v1/community/item-rekey` | Relecture et réécriture des sondages, idées et réponses par le modérateur après un renouvellement |
| GET | `/v1/role` | Rôle du pair dans la communauté. Signature `role` ; l’identifiant annoncé doit être l’empreinte de la clé |
| GET/POST | `/v1/index` | Lecture et stockage d’index chiffrés |
| GET/POST | `/v1/wall` | Lecture et ajouts au mur chiffré |
| POST | `/v1/community/poll`, `/v1/community/idea` | Création d’un sondage ou d’une idée chiffrée |
| GET | `/v1/community/polls`, `/v1/community/ideas` | Liste active et compteur d’éléments |
| GET | `/v1/community/polls/archives`, `/v1/community/ideas/archives` | Lecture explicite des archives chiffrées |
| POST | `/v1/community/poll/action`, `/v1/community/idea/action` | Archivage ou suppression par le créateur ou le modérateur |
| POST | `/v1/community/poll/vote`, `/v1/community/idea/react` | Vote ou reaction chiffrée sur un élément actif |
| GET | `/v1/community/polls/votes`, `/v1/community/ideas/reactions` | Résultats actifs à déchiffrer et compter par le client |
| GET | `/v1/community/polls/votes/archives`, `/v1/community/ideas/reactions/archives` | Résultats archivés, lus explicitement |
| POST | `/v1/community/poll/report`, `/v1/community/idea/report` | Signalement d’un élément |
| GET | `/v1/community/polls/reports`, `/v1/community/ideas/reports` | Liste des signalements, réservée au modérateur |
| POST | `/v1/community/poll/report/ignore`, `/v1/community/idea/report/ignore` | Effacement des signalements par le modérateur |
| GET/POST | `/v1/community/mod` | Règle de modération d’une communauté |
| GET/POST | `/v1/community/wall-post` | Réglage des droits de publication du mur |
| GET/POST | `/v1/community/word-filter` | Réglage du filtre de mots |
| POST | `/v1/community/hook` | Configuration du webhook de forge |
| POST | `/v1/hook/{token}` | Réception publique d’un avis de forge |
| POST | `/v1/bot` | Commandes et assistant optionnel |
| POST | `/v1/moderate-text` | Évaluation d’un message du mur |
| GET | `/v1/info`, `/v1/terms` | Informations publiques du serveur |
| GET/POST | `/v1/templates` | Liste, historique (25 lignes : id, date, add ou update), identifiants signalés, et dépôt de templates UI. Une liste signée `template-role` ajoute `theme_moderator` |
| POST | `/v1/templates/drop` | Suppression des copies plus anciennes d’un même nom |
| POST | `/v1/templates/report` | Signalement d’un thème envoyé. Signature `template-report\|id`, portée `templates` |
| POST | `/v1/templates/reports` | Liste des signalements de thèmes, réservée à un pair listé dans `theme_moderators` |
| POST | `/v1/templates/ignore` | Effacement des signalements d’un thème, demandé par un pair listé dans `theme_moderators`. Le thème reste |
| POST | `/v1/templates/remove` | Suppression d’un thème signalé, demandée par un pair listé dans `theme_moderators` |
| GET | `/v1/template` | Téléchargement d’un template |
| GET | `/v1/template/preview?id=` | Aperçu d’un thème envoyé : couleurs, JPEG, largeur et hauteur. Pas la feuille de style |
| POST | `/v1/blocklist/update` | Rechargement des blocklists, uniquement depuis une connexion locale |
| GET | `/v1/metrics`, `/v1/alert` | Métriques (intervalle `metrics_interval_minutes`, défaut 16, multiple de 8, même sans endpoint LLM) et dernière alerte, uniquement depuis une connexion locale |

Un thème envoyé peut être signalé avec `POST /v1/templates/report`. La signature couvre `template-report|id` sous la portée `templates`. `light` et `dark` sont refusés. Un même pair ne compte qu’une fois, et 32 signalements au plus sont conservés par thème. `GET /v1/templates` ajoute `reported`, la liste des identifiants signalés, et `created_at`, la date du dernier enregistrement de chaque thème, ainsi que `version`, un numéro monotone qui change à chaque enregistrement. Le client lit ces dates seulement lorsque `themes_rev` ou `X-F2f-Themes` a changé. Un thème déjà récupéré est appliqué depuis la copie locale. `GET /v1/template` n’est demandé que si cette copie manque, ou si la date du thème actif a changé. `POST /v1/templates/remove` ne retire le thème que si l’appelant figure dans `theme_moderators` et que ce thème a été signalé. Créer une communauté ne donne pas ce droit. Une liste vide refuse tout retrait par un pair. Sans signalement, le thème reste. `POST /v1/templates/ignore` efface ces signalements et conserve le thème, pour le même rôle. La signature couvre `template-ignore|id`. Un nouveau signalement le rend de nouveau supprimable. `POST /v1/templates/reports` ajoute `uploader` : le pair qui a signé le dépôt. `author` de `POST /v1/templates` reste un libellé libre. Une lecture `GET /v1/templates` signée `template-role` sous la portée `templates` ajoute `theme_moderator`. Une lecture anonyme omet ce champ. Le dépôt exige une signature `template-upload|id` sous la portée `templates`, avec `peer_id`, `timestamp`, `signature` et `public_key`. Le premier pair signé est conservé. Une signature absente ou invalide refuse l’enregistrement. Le catalogue garde au plus 256 thèmes envoyés ; `light` et `dark` n’entrent pas dans ce plafond. Un nouvel envoi du même identifiant reste accepté lorsque le catalogue est plein. `GET /v1/template/preview?id=` renvoie l’aperçu stocké (`color`, `ink`, `image`, `width`, `height`). L’image est un JPEG d’au plus 480 pixels sur son plus grand côté, aux proportions d’origine. Le serveur le crée au dépôt. La sauvegarde du thème, son historique et l’invalidation de l’aperçu sont transactionnels ; un aperçu construit depuis une version plus ancienne ne peut pas remplacer celui d’une version plus récente. Toutes les 24 heures, il crée ceux qui manquent encore. `light` et `dark` sont refusés. L’adresse est limitée. Le nettoyage des doublons (`POST /v1/templates/drop`) continue de retirer une copie plus ancienne du même nom. Cette suppression est signée avec la portée `templates` et la charge `template-drop|id1,id2,...` ; une requête anonyme est refusée.

### Présence et authentification

La présence et les lectures sensibles portent `community_id`, `peer_id`, `timestamp`, une signature Ed25519 propre à la route et `community_signature`. Le client dérive la clé privée de communauté localement ; le serveur vérifie l’horodatage, que `peer_id` est l’empreinte de la clé publique et la preuve de possession de la clé de communauté. Seule `POST /v1/presence` inscrit un pair ; les lectures sensibles de mur, signal, index, rôle, événements, réglages de modération, droits de publication et filtre de mots, ainsi que `POST /v1/moderate-text`, exigent une présence préalable et une preuve de communauté. Si une de ces lectures, ou une écriture admise, répond `403` et le texte `not a member`, le client peut renvoyer immédiatement la présence de cette communauté et rejouer la requête une fois. Un refus `banned` ou `peer is silenced` n’est pas rejoué. Les écritures de signal, relais, index et mur exigent la signature pair et l’admission courante ; les actions de modération vérifient en plus le rôle. Le départ reste une action de soi-même, y compris pour un pair banni. Les lockouts après échec de signature sont décrits plus haut. Le verrouillage utilise la même adresse que l’échec, y compris l’adresse visiteur transmise par le proxy local et une adresse IPv6 complète.

Pour la présence, `endpoint` est l’endpoint privé déclaré par le client et `public_endpoint` est l’endpoint public facultatif (par exemple une redirection de port configurée). La signature pair couvre `endpoint|public_endpoint|public_key`, avec `|pseudonyme` ajouté si le pseudonyme n’est pas vide. `community_signature` couvre la même charge avec la clé privée dérivée du secret, sans transmettre ce secret. Le champ `public_ip` n’est pas envoyé par le client ni signé : le serveur le déduit de l’adresse visiteur authentifiée et le conserve comme métadonnée, sans transformer le port source HTTP en port P2P. Le corps est limité à 16 Kio. Lorsque `client_ports` n’est pas vide, les ports de `endpoint` et de `public_endpoint` (`hôte:port` ou `[ipv6]:port`) doivent appartenir à une plage ; sinon la réponse est `403` et le texte `port not allowed`, et le pair n’est pas inscrit. Les champs `version` et `compat` ne sont pas signés. `compat` est le numéro de compatibilité du lien direct ; le client courant annonce `1`. Une valeur absente, négative ou supérieure à 1024 est conservée comme `0`. Une réponse acceptée est 204 et porte `X-F2f-Version`. Elle peut aussi porter `X-F2f-Index-Refresh` (`1` près de l’échéance, `2` si aucun index n’est déposé) quand le serveur veut l’index de ce client pour cette communauté. `X-F2f-Index-Held: 1` signifie que le serveur a encore une copie. Elle peut être plus ancienne que l’index local : au démarrage, le client renvoie si l’empreinte actuelle diffère du dernier dépôt accepté. `X-F2f-Wall-Rev` est une révision dérivée de l’état persisté du mur (dernier numéro, nombre de lignes et retraits), et `X-F2f-Signal` vaut `1` ou `0` selon qu’un signal attend ce pair. `X-F2f-Themes` est la révision des thèmes envoyés. Elle change à l’ajout, à un nouvel enregistrement, à un renommage ou à un retrait. Les feuilles de style n’y figurent pas. `X-F2f-Secret-Gen` est le numéro de génération du secret. `X-F2f-Secret-Due` vaut `1` lorsque le délai de 32 jours est écoulé. Ces en-têtes ne contiennent ni noms de fichiers, ni texte du mur, ni message, ni secret. Le format de présence à deux endpoints est volontairement non rétrocompatible avec l’ancien format signé à un endpoint.

`GET /v1/peers` et `GET /v1/peer-events` renvoient `version` et `compat` pour chaque pair présent. Un pair qui n’a annoncé ni version ni numéro apparaît avec `version` `unknown` et `compat` `0`. Un client compare `compat` au sien seulement lorsque le serveur a publié ces champs. Un serveur plus ancien qui les omet laisse le client tenter la connexion. Si cette poignée de main montre un autre protocole, le client arrête les nouvelles tentatives directes vers ce pair jusqu’à ce que le numéro de compatibilité annoncé change, ou jusqu’à ce que le pair quitte. Un changement de la seule version affichée ne relance pas la connexion. Seul un échec de forme de la poignée de main (réponse, HELLO ou défi illisible) compte comme un autre protocole ; un échec de signature, d’horodatage ou d’authentification reste réessayable. Un pair déjà marqué incompatible n’est pas recomposé à chaque battement. Deux versions git différentes restent compatibles tant que `compat` est le même.

`GET /v1/peer-events` attend jusqu’à 16 secondes. Le client fournit le dernier numéro `seq` dans `since` ; `reset` lui demande de relire `/v1/peers`. Un pair ne tient qu’une attente à la fois dans une communauté. Une adresse en tient au plus 16. Au-delà, la réponse est 429.

Les routes locales `/v1/metrics`, `/v1/alert` et `/v1/blocklist/update` exigent un pair TCP local et une adresse `clientIP` en boucle locale. Derrière le proxy, cette adresse est le visiteur transmis : un client Internet reçoit 403. Les exemples de proxy répondent 403 sur ces chemins avant de transmettre le reste.

Le serveur HTTP public fixe `ReadHeaderTimeout` à 10 secondes, `ReadTimeout` à 128 secondes, `WriteTimeout` à 512 secondes et `IdleTimeout` à 128 secondes. Le serveur d’administration local utilise 32 secondes en lecture et en écriture, et 64 secondes d’inactivité.

### Signalisation et relais

`POST /v1/signal` accepte des corps de 256 Kio au plus et conserve jusqu’à 32 signaux par destinataire. `GET` interroge la file avec la signature pair et `community_signature`, toutes deux couvrant `signal-poll`, et une présence courante. Une communauté inconnue ou non admise est refusée, jamais créée. La signature acceptée est mémorisée pendant la fenêtre d’horodatage. Un rejeu de cette lecture répond 401 et ne vide pas la file.

`POST /v1/relay` accepte des corps de 2 Mio au plus. Le destinataire doit être présent ; la file partagée avec les signaux est limitée à 32 messages. La signature pair couvre `to|payload`, y compris un destinataire vide pour une diffusion ; le serveur refuse toute modification de la destination. Une retransmission exacte est acquittée sans mettre le message en file une seconde fois, avec un cache borné. Les messages restent chiffrés avec le secret de communauté. Le relais ne transporte pas les fichiers. Un message `PROFILE` sur le lien direct, ou dans ce relais, porte le pseudonyme et, s'il y en a une, une image JPEG ou PNG d'au plus 96 pixels et 32 Ko. Le serveur ne voit pas cette image. Un client n'accepte qu'une mise à jour de ce profil toutes les 30 secondes. Une image qui n'est pas un JPEG ou un PNG est ignorée ; le pseudonyme est quand même retenu.

### Signalisation vocale

`POST /v1/voice/signal` transporte une charge opaque au format `call_id.scope.base64(ciphertext)`. Le serveur vérifie la signature Ed25519 couvrant `to|payload`, la présence de l’émetteur et du destinataire, puis conserve au plus 16 messages par destinataire ; le corps HTTP est limité à 256 Kio. `GET /v1/voice/signal` exige la signature pair et `community_signature` couvrant `voice-signal-poll`, ainsi qu’une présence courante. Le serveur ne déchiffre pas le message.

La clé AES-256-GCM est dérivée localement par HKDF à partir du secret et de l’identifiant de communauté. Les données authentifiées associées sont `community_id|from|to|scope|call_id`, qui lient le ciphertext à son routage complet. Le client vérifie aussi que les champs internes du message correspondent à l’enveloppe avant de le remettre au navigateur. Les files, les caches de rejouement et les files du navigateur sont bornés.

`GET /v1/voice/room` lit un roster avec les signatures `voice-room-read` ; `POST /v1/voice/room` signe une action `join` ou `leave`. Le mode `client` de `voice_room_metadata` désactive ces routes serveur. Les routes locales du client `/voice/config`, `/voice/signals` et `/voice/room` exigent le jeton de l’interface locale et n’exposent ni secret de communauté ni clé privée.

### Mur

Le mur est une chaîne d’ajouts chiffrés (AES-GCM), pas un blob remplaçable. Un avis `WALL` sur un lien direct ne part que vers un membre de cette communauté, et seulement si ce lien a été ouvert pour elle. Le texte affiché vient de la chaîne du serveur. Les types `kind` sont `msg`, `react`, `report`, `delete`, `ignore` et `drop`. Un ajout signe `wall|prev|kind|` suivi du base64 du texte chiffré ; un retrait signe `wall-drop|hash`. Le texte chiffré d'un `msg` contient le pseudonyme choisi au moment de la publication. Le serveur ne le lit pas. Un ancien message sans ce champ affiche le dernier pseudonyme reçu de ce membre, sinon l'identifiant court. `GET /v1/wall` ne crée pas de communauté en mémoire. Il honore `offset` et `limit`. Une page fait 128 enregistrements par défaut, et au plus 128. Le blob historique n’est renvoyé que pour `offset` 0. Le client officiel lit les pages de 128 depuis l’offset 0 et les concatène avant de replier la chaîne. Cette lecture est limitée à 2 requêtes par seconde et par adresse. La rafale suit `max_wall_records` : une unité par page de 128 enregistrements, plus 8. Au défaut de 4 096 enregistrements, elle vaut 40. Il ajoute `at` sur chaque enregistrement visible : l’heure Unix de son enregistrement. Le client modérateur s’en sert pour dater un signalement. Ce champ n’est pas dans le texte chiffré. Un `ignore` n’est enregistré que si le signataire est le modérateur de cette communauté. Son texte chiffré porte l’horodatage du message. Les clients qui le relisent retirent les signalements déjà vus pour cet horodatage et laissent le message. Un signalement plus récent réapparaît. Un `delete` appliqué par l’auteur ou le modérateur retire aussi ces signalements. Le client refuse un blob de mur ou de sondage dont le gzip dépasse 8 Mio après décompression.

Le champ `prev` doit correspondre au dernier hash. Sinon le serveur répond 409 `conflict` avec le hash attendu. Un retrait ne change pas la tête de chaîne ; les enregistrements retirés comptent toujours dans `seq`. Un ancien POST sans `kind` répond 400.

Le modérateur ou l’auteur peut retirer un enregistrement. Si le mur est réservé au modérateur, seuls ses messages `msg` sont acceptés ; les réactions et avis de forge restent possibles. Plafonds par défaut : enregistrement 768 Kio, chaîne 48 Mio et 4 096 enregistrements (retraits compris). Le corps HTTP suit la taille d’enregistrement (base64 plus 16 Kio). L’administrateur peut régler `max_wall_record_kib` (256 à 2 048, défaut 768), `max_wall_chain_kib` (2 048 à 262 144, défaut 49 152) et `max_wall_records` (multiple de 8, de 128 à 16 384, défaut 4 096). Une clé absente ou nulle garde le défaut ; une valeur hors plage est journalisée et remplacée par le défaut. Le POST est limité à 4 requêtes/s par adresse (rafale 48) et 2 requêtes/s par clé (rafale 32).

### Sondages et boîte à idées

Le guide utilisateur dédié se trouve dans [Community items](../utilisateurs/COMMUNITY-ITEMS.md).

Les corps de sondages et d’idées sont chiffrés par le client avec la clé de communauté. Le serveur stocke le ciphertext opaque, sa taille, ses métadonnées de cycle de vie et les identifiants nécessaires aux droits ; il ne déchiffre ni ne journalise le texte. Un corps chiffré est limité à 64 Kio et le texte déchiffré à 60 Kio. La création signe `community-item-create-v1`, qui contient le type, l’anonymat et le SHA-256 du ciphertext, plutôt que le texte en clair.

Chaque membre non modérateur peut avoir au maximum 2 éléments actifs d’un même type. Le modérateur est exempté de cette limite. Le créateur et le modérateur courant peuvent archiver ou supprimer un élément ; les autres membres reçoivent 403. Pour une idée anonyme, le champ `creator` est vide dans les réponses destinées aux autres membres. Le champ `mine` indique seulement au créateur signé que l’élément lui appartient, sans exposer son identifiant.

Pour une idée, le champ `title` est facultatif et reste chiffré avec le corps. Sans titre explicite, le client utilise la première phrase ou le premier paragraphe comme titre et affiche le reste du texte séparément, avec le même style `.poll-title` que les sondages. Les compteurs actifs sont publiés dans les en-têtes `X-F2f-Polls-Count` et `X-F2f-Ideas-Count` de la réponse de présence : le client les applique sans faire de requête `/count` en arrière-plan. Une initialization unique permet de compatibilité avec les serveurs plus anciens ; les listes complètes et les archives restent à la demande ou après une modification locale.

Les listes actives renvoient `items` et `count`. Les archives ne sont lues que par une requête GET explicite vers `/archives`, avec une signature distincte `community-item-read-v1|kind|archived=true`. Le client ne les télécharge donc pas pendant les rafraîchissements normaux. L’archivage conserve le ciphertext sur le serveur ; la suppression retire aussi les signalements de l’élément.

Un sondage contient une question et entre 2 et 16 options distinctes, saisies une par ligne. Chaque membre a une seule réponse courante par sondage : choisir une autre option la remplace, et `vote = -1` la retire. Les reactions d’une idée suivent le même principe avec un emoji et un indicateur `on` ; choisir un autre emoji le remplace. Les votes et reactions sont chiffrés par le client, et le serveur ne voit ni l’option ni l’emoji. Au plus 200 réponses courantes sont conservées par élément ; une réponse existante peut toujours être modifiée. Une liste de résultats est plafonnée à 4 096 lignes. Les endpoints de lecture des résultats exigent les signatures pair et communauté et une présence courante. Les résultats archivés sont lus seulement avec la route `/archives` correspondante ; les éléments archivés refusent tout nouveau vote ou reaction.

Un membre peut signaler un élément qui ne lui appartient pas, y compris une idée anonyme. Le signalement ne contient ni corps ni explication : il enregistre seulement le pair, l’élément, le type et l’heure. Un même pair ne compte qu’une fois, avec 32 signalements conservés par élément et 50 lignes dans une réponse de modérateur. La liste des signalements et leur effacement sont réservés au modérateur courant. `ignore` conserve l’élément et permet un nouveau signalement ultérieur. Les routes de lecture et d’écriture exigent les signatures pair et communauté, une présence courante et les mêmes vérifications d’admission que le mur.

### Modération et bot

`POST /v1/moderate-text` reçoit le texte, le but (`post` ou `report`), la communauté, l’identité, une signature couvrant `moderate|<but>|SHA-256(texte)` et `community_signature`. La preuve de communauté et l’admission courante sont exigées avant l’évaluation. Le texte est limité à 4 096 caractères et n’est pas journalisé. La réponse contient `action`, `reason`, `level`, `admin` et `community`. Le modèle n’est évalué que sur son premier mot : YES autorise, NO ou NON refuse. Une adresse est limitée à une requête toutes les 2 secondes, rafale de 4. La génération courte partage le plafond de deux générations standard simultanées.

Dans `POST /v1/bot`, `language` choisit la langue des commandes et `profile` vaut `default` ou `expert`. Le client ne transmet pas de nom de modèle. Le modèle standard accepte deux générations simultanées, avec une limite d’une demande par membre toutes les 5 secondes ; si les deux places sont prises, une demande attend au plus 30 secondes. Le profil expert nécessite `ollama_expert_model`, est limité à une génération par pair toutes les 4 secondes et à quatre générations simultanées pour tout le serveur. Si les quatre places sont prises, une demande attend au plus 30 secondes. L’endpoint compatible Ollama alloue la fenêtre de contexte au chargement du modèle. Le serveur lit cette fenêtre, compacte l’historique puis la documentation si le prompt ne tient pas, et refuse la coupe silencieuse. Si le contexte a été réduit ou si la réponse a été coupée, le texte de réponse l’indique. L’endpoint compatible Ollama met en file les générations admises. Cet endpoint peut être distant (proxy ou load-balancer) : la file et les compteurs décrivent le service contacté, pas nécessairement la machine f2f. Avec `Accept: application/x-ndjson`, le serveur transmet chaque fragment sous la forme `{"chunk":"…"}` et termine par `{"done":true}`. Le client garde le formulaire verrouillé jusqu’à cet événement final. Sans cet en-tête, la réponse reste le JSON complet historique.

Les commandes `/status`, `/peers`, `/diag`, `/clear`, `/claim` et les commandes `/info` sont documentées dans l’interface et les guides utilisateur et administrateur. `/info api` reprend le tableau des endpoints principaux ci-dessus et reste disponible à tout membre. Les lectures système détaillées sont réservées au créateur.

## Chiffrement P2P

1. L’initiateur envoie `HELLO` avec la communauté, son identité, un horodatage, une clé éphémère X25519 et une signature de `hello|<clé éphémère>`.
2. Le destinataire vérifie cette signature, contrôle l’admission, puis répond `CHALLENGE` avec un nonce de 32 octets, sa propre clé éphémère, un horodatage et une signature.
3. L’initiateur répond `AUTH` en signant le défi, les deux clés éphémères et l’identité attendue du destinataire.
4. Le destinataire répond `OK` avec son identité et une signature du même défi.
5. Les clés de session viennent de l’accord X25519, de l’identifiant de communauté et des deux identifiants de pair. Le secret de communauté n’entre pas dans cette dérivation.
6. Les messages suivants sont chiffrés en AES-256-GCM.

Ce handshake n’est pas compatible avec un client qui échangeait encore des nonces en clair. Les deux pairs doivent être à jour. Un client accepte au plus 64 handshakes entrants à la fois.

Le serveur ne participe pas au chiffrement P2P. Le cache local `known-peers.enc` ne contient que des indices chiffrés d’endpoints : il ne dispense pas d’une admission fraîche et ne permet aucune reconnexion hors ligne. Les sessions P2P déjà établies peuvent continuer pendant une panne du serveur, mais toute nouvelle session directe exige une liste fraîche et la présence courante du pair. Si un pair compose alors que la liste locale ne le contient pas encore, le client relit une fois `GET /v1/peers` pour cette communauté avant de refuser la connexion. Cette relecture reste bornée, et une rafale de pairs inconnus ne déclenche qu’une lecture par communauté pendant 2 secondes. Une liste réussie qui omet une seule fois un pair encore connecté ne ferme pas cette session ; la seconde omission consécutive la ferme. Un événement de départ, d’exclusion ou de bannissement la ferme dès sa réception. Si une session directe se ferme alors que la dernière liste est encore fraîche et que le pair y figure toujours, le client recompose tout de suite. Une seconde fermeture du même lien dans les 8 secondes reprend le délai de 8 secondes. Les sockets pair-à-pair activent le keepalive TCP : 8 secondes d’inactivité, puis une sonde toutes les 8 secondes, et 4 sondes sans réponse ferment le lien.

Les clients peuvent aussi s’annoncer sur le réseau local, en UDP multicast sur le port 37888 (`239.255.70.70` et `ff02::f2f0`). L’annonce est signée par la clé du pair et ne porte ni secret ni identifiant de communauté. Elle sert seulement d’indice d’adresse, avec l’IPv4 avant l’IPv6. Elle n’inscrit pas le pair et ne remplace pas la liste du serveur. Une source qui n’appartient pas au réseau local est ignorée, et une source qui ne correspond pas à une adresse signée n’est pas composée, sauf adresse link-local.

Les messages CHAT et PM sont envoyés avec un identifiant aléatoire de livraison. Le destinataire les déduplique pendant une heure et accuse réception ; sans accusé, l’expéditeur les renvoie sur le lien direct ou par relais. Un message, et son accusé, ne partent sur un lien direct que si ce lien a été ouvert pour la même communauté. Sinon ils passent par le relais chiffré de cette communauté. Le destinataire range le message dans la communauté de la session. Chaque client conserve au plus 1 024 livraisons en attente et 8 Mio, avec expiration après une heure. Si le cache de déduplication est saturé, une nouvelle livraison est refusée sans accusé plutôt que d’évincer une entrée encore valide. Le relais transporte les enveloppes chiffrées avec le secret de communauté. L’option locale persist_chat_outbox (désactivée par défaut) chiffre la file sur disque avec AES-GCM et une clé dérivée de la clé privée d’identité. Elle restaure les messages à remettre après un redémarrage, pas l’historique des conversations.

## Création de communauté

- `GET /v1/community/challenge` renvoie `{challenge, difficulty, expires_in}`. `challenge` est 16 octets aléatoires en hexadécimal, valable 3 minutes, et consommé avant l’enregistrement de la communauté ; une signature invalide ne le consomme pas. L’émission est limitée à une rafale de 4 demandes puis 1 par seconde et par adresse, avec des compartiments hachés bornés.
- `POST /v1/community/create` avec les en-têtes `X-PoW-Challenge` et `X-PoW-Nonce`. Le serveur n’accepte que son propre défi, et vérifie `SHA-256(défi || nonce)` avec **26 bits** de zéros en tête (`protocol.PowDifficulty`). Un défi inventé par le client, déjà utilisé, ou expiré est refusé. Le corps porte `community_id`, `community_public_key`, `peer_id`, `timestamp`, `signature` et `public_key` ; la signature couvre `create|<clé publique>`. Le serveur n’enregistre que la clé publique et ne reçoit ni nom ni secret. Le pair signataire devient le créateur.
- Une ancienne communauté sans clé publique répond `426 Upgrade Required` à la présence et aux lectures sensibles. Le créateur persisté peut appeler `POST /v1/community/migrate` avec une signature couvrant `migrate|<nouvelle clé publique>` ; aucun autre pair ne peut remplacer cette clé. La mise à jour SQLite n’est acceptée que si la clé stockée est encore vide, ce qui empêche une rotation concurrente.
- Le secret de communauté peut être renouvelé. `POST /v1/community/rotate` est réservé au modérateur présent, exige la preuve de la clé courante, et n’est accepté qu’après 32 jours depuis la création ou le renouvellement précédent. La signature couvre `rotate|<nouvelle clé>|<génération>|<blob>`. Le serveur range l’ancienne clé publique comme clé de grâce, incrémente la génération et conserve le blob opaque. La présence et les lectures sensibles acceptent alors la clé courante ou la clé précédente. La clé précédente cesse d’être acceptée au renouvellement suivant.
- `GET /v1/community/rekey` renvoie la génération et le blob. Un membre en retard l’ouvre avec l’ancien secret, enregistre le nouveau secret et conserve l’ancien pour déchiffrer l’historique encore écrit avec lui. Le modérateur réécrit ensuite le mur, les sondages et les idées avec `GET/POST /v1/community/wall-rekey` et `GET/POST /v1/community/item-rekey`, afin qu’un nouveau membre puisse lire l’historique. Ces écritures exigent la clé courante.
- Une invitation version 2 masque le secret par un XOR à constante fixe puis un encodage base64, et porte l’identifiant figé. Une invitation version 1 en clair reste acceptée. Le masquage n’est pas un chiffrement.
- L’admin peut interdire les créations (`allow_create: false`) : le défi et la création répondent alors 403.

## État serveur, configuration du mur et conditions

Le client sonde `GET /v1/info` et attend jusqu’à 16 secondes cette réponse, ainsi que les autres lectures courtes vers le serveur. Au-delà, il considère le serveur injoignable. La réponse contient notamment :

- `index_memory` (`ok`, `high` à partir de 80 % du budget RAM des index, `full` à 100 %) et `index_memory_percent` ; ces valeurs ne sont jamais incluses dans la réponse publique. Elles sont renvoyées seulement pour une requête `/v1/info` signée par le créateur, avec la charge `info`, la preuve de communauté et une présence courante.
- `ollama`, `ollama_up` et `filter_words`. L’adresse de l’endpoint compatible Ollama n’est jamais renvoyée.
- `terms_sha256`, empreinte du texte normalisé des conditions, ou chaîne vide.
- `client_ports`, liste de paires `[début, fin]` des ports pair-à-pair autorisés. Une liste vide laisse tous les ports autorisés (1025–65535) ; les ports inférieurs ou égaux à 1024 sont toujours refusés.
- `themes_rev`, révision des thèmes envoyés. Elle change lorsqu’un thème est ajouté, enregistré à nouveau, renommé ou retiré. Le client la compare à la dernière révision déjà lue. Tant qu’elle ne change pas, il ne relit pas `GET /v1/templates`. Lorsqu’elle change, il compare les versions et met à jour le thème actif si besoin. `light` et `dark` n’entrent pas dans cette révision.
- `peer_events_hold`, vrai lorsque le serveur garde `GET /v1/peer-events` ouvert. Le client n’ouvre cette attente que si le champ est vrai. Un champ absent, ou faux, laisse le battement relire `GET /v1/peers`.
- `version` et `compat` : version du serveur et numéro de compatibilité, le même que celui annoncé par les clients. Un champ `compat` absent, ou différent de celui du client, fait afficher dans le bandeau que le serveur est incompatible. La connexion au serveur reste possible. Une version git différente, avec le même `compat`, ne change pas ce bandeau.
- `max_clients`, `max_index_bytes`, `max_wall_record_bytes`, `max_wall_chain_bytes` et `max_wall_records` : plafonds effectifs, en octets sauf le nombre de clients et d’enregistrements. Le client refuse localement un index ou un enregistrement plus grand, et dimensionne ses téléchargements sur ces valeurs. Un serveur qui omet ces champs laisse le client sur ses plafonds précédents : 64 Mio pour la lecture des index, 8 Mio par page de mur, 32 pages.
- `client_updates`, politique de mise à jour des clients. Le serveur ne sert pas les binaires. `source` vaut `forge` ou `custom`. `channel` absent laisse le client choisir `stable`, `unstable` ou `dev` ; une valeur présente verrouille ce canal. `dev` demande `forge`. `url` est l’adresse imposée. `auto_check` et `auto_install` absents laissent le choix à l’utilisateur ; `true` ou `false` verrouillent la case. `allow_http` autorise `http`. Une source `custom` n’accepte qu’une adresse privée ou LAN. Sans objet publié, un serveur Internet laisse le client utiliser la source publique GitHub ; un serveur en LAN ne le fait pas.

Sans endpoint compatible Ollama, `POST /v1/community/mod` est refusé. `GET` et `POST /v1/community/wall-post` indiquent si le mur est réservé (`mod_only`) et les restrictions individuelles de publication. L’écriture est signée `wallpost|mod` ou `wallpost|all` par le modérateur ; la lecture est signée `wallpost-read`. Un résultat de modération `ban` sur une publication révoque le droit d’écriture du pair dans SQLite. Le modérateur le rétablit avec une requête signée `wallpost-restore|<peer_id>`. Le serveur refuse ensuite les ajouts `msg` de ce pair ; cette sanction ne bloque ni les réactions ni l’accès à la communauté.

Les enregistrements du mur restent opaques pour le serveur, qui ne peut donc pas filtrer leur texte. Il refuse les écritures d’un pair absent ou banni, et celles d’un membre quand le mur est réservé. Les clients refusent aussi ces publications locales et ignorent les messages P2P non autorisés. Les réactions et les publications du modérateur, dont les avis de forge, restent permises.

`GET /v1/terms` renvoie `{"text":"..."}` sans authentification. Le texte est public, plafonné à 8 192 caractères et n’est pas journalisé. Le client livré bloque l’interface tant que `terms_accepted` ne correspond pas à `terms_sha256`, puis redemande l’acceptation si le texte change. Le serveur n’impose pas cette acceptation sur les autres routes.

## Index de fichiers (confidentiel)

- Le client chiffre son index avec une clé dérivée du secret de communauté (`AES-GCM`).
- Compression gzip avant chiffrement.
- Le serveur ne stocke que le blob opaque.
- Expiration automatique côté serveur des index qu’il héberge (défaut **128 h**, paramétrable `index_ttl_hours` ou `F2F_INDEX_TTL_HOURS`). L’horodatage est renouvelé à chaque `POST`. Cette purge concerne les copies serveur, en mémoire comme persistées dans SQLite ; elle ne supprime rien sur les clients et ne limite pas la durée de conservation des fichiers sources partagés.
- Un envoi au démarrage du processus, même si l’empreinte des noms publiés est déjà connue : le serveur peut avoir perdu la copie tenue en mémoire. Ensuite, à l’ajout d’un répertoire et à l’arrêt de son partage, seulement si cette empreinte diffère du dernier envoi accepté. Une liste inchangée n’est pas renvoyée de l’initiative du client. Le serveur la redemande sur la présence acceptée, en-tête `X-F2f-Index-Refresh`. La valeur `1` couvre les 8 dernières heures de la durée de vie (moins si `index_ttl_hours` est plus court) : le client répond au plus une fois toutes les 8 minutes. La valeur `2` concerne un client présent sans index : la première demande attend 2 heures, plus un décalage stable de moins d’une heure tiré de l’identifiant du pair, puis se répète au plus toutes les 8 heures, sur les présences d’une fenêtre de 32 minutes. Un pair absent pendant cette fenêtre est redemandé une fois à son retour. Le client répond à cette demande au plus une fois toutes les 8 heures, même si les noms n’ont pas changé. Tant que la mémoire des index est haute ou pleine, ni `1` ni `2` n’est envoyé ; `X-F2f-Index-Held` reste posé si la copie est là. Au démarrage, le client saute l’envoi d’une communauté lorsque cet en-tête est présent et que l’empreinte locale est celle du dernier dépôt accepté. Une empreinte différente est envoyée : la copie détenue peut être l’ancienne liste. Le mur n’est retéléchargé que si `X-F2f-Wall-Rev` a changé ou qu’une écriture locale est en attente. Les signaux ne sont lus que lorsque `X-F2f-Signal` vaut `1`, avec une relecture de rattrapage toutes les 8 heures. Les quotas du `POST` restent en vigueur. Un refus n’est pas mémorisé ; un 429 avec `Retry-After` est replanifié en respectant le délai (plafonné à 5 minutes), avec au plus trois tentatives, et les autres refus sont retentés au prochain envoi. Quand un client joint plusieurs communautés, ses heartbeats, rafraîchissements et POST sont espacés, et ses sondes `/v1/info` sont mutualisées. Un client qui ignore l’en-tête laisse la copie expirer selon `index_ttl_hours` (128 h par défaut).
- Une communauté garde **un index par client autorisé** (`max_clients`, défaut 32). Un blob fait au plus **32 Mio** par défaut (`max_index_kib`, de 1 024 à 65 536, défaut 32 768). Le client mémorise au plus 256 Mio de la réponse `GET /v1/index`, et au moins un blob publié. Sans `persist_indexes`, l’ensemble des index du processus peut occuper **la moitié de la RAM encore disponible** (le chiffre est relu à chaque envoi). Au-delà, le `POST` est refusé. Avec `persist_indexes`, les blobs restent dans SQLite et ne sont pas conservés en mémoire.
- `GET /v1/index` exige la signature Ed25519 du pair et `community_signature`, toutes deux couvrant `GET /v1/index`, ainsi qu’une présence courante. Il ne crée pas de communauté vide : une communauté inconnue ou non admise est refusée. Le GET est limité à **2 requêtes par seconde** et par adresse (rafale de 8). Le POST est limité à part : **une requête toutes les 30 secondes** et par adresse (rafale de 4, avant lecture du corps). Un blob différent de celui déjà stocké est en plus limité à **un remplacement par minute** et par membre dans une communauté (rafale de 2). Un blob identique ne compte pas comme un remplacement : il ne fait que renouveler l’horodatage.
- Les clients surveillent leurs répertoires toutes les 16 minutes (ou `index_poll_seconds` s'il est fixé). Cette passe compare les noms, tailles et dates. Elle ne hache un fichier que lorsqu’un nom déjà publié depuis une racine précédente n’a pas sa propre ligne : la même empreinte reste ignorée, une autre empreinte relance l’index. Une erreur de parcours ou de validation est signalée au lieu d'être traitée comme une arborescence inchangée. L'indexation incrémentale ne démarre que si un écart est vu, et pas si une indexation est déjà en cours ; un téléchargement terminé dans le dossier de téléchargements partagé lance aussi cette passe, puis la publication de l’index ; en cas d'erreur ou de pause, l'index précédent est conservé ; un nom relatif présent dans deux racines est publié une fois si l’empreinte est la même, et deux fois si les contenus diffèrent ; un `GET` porte alors cette empreinte, et un `GET` sans empreinte est refusé lorsque le nom désigne plusieurs contenus ; une pause en cours de passe bloque aussi sa publication jusqu'à une passe réussie. Les composants symboliques sont refusés et la racine est réidentifiée après la passe. Un fichier ayant plusieurs liens physiques est écarté, et le reste de la passe continue. L’indexation hache plusieurs fichiers à la fois : un cœur reste libre, deux cœurs à partir de 8 processeurs, et moins de workers si la charge de la machine dépasse déjà le nombre de CPU.
- Un nom ou un chemin qui contient, hors d’un mot plus long, `secret`, `credential`, `token`, `password` ou `passwd` (un `s` final facultatif) n’est pas indexé et n’entre pas dans le blob. `secretary` et `tokenizer` restent. Le journal ne compte que le nombre d’écarts, sans les chemins.
- Dédoublonnage par hash SHA-256 du fichier entier. L’index JSON est compressé en gzip avant le chiffrement. Un client accepte encore un ancien blob non compressé. La décompression s’arrête à 64 Mio et à 131 072 fichiers.
- Même en cas de compromission du serveur, les noms de fichiers restent illisibles.

## Images dans un message

Un message de chat ou de mur contient au plus une image, sous la forme `[[img:data:image/jpeg;base64,…]]` ou `[[img:data:image/png;base64,…]]`. Le client émetteur décode un JPEG ou un PNG, ramène le plus grand côté à 1 280 pixels et le fichier à 200 Ko, puis réencode dans le même format. Un PNG garde sa transparence. Le GIF et le SVG sont refusés. Chaque client qui reçoit le message refait cette opération avant de l’afficher : un fichier illisible, trop grand, ou d’un autre format, est retiré. Le mur reste chiffré : le serveur ne voit pas l’image.

Une réaction de mur est un code d’emoji (`lol`, `smile`, …) associé aux identifiants des membres qui l’ont choisie. Le nombre affiché est la taille de cette liste. Un second choix du même membre retire son identifiant. Seuls les codes connus sont gardés, et une réaction compte au plus 200 membres. Tout cela est dans le mur chiffré : le serveur ne voit ni l’emoji ni le compte.

## Avis de workflow (GitHub, Forgejo)

Le guide pas à pas (Actions, webhook natif, secret) est dans `docs/moderateurs/WEBHOOKS.md`. Le créateur active une adresse dans les paramètres du client. Le serveur répond une fois avec le jeton (`enable` ou `rotate`). `rotate` remplace l’empreinte : l’ancienne adresse ne marche plus, les avis déjà en file restent. `disable` retire l’empreinte et la file. `status` dit seulement si une adresse existe. `pull` renvoie les avis et les efface. Un pair qui n’est pas le créateur, ou qui est banni, reçoit 403.

`POST /v1/hook/{token}` ne demande pas le secret de communauté. Le chemin est de l’hexadécimal minuscule (64 caractères). Le corps fait au plus 64 Ko.

- `{"text":"…"}` est mis en file (500 caractères au plus). C’est l’appel à utiliser dans GitHub Actions et dans Forgejo.
- Un objet `workflow_run` dont `conclusion` vaut `failure` devient `Échec du workflow {nom} sur {branche}`, plus une URL `https` si elle est courte, sans espace et sans identifiant. Les autres conclusions répondent 204 et ne sont pas mises en file, pour que la forge ne recommence pas.
- Un objet `release` avec `action` `published` ou `created` devient `Nouvelle version {tag}`, avec la même règle d’URL. Les autres actions répondent 204.
- Un autre objet JSON répond 204. Un corps qui n’est pas du JSON répond 400.

Le serveur journalise `hook {id} queued` ou `hook rejected`, jamais le jeton ni le texte. Au plus 16 avis acceptés par communauté et par heure (compteur en mémoire, remis à zéro au redémarrage). Au-delà : 429, rien n’est ajouté. Une adresse qui se trompe de jeton est limitée à environ 30 essais par minute et par IP. La file garde 16 avis ; les plus anciens sont écartés. Le texte reste lisible par le serveur tant que le client du créateur ne l’a pas publié sur le mur chiffré. S’il s’arrête entre le `pull` et cette publication, l’avis est perdu.

## Recherche

- La requête fait entre **2 et 64** caractères. Une requête vide est refusée : elle renvoyait auparavant toute la bibliothèque.
- Au plus **256** fichiers par réponse. La réponse suit le nom du fichier, sans tenir compte de la casse, puis la taille, puis l’empreinte. La limite garde donc les mêmes fichiers d’une recherche à l’autre.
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

Une adresse d’écoute wildcard (`0.0.0.0`, `[::]` ou hôte vide) est remplacée dans la présence par une adresse d’interface locale, car une adresse wildcard ne peut pas servir de destination TCP. `0.0.0.0` reste en IPv4 seulement si l’écoute des deux familles a échoué. Sinon, comme `[::]` et l’hôte vide, le client préfère une adresse IPv4 privée, puis une autre adresse IPv4, puis IPv6. Les adresses IPv6 link-local sont annoncées avec leur zone d’interface. Sur le réseau local, la connexion directe essaie d’abord les indices IPv4.

## Téléchargement multi-sources

- Un fichier peut être téléchargé en parallèle depuis plusieurs pairs.
- Découpage en ranges.
- Score de pairs (moyenne mobile de la vitesse) : les pairs rapides sont privilégiés.
- Bascule automatique : si un pair devient injoignable, le range restant est réassigné à un autre pair connecté.
- Les écritures partielles et le renommage final restent dans le dossier de téléchargement, sans suivre les liens symboliques ni remplacer une destination existante. Si le nom de base est déjà pris, le fichier reçu prend un nom libre dérivé de son empreinte. Un fichier multi-sources n'est renommé et marqué terminé qu'après réception de toutes ses plages ; un EOF avant la fin d'une plage la marque en erreur. Avant cette publication, le client recalcule le SHA-256 du fichier reçu. Une empreinte vide ou différente refuse la publication.
- Une nouvelle requête d'envoi ou le remplacement de la session directe annule la vérification de contenu obsolète d'un envoi exact, afin de borner les hashes pleine taille provoqués par des requêtes répétées.

## Isolation

- Un serveur / un client peuvent gérer N communautés.
- Aucune donnée n’est partagée entre CommunityID différents.
- Les clés de session P2P lient l’identifiant de communauté et les deux identifiants de pair.
- Un message reçu sur un lien direct appartient à la communauté de cette session. Un fichier n’est proposé et envoyé que s’il est visible dans cette communauté.

## Stockage serveur

- Présence : mémoire (TTL 128 s). Le client la renouvelle toutes les 8 secondes. Si le serveur redevient joignable, ou si une action reçoit `403` `not a member`, le client renvoie la présence tout de suite et, dans ce second cas, rejoue l’action une fois. Le journal du serveur note l’arrivée, le départ (timeout, quit, kick) et la réception d’un index. Un simple renouvellement de présence n’est pas journalisé. L’arrivée, un changement et un refus incluent la version annoncée par le client. Ce n’est pas une preuve du binaire : le champ n’est pas signé. Le journal du client note le passage à `connected to <adresse>` ou `disconnected from <adresse>` selon cette sonde `GET /v1/info`. Un changement d’adresse écrit aussi cette ligne, même si le lien reste joignable. Lorsque `GET /v1/info` ou une présence acceptée annonce la version du serveur, le client écrit une ligne `server version` (une fois, puis seulement si elle change). Une présence refusée ne contient pas la version du serveur. Le pseudonyme éventuel voyage dans cette présence, dans `GET /v1/peers`, et dans `GET /v1/peer-events`. Ces deux lectures renvoient aussi la version et le numéro `compat` annoncés. Un changement qui ne porte que sur `version` ou `compat` est enregistré tout de suite et reste visible dans `GET /v1/peers`. Il n’est journalisé et poussé dans `GET /v1/peer-events` qu’au plus une fois toutes les 32 secondes pour un même pair. La commande `/peers` de l’assistant ajoute la version sur chaque ligne (ou `unknown` si le pair n’en a pas annoncé).
- Recherche de fichiers : entre pairs seulement. Le message `SEARCH` peut porter `kind` : `image`, `audio`, `video`, `doc` ou `archive`. Absent, tous les types répondent. Un type inconnu est refusé. La réponse et un `GET` ne portent que les fichiers visibles dans la communauté de la session. Un dossier limité à une autre communauté reste hors de cette session.
- Créateur + bans : SQLite (`f2f.db`)
- Index de fichiers : blobs chiffrés en mémoire
- Le serveur ne voit pas le contenu des chats, des fichiers, du mur ou les secrets de communauté.
- Exception : le texte d’un avis de workflow en attente reste lisible par le serveur jusqu’à sa publication sur le mur chiffré.
