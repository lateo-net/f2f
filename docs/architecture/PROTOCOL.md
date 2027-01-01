# Protocole f2f

> **Pages liées :** [index de la documentation](../../README.md) · [présence](PRESENCE.md) · [pair-à-pair](P2P.md) · [mur](WALL.md) · [fichiers](FILES.md) · [communautés](COMMUNITY.md) · [appels vocaux](../utilisateurs/VOICE.md)

## Identité

- **CommunityID** = `SHA-256(nom || "\0" || secret)`, calculé à la création puis figé. Un renouvellement du secret ne change pas cet identifiant.
- Le serveur conserve la clé publique courante, la clé précédente, la génération, la date de renouvellement et un blob de re-clé. Il ne reçoit jamais le secret.
- **PeerID** est l’empreinte de la clé publique Ed25519. Chaque pair signe avec sa clé privée.

## Authentification

Les requêtes de communauté portent `community_id`, `peer_id`, `timestamp` et une signature Ed25519. Les lectures sensibles exigent aussi `community_signature`, produite localement. Le serveur vérifie la fraîcheur : au plus 300 secondes dans le passé et 60 secondes dans le futur.

Après 8 échecs de signature, l’adresse est verrouillée progressivement, de 5 minutes à 24 heures, par adresse et communauté.

## Endpoints principaux

| Méthode | Chemin | Fonction |
|---------|--------|----------|
| POST | `/v1/presence` | Inscription et renouvellement de présence |
| GET | `/v1/peers` | Membres présents dans une communauté |
| GET | `/v1/peer-events` | Changements récents de présence |
| POST/GET | `/v1/signal` | Signalisation P2P et interrogation des signaux |
| POST/GET | `/v1/voice/signal` | Signalisation vocale chiffrée et interrogation de sa file |
| GET/POST | `/v1/voice/room` | Roster vocal optionnel selon `voice_room_metadata` |
| POST | `/v1/voice/transcribe` | Transcription d’un enregistrement WAV envoyé volontairement en fin de session |
| POST | `/v1/voice/transcribe/load` | Chargement du modèle audio, demandé quand un membre coche la case de transcription |
| POST | `/v1/voice/transcribe/release` | Fin d’appel signalée par ce membre ; le modèle audio est déchargé 8 minutes plus tard s’il n’est plus retenu |
| POST | `/v1/relay` | Relais des messages quand le P2P échoue |
| POST | `/v1/mod` | Silence, kick, ban et unban (créateur uniquement) |
| POST | `/v1/community/leave` | Départ d’un membre |
| POST | `/v1/community/transfer` | Transfert du rôle de créateur |
| POST | `/v1/community/rotate` | Renouvellement du secret, réservé au modérateur, au plus une fois tous les 32 jours |
| GET | `/v1/community/rekey` | Blob opaque permettant à un membre encore muni de l’ancien secret de récupérer le secret courant |
| GET/POST | `/v1/community/wall-rekey` | Relecture et réécriture du mur par le modérateur après un renouvellement |
| GET/POST | `/v1/community/item-rekey` | Relecture et réécriture des sondages, idées et réponses par le modérateur après un renouvellement |
| GET | `/v1/role` | Rôle du pair dans la communauté. Signature `role` ; l’identifiant annoncé doit être l’empreinte de la clé |
| GET/POST | `/v1/index` | Lecture et stockage d’index chiffrés. `allow_files` à faux répond `403` |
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
| POST | `/v1/wall/bot-report` | Signalement d’un message averti, signé par le bot |
| GET | `/v1/info`, `/v1/terms` | Informations publiques du serveur |
| GET/POST | `/v1/templates` | Liste, historique, identifiants signalés, et dépôt de templates |
| POST | `/v1/templates/drop` | Suppression des copies plus anciennes d’un même nom |
| POST | `/v1/templates/report` | Signalement d’un thème envoyé |
| POST | `/v1/templates/reports` | Liste des signalements de thèmes, réservée à `theme_moderators` |
| POST | `/v1/templates/ignore` | Effacement des signalements d’un thème |
| POST | `/v1/templates/remove` | Suppression d’un thème signalé |
| GET | `/v1/template` | Téléchargement d’un template |
| GET | `/v1/template/preview?id=` | Aperçu d’un thème envoyé |
| POST | `/v1/blocklist/update` | Rechargement des blocklists, uniquement depuis une connexion locale |
| GET | `/v1/metrics`, `/v1/alert` | Métriques et dernière alerte, uniquement depuis une connexion locale |

`/info api` reprend ce tableau et reste disponible à tout membre.

## Suite

| Sujet | Document |
| --- | --- |
| Présence, pairs, `/v1/info` | [Présence](PRESENCE.md) |
| Poignée de main, relais, isolation | [Pair-à-pair](P2P.md) |
| Mur, images, sondages | [Mur](WALL.md) |
| Index, recherche, téléchargement | [Fichiers](FILES.md) |
| Création et renouvellement | [Communautés](COMMUNITY.md) |
| Signalisation vocale | [Appels vocaux](../utilisateurs/VOICE.md) |
