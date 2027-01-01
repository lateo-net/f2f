# TODO f2f

Légende : 

> [x] = fait. \
> [~] = partiellement fait. \
> [ ] = à faire. \
> [?] = peut-être. 

> **Pages liées :** [index de la documentation](../../README.md) · [configuration](../administrateurs/CONFIG.md) · [guide utilisateur](../utilisateurs/USER-GUIDE.md) · [build](BUILD.md)

## Fait

### Serveur
- [x] Présence, peers, signaling, relay
- [x] Isolation stricte par CommunityID
- [x] Rôles, kick/ban, silence, SQLite — le kick bloque aussi la reconnexion pendant la durée du silence configurable
- [x] Blocklist (bogons + fichier + listes optionnelles)
- [x] `allow_private` (défaut false ; ranges RFC1918 bloqués sauf `allow_private: true`)
- [x] `allow_loopback` (défaut false ; exception IPv4 loopback pour un test local direct)
- [x] Ports clients : attribution impossible <= 1024 (minimum 1025, y compris sans plage configurée)
- [x] Anti-bruteforce progressif + rate-limit par IP
- [x] Index de recherche : un par client autorisé (`max_clients`, défaut 32), mémoire = moitié de la RAM disponible, 2 req/s par adresse sur `/v1/index`
- [x] PoW à la création de communauté (26 bits, défi serveur à usage unique, expire en 3 min)
- [x] Limite de créations par IP (4/jour)
- [x] `allow_create` (admin peut interdire les créations)
- [x] Index chiffrés + compressés, TTL serveur 128 h (paramétrable ; aucune expiration côté client). Le serveur redemande l’index sur la présence dans les 8 dernières heures (le client répond au plus toutes les 8 minutes), et toutes les 8 heures si le client présent n’en a pas déposé (après 2 heures plus un décalage d’au plus une heure, pendant 32 minutes ; le client répond au plus toutes les 8 heures). Un pair absent de cette fenêtre est redemandé à son retour. La demande se tait si la mémoire des index est pleine. `X-F2f-Index-Held` évite le renvoi au démarrage seulement si cette copie est celle du dernier dépôt accepté. Le mur et les signaux ne sont relus que s’ils ont changé.
- [x] Persistance optionnelle des index (`persist_indexes`, défaut false)
- [x] Indexes persistants : SQLite en WAL, attente de 5 s sur le verrou, transactions d’écriture immédiates. Une lecture d’index ne fait plus échouer une écriture du mur, d’un webhook ou d’un autre index. Le plafond d’un index par client est vérifié dans la même transaction.
- [x] Signature obligatoire sur `GET /v1/index`
- [x] Mur permanent chiffré
- [x] Limiter les risques de malveillance sur le mur : plafonds mémoire (48 Mio / 4 096 enregistrements, réglables), chaînes et files de signaux bornés, rate limits
- [x] Purge automatique des métriques (> 30 jours)
- [x] Reverse proxy documenté (Nginx air-gap / Caddy Internet)
- [x] Service systemd (Linux) + config JSON/env
- [x] Commandes admin locales (`ls`, `ps`, `rm`, `stop`, `reload`, `help`) avec endpoint loopback authentifié
- [x] Mise à jour du serveur : manifeste signé, `update check`, `update apply` et `update rollback`, sans redémarrage automatique
- [x] Synchronisation du JSON serveur : ajout des paramètres manquants, clés disparues conservées et journalisées
- [x] Verrous de reload et arrêt gracieux
- [x] `community_items` paramétrable par l’admin (JSON et environnement), avec routes, onglets et compteurs conditionnels
- [x] Plateformes du serveur documentées : Linux
- [x] Logs à la réception d’un index, à la connexion d’un client et aux changements de présence
- [x] Modifications de statut des pairs poussées aux clients
- [x] Migration de la base SQLite
- [x] En complément de la logique de blocklist, ajouter une logique de whitelist IP configurable côté serveur
- [x] Bot avec endpoint compatible Ollama, local ou distant — assistance standard et experte, disponibilité du modèle vérifiée, délais bornés et reprise après indisponibilité.
- [x] Templates UI globaux — sanitization, validation ZIP, CSS appliqué. Optionnel.
- [x] **Mise à jour des clients pilotée par l’admin du serveur** : `client_updates` dans le JSON et les variables `F2F_CLIENT_UPDATE_*`, valeurs par défaut sûres, politique publiée par `GET /v1/info`.

### Client
- [x] Daemon + tray + UI localhost:1337 (token)
- [x] Multi-communautés, config, invitations (.f2finvite)
- [x] Live chat + mur + messages privés
- [x] Annuaire de pairs si le serveur est indisponible : mémoire des pairs connus pendant 24 heures, élection d’environ un pair sur 8, priorité au réseau local, reconnexion pendant 48 heures, sessions déjà ouvertes conservées ensuite
- [x] Chats : mots grossiers masqués depuis `filters/badwords-fr` ou `filters/badwords-en`, selon la langue de l’interface (dossier relu au démarrage du client quand le projet est visible). Mention en italique si le texte change. `filter_words` du serveur (actif par défaut) ; la case du modérateur a le dernier mot
- [x] Mur : pastille de synchro avec le serveur
- [x] Mur : relecture par le LLM avant publication ; une politique active refuse la publication si le modèle configuré est indisponible.
- [x] Mur & PM : Indicateur d'attente dans le formulaire, si évaluation LLM. 
- [x] Recherche (trigrammes > 20 480, priorité pairs rapides, requête 2–64 caractères, 256 réponses, 4 s entre deux demandes)
- [x] Téléchargement multi-sources, reprise, score de pairs, bascule
- [x] Indexation parallèle selon les CPU et la charge, vérification toutes les 16 min (noms, tailles, dates, sans hachage si rien n'a changé), push au démarrage / ajout
- [x] Persistance locale de l’index (`f2f-index.json`, dossier de configuration du compte)
- [x] Index incrémental (mtime + taille)
- [x] i18n (fr_FR défaut, en_US)
- [x] Notifications (notify-send Linux/FreeBSD, toasts Windows)
- [x] Avatars (défaut, sélection fournie + upload)
- [x] Champ description dans les paramètres et les profils partagés
- [x] Séparation du contenu et du formulaire du Wall, avec Entrée pour passer à la ligne
- [x] Rate-limit effectif (global + par pair)
- [x] Quitter une communauté
- [x] Adressage IP : endpoints privé/public, priorité au pair privé et fallback public
- [x] Transfert du rôle de modérateur à un pair en ligne, via la commande slash `/abdicate`
- [x] Départ du modérateur : avis sur le mur, rôle repris avec `/claim`. La communauté n’est pas orpheline
- [x] Pause de l’indexation
- [x] Réindexation complète demandée depuis **Répertoires partagés**, avec confirmation et publication forcée après une passe réussie
- [x] Filtres de recherche par type de fichier
- [x] Recherche : fichiers locaux et fichiers proposés par les pairs séparés. Les fichiers locaux ne comptent pas dans le seuil qui décide d’interroger les pairs lents
- [x] Pseudonyme
- [x] Lectures du serveur réservées au modérateur : `/info part`, `/info mem`, `/info gpu`, `/info load`, `/info temp`, `/info llm` ; `/status`, `/diag` et `/info` utilisent des tableaux Markdown, et `/info temp` inclut tous les capteurs exposés ; `/peers` et `/help` sont aussi en tableaux Markdown, avec un résumé SMART si disponible
- [x] Bot/LLM : modèle expert facultatif défini par l’admin, sélectionnable dans le chat du bot
- [x] Templates : balises `fieldset`, `kbd`, `samp` (`code` et `pre` l'étaient déjà)
- [x] Sélection + upload de templates (CSS appliqué)

### Commun
- [x] Protocole Ed25519 + AES-GCM
- [x] Tests automatisés (protocol, blocklist) + workflows ForgeJo et GitHub
- [x] Builds : linux (amd64/arm64, client et serveur), windows (client amd64), freebsd (client amd64/arm64), darwin (client amd64/arm64)
- [x] Docstrings sur les fonctions principales
- [x] Documentation (README, docs/, examples/)
- [x] Licence YOLO
- [x] Annonce de version, identification des versions custom/sales (non fiable mais mieux que rien) 
- [x] Mise à jour des clients : canaux `dev`, `unstable` et `stable`, source forge ou personnalisée, politique imposée par l’administrateur
- [x] Mise à jour du serveur Linux : binaires signés, commandes locales, sauvegarde de la base avant application
- [x] Documentation de la mise à jour du serveur sur systemd
- [x] Synchronisation du JSON serveur : `config sync` ajoute les paramètres manquants
- [x] Commandes `config show` et `config safety` : tableaux ASCII des valeurs actives et des avertissements de déploiement

## À faire — Serveur

- [?] **Connecteur PostgreSQL (serveur)** : préparer un connecteur PostgreSQL pour les grosses instances, avec un grand nombre de communautés et de contenu. L’endpoint du SGBDR serait configurable par l’admin (JSON et/ou variable d’environnement). Prévoir aussi un mécanisme d’ingestion/migration des données SQLite vers PostgreSQL (commande admin ou mécanisme dédié), avec validation, traçabilité et absence de perte de données.
- [ ] Script d'assistance à la configuration
- [~] Modèle décisionnel de l’endpoint compatible Ollama : le tag est chargé par `/v1/systemone` lorsqu’il est configuré, et `/info llm` l’indique. Les évaluations YES/NO de la modération (`handleModerateText` / `GenerateShort`) restent sur le modèle standard. Il reste à brancher ces évaluations sur le modèle décisionnel, sans changer leur politique, et à mesurer le gain avant activation. La route décisionnelle n’accepte pas `num_ctx` ; `d1:3b` se charge avec la fenêtre 16384 de son modèle.
- [ ] Envisager l'utilisation d'un modèle type Guard/Guardian dédié à la modération (ex : `granite3-guardian:2b`) : intégration, évaluation et calibrage avant activation. On pourrait ajouter un champ `ollama_guard_model` pour cette configuration.

## À faire — Validations transverses

- [~] **Validation navigateur de la description** : formulaire, persistance et propagation HTTP validés ; affichage dans les cartes de pairs à valider dans un navigateur.
- [~] **Validation de bout en bout du mode `community_items` désactivé** : routes absentes, annonce `/v1/info`, état client et absence de refresh validés ; masquage des onglets à valider dans un navigateur.
- [~] **Validation de bout en bout du `rm` d’une communauté active** : hors `--force`, `stop` et `reload` restent à tester. Les tests automatisés couvrent déjà `--force` et l’isolation avec deux communautés.

- [~] **Index après une mise à jour ou un merge** : les passes incomplètes et en pause sont bloquées par les tests ; le scénario de mise à jour/fusion et les messages associés restent à investiguer.
- [x] **Présence et `peer-events`** : renouvellement avant le TTL, indicateur `/v1/info`, attente de 16 secondes et reset de curseur couverts par les tests.
- [x] **Index** : le `POST /v1/index` signé aboutit à `index received` ; les snapshots incomplets ou en pause ne sont pas publiés.
- [x] **Thèmes** : une lecture de liste en cours est réutilisée sans nouvelle requête concurrente.

## À faire — Client

- [x] **UI client après redémarrage** : identifiant de processus exposé dans `/state`, rechargement complet en cas de changement et page HTML sans cache ; tests de cycle de vie ajoutés.
- [~] Interface déconnectée du client : les échecs répétés de `/state` affichent désormais un bandeau explicite dans une page déjà ouverte, distinct d'un serveur distant injoignable. Une page jamais chargée alors que le client est déjà arrêté reste à traiter par un mécanisme externe à ce serveur local.
- [~] Support IPv6 complet dans les connexions P2P : l’écoute mixte, la priorité IPv4 sur le réseau local, les zones link-local et une découverte locale signée sont implémentés ; reste à valider les cas sans adresse utilisable et l’intégration de bout en bout.
- [ ] **Recherche dans la documentation** : recherche classique locale dans l’onglet Documentation, sur les mêmes guides que le menu, archives exclues. Un résultat indique le guide et la section, et l’ouvre. La requête, le nombre de résultats et les extraits sont bornés. Cette recherche reste sur le client, sans serveur ni modèle.
- [?] **RAG sur bibliothèque(s) de documents locaux (client)** : évaluer une recherche augmentée par récupération sur les documents locaux du client, avec indexation incrémentale, permissions par communauté et absence de fuite du contenu vers le serveur ou le LLM.
- [?] Packaging (rpm, deb, Windows installer, Homebrew, pkg FreeBSD)

## À faire — Communications et sondages

- [x] Chat vocal (PM et chatroom) :
  - [x] Signalisation chiffrée, file locale bornée et roster optionnel : session directe préférée, rejeu de lecture refusé, salon limité à 8, modes client/hybrid/server distincts.
  - [~] Interface WebRTC pour les appels PM et chatroom : page `/voice` et flux simulés implémentés ; validation avec deux navigateurs réels à faire.
  - [~] Indicateur visuel lorsqu’un participant est en train de parler : analyse locale de l’audio implémentée, validation navigateur à faire.
  - [~] Coupe du son distincte pour tous les PM d’un côté et pour la chatroom de l’autre : deux flux microphone indépendants implémentés, validation navigateur à faire.
  - [x] Chatbox sur `/voice` : le chat privé et le chat de salon déjà chiffrés, sans second canal de messages, avec l’avatar de chaque auteur.
  - [x] Affichage de `/voice` : l’espace principal est réservé au partage de fenêtre et laisse voir le thème ; commandes, participants et discussion sont dans des panneaux latéraux repliables et un peu transparents. Appel privé, chatroom et participants sont repliés au départ, avec le nombre de participants visible. Les panneaux de la colonne de droite peuvent être masqués, sauf la discussion, qui prend alors toute la hauteur.
  - [x] Transcription de session : désactivée tant que `ollama_transcribe_model` est vide ou que `allow_transcribe` est faux ; la case de la page vocale demande le chargement du modèle audio, puis l’enregistrement local ; le modèle est déchargé 8 minutes après la fin de l’appel, ou au bout de 2 heures si cette fin n’est pas signalée ; après l’appel, le participant peut envoyer un WAV d’au plus 256 Mio et 7200 secondes et télécharger le texte. `/info llm` indique le modèle audio au modérateur. `ollama_transcribe_num_ctx` fixe la fenêtre de ce modèle. Validation navigateur et présence du modèle sur l’endpoint à faire.
- [?] Relais de chat par un pair, si le serveur est indisponible et que le lien direct échoue. Hors du premier chantier d’annuaire : les trames resteraient chiffrées, sans droit de modération.
- [x] Sondages de communauté :
  - [x] Tous les membres peuvent proposer un sondage.
  - [x] Maximum 2 sondages actifs par membre, sans limite pour le modérateur.
  - [x] Le créateur du sondage et le modérateur peuvent le supprimer ou l’archiver.
  - [x] Les sondages archivés sont stockés chiffrés côté serveur et ne sont récupérés par les clients qu’à la demande, par exemple avec un bouton « consulter les archives ».
  - [x] Options de sondage, vote, changement ou retrait du vote et compteurs de résultats.
  - [x] Signalements, ignore modérateur et compteur d’éléments actifs dans l’onglet.
  - [x] Compteurs des onglets publiés dans la présence, sans polling `/count`.
  - [x] Pastille de synchro avec le serveur.
  - [x] Validation de bout en bout avec un client et un serveur locaux.
- [x] Boîte à idées de communauté :
  - [x] Maximum 2 idées actives par membre, sans limite pour le modérateur.
  - [x] Les idées peuvent être anonymes (case à cocher).
  - [x] Champ « titre » facultatif pour les idées, avec première phrase/paragraphe comme titre de repli.
  - [x] Possibilité de réagir comme sur le Wall, avec changement ou retrait de la reaction.
  - [x] Modération et archivage identiques à ceux des sondages.
  - [x] Signalements, ignore modérateur et compteur d’éléments actifs dans l’onglet.
  - [x] Pastille de synchro avec le serveur.

## À faire — Références documentaires

- [ ] Onglet « Références » pour la bibliothèque documentaire de la communauté :
  - [ ] Le modérateur peut créer des catégories et classer les documents par catégorie.
  - [ ] Formulaire d’envoi de fichiers bureautiques, rattachés au type « Documents » des transferts.
  - [ ] Le formulaire d’envoi permet de sélectionner la catégorie du document.
  - [ ] Les fichiers sont stockés sur le serveur, chiffrés.

## À faire — Commun / futur

- [?] Backup distribué chiffré : l’interface est inactive ; réplication, synchronisation et chiffrement restent à concevoir.
- [?] Notifications tray plus riches (nouveau message, etc.)
- [?] Internationaliser les messages d’erreur. Les textes de l’interface sont dans `fr_FR` / `en_US` ; les erreurs renvoyées par le client et le serveur restent en français en dur.
- [?] Autres langues (après fr_FR / en_US)

## Archivé

- Hébergement mutualisé : preuve de concept fonctionnelle, mais non applicable. L’exécution de `f2f-server` n’est pas conforme aux conditions générales de vente de la plupart des fournisseurs d’hébergement mutualisé. Il n’y aura plus de travail dessus. Le texte annoté est dans `docs/archives/SHARED-HOSTING.md` ; les exemples sont dans `examples/archives/shared-hosting/`.
- Mise à jour du serveur en hébergement mutualisé, y compris la procédure validée sur l’hôte.
- Wrapper WSGI : redémarrages pour jeton, cadrage des corps, réponses gateway, instantané `Settings`, tests Python, documentation et validation de la mise à jour du binaire.
- Réponse immédiate de `GET /v1/peer-events` derrière ce proxy, et limite d’une lecture toutes les 2 secondes.
- Mesure du wrapper Python (`wrapper.pid`).
