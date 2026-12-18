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
- Assistant Ollama (**expérimental**) et templates d’interface

## Démarrage rapide

```bash
# Serveur
go run ./cmd/server -config examples/self-hosted/f2f-server.json

# Client
go run ./cmd/client -daemon
# UI : http://127.0.0.1:1337
# Communautés et partages : ~/.config/f2f/f2f-config.json
```

## État de maturité

Le cœur fonctionnel (présence, chat, mur, fichiers, modération, blocklist, i18n) est considéré **prêt pour un premier déploiement en laboratoire**.

La fonctionnalité **backup distribué** est **expérimentale** : elle permet de déclarer des offres et des demandes, mais ne réplique pas encore les données.

La **mise à jour Git** est **expérimentale**. Le bouton reste désactivé. Une case, décochée par défaut, peut seulement comparer le dépôt déclaré à la copie locale.

L’intégration **Ollama** (bot) est **expérimentale** et optionnelle. Les templates d’interface sont optionnels.

Avant un usage en production réelle :

- Vérifier les secrets (24+ caractères)
- Configurer `allow_private` selon l’environnement (LAN/air-gap vs Internet)
- Mettre un reverse proxy (Nginx/Caddy) avec TLS
- Surveiller les logs et `/v1/metrics` (connexion locale)

## Documentation

| Fichier | Contenu |
| --- | --- |
| `docs/PROTOCOL.md` | Protocole, isolation, chiffrement, endpoints |
| `docs/INSTALL-SERVER.md` | Installation serveur + systemd |
| `docs/SHARED-HOSTING.md` | Hébergement mutualisé (Passenger) et pièges de mise en œuvre |
| `docs/INSTALL-CLIENT.md` | Installation client (tous OS) |
| `docs/ADMIN-GUIDE.md` | Guide administrateur (config, modération, reverse proxy) |
| `docs/USER-GUIDE.md` | Guide utilisateur (secrets, invitations, bonnes pratiques) |
| `docs/MODERATOR-GUIDE.md` | Guide du modérateur de communauté |
| `docs/WEBHOOKS.md` | Avis de mur depuis GitHub ou Forgejo |
| `docs/TEMPLATE-GUIDE.md` | Création de templates UI (globaux, sanitizés) |
| `docs/BUILD.md` | Build et intégration continue |
| `docs/TODO.md` | Roadmap |
| `examples/self-hosted/f2f-server.json` | Exemple de configuration serveur |

## Principes

- Le secret de communauté ne quitte jamais les clients.
- Index de fichiers chiffré et compressé, poussé uniquement au démarrage / ajout de répertoire.
- Recherche accélérée (trigrammes au-delà de 20 000 fichiers, priorité aux pairs rapides).
- Les communautés sont strictement étanches (CommunityID = SHA-256(name ‖ secret)).
- Fonctionne en LAN air-gap comme sur Internet.

## Licence

[YOLO](LICENSE) — fais-en ce que tu veux.
