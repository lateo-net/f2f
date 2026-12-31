# Guide administrateur f2f

Ce document s’adresse à la personne qui déploie et administre le serveur f2f.

> **Pages liées :** [index de la documentation](../../README.md) · [installation du serveur](INSTALL-SERVER.md) · [guide utilisateur](../utilisateurs/USER-GUIDE.md) · [protocole](../architecture/PROTOCOL.md)

## Rôle de l’admin

- Déployer et maintenir le serveur de découverte / signaling
- Définir la politique de modération globale
- Gérer la blocklist
- Surveiller les logs
- L’admin **ne voit jamais** les secrets de communauté, le contenu des fichiers, ni le mur en clair
- Le renouvellement du secret est fait par le client du modérateur, au plus tous les 32 jours. Le serveur conserve seulement les clés publiques courante et précédente, plus un blob opaque. Un redémarrage du serveur applique la migration SQLite correspondante.

## Installation

Voir `INSTALL-SERVER.md` pour la procédure complète (compilation, utilisateur, systemd).

Résumé :
```bash
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o f2f-server ./cmd/server
sudo cp f2f-server /usr/local/bin/
sudo cp examples/self-hosted/f2f-server.service.example.txt /etc/systemd/system/f2f-server.service
sudo systemctl enable --now f2f-server
```

## Configuration

Toute la configuration se fait par **fichier JSON** et/ou **variables d’environnement**.  
Aucun flag métier n’est nécessaire (seul `-config` ou `F2F_CONFIG`).

### Fichier (`/etc/f2f/server.json`)

```json
{
  "listen": ":8080",
  "db": "/var/lib/f2f/f2f.db",
  "ollama_url": "http://llm.example.net:11434",
  "ollama_model": "ministral-3:3b",
  "ollama_expert_model": "",
  "ollama_decision_model": "",
  "ollama_transcribe_model": "",
  "mod_level": "warn",
  "index_ttl_hours": 128,
  "max_clients": 32,
  "max_index_kib": 32768,
  "max_wall_record_kib": 768,
  "max_wall_chain_kib": 49152,
  "max_wall_records": 4096,
  "metrics_interval_minutes": 16,
  "allow_create": true,
  "community_items": true,
  "allow_private": false,
  "allow_loopback": false,
  "filter_words": true,
  "theme_moderators": [],
  "blocklist": "/etc/f2f/blocklist.txt",
  "ip_whitelist": [],
  "voice_room_metadata": "hybrid",
  "auto_bluetack_level1": false,
  "blocklists": []
}
```

`ollama_url` peut désigner un endpoint local ou distant : proxy, load-balancer ou service LLM tel qu’Olla. Le serveur f2f appelle cette URL ; le service LLM n’a pas besoin d’être installé sur la même machine.

`voice_room_metadata` contrôle le roster vocal optionnel. `client` désactive les routes de roster côté serveur : les participants se découvrent par la liste des pairs. `hybrid` publie le roster comme indication. `server` traite le roster comme autoritatif. Le défaut est `hybrid`. Un salon compte au plus 8 membres. Les messages vocaux restent chiffrés ; une session pair directe est préférée à la file du serveur. La page `/voice` implémente les appels ; la validation de bout en bout avec deux navigateurs réels reste à faire.

### Modérateurs et signalements

L’administrateur ne désigne pas de modérateur de communauté dans la configuration. Le créateur de la communauté en est le modérateur, y compris pour les signalements du mur, des idées et des sondages. Les champs `mod_level` et `mod_prompt` règlent uniquement le filtrage de contenu ; ils ne transfèrent pas ce rôle. La seule exception est la modération globale des skins, réservée aux identifiants de `theme_moderators`.

### Commandes d’administration

Les commandes admin sont dispatchées avant le démarrage normal du serveur ; elles ne changent pas le chemin de démarrage habituel. Les options globales (`-config`, `-debug`) doivent précéder la sous-commande.

```text
f2f-server help
f2f-server ls
f2f-server ps
f2f-server rm <community-id> --yes [--force]
f2f-server stop
f2f-server reload
f2f-server update check
f2f-server update apply
f2f-server update rollback
f2f-server config sync
f2f-server metrics
```

- `help` affiche les commandes sans ouvrir SQLite ni démarrer le serveur.
- `ls` et `ps` interrogent le endpoint admin local ; `ps` indique les communautés actives et leur nombre de membres.
- `rm` exige `--yes`. Si des membres sont actifs, `--force` est également requis. La suppression est transactionnelle et nettoie les données liées à la communauté.
- `stop` et `reload` utilisent le endpoint admin local protégé par jeton. `reload` attend la fin gracieuse de l’ancien processus avant de lancer le nouveau avec les mêmes options globales.
- `update check`, `update apply` et `update rollback` lisent la configuration locale. Ils n’ouvrent pas le endpoint admin pour télécharger, et ils ne démarrent pas le serveur. Le détail est dans [Mise à jour du serveur](#mise-à-jour-du-serveur).
- `config sync` ajoute au JSON les paramètres connus qui manquent, avec leur valeur par défaut. Il laisse les clés disparues. Le détail est dans [Synchronisation du fichier](#synchronisation-du-fichier).
- `metrics` lit `*.metrics` et affiche des tableaux Markdown pour la dernière heure, les dernières 24 heures, la dernière semaine et le dernier mois. Il ne démarre pas le serveur.
- Le endpoint admin écoute uniquement sur loopback et utilise un jeton aléatoire stocké dans un fichier mode `0600` à côté de la base (`<db>.admin`). Il n’est jamais journalisé.

### Conditions d’utilisation

Le champ `terms` contient un texte public de **8 192 caractères au plus**. Il est servi sans authentification par `GET /v1/terms` : n’y place aucun secret.

Comportement :

- Sans champ `terms`, le serveur publie un court texte intégré (échange entre connaissances, pas de secrets). `examples/self-hosted/f2f-server.json` en montre un autre.
- `"terms": ""` désactive les conditions. Tout autre texte remplace le texte par défaut.
- Un changement de texte change son empreinte SHA-256 et demande une nouvelle acceptation au client livré avec f2f.
- Un client modifié peut ignorer cette fenêtre ; le serveur n’impose pas l’acceptation sur les autres routes.
- Un texte trop long est ignoré. Le journal indique `terms too long, ignored` sans recopier le texte.

La configuration est relue au démarrage. Après une modification, redémarre le serveur puis le client.

`community_items` contrôle les sondages et la boîte à idées. Il est **activé par défaut**. Avec `"community_items": false`, le serveur n’expose pas leurs routes et le client masque leurs onglets. Tu peux aussi écrire `F2F_COMMUNITY_ITEMS=0` ou `F2F_COMMUNITY_ITEMS=false` pour désactiver la fonctionnalité, ou `1`/`true` pour la réactiver. Le [guide Community items](../utilisateurs/COMMUNITY-ITEMS.md) décrit leur utilisation.

### Variables d’environnement (surchargent le fichier)

| Variable | Description |
|----------|-------------|
| `F2F_CONFIG` | Chemin du fichier JSON |
| `F2F_LISTEN` | Adresse d’écoute |
| `F2F_DB` | Chemin SQLite |
| `F2F_MOD` | `off` \| `warn` \| `censor` \| `ban` |
| `F2F_MOD_PROMPT` | Prompt de politique personnalisé |
| `F2F_INDEX_TTL_HOURS` | Durée de vie des copies d’index conservées par le serveur, en heures (défaut 128). N’efface ni les index sur les clients ni les fichiers partagés. |
| `F2F_MAX_CLIENTS` | Clients autorisés dans une communauté (défaut 32). Un index de fichiers par client. |
| `F2F_METRICS_INTERVAL_MINUTES` | Intervalle des métriques et du journal de ressources, en minutes. Multiple de 8. Défaut 16 |
| `F2F_ALLOW_CREATE` | `0` ou `false` pour interdire la création de communautés |
| `F2F_BLOCKLIST` | Fichier blocklist local |
| `F2F_IP_WHITELIST` | Plages CIDR IPv4/IPv6 autorisées, séparées par des virgules ; `none` désactive la whitelist |
| `F2F_PROXY_TOKEN` | Jeton du reverse proxy local. Vide : aucun en-tête d’adresse visiteur n’est lu. Le jeton n’est pas journalisé |
| `F2F_AUTO_BLUETACK` | `1` ou `true` pour activer Level1 |
| `F2F_ALLOW_LOOPBACK` | `true` pour autoriser les sources IPv4 loopback (`127.0.0.0/8`) pour un test local direct ; `false` par défaut |
| `F2F_CLIENT_UPDATES` | `false` pour couper les mises à jour des clients |
| `F2F_CLIENT_UPDATE_SOURCE` | `forge` ou `custom` |
| `F2F_CLIENT_UPDATE_CHANNEL` | `stable`, `unstable` ou `dev`. Une valeur présente verrouille le canal |
| `F2F_CLIENT_UPDATE_URL` | Adresse imposée de la forge ou de la source personnalisée |
| `F2F_SERVER_UPDATES` | `false` pour couper les mises à jour du serveur |
| `F2F_SERVER_UPDATE_SOURCE` | `forge` ou `custom` |
| `F2F_SERVER_UPDATE_CHANNEL` | `stable` ou `unstable`. Le défaut est `stable` |
| `F2F_SERVER_UPDATE_FORGE` | `github` ou `forgejo` |
| `F2F_SERVER_UPDATE_URL` | Adresse de la forge ou de la source personnalisée du serveur |
| `F2F_SERVER_UPDATE_ALLOW_HTTP` | `true` pour autoriser `http` |
| `OLLAMA_URL` | URL de l’endpoint compatible Ollama, local ou distant (vide = bot sans LLM) |
| `OLLAMA_MODEL` | Modèle de l’endpoint compatible Ollama |
| `OLLAMA_EXPERT_MODEL` | Modèle expert optionnel, proposé aux membres dans le chat privé du bot |
| `OLLAMA_TRANSCRIBE_MODEL` | Modèle de transcription des sessions vocales ; une valeur vide désactive la transcription |

Les métriques sont historisées dans un fichier séparé (`*.metrics`). Un échantillon est enregistré selon `metrics_interval_minutes` (défaut **16**, multiple de **8**), même sans endpoint compatible Ollama. Le premier échantillon est écrit au démarrage. Chaque échantillon journalise aussi une ligne `resources:` avec le RSS et le CPU du serveur Go. Derrière le reverse proxy local, `SIGHUP` est ignoré et journalisé ; `SIGTERM` et l’interruption journalisent `shutdown:` puis arrêtent le serveur. L’analyse LLM des échecs d’authentification n’a lieu que si cet endpoint est configuré.  
Les échantillons de plus de **30 jours** sont purgés automatiquement (toutes les 6 h).  
`GET /v1/metrics` et `GET /v1/alert` ne répondent qu’à une connexion locale. Le pair TCP doit être cette machine ou le proxy local, et l’adresse visiteur doit être en boucle locale. Derrière le proxy, un visiteur Internet reçoit 403. Les exemples Nginx et Caddy répondent 403 sur `/v1/metrics`, `/v1/alert` et `/v1/blocklist/update` avant de transmettre le reste.  
`f2f-server metrics` affiche ces échantillons en tableaux.

### Persistance des index chiffrés

Par défaut les index de fichiers chiffrés restent **en mémoire** (meilleures performances si le serveur a assez de RAM).

Pour les conserver sur disque et **ne plus les garder en mémoire vive** (redémarrage nécessaire) :
```json
"persist_indexes": true
```
Le fichier SQLite porte alors les blobs. Une lecture les charge le temps de la réponse, puis les relâche. La base est en mode WAL : une lecture d’index peut avoir lieu en même temps qu’une écriture (autre index, mur, webhook). Si le verrou d’écriture est déjà pris, la connexion attend jusqu’à 5 secondes au lieu d’échouer tout de suite. Quand la mémoire des index en RAM approche de la limite, le bot le rappelle au créateur de la communauté (`/status`).

### Ranges IP privés (air-gap)

Par défaut, les ranges privés (RFC1918 : 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16) sont **bloqués**. Pour les autoriser sur un LAN / air-gap, active explicitement :
```json
"allow_private": true
```

`allow_loopback` est **désactivé par défaut**. Pour un test local direct uniquement, mettez `"allow_loopback": true` pour autoriser les sources IPv4 loopback (`127.0.0.0/8`).

Dans l'implémentation actuelle, cette option retire uniquement cette plage du blocklist embarqué. Elle ne modifie pas `listen`, les autres bogons, les blocklists locales ou distantes, ni l'authentification d'un proxy. Elle ne change pas non plus le traitement du loopback IPv6.

Elle ne restreint pas `listen` et ne doit pas être utilisée pour exposer un serveur de test. Ne l'activez pas pour contourner les contrôles d'adresse des clients distants.

### Ports des clients

Par défaut, chaque client choisit son port pair-à-pair. `listen_addr` vaut `0.0.0.0:0` et le système attribue un port libre supérieur à 1024. Cette écoute accepte aussi IPv6 lorsque la famille est disponible ; l’adresse annoncée sur le réseau local préfère IPv4. L’administrateur peut limiter ces ports :

```json
"client_ports": ["40000-40100", "41000"]
```

- Une entrée est un port, ou deux ports séparés par un tiret. Les bornes d’entrée sont comprises, entre 1 et 65535 ; les ports retenus vont de 1025 à 65535. Une plage qui chevauche 1024 est tronquée à 1025 ; une entrée entièrement inférieure est ignorée.
- Au plus 16 entrées. Une entrée illisible est ignorée et journalisée. Les plages qui se chevauchent ou se touchent sont fusionnées.
- Une liste vide ou absente laisse le choix libre, mais uniquement dans la plage 1025–65535.
- `GET /v1/info` publie `client_ports` sous la forme `[[40000,40100],[41000,41000]]`.
- Une présence dont le port annoncé est hors plage reçoit `403` et le texte `port not allowed`. Le pair n’est pas inscrit.
- Le client livré lit cette liste avant d’écouter. Il garde un port déjà enregistré s’il est encore dans une plage, sinon il en prend un autre dans l’union. Si le serveur ne répond pas au démarrage, le client écoute comme d’habitude, puis change de port dès que la liste est connue et que le port courant est hors plage.
- Le port `1337` de l’interface locale reste inchangé.
- Ces ports doivent être joignables sur les machines clientes lorsque les pairs ne sont pas sur le même réseau. Les ports inférieurs ou égaux à 1024 sont impossibles à attribuer ; le minimum accepté est 1025.
- Le journal de démarrage indique `[config] client ports any`, ou la liste fusionnée.

### Mise à jour des clients

Le serveur publie seulement la politique. Il ne sert pas les binaires, et les pairs ne les distribuent pas.

```json
"client_updates": {
  "enabled": true,
  "source": "forge",
  "forge": "github",
  "url": "https://github.com/lateo-net/f2f",
  "allow_http": false
}
```

- « En LAN » désigne le serveur de communauté, pas le client. Un serveur Internet (`allow_private` faux) suppose que le client a accès à Internet.
- Sans objet `client_updates`, un serveur Internet utilise la forge GitHub et `https://github.com/lateo-net/f2f`. Le canal reste libre. Le client peut donc se mettre à jour depuis cette source publique tant que l’administrateur n’a rien paramétré.
- Sur un serveur en LAN (`allow_private`), la forge par défaut est ForgeJo et l’URL reste vide. Les mises à jour restent inactives tant que l’administrateur n’a pas fourni l’adresse. Le client ne choisit pas une source publique d’après son propre réseau.
- `source` vaut `forge` ou `custom`. Les deux sources ne sont jamais interrogées ensemble.
- `channel` omis laisse le client choisir `stable`, `unstable` ou `dev`. Tant que l’utilisateur n’a rien choisi, le client utilise `stable`. Une valeur présente impose ce canal et le verrouille. `dev` demande la source `forge` et lit le dépôt git. `unstable` et `stable` lisent un manifeste signé.
- L’URL d’une forge est la page du dépôt. GitHub sert `stable` sous `/releases/latest/download/`. ForgeJo sert `stable` sous `/releases/download/latest/`. Les deux servent `unstable` sous `/releases/download/unstable/`.
- `custom` accepte un dépôt brut, par exemple Nexus, ou un simple serveur web. L’adresse doit être privée ou LAN, y compris la boucle locale, le lien-local, l’unique-local IPv6 et un préfixe déjà présent sur la machine.
- `http` est accepté seulement avec `"allow_http": true`. Le client affiche alors un avertissement. La signature et l’empreinte restent exigées.
- `auto_check` et `auto_install` omis laissent le choix à l’utilisateur, décoché par défaut. `true` ou `false` imposent la case et la verrouillent. `"auto_install": true` demande `"auto_check": true`.
- `"enabled": false` coupe les mises à jour.
- Une politique invalide est journalisée, les mises à jour sont coupées, et le serveur démarre quand même.
- `GET /v1/info` publie `client_updates`. Le client garde la dernière politique valide si le serveur ne répond plus, pour la même adresse. Un changement de serveur oublie cette politique.

Les variables d’environnement correspondantes sont `F2F_CLIENT_UPDATES`, `F2F_CLIENT_UPDATE_SOURCE`, `F2F_CLIENT_UPDATE_CHANNEL`, `F2F_CLIENT_UPDATE_FORGE`, `F2F_CLIENT_UPDATE_URL`, `F2F_CLIENT_UPDATE_BRANCH`, `F2F_CLIENT_UPDATE_ALLOW_HTTP`, `F2F_CLIENT_UPDATE_AUTO_CHECK` et `F2F_CLIENT_UPDATE_AUTO_INSTALL`. Le journal de démarrage écrit `[config] client updates ...`.

La configuration est relue au démarrage. Après une modification, redémarre le serveur puis le client.

### Synchronisation du fichier

Au démarrage, le binaire compare le JSON aux clés qu’il connaît. Il ajoute seulement les clés manquantes, avec la valeur par défaut réelle, ou une valeur vide quand le défaut est vide. Les valeurs déjà présentes restent intactes, y compris `$HOME` et `~`. L’ordre des clés existantes est conservé ; les nouvelles clés sont ajoutées à la fin. L’ancien fichier est recopié à côté, avec le suffixe `.prev`.

- `terms` omis reçoit le texte par défaut. Une chaîne vide désactiverait les conditions.
- `filter_words` omis reçoit `true`.
- `client_updates` omis reçoit la source par défaut, sans `channel` : le canal reste libre.
- `proxy_token` manquant reçoit une chaîne vide. Le jeton d’environnement n’est pas recopié dans le fichier.
- Une clé disparue reste dans le fichier. Le journal écrit `config: ignored unknown keys: ...`. Un retour au binaire précédent retrouve encore l’ancien réglage.
- Un JSON illisible n’est pas modifié.
- Si le fichier n’est pas inscriptible, le démarrage journalise les clés manquantes et continue avec les défauts. Sous systemd, `/etc/f2f/server.json` appartient souvent à root. Lance alors `sudo f2f-server -config /etc/f2f/server.json config sync`.

`update apply` demande ensuite au binaire fraîchement installé de faire cette synchronisation. Le démarrage suivant la refait si le fichier est inscriptible, y compris après une copie manuelle du binaire.

```bash
sudo f2f-server -config /etc/f2f/server.json config sync
```

### Mise à jour du serveur

Le serveur télécharge lui-même son binaire. Les clients et les pairs ne poussent pas de mise à jour, et le serveur n’expose pas d’endpoint public pour cela. La chaîne de confiance est la même que pour les clients : manifeste signé, Ed25519, SHA-256, canaux `stable` et `unstable`, source `forge` ou `custom`.

```json
"server_updates": {
  "enabled": true,
  "source": "forge",
  "channel": "stable",
  "forge": "github",
  "url": "https://github.com/lateo-net/f2f",
  "allow_http": false
}
```

- Cette politique est locale. Elle est distincte de `client_updates` et n’est pas publiée par `GET /v1/info`.
- Sans objet `server_updates`, un serveur Internet utilise GitHub, `https://github.com/lateo-net/f2f` et le canal `stable`.
- Sur un serveur en LAN (`allow_private`), la forge par défaut est ForgeJo, le canal est `stable`, et l’URL reste vide. Les commandes restent inactives tant que l’administrateur n’a pas fourni l’adresse.
- `channel` omis vaut `stable`. `dev` est refusé. `custom` n’accepte qu’une adresse privée ou LAN.
- `http` est accepté seulement avec `"allow_http": true`. La signature et l’empreinte restent exigées.
- `"enabled": false` coupe les commandes de mise à jour.
- Une politique invalide est journalisée, les mises à jour du serveur sont coupées, et le serveur démarre quand même.
- Il n’y a pas d’installation automatique dans cette version.

```bash
f2f-server -config /etc/f2f/server.json update check
sudo systemctl stop f2f-server
sudo cp /var/lib/f2f/f2f.db /var/lib/f2f/f2f.db.bak
sudo f2f-server -config /etc/f2f/server.json update apply
sudo systemctl start f2f-server
```

- `update check` compare le commit du manifeste à la version de ce binaire. Cette version reste un indice de journal, pas une preuve.
- `update apply` télécharge le binaire Linux de cette plateforme, vérifie la signature et l’empreinte, écrit le nouveau fichier, et conserve l’ancien sous le suffixe `.prev`. La commande ne redémarre pas le serveur. Elle demande ensuite au nouveau binaire d’ajouter les paramètres manquants dans le JSON.
- Arrête le serveur avant `apply` ou `rollback`. Une seule instance doit tourner. Le redémarrage vide la présence, le relais et l’état en mémoire.
- Sauvegarde la base avant `apply`. Les migrations s’appliquent au démarrage. Un ancien binaire peut refuser une base déjà migrée.
- `update rollback` remet le fichier `.prev`. Ne le fais que si le schéma n’a pas changé ; sinon restaure aussi la sauvegarde de la base.
- L’unité systemd d’exemple a `ProtectSystem=strict` et n’écrit que dans `/var/lib/f2f`. Le service en cours ne peut donc pas remplacer `/usr/local/bin/f2f-server`. Lance `update apply` hors de ce service, avec les droits d’écriture sur le binaire.
- Un binaire lancé par `go run` est refusé : le fichier temporaire disparaît au prochain démarrage.
- Les téléchargements restent bornés : délai, taille maximale, peu de redirections, source personnalisée limitée au LAN. Une redirection de forge vers une adresse locale, privée ou link-local est refusée.
- Le manifeste signé porte un numéro `seq`. Le serveur retient le dernier numéro accepté à côté du fichier de contrôle. Un manifeste plus ancien est refusé.

Les variables d’environnement correspondantes sont `F2F_SERVER_UPDATES`, `F2F_SERVER_UPDATE_SOURCE`, `F2F_SERVER_UPDATE_CHANNEL`, `F2F_SERVER_UPDATE_FORGE`, `F2F_SERVER_UPDATE_URL` et `F2F_SERVER_UPDATE_ALLOW_HTTP`. Le journal de démarrage écrit `[config] server updates ...`.

### Whitelist d’adresses IP

Par défaut, aucune whitelist n’est active. Pour n’accepter que certaines adresses sources, configure `ip_whitelist` avec des plages CIDR IPv4 ou IPv6 :

```json
"ip_whitelist": ["192.168.10.0/24", "2001:db8:1234::/48"]
```

Quand elle est active, toute requête HTTP dont l’adresse TCP source n’appartient à aucune plage reçoit `403`, `/health` compris.

- Une plage mal formée ou une liste de plus de 4 096 plages empêche le démarrage.
- `F2F_IP_WHITELIST` accepte des CIDR séparés par des virgules.
- Une variable vide ou `none` désactive la liste du fichier JSON.
- Les en-têtes `X-Forwarded-For` ne sont pas utilisés. Derrière un proxy qui peut conserver l’adresse source, préserve cette adresse ou autorise l’adresse du proxy avec prudence.
- Un proxy local ne conserve pas l’adresse TCP du visiteur. Avec `F2F_PROXY_TOKEN`, le serveur lit `X-F2F-Client-IP` seulement sur une socket Unix ou un loopback, et seulement si le jeton correspond.

Les exemples de configuration sont dans le dossier `examples/` :

- `examples/self-hosted/f2f-server.json`
- `examples/self-hosted/nginx.conf` (air-gap / mTLS)
- `examples/self-hosted/Caddyfile` (Internet)
- `examples/self-hosted/f2f-server.service.example.txt`
### Templates d’interface

Les utilisateurs choisissent une apparence dans la liste renvoyée par `GET /v1/templates`. Le client l’applique à l’interface et à la page `/voice`. `light` (apparence d’origine) et `dark` sont toujours disponibles. Les utilisateurs peuvent aussi soumettre un template avec `POST /v1/templates`. Le client conserve une copie des thèmes déjà récupérés : tant que la version du serveur correspond, le thème est appliqué depuis cette copie, sans nouveau téléchargement ; une version absente ou différente déclenche une vérification du stylesheet, même si la date reste inchangée. Sans serveur, ces thèmes restent sélectionnables. Un thème retiré du serveur disparaît de cette copie dès que le client revoit la liste. `GET /v1/info` publie `themes_rev`, et la présence acceptée publie `X-F2f-Themes` : la révision des thèmes envoyés. Elle change à l’ajout, à un nouvel enregistrement, à un renommage ou à un retrait. Tant que cette révision ne change pas, le client ne relit pas la liste. Lorsqu’elle change, il lit les versions et met à jour le thème actif si besoin. `light` et `dark` n’entrent pas dans cette révision. Au démarrage, le client journalise `template list requested` et `template revision` suivi de la révision reçue. Un téléchargement de feuille de style journalise `template <id> downloaded` côté client et `template <id> downloaded by <adresse>` côté serveur. Un envoi ou une mise à jour journalise `template <id> added` ou `updated`, avec la nouvelle révision.

Les templates sont **globaux**, sans lien avec une communauté, et filtrés à l’ingestion : pas de script ni d’événement, balises limitées à une liste autorisée. Les images doivent être incluses dans l’archive (PNG, JPEG ou GIF) ; les adresses distantes ne sont pas acceptées. L’archive fait au plus 1024 Ko et huit fichiers. Le thème stocké, images intégrées, fait au plus 2048 Ko. Le nom est capitalisé. `POST /v1/templates/drop` retire une copie plus ancienne du même nom ; `light` et `dark` ne sont pas concernés. La requête doit porter une signature `template-drop|id1,id2,...` sous la portée `templates`, couvrant la liste exacte des identifiants ; elle est refusée sans signature. L’adresse est limitée à quelques appels. `GET /v1/templates` inclut `history` : pour chaque nom capitalisé, les 25 derniers envois (`id`, date unix `at`, `add` ou `update`). `add` est le premier enregistrement de cet identifiant. `update` est un nouvel envoi du même identifiant. L’ancienne feuille de style n’est pas conservée. Le même GET inclut `reported`, les identifiants signalés. `POST /v1/templates/report` enregistre un signalement signé. `POST /v1/templates` exige la signature `template-upload|id` et enregistre ce pair dans `uploader`. Un dépôt sans signature est refusé. Le catalogue garde au plus 256 thèmes envoyés ; `light` et `dark` n’entrent pas dans ce plafond. Un nouvel envoi du même identifiant reste accepté lorsque le catalogue est plein. `theme_moderators` liste les pairs qui peuvent ignorer ou retirer un thème signalé. Une liste vide refuse ces actions. Créer une communauté ne donne pas ce droit. `POST /v1/templates/remove` ne retire un thème que pour un pair de cette liste, et seulement si ce thème a été signalé. `POST /v1/templates/ignore` efface les signalements d’un thème et le conserve, pour le même rôle. `light` et `dark` restent. `GET /v1/template/preview` sert un JPEG d’au plus 480 pixels, aux proportions de l’image. Il est créé au dépôt, puis toutes les 24 heures pour les thèmes qui n’en ont pas. `POST /v1/templates/reports` renvoie le pair `uploader`. Le champ `author` reste un libellé.

Voir `../utilisateurs/TEMPLATE-GUIDE.md`.

### Bloquer la création de communautés

```json
"allow_create": false
```
Ou : `F2F_ALLOW_CREATE=0`

Les clients affichent alors « Création de communautés interdite par l’admin ».

Quand la création est autorisée, une même adresse IP peut créer au plus **4 communautés par jour**. Chaque création exige en plus un proof-of-work de 26 bits, sur un défi émis par le serveur, à usage unique et valable 3 minutes. Le calcul est fait par le client (souvent de l’ordre de quelques secondes à une vingtaine de secondes). Un client qui réenvoie un vieux résultat est refusé. L’émission du défi est en outre limitée à une rafale de **4 demandes**, puis à **1 demande par seconde et par adresse** ; des compartiments hachés bornent la mémoire utilisée.

### Limites HTTP et traces de changement

Avant le routage, le serveur public réserve au plus **8 requêtes POST par seconde et par adresse**, avec une rafale de **64**. Cette limite distincte couvre aussi les routes inexistantes et les corps malformés ; une rafale excessive reçoit `429`. Les limites spécialisées des index, du mur, des templates et de la modération restent applicables séparément. Le client journalise les envois de changement sous la forme `client change POST <route>`, sans corps, signature ni secret. Le sondage périodique du webhook de forge (`hook|pull`) n’écrit cette ligne qu’avec `-debug`. Le serveur journalise les mutations reçues, mais pas les lectures ordinaires de listes comme `community item listed`.

### Index de recherche

La recherche elle-même ne passe pas par le serveur : le texte cherché reste entre les clients. Le serveur ne stocke que l’index chiffré qui sert d’accélérateur.

`GET /v1/index` est limité à **2 requêtes par seconde** et par adresse (rafale de 8). `POST /v1/index` est limité à part, avant la lecture du corps : **une requête toutes les 30 secondes** et par adresse (rafale de 4). Un contenu différent de l’index déjà stocké est en plus limité à **un remplacement par minute** pour un même membre dans une communauté (rafale de 2). Un envoi identique ne réécrit pas le blob : il renouvelle seulement sa date de réception. Le serveur demande cet envoi dans la réponse de présence (`X-F2f-Index-Refresh`). La valeur `1`, pendant les 8 dernières heures avant expiration, est honorée au plus une fois toutes les 8 minutes. La valeur `2`, pour un client présent sans index, attend 2 heures plus un décalage d’au plus une heure, puis se répète au plus toutes les 8 heures pendant 32 minutes de présence ; le client y répond au plus une fois toutes les 8 heures. Un pair qui a manqué cette fenêtre est sollicité une fois à son retour. Ni `1` ni `2` n’est envoyé tant que le budget mémoire des index est haut ou plein. `X-F2f-Index-Held: 1` évite qu’un redémarrage renvoie une copie encore présente seulement lorsque l’index local est celui du dernier dépôt accepté. Un index différent est renvoyé. `X-F2f-Wall-Rev` et `X-F2f-Signal` évitent les lectures de mur et de signaux lorsqu’ils n’ont pas changé.

Lorsqu’un client appartient à plusieurs communautés, son client espace les heartbeats et rafraîchissements par communauté et mutualise les sondes `/v1/info` pendant deux secondes. Les envois d’index sont espacés de 31 secondes au minimum entre deux requêtes pacées vers un même serveur, et de 62 secondes entre deux remplacements d’index pour une même communauté. Un 429 avec en-tête `Retry-After` est respecté, avec un délai plafonné à 5 minutes et au plus trois tentatives automatiques, sans marquer l’index comme accepté. Une communauté seule conserve l’envoi immédiat hors nouvelle tentative. Les lectures de pairs ne sont pas modifiées.

`max_clients` (défaut **32**, ou `F2F_MAX_CLIENTS`) est le nombre de clients autorisés dans une communauté. Le serveur conserve au plus un index par client autorisé, et refuse un client de plus à la présence.

Un index fait au plus **32 Mio** par défaut. `max_index_kib` règle ce plafond, de 1 024 à 65 536 Kio. `max_wall_record_kib` règle un enregistrement du mur, de 256 à 2 048 Kio, défaut 768. `max_wall_chain_kib` règle la chaîne d’une communauté, de 2 048 à 262 144 Kio, défaut 49 152, et au moins la taille d’un enregistrement. `max_wall_records` règle le nombre d’enregistrements, multiple de 8, de 128 à 16 384, défaut 4 096. La rafale de `GET /v1/wall` suit ce plafond : une unité par page de 128, plus 8. Au défaut, elle vaut 40. Une clé absente ou nulle garde le défaut. Une valeur hors plage est journalisée et le défaut s’applique. `GET /v1/info` publie les plafonds effectifs. Le client refuse alors un envoi trop grand avant de le poster. Redémarre le serveur après un changement. La somme de tous les index peut atteindre **la moitié de la RAM encore disponible** sur la machine. Ce chiffre est recalculé à chaque envoi. Au-delà, l’envoi est refusé.

À partir de **80 %** du budget, le serveur écrit un avertissement dans ses logs, au plus toutes les 10 minutes tant que la pression persiste, puis à chaque refus. Le créateur de la communauté voit aussi cet avertissement dans son client.

La commande bot `/status` présente dans un tableau Markdown la version du serveur et les ressources CPU, disque de données, RAM et VRAM locale. Les métriques sont libellées `ok`, `warn` ou `crit`, avec leur pourcentage utilisé ; les métriques non mesurables sont dites indisponibles. Le CPU et la VRAM locale passent à `warn` dès 80 % et à `crit` dès 95 %. Le disque et la RAM gardent les seuils de capacité ci-dessous. La charge moyenne figure dans le tableau. Seul le créateur voit le détail de la RAM disponible et la place prise par les index en mémoire. Les relevés système et ceux de l’endpoint compatible Ollama sont mis en cache cinq secondes ; le relevé CPU prend 200 ms et chaque lecture GPU est bornée à 750 ms. Le résumé SMART apparaît lorsque `smartctl` fournit une lecture ; à défaut, une ligne « SMART : indisponible » est affichée. Les lectures utilisent `--scan-open` et `-a` en repli. Les détails par disque sont réservés au créateur et ne contiennent ni chemin, ni numéro de série, ni modèle. La lecture SMART est mise en cache 30 secondes et limitée à deux disques.

`/info gpu` essaie `nvtop`, `nvidia-smi`, `amd-smi` et `gpustat` dans cet ordre, puis les informations PCI/DRM et NVIDIA du noyau si aucun outil ne fournit de relevé. Seules les informations GPU normalisées sont affichées : pas de chemins de périphériques, de numéros de série ni d’arguments de processus.

La VRAM n’est indiquée que si `nvtop` fournit des octets utilisés et totaux. Sur une architecture à mémoire unifiée comme le DGX Spark, il n’y a pas de VRAM dédiée à mesurer séparément ; le statut indique alors que la mesure est indisponible au lieu de confondre mémoire système et VRAM. [NVIDIA décrit la mémoire unifiée du DGX Spark](https://docs.nvidia.com/dgx/dgx-spark/hardware.html) et précise que `nvidia-smi` ne rapporte l’utilisation mémoire que pour la VRAM dédiée ([support NVIDIA](https://nvidia.custhelp.com/app/answers/detail/a_id/5775/kw/changing%20settings/related/1)).

Les informations de l’endpoint compatible Ollama sont regroupées sous **Endpoint compatible Ollama** : état du connecteur, modèle standard et modèle expert éventuel, puis mémoire GPU attribuée par cet endpoint aux modèles chargés. `GET /api/ps` et son champ `size_vram` donnent une quantité, pas le pourcentage d’occupation globale ni la charge de calcul du GPU ; cet endpoint ne fournit pas le total VRAM dans cette réponse. Si le champ manque ou si l’endpoint compatible ne le prend pas en charge, le statut indique que la mesure est indisponible. Sur une machine à mémoire unifiée, une valeur nulle rapportée par cet endpoint ne prouve pas que le GPU ne travaille pas. L’endpoint peut être distant (proxy ou load-balancer) : ces informations décrivent le service contacté, pas nécessairement la machine f2f.

Seuils :

- Disque et RAM : `warn` sous 20 % ou 2 Gio libres ; `crit` sous 10 % ou 1 Gio.
- CPU et VRAM locale : `warn` à partir de 80 % utilisés ; `crit` à partir de 95 %.
- Charge moyenne : `warn` à partir d’un point par cœur ; `crit` à partir de deux.
- Les pourcentages sont toujours affichés ; le détail de RAM disponible reste réservé au créateur.

`GET /v1/info` ne publie pas `index_memory` (`ok`, `high` ou `full`) ni `index_memory_percent` à une requête anonyme. Ces champs ne sont ajoutés que lorsque le créateur fournit les signatures de la charge `info` et une présence courante ; les autres membres ne les reçoivent pas. Les chemins disque, arguments de processus et messages d’erreur bruts ne sont pas publiés. L’état de l’endpoint compatible Ollama apparaît dans son bloc dédié ; SQLite et les listes de blocage demandées apparaissent dans la ligne des services quand ils échouent.

### Relecture des messages signalés

```json
"review_reported": true
```

Désactivé par défaut. Si c’est activé, un message du mur qu’un membre signale est envoyé à l’assistant du serveur (endpoint compatible Ollama, si configuré). Le client n’a pas ce réglage : le mur est chiffré, donc seul le client qui signale peut transmettre le texte, et il le fait uniquement parce que le serveur l’exige.

### Filtre de mots dans les chats

```json
"filter_words": false
```

Activé si la clé est absente. `false` demande aux clients de ne pas masquer les grossièretés du salon, du chat privé et de l’assistant. Le modérateur d’une communauté peut imposer l’inverse depuis sa liste de communautés : sa case l’emporte, dans les deux sens. Le journal de démarrage dit `[config] word filter on` ou `off`. `GET /v1/info` publie `filter_words`. Le texte des messages n’est pas journalisé : le masquage se fait dans le client. Quand un mot est remplacé, le client ajoute une ligne en italique qui le dit.

## Modération

### Actions de modération (créateur)

Le créateur d’une communauté peut, via `POST /v1/mod` :

| Action | Effet |
|--------|--------|
| `silence` | Empêche le pair d’envoyer des messages jusqu’à une date (`until`) |
| `unsilence` | Lève le silence |
| `kick` | Force la déconnexion |
| `ban` | Exclusion permanente (persistée en SQLite) |

Le silence est stocké en mémoire et expiré automatiquement.

Un membre peut quitter (`POST /v1/community/leave`, payload signé `leave`). S’il était le créateur, la colonne `creator` est vidée et le serveur journalise que le rôle est ouvert. La communauté reste. Un autre membre la reprend avec `/claim` auprès du bot. Le créateur peut aussi donner le rôle tout de suite (`POST /v1/community/transfer`, payload `transfer|{peer}`) à un pair présent et non banni. Le départ retire l’index de fichiers de ce pair. Un pair banni peut quand même quitter : l’exclusion reste enregistrée, il ne peut ni reprendre le rôle ni le recevoir. La lecture du rôle exige une présence fraîche et ne conditionne pas le départ ; le client peut tenter la requête signée même si cette lecture échoue, et le serveur reste l’unique autorité pour confirmer le départ.

## Bot avec endpoint compatible Ollama

L’intégration d’un endpoint compatible Ollama est facultative, locale ou distante. Sans `ollama_url`, le bot reste disponible pour ses commandes, mais ne génère pas de réponses LLM.

Le serveur vérifie au démarrage que l’API répond et que les modèles standard et expert figurent dans `/api/tags`, puis répète la vérification chaque minute, même si le service ou les modèles étaient indisponibles au démarrage. Il journalise les transitions. Les générations standard peuvent durer jusqu’à 4 minutes, les relectures courtes jusqu’à 128 secondes et le profil expert jusqu’à 8 minutes. Les clients attendent jusqu’à 4 minutes pour le modèle standard, 136 secondes pour une relecture du mur et 8 minutes pour le modèle expert. Le modèle standard accepte deux générations simultanées ; un membre ne peut en lancer qu’une toutes les 5 secondes. L’exemple Nginx garde la connexion de lecture ouverte 64 minutes, pour couvrir aussi une transcription longue. En cas d’erreur ou de dépassement du délai, le chat standard affiche une réponse de secours explicite ; le profil expert indique que la génération a échoué. Les commandes locales restent accessibles.

Configuration des modèles :

- `ollama_model` choisit le modèle standard ; sans cette clé, le serveur demande `ministral-3:3b`.
- `ollama_expert_model` définit l’unique modèle alternatif proposé aux membres dans le chat privé du bot. Le client choisit un profil (`default` ou `expert`), jamais un nom de modèle.
- `ollama_decision_model` réserve le tag d’un modèle décisionnel destiné à accélérer les évaluations YES/NO. Pour l’instant, il est uniquement affiché par `/info llm` et n’est pas chargé ni utilisé.
- `ollama_transcribe_model` choisit le modèle de transcription des sessions vocales. La clé omise ou une chaîne vide laisse la transcription désactivée, même si `ollama_url` est renseigné. Pour l’activer, indique un modèle qui accepte l’audio, par exemple `lfm3-audio`, et tire-le sur le même endpoint. Le serveur accepte un WAV d’au plus 256 Mio et 7200 secondes, sous le plafond de 512 Mio et de deux heures de cet endpoint. L’attente du modèle peut durer 32 minutes, et le client attend jusqu’à 64 minutes. `/info llm` affiche ce tag au modérateur. `GET /v1/info` ne publie ni ce nom ni l’adresse de l’endpoint.
- Une valeur vide, ou identique au modèle standard, désactive le choix expert.
- Le modèle standard reste utilisé pour la modération, les commandes, les relectures et les réponses par défaut.
- Le serveur exécute jusqu’à quatre générations expertes à la fois et limite chaque membre à une requête toutes les 4 secondes. Si les quatre places sont prises, une demande attend au plus 30 secondes. L’endpoint compatible Ollama met en file les générations admises. L’endpoint compatible Ollama alloue la fenêtre de contexte au chargement, selon sa propre configuration (`OLLAMA_CONTEXT_LENGTH`, paramètre du modèle, ou défaut lié à la VRAM). Le serveur lit cette fenêtre dans `/api/ps`, compacte d’abord l’historique puis la documentation si le prompt ne tient pas, et demande à cet endpoint de refuser une coupe silencieuse. `/status` indique la fenêtre chargée. Si le contexte a été réduit ou si la réponse a été coupée, le chat l’indique. Le premier appel peut charger le modèle et durer jusqu’à huit minutes. Les appels standard utilisent également un délai maximal de quatre minutes. Ces files, fenêtres et compteurs appartiennent à l’endpoint contacté, qui peut être distant.

Au démarrage, le journal indique si un endpoint compatible Ollama est configuré et si le modèle standard est prêt. Le serveur vérifie ensuite le modèle standard et le modèle expert chaque minute et journalise leurs transitions. `/info llm` et le badge LLM indiquent si le modèle standard est prêt, sans exposer l’adresse du service. `/info llm` indique aussi le modèle audio configuré, ou « désactivé ».

Quand elle est activée :
- Assistance conversationnelle. Pour les questions sur f2f, le modèle reçoit au plus deux sections pertinentes des guides compilés (guide utilisateur, community items, installation client, webhooks, et guide du modérateur si l’auteur est modérateur). Le guide administrateur et le guide de protocole ne sont pas envoyés. Pour les autres questions, le bot répond normalement.
- Évaluation du mur selon le niveau et le prompt configurés. Une indisponibilité n’autorise pas le message.
- L’accélération des évaluations YES/NO par modèle décisionnel n’est pas encore implémentée.

Configuration :

- `off` : le mur n’est pas évalué
- `warn` : le message du mur est publié, l’auteur est prévenu
- `censor` : le message du mur n’est pas publié
- `ban` : le message du mur n’est pas publié. Le membre n’est pas exclu. L’exclusion reste `POST /v1/mod`

Le client transmet le texte de mur au serveur dès qu’un endpoint LLM est configuré. Si le modèle est indisponible ou dépasse son délai, le serveur renvoie `unavailable` et le client refuse la publication : une panne ne désactive donc pas la règle. Sans endpoint, le serveur utilise sa courte liste de mots-clés. Le salon et le chat privé utilisent le filtre local du client (`filters/badwords-fr` ou `filters/badwords-en`), selon la langue de l’interface.

### Prompt personnalisé (`mod_prompt`)

L’admin décrit la politique attendue. Le LLM (si activé) utilise ce texte pour évaluer les messages. La consigne ajoutée ensuite précise que YES signifie « autorisé », que le modèle ne doit pas inventer d’autre interdiction, et qu’un doute laisse passer le message. Sans `mod_prompt`, la règle par défaut refuse le sexe explicite, la violence, les menaces et la haine, et laisse passer le reste, y compris une annonce.  
Exemples dans `../moderateurs/MODERATOR-GUIDE.md`.

### Règle la plus stricte

Si le créateur d’une communauté définit son propre niveau / prompt, **le plus strict des deux l’emporte**.

### Endpoint utile

- `POST /v1/moderate-text` — évalue un texte signé sur son empreinte SHA-256 (4 096 caractères au plus). La preuve de communauté et l’admission courante sont exigées. Limite : une requête par adresse toutes les 2 secondes, rafale de 4. La génération courte partage le plafond de deux générations standard. Le texte et la règle ne sont pas journalisés. Si un endpoint compatible Ollama est configuré mais indisponible, l’action est `unavailable` et le client ne publie pas le message du mur. Sans endpoint compatible Ollama, la route utilise une courte liste de mots-clés.
- `GET` et `POST /v1/community/mod` — le modérateur lit ou remplace le niveau et la règle de sa communauté. La lecture exige les signatures pair et de communauté (`mod-read`) ainsi qu’une présence courante ; l’écriture conserve la signature pair et le contrôle du rôle. Le texte de la règle n’est pas journalisé. Le formulaire client se trouve dans **Paramètres** ; il est inactif sans endpoint compatible Ollama.
- `GET` et `POST /v1/community/wall-post` — le modérateur réserve (`wallpost|mod`) ou rouvre (`wallpost|all`) la publication. La lecture (`wallpost-read`) donne les restrictions individuelles. Une réponse de modération `ban` révoque le droit de publier sur le mur, stocké dans SQLite ; le modérateur le rétablit avec `wallpost-restore|<peer_id>`. Le serveur refuse les publications d’un pair absent, d’un pair révoqué ou d’un autre membre quand le mur est réservé. Les réactions et les avis relayés par le modérateur restent possibles.
- `GET` et `POST /v1/community/word-filter` — configure le masquage des grossièretés dans le salon et le chat privé. La lecture est signée `wordfilter-read` ; l’écriture, réservée au modérateur, est signée `wordfilter|on` ou `wordfilter|off`. Sans réglage de communauté, les clients suivent `filter_words` (vrai par défaut).
- `GET /v1/info` — indique `ollama`, `ollama_up` et `filter_words`, sans publier l’adresse de l’endpoint compatible Ollama. Le badge **LLM** est vert seulement si l’endpoint répond et si le modèle standard est présent.

## Blocklist

- Bogons embarqués, avec une exception loopback uniquement si `allow_loopback` est activé
- Fichier local (format PeerGuardian ou texte)
- Listes distantes optionnelles : HTTPS uniquement, redirections refusées et taille bornée (les anciennes URL Bluetack sont converties en HTTPS)
- Plages IPv4/IPv6, adresses seules et CIDR acceptées dans les fichiers PeerGuardian
- `auto_bluetack_level1` : **désactivé par défaut** (compatible air-gap)
- Mise à jour manuelle : `POST /v1/blocklist/update` recharge les listes configurées. La route n’accepte qu’une connexion locale : pair TCP local et adresse visiteur en boucle locale.

La whitelist CIDR décrite dans [Whitelist d’adresses IP](#whitelist-dadresses-ip) fonctionne en complément : elle limite les adresses sources autorisées avant l’application de la blocklist.

## Sécurité

- Anti-bruteforce : 8 échecs de signature → lockout progressif (5 min → 24 h)
- Index de fichiers et mur stockés **chiffrés** (AES-GCM dérivé du secret)
- Aucun secret de communauté n’est conservé par le serveur
- Les avis de workflow en attente font exception : leur texte reste lisible par le serveur jusqu’à leur publication sur le mur (voir [Webhooks](../moderateurs/WEBHOOKS.md))
- Configure `ip_whitelist` pour limiter les adresses sources, en particulier si le service est exposé.
- Place le serveur derrière un reverse proxy TLS et fais écouter le backend sur une interface contrôlée.

## Reverse proxy

Le serveur f2f écoute par défaut sur `:8080`.  
En production, place-le derrière un reverse proxy.

> **Attention — configurations indicatives et non testées :** Les configurations Nginx/Caddy et le fichier `f2f-server-proxy.json` fournis sont **indicatifs et non testés**. Adaptez les chemins, le jeton, les en-têtes et la topologie réseau, puis validez-les avec `nginx -t` ou `caddy validate` dans votre environnement.

### Recommandation

| Environnement | Reverse proxy | Raison |
|---------------|---------------|--------|
| **Internet** | **Caddy** | TLS automatique (Let’s Encrypt), configuration minimale |
| **Air-gap / LAN fermé** | **Nginx** | Certificats gérés par l’entité, pas de dépendance externe |

Caddy peut techniquement utiliser des certificats internes, mais Nginx reste le choix le plus simple et le plus répandu dans les environnements air-gap avec une CA d’entreprise.

### Nginx (air-gap / CA interne + mTLS)

Chemins typiques sur RHEL / CentOS / Fedora :
- Certificats serveur : `/etc/pki/srv-certs/`
- CA de confiance : `/etc/pki/ca-trust/source/anchors/`

`/etc/nginx/conf.d/f2f.conf` :

```nginx
server {
    listen 443 ssl;
    server_name f2f.internal.example;

    ssl_certificate     /etc/pki/srv-certs/f2f.crt;
    ssl_certificate_key /etc/pki/srv-certs/f2f.key;

    # mTLS : exige un certificat client signé par la CA interne
    ssl_client_certificate /etc/pki/ca-trust/source/anchors/internal-ca.crt;
    ssl_verify_client on;
    ssl_verify_depth 2;

    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_prefer_server_ciphers on;

    # Metrics, alerts, and blocklist reload stay on the machine itself.
    location = /v1/metrics { return 403; }
    location = /v1/alert { return 403; }
    location = /v1/blocklist/update { return 403; }

    location / {
        if ($ssl_client_verify != SUCCESS) {
            return 403;
        }

        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-F2F-Proxy-Token "REPLACE_WITH_A_LONG_RANDOM_SECRET";
        proxy_set_header X-F2F-Client-IP $remote_addr;
        proxy_set_header X-Client-DN $ssl_client_s_dn;
        proxy_set_header X-Client-Verify $ssl_client_verify;
        proxy_hide_header X-F2F-Proxy;
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 64m;
        proxy_send_timeout 64m;
        client_max_body_size 512m;
    }
}
```

```bash
# Certificats serveur
sudo mkdir -p /etc/pki/srv-certs
sudo cp f2f.crt f2f.key /etc/pki/srv-certs/
sudo chmod 600 /etc/pki/srv-certs/f2f.key

# CA interne (pour vérifier les certificats clients)
sudo cp internal-ca.crt /etc/pki/ca-trust/source/anchors/
sudo update-ca-trust

sudo nginx -t && sudo systemctl reload nginx
```

### SELinux (RHEL / CentOS / Fedora / Rocky / Alma)

Sur un système Red Hat avec SELinux en mode enforcing, Nginx (type `httpd_t`) ne peut pas lire des certificats dans un contexte arbitraire.

#### Contexte des certificats serveur

```bash
# Contexte adapté aux certificats utilisés par httpd/nginx
sudo semanage fcontext -a -t cert_t "/etc/pki/srv-certs(/.*)?"
sudo restorecon -Rv /etc/pki/srv-certs

# Vérification
ls -lZ /etc/pki/srv-certs/
# Attendu : unconfined_u:object_r:cert_t:s0  (ou system_u)
```

#### Autoriser Nginx à se connecter au backend local

```bash
# Nginx → 127.0.0.1:8080
sudo setsebool -P httpd_can_network_connect on
```

#### Ports

Si f2f écoute sur un port non standard côté proxy :

```bash
sudo semanage port -a -t http_port_t -p tcp 8080
# ou, si déjà défini :
sudo semanage port -m -t http_port_t -p tcp 8080
```

#### Vérification

```bash
# Mode
getenforce

# Alertes récentes
sudo ausearch -m avc -ts recent | grep nginx
# ou
sudo journalctl -t setroubleshoot --since "5 min ago"
```

Si une alerte apparaît, `sealert -l <id>` propose souvent la commande `restorecon` ou le booléen manquant.

#### Résumé SELinux

| Élément | Contexte / booléen |
|---------|-------------------|
| Certificats serveur | `cert_t` |
| Clé privée | `cert_t` + mode `600` |
| Connexion Nginx → backend | `httpd_can_network_connect` |
| Port 8080 (si exposé) | `http_port_t` |

Les clients doivent présenter un certificat signé par `internal-ca.crt`.  
Nginx refuse la connexion (`403`) si le certificat est absent ou invalide.

### Caddy (Internet)

`Caddyfile` :

```caddy
f2f.example.com {
    @localadmin path /v1/metrics /v1/alert /v1/blocklist/update
    respond @localadmin 403

    reverse_proxy 127.0.0.1:8080 {
        header_up X-Real-IP {remote_host}
        header_up X-F2F-Proxy-Token "REPLACE_WITH_A_LONG_RANDOM_SECRET"
        header_up X-F2F-Client-IP {remote_host}
        header_down -X-F2F-Proxy
        flush_interval -1
    }
    header {
        -Server
    }
}
```

Caddy obtient et renouvelle automatiquement le certificat Let’s Encrypt.

```bash
caddy reload
```

### Recommandations communes

- Termine le TLS au reverse proxy
- Fais écouter f2f uniquement sur `127.0.0.1:8080`
- N’expose pas le port 8080 directement
- En air-gap : pas de `auto_bluetack_level1`, utilise un fichier blocklist local
- Les ports à ouvrir, côté serveur et côté clients, sont décrits dans [Installation du serveur](INSTALL-SERVER.md#réseau-et-pare-feu)

## Logs

```bash
journalctl -u f2f-server -f
```

Surveille notamment :

- Les créations de communautés, lockouts, chargements de blocklists et erreurs Ollama.
- Le bloc de configuration de démarrage : chaque ligne commence par `[config]`. Il indique l’écoute, la base, la modération, les limites, les ports des clients, le stockage des index, les blocklists, la whitelist IP et l’état d’Ollama.
- Le prompt de modération n’est jamais écrit dans les logs.

## Journal

Le serveur journalise les arrivées, départs, changements d’adresse ou de pseudonyme, ainsi que la réception d’un index chiffré. Un changement de version ou de numéro de compatibilité est journalisé au plus une fois toutes les 32 secondes pour un même pair. Un renouvellement de présence identique ne produit pas de ligne. Les refus sont limités à une ligne par minute pour un même pair, une même raison et une même version.

La version annoncée par le client contient le commit court, la date et `clean` ou `dirty`. Elle n’est pas signée et ne prouve donc pas quel binaire est exécuté. Le client annonce aussi `compat`, le numéro de compatibilité du lien direct. `GET /v1/peers` et `GET /v1/peer-events` renvoient ces deux champs aux autres membres. Un changement qui ne porte que sur la version ou sur `compat` est enregistré tout de suite. Il n’est journalisé, et poussé aux autres membres, qu’au plus une fois toutes les 32 secondes pour un même pair. La liste `GET /v1/peers` montre déjà la nouvelle valeur. `GET /v1/info` publie aussi `version` et `compat`. La version serveur est envoyée après acceptation dans `X-F2f-Version`. Un binaire compilé hors du dépôt sans `scripts/version-ldflags.sh` annonce `unknown unknown unknown`.

## Maintenance

### Sauvegarde

Arrête le serveur avant de copier la base afin d’obtenir une sauvegarde cohérente. La base est en mode WAL : tant que le serveur tourne, `f2f.db-wal` et `f2f.db-shm` complètent `f2f.db`. Après l’arrêt, ces deux fichiers sont repliés et la copie du seul `f2f.db` suffit. Le fichier de métriques suit le même mode.

```bash
sudo cp /var/lib/f2f/f2f.db /var/lib/f2f/f2f.db.bak
```

### Mise à jour

La voie signée est décrite dans [Mise à jour du serveur](#mise-à-jour-du-serveur). Pour reconstruire à la main :

```bash
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o f2f-server ./cmd/server
sudo systemctl stop f2f-server
sudo cp /var/lib/f2f/f2f.db /var/lib/f2f/f2f.db.bak
sudo cp f2f-server /usr/local/bin/
sudo systemctl start f2f-server
```

La base SQLite conserve les créateurs, exclusions de communauté, restrictions de publication au mur, paramètres, templates et le mur chiffré. Au démarrage, les migrations manquantes sont appliquées et journalisées (`database migration N applied`). Les anciennes bases sont mises à niveau sans être recréées.

Les avis GitHub / Forgejo en attente sont stockés dans SQLite. Le serveur ne conserve que l’empreinte du jeton, mais le texte d’un avis reste lisible jusqu’à sa publication par le client du modérateur sur le mur chiffré. Voir [Webhooks](../moderateurs/WEBHOOKS.md).

Les rechargements fréquents du mur sont limités dans les logs : au plus une ligne `wall reload` par adresse, communauté et minute. Le seuil suit `max_wall_records` : deux téléchargements complets de la chaîne, plus 8. Au défaut de 4 096 enregistrements, la ligne devient `wall reload spam` au-delà de 72 lectures par minute. Aucun contenu chiffré n’est journalisé.

## Dépannage

| Problème | Piste |
|----------|-------|
| Clients ne voient pas les pairs | Vérifier `curl http://127.0.0.1:8080/health` |
| Bot ne répond pas | Vérifier `OLLAMA_URL` et que Ollama tourne |
| Trop de lockouts | Vérifier les horloges (timestamp ±5 min) |
| Air-gap | Laisser `auto_bluetack_level1: false` et utiliser un fichier local |

## Références

- `INSTALL-SERVER.md` — installation
- `../architecture/PROTOCOL.md` — protocole et isolation
- `../utilisateurs/USER-GUIDE.md` — guide utilisateurs
- `../moderateurs/MODERATOR-GUIDE.md` — guide du modérateur de communauté
- `../developpement/BUILD.md` — build et CI
- `f2f-server.json.example` — exemple de configuration
