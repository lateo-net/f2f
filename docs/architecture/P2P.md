# Pair-à-pair

> **Pages liées :** [protocole](PROTOCOL.md) · [présence](PRESENCE.md) · [fichiers](FILES.md)

## Poignée de main

1. L’initiateur envoie `HELLO` avec la communauté, son identité, une clé éphémère X25519 et une signature.
2. Le destinataire répond `CHALLENGE`.
3. L’initiateur répond `AUTH`.
4. Le destinataire répond `OK`.
5. Les clés de session viennent de X25519, de l’identifiant de communauté et des deux identifiants de pair. Le secret de communauté n’entre pas dans cette dérivation.
6. Les messages suivants sont chiffrés en AES-256-GCM.

Un client accepte au plus 64 poignées de main entrantes. Le serveur ne participe pas à ce chiffrement.

## Session et isolation

Tant que le serveur répond, une nouvelle session directe exige une liste fraîche et la présence du pair. `known-peers.enc` n’admet personne. `known-members.enc` expire après 24 heures.

Un message reçu sur un lien direct appartient à la communauté de cette session. CHAT, PM et l’accusé n’empruntent ce lien que s’il a été ouvert pour la même communauté. Sinon ils passent par le relais chiffré. Un fichier n’est proposé que s’il est visible dans cette communauté.

Si une session se ferme alors que la dernière liste est encore fraîche et contient le pair, le client recompose tout de suite. Une seconde fermeture du même lien dans les 8 secondes reprend le délai de 8 secondes. Le keepalive TCP attend 8 secondes, sonde toutes les 8 secondes, et ferme après 4 sondes sans réponse.

## Relais

`POST /v1/signal` accepte 256 Kio et conserve 32 signaux par destinataire. Un rejeu de lecture répond 401 et ne vide pas la file.

`POST /v1/relay` accepte 2 Mio. La file partagée est limitée à 32 messages. Les messages restent chiffrés. Le relais ne transporte pas les fichiers. Si le lien direct échoue, le chat et le mur passent par ce relais, et le partage de fichiers s’arrête.

Un message `PROFILE` porte le pseudonyme et, s’il y en a une, une image JPEG ou PNG d’au plus 96 pixels et 32 Ko.

## Secours

Une coupure courte n’ouvre pas l’annuaire. Le client attend 64 secondes sans `GET /v1/info`, et demande à des pairs connectés s’ils voient encore le serveur. Ensuite, pendant au plus 48 heures, des pairs annuaire peuvent présenter la dernière liste. Après 48 heures, seules les sessions déjà ouvertes continuent. Le mur attend le serveur.

Sur le réseau local, les clients s’annoncent en UDP multicast sur le port 37888. L’annonce est signée, sans secret ni identifiant de communauté, et n’inscrit pas le pair.

## Remise

CHAT et PM portent un identifiant de livraison. Le destinataire déduplique pendant une heure et accuse réception. Chaque client conserve au plus 1 024 livraisons en attente et 8 Mio. `persist_chat_outbox`, désactivé par défaut, chiffre cette file sur disque.
