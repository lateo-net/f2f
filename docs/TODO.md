# TODO f2f

Légende : 

> [x] = fait. \
> [~] = partiellement fait. \
> [ ] = à faire. \
> [?] = peut-être. 


## Fait

### Serveur
- [x] Présence, peers, signaling, relay
- [x] Isolation stricte par CommunityID
- [x] Rôles, kick/ban, silence, SQLite
- [x] Blocklist (bogons + fichier + listes optionnelles)
- [x] `allow_private` (défaut true, air-gap friendly)
- [x] Anti-bruteforce progressif + rate-limit par IP
- [x] Index de recherche : un par client autorisé (`max_clients`, défaut 32), mémoire = moitié de la RAM disponible, 2 req/s par adresse sur `/v1/index`
- [x] PoW à la création de communauté (26 bits, défi serveur à usage unique, expire en 3 min)
- [x] Limite de créations par IP (5/jour)
- [x] `allow_create` (admin peut interdire les créations)
- [x] Index chiffrés + compressés, TTL serveur 48 h (paramétrable ; aucune expiration côté client)
- [x] Persistance optionnelle des index (`persist_indexes`, défaut false)
- [x] Signature obligatoire sur `GET /v1/index`
- [x] Mur permanent chiffré
- [x] Limiter les risques de malveillance sur le mur
- [x] Purge automatique des métriques (> 30 jours)
- [x] Reverse proxy documenté (Nginx air-gap / Caddy Internet)
- [x] Service systemd (Linux) + rc.d (FreeBSD) + config JSON/env
- [x] Logs à la réception d’un index, à la connexion d’un client et aux changements de présence
- [x] Modifications de statut des pairs poussées aux clients
- [x] Migration de la base SQLite

### Client
- [x] Daemon + tray + UI localhost:1337 (token)
- [x] Multi-communautés, config, invitations (.f2finvite)
- [x] Live chat + mur + messages privés
- [x] Chats : mots grossiers masqués depuis `filters/badwords-fr` ou `filters/badwords-en`, selon la langue de l’interface (dossier relu au démarrage du client quand le projet est visible). Mention en italique si le texte change. `filter_words` du serveur (actif par défaut) ; la case du modérateur a le dernier mot
- [x] Mur : pastille de synchro avec le serveur
- [x] Mur : relecture par le LLM avant publication ; une politique active refuse la publication si le modèle configuré est indisponible.
- [x] Mur & PM : Indicateur d'attente dans le formulaire, si évaluation LLM. 
- [x] Recherche (trigrammes > 20k, priorité pairs rapides, requête 2–64 caractères, 100 réponses, 5 s entre deux demandes)
- [x] Téléchargement multi-sources, reprise, score de pairs, bascule
- [x] Indexation parallèle, poll 5 min, push au démarrage / ajout
- [x] Persistance locale de l’index (`f2f-index.json`, dossier de configuration du compte)
- [x] Index incrémental (mtime + taille)
- [x] i18n (fr_FR défaut, en_US)
- [x] Notifications (notify-send Linux/FreeBSD, toasts Windows)
- [x] Avatars (défaut + upload)
- [x] Rate-limit effectif (global + par pair)
- [x] Quitter une communauté
- [x] Transfert du rôle de modérateur à un pair en ligne
- [x] Départ du modérateur : avis sur le mur, rôle repris avec `/claim`. La communauté n’est pas orpheline
- [x] Pause de l’indexation
- [x] Filtres de recherche par type de fichier
- [x] Recherche : fichiers locaux et fichiers proposés par les pairs séparés
- [x] Pseudonyme
- [x] Lectures du serveur réservées au modérateur : `/info part`, `/info mem`, `/info gpu`, `/info load`, `/info temp`, `/info llm`

### Commun
- [x] Protocole Ed25519 + AES-GCM
- [x] Tests automatisés (protocol, blocklist) + workflow ForgeJo
- [x] Builds : linux (amd64/arm64), windows (amd64), freebsd (amd64/arm64)
- [x] Docstrings sur les fonctions principales
- [x] Documentation (README, docs/, examples/)
- [x] Licence YOLO
- [x] Annonce de version, identification des versions custom/sales (non fiable mais mieux que rien) 

## À faire — Serveur

- [ ] Script d'assistance à la configuration
- [x] En complément de la logique de blocklist, ajouter une logique de whitelist IP configurable côté serveur
- [ ] Débug les indexes persistants / locks SQLite
- [x] Bot Ollama — assistance standard et experte, disponibilité du modèle vérifiée, délais bornés et reprise après indisponibilité.
- [ ] Brancher l’analyse périodique des anomalies sur le modèle décisionnel ; elle n’est pas encore implémentée.
- [ ] Étudier un modèle décisionnel Ollama dédié à la modération (ex. `d1:3b` / System One) : intégration, évaluation et calibrage avant activation. Le champ `ollama_decision_model` est réservé dans la configuration et visible par `/info llm`.
- [~] Templates UI globaux (**expérimental**) — sanitization, validation ZIP, CSS appliqué. Optionnel.
- [~] Durcissements du mur : quotas mémoire hors recherche — plafonds généreux sur présence, signal, relais et mur ; le mur est une chaîne d’ajouts (48 Mio / 4 000 enregistrements) et non plus un blob remplaçable ; la file partagée de signalisation et relais garde jusqu’à 32 messages

## À faire — Client

- [x] Bot/LLM : modèle expert facultatif défini par l’admin, sélectionnable dans le chat du bot
- [ ] Templates : autoriser d'autres tags (ex: fieldset)
- [~] Sélection + upload de templates (CSS appliqué) — **expérimental**
- [ ] Support IPv6 complet dans les connexions P2P (actuellement blocklist seulement)
- [?] Packaging (deb, Homebrew, Windows installer, pkg FreeBSD)

## À faire — Commun / futur

- [ ] Améliorer la gestion de la perte de connexion à Ollama
- [~] Mécanisme de mise à jour depuis un dépôt git (optionnel, source paramétrable, **expérimental**). Avance rapide et reconstruction du client sont en place. Le bouton des paramètres reste désactivé. La vérification automatique est une case décochée par défaut. Son résultat tient en trois lignes : avance ou retard, puis le dernier message de commit local et celui du dépôt distant.
- [~] Backup distribué chiffré (**expérimental**). Offres et demandes en place. Synchronisation et chiffrement à faire.
- [?] Notifications tray plus riches (nouveau message, etc.)
- [?] Internationaliser les messages d’erreur. Les textes de l’interface sont dans `fr_FR` / `en_US` ; les erreurs renvoyées par le client et le serveur restent en français en dur.
- [?] Autres langues (après fr_FR / en_US)
