# TODO f2f

Légende : **S** = serveur, **C** = client, **S+C** = les deux.

## Fait

### Serveur
- [x] Présence, peers, signaling, relay
- [x] Isolation stricte par CommunityID
- [x] Rôles, kick/ban, silence, SQLite
- [x] Blocklist (bogons + fichier + listes optionnelles)
- [x] `allow_private` (défaut true, air-gap friendly)
- [x] Anti-bruteforce progressif + rate-limit par IP
- [x] PoW à la création de communauté (difficulté 18)
- [x] Limite de créations par IP (10/jour)
- [x] `allow_create` (admin peut interdire les créations)
- [x] Index chiffrés + compressés, TTL 48 h (paramétrable)
- [x] Persistance optionnelle des index (`persist_indexes`, défaut false)
- [x] Signature obligatoire sur `GET /v1/index`
- [x] Mur permanent chiffré
- [~] Bot Ollama (**expérimental**) — assistance, modération, analyse d’anomalies. Optionnel, non requis.
- [x] Purge automatique des métriques (> 30 jours)
- [~] Templates UI globaux (**expérimental**) — sanitization, validation ZIP, CSS appliqué. Optionnel.
- [x] Reverse proxy documenté (Nginx air-gap / Caddy Internet)
- [x] Service systemd (Linux) + rc.d (FreeBSD) + config JSON/env

### Client
- [x] Daemon + tray + UI localhost:1337 (token)
- [x] Multi-communautés, config, invitations (.f2finvite)
- [x] Live chat + mur + messages privés
- [x] Recherche (trigrammes > 20k, priorité pairs rapides)
- [x] Téléchargement multi-sources, reprise, score de pairs, bascule
- [x] Indexation parallèle, poll 5 min, push au démarrage / ajout
- [x] Persistance locale de l’index (`f2f-index.json`)
- [x] Index incrémental (mtime + taille)
- [x] i18n (fr_FR défaut, en_US)
- [~] Sélection + upload de templates (CSS appliqué) — **expérimental**
- [x] Notifications (notify-send Linux/FreeBSD, toasts Windows)
- [x] Avatars (SVG défaut + upload)
- [x] Rate-limit effectif (global + par pair)

### Commun
- [x] Protocole Ed25519 + AES-GCM
- [x] Tests automatisés (protocol, blocklist) + workflow ForgeJo
- [x] Builds : linux (amd64/arm64), windows (amd64), freebsd (amd64/arm64)
- [x] Docstrings sur les fonctions principales
- [x] Documentation (README, docs/, examples/)
- [x] Licence YOLO

## À faire — Serveur

- [ ] Quotas mémoire par communauté (taille max du mur, nombre de signals)
- [ ] Endpoint admin pour recharger la blocklist à chaud

## À faire — Client

- [ ] Support IPv6 complet dans les connexions P2P (actuellement blocklist seulement)
- [ ] Packaging (deb, Homebrew, Windows installer, pkg FreeBSD)

## À faire — Commun / futur

- [~] Backup distribué chiffré (**expérimental**)  
      Offres et demandes en place. Synchronisation et chiffrement à faire.
- [ ] Notifications tray plus riches (nouveau message, etc.)
- [ ] Autres langues (après fr_FR / en_US)
