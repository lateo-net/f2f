# f2f

[English](README-EN.md)

![f2f](docs/f2f_alt.png)

Application friend-to-friend (f2f) sécurisée, légère et multi-communautés.

Projet né de ma nostalgie et inspiré de [WASTE](https://waste.sourceforge.net/), mais avec :

- Découverte centralisée (serveur HTTP)
- Trafic P2P chiffré (AES-256-GCM)
- Client en arrière-plan + UI web localhost
- Chat privé, salon, mur et partage de fichiers
- Isolation stricte entre communautés
- Blocklist IP et whitelist CIDR IPv4/IPv6, configurables par l’administrateur
- Assistant avec un endpoint compatible Ollama (**expérimental**) et templates d’interface

## Démarrage rapide

```bash
# Serveur
go run ./cmd/server -config examples/self-hosted/f2f-server.json

# Client
go run ./cmd/client -daemon
# UI : http://127.0.0.1:1337
# Communautés et partages : ~/.config/f2f/f2f-config.json
```

> Le serveur est prévu pour Linux. Les workflows de forge publient les serveurs Linux. Les clients Windows, FreeBSD et macOS restent des cibles distinctes.

## État de maturité

Le cœur fonctionnel (présence, chat, mur, fichiers, modération, blocklist, i18n) est considéré **prêt pour un premier déploiement en laboratoire**.

L’intégration d’un **endpoint compatible Ollama** (bot, local ou distant) est encore considérée **expérimentale**. Elle est et restera optionnelle.

La **mise à jour** des clients suit la politique de l’administrateur du serveur. Les cases de vérification et d’installation automatiques restent décochées par défaut, sauf si l’administrateur les fixe. La mécanique reste **expérimentale** à ce stade.

Le **vocal** est **expérimental**.

La fonctionnalité **backup distribué** n’est pas encore disponible : la déclaration des offres et des demandes est implémentée, mais pas la réplication des données.

Avant un usage en production réelle :

- Vérifier les secrets (24+ caractères)
- Configurer `allow_private` selon l’environnement (LAN/air-gap vs Internet)
- Mettre un reverse proxy (Nginx/Caddy) avec TLS
- Surveiller les logs et `/v1/metrics` (connexion locale)

## Documentation

L’[index de la documentation](README.md) rassemble tous les guides. Les pages principales sont :

- [Guide utilisateur](docs/utilisateurs/USER-GUIDE.md)
- [Communautés](docs/utilisateurs/COMMUNITIES.md)
- [Fichiers](docs/utilisateurs/FILES.md)
- [Chat et mur](docs/utilisateurs/CHAT.md)
- [Appels vocaux](docs/utilisateurs/VOICE.md)
- [Installation du client](docs/utilisateurs/INSTALL-CLIENT.md)
- [Installation du serveur](docs/administrateurs/INSTALL-SERVER.md)
- [Guide administrateur](docs/administrateurs/ADMIN-GUIDE.md)
- [Configuration du serveur](docs/administrateurs/CONFIG.md)
- [Build et intégration continue](docs/developpement/BUILD.md)
- [TODO](docs/developpement/TODO.md)

## Principes

- Le secret de communauté ne quitte jamais les clients.
- Index de fichiers chiffré et compressé, poussé uniquement au démarrage / ajout de répertoire.
- Recherche accélérée (trigrammes au-delà de 20 000 fichiers, priorité aux pairs rapides).
- Les communautés sont strictement étanches (CommunityID = SHA-256(name ‖ secret)).
- Fonctionne en LAN air-gap comme sur Internet.

## Licence

[YOLO](LICENSE) — fais-en ce que tu veux.
