# Installation du serveur f2f

Serveur de découverte, signaling, rôles, bot optionnel et blocklist. f2f signifie friend to friend (d’ami à ami).

> **Plateformes du serveur :** le serveur est prévu pour Linux. Les workflows de forge publient les serveurs Linux. Cette restriction concerne uniquement le serveur ; les clients Windows, FreeBSD et macOS sont documentés séparément.

> **Pages liées :** [index de la documentation](../../README.md) · [installation du client](../utilisateurs/INSTALL-CLIENT.md) · [guide administrateur](ADMIN-GUIDE.md) · [protocole](../architecture/PROTOCOL.md)

## Prérequis

- Linux + systemd (recommandé)
- Go 1.26.0+ pour compiler sur une machine de build
- Optionnel : endpoint compatible Ollama (bot LLM), local ou distant
- Optionnel : `smartctl` pour les informations SMART de `/status`

## Compilation

```bash
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o f2f-server ./cmd/server
sudo cp f2f-server /usr/local/bin/
```

`scripts/build.sh` et l’intégration continue gravent la même version. Un `go build` ou un `go run` lancé dans le dépôt la lit dans git au démarrage. Un binaire copié hors du dépôt sans ces options journalise `unknown unknown unknown`.

Pour diagnostiquer les requêtes HTTP, démarre temporairement le serveur avec `-debug` (en conservant les mêmes arguments `-config` et variables d’environnement), ou définis `F2F_DEBUG=1`. Le journal indique méthode, chemin sans query string, statut et durée; les jetons de hook dans les chemins sont masqués. Désactive ce mode après le diagnostic.

## Utilisateur et répertoires

```bash
sudo useradd -r -s /usr/sbin/nologin f2f
sudo mkdir -p /etc/f2f /var/lib/f2f
sudo chown f2f:f2f /var/lib/f2f
```

## Configuration

```bash
sudo cp examples/self-hosted/f2f-server.json /etc/f2f/server.json
sudo nano /etc/f2f/server.json
```

Principaux champs :
- `listen` : adresse d’écoute (défaut `:8080`). `unix:/chemin/f2f.sock` ouvre une socket privée
- `db` : chemin SQLite. `listen`, `db` et `blocklist` acceptent `$VAR` et `~`
- `ollama_url` : vide = bot sans génération LLM. L’URL peut pointer vers une machine locale ou distante (proxy, load-balancer ou service LLM tel qu’Olla), joignable depuis f2f-server
- `ollama_model` : nom du modèle connu de l’endpoint compatible Ollama. Sans cette clé, le serveur prend `ministral-3:3b`. En production, l’administrateur peut choisir `gemma4:e4b` ou un modèle plus grand (jusqu’à environ 20 milliards de paramètres). L’endpoint compatible Ollama alloue la fenêtre de contexte au chargement ; pour l’élargir, utilise les paramètres de cet endpoint (par exemple `OLLAMA_CONTEXT_LENGTH` lorsqu’il est pris en charge).
- `ollama_expert_model` : tag de modèle présent dans l’endpoint compatible Ollama, défini par l’administrateur et sélectionnable par un membre dans le chat privé du bot. Vide ou identique à `ollama_model`, le choix expert est désactivé.
- `ollama_decision_model` : tag réservé à un futur modèle décisionnel. Il est affiché par `/info llm`, mais n’est pas encore chargé ni utilisé.
- `ollama_transcribe_model` : modèle de transcription audio. La clé omise ou une valeur vide désactive la fonction, même si `ollama_url` est renseigné. Pour l’activer, tire un modèle qui accepte l’audio, par exemple `ollama pull lfm3-audio`, et indique ce tag. La transcription n’est proposée que si `ollama_url` est aussi renseigné. `/info llm` affiche ce tag au modérateur, sans l’adresse de l’endpoint. Un enregistrement fait au plus 256 Mio et 7200 secondes.
- `mod_level` : `off` | `warn` | `censor` | `ban`
- `filter_words` : masquage des grossièretés dans les chats. Absent ou `true` l’active. `false` le coupe, sauf si le modérateur d’une communauté le rallume
- `blocklist` : fichier local (format PeerGuardian ou texte)
- `allow_private` : `false` par défaut ; `true` autorise les ranges RFC1918 pour un LAN / air-gap
- `allow_loopback` : `false` par défaut ; `true` autorise les sources IPv4 loopback (`127.0.0.0/8`) pour un test local direct, sans modifier `listen`, les autres bogons ou l'authentification du proxy
- `auto_bluetack_level1` : `false` par défaut (air-gap friendly)
- `blocklists` : URLs HTTPS supplémentaires (optionnel) ; redirections refusées, taille bornée
- `ip_whitelist` : plages CIDR IPv4/IPv6 autorisées uniquement ; vide ou absent désactive la restriction
- `client_ports` : ports pair-à-pair que les clients peuvent annoncer. Vide ou absent : tous les ports autorisés (1025–65535). Le détail est dans le [guide administrateur](ADMIN-GUIDE.md#ports-des-clients)
- `voice_room_metadata` : politique du roster vocal optionnel (`client`, `hybrid` ou `server` ; défaut `hybrid`). `client` désactive les routes de roster côté serveur et laisse les pairs se découvrir entre eux. `hybrid` publie le roster comme indication. `server` le traite comme autoritatif. Un salon compte au plus 8 membres. Les messages vocaux restent chiffrés et ne sont jamais lisibles par le serveur
- `metrics_interval_minutes` : intervalle des métriques et de la ligne `resources:` du journal. Multiple de 8, défaut 16. `F2F_METRICS_INTERVAL_MINUTES` le surcharge
- `max_index_kib` : taille d’un index de fichiers chiffré, en Kio. Défaut 32 768, de 1 024 à 65 536
- `max_wall_record_kib` : taille d’un enregistrement du mur, en Kio. Défaut 768, de 256 à 2 048
- `max_wall_chain_kib` : taille de la chaîne du mur d’une communauté, en Kio. Défaut 49 152, de 2 048 à 262 144, et au moins un enregistrement
- `max_wall_records` : nombre d’enregistrements du mur d’une communauté. Multiple de 8, défaut 4 096, de 128 à 16 384. La rafale de lecture du mur suit ce plafond. Une clé absente ou nulle garde le défaut ; une valeur hors plage est journalisée et remplacée par le défaut. Le détail est dans le [guide administrateur](ADMIN-GUIDE.md#index-de-recherche)
- `client_updates` : politique de mise à jour imposée aux clients. Le détail est dans le [guide administrateur](ADMIN-GUIDE.md#mise-à-jour-des-clients)
- `server_updates` : source locale des mises à jour du serveur. Le détail est dans le [guide administrateur](ADMIN-GUIDE.md#mise-à-jour-du-serveur)
- `theme_moderators` : identifiants de pairs autorisés à ignorer ou retirer un thème signalé. Une liste vide refuse ces actions. Créer une communauté ne donne pas ce droit. Le détail est dans le [guide administrateur](ADMIN-GUIDE.md#templates-dinterface)

L’endpoint compatible Ollama n’a pas besoin d’être sur la même machine que f2f-server : il peut être un proxy, un load-balancer ou un service LLM distant. Le serveur appelle l’URL configurée ; les compteurs, la file et les informations GPU proviennent de cet endpoint, pas nécessairement de la machine f2f.

Les variables d’environnement (surchargent le fichier) :
- `F2F_CONFIG` — chemin du fichier JSON
- `F2F_LISTEN`
- `F2F_DB`
- `F2F_PROXY_TOKEN` — jeton du reverse proxy local. Vide : les en-têtes d’adresse visiteur sont ignorés
- `F2F_MOD` (off|warn|censor|ban)
- `F2F_MOD_PROMPT` — prompt de politique personnalisé
- `F2F_BLOCKLIST`
- `F2F_IP_WHITELIST` — plages CIDR séparées par des virgules ; `none` désactive la whitelist
- `F2F_AUTO_BLUETACK=1`
- `F2F_ALLOW_LOOPBACK=true` — exception IPv4 loopback pour un test local direct
- `F2F_METRICS_INTERVAL_MINUTES` — intervalle des métriques, multiple de 8, défaut 16
- `OLLAMA_URL`, `OLLAMA_MODEL`, `OLLAMA_EXPERT_MODEL`, `OLLAMA_TRANSCRIBE_MODEL`
- `F2F_SERVER_UPDATES`, `F2F_SERVER_UPDATE_SOURCE`, `F2F_SERVER_UPDATE_CHANNEL`, `F2F_SERVER_UPDATE_FORGE`, `F2F_SERVER_UPDATE_URL`, `F2F_SERVER_UPDATE_ALLOW_HTTP`

Aucune option en ligne de commande n’est nécessaire (sauf `-config`).

## Une instance active par base

Ne lancez pas deux processus `f2f-server` actifs avec le même fichier `db` (ni deux réplicas derrière un équilibreur). La présence, l’admission courante, les kick/ban en mémoire, les quotas et les limites de membres sont propres à un processus : SQLite ne les transforme pas en un système distribué. Utilisez une seule instance active et redémarrez-la pour changer sa configuration. Deux processus ne doivent pas non plus partager la même socket ou le même port.

## Service systemd

```bash
sudo cp examples/self-hosted/f2f-server.service.example.txt /etc/systemd/system/f2f-server.service
sudo systemctl daemon-reload
sudo systemctl enable --now f2f-server
```

Vérification :

```bash
sudo systemctl status f2f-server
curl http://127.0.0.1:8080/health
```

## Réseau et pare-feu

Le serveur ne relaie pas les fichiers. Il sert la découverte, le mur chiffré, les index chiffrés, les signaux et, si le lien direct échoue, le relais des messages. Les fichiers passent d’un client à l’autre.

```
  Navigateur                 Client A                         Client B
  de la machine A            machine A                        machine B
       |                        |                                 |
       | HTTP local             |                                 |
       | 127.0.0.1:1337         |                                 |
       +----------------------->|                                 |
                                |                                 |
                                | HTTP ou HTTPS                   |
                                | 443, ou 8080 sans proxy         |
                                +------------> Serveur f2f <------+
                                |                  ^
                                |                  | présence, mur,
                                |                  | index, signaux
                                |                  |
                                | TCP pair-à-pair  |
                                | port annoncé     |
                                +-------------------------------->+
                                |                                 |
                                | si ce lien échoue :             |
                                | relais chiffré via le serveur   |
                                +------------> Serveur ---------->+
```

Le pair dont l’identifiant est le plus petit ouvre la connexion vers le port annoncé par l’autre. Si elle échoue, il demande à l’autre, par le serveur, de rappeler. Chaque client doit donc pouvoir sortir vers le serveur, sortir vers les ports des autres clients, et accepter les connexions entrantes sur son propre port pair-à-pair.

### Ports du serveur

| Port | Sens | À ouvrir sur le réseau |
| --- | --- | --- |
| `443/tcp` | entrant | Oui, lorsque un reverse proxy termine le TLS. C’est le cas recommandé sur Internet. |
| `8080/tcp` | entrant | Seulement sur un réseau fermé, si les clients joignent le serveur sans proxy. En production, le proxy parle au serveur sur `127.0.0.1:8080` : ce port reste fermé depuis l’extérieur. |
| `80/tcp` | entrant | Seulement le temps d’obtenir ou de renouveler un certificat Let’s Encrypt, si le proxy l’utilise. |
| `11434/tcp` | local | Non. Ollama reste sur la machine du serveur, ou sur un réseau d’administration. |
| sortant `80` et `443` | sortant | Oui, si le serveur télécharge des listes de blocage, ou si le proxy renouvelle un certificat. |

### Ports des clients, vus depuis le serveur

| Port | Sens | À ouvrir |
| --- | --- | --- |
| `1337/tcp` | local | Non. L’interface n’écoute que `127.0.0.1`. |
| port pair-à-pair | entrant et sortant, entre clients | Oui, sur chaque machine cliente et sur la box, dès que les pairs ne sont pas tous sur le même réseau local. |

Sans `client_ports`, le client laisse le système choisir un port supérieur à 1024. Sur beaucoup de Linux, cette plage va de 32768 à 60999 ; ce n’est pas une limite de f2f. Pour n’ouvrir qu’une plage connue, fixe `client_ports` puis ouvre exactement ces ports TCP sur les machines clientes. Un client derrière une box a aussi besoin d’une redirection de son port pair-à-pair vers sa machine. Sans cette entrée, le chat peut passer par le relais ; le partage de fichiers, lui, demande le lien direct.

Le guide d’installation du client reprend ces règles côté machine cliente.

## Sécurité

- Filtrage IP : bogons intégrés et blocklists configurées ; whitelist CIDR facultative, décrite dans le [guide administrateur](ADMIN-GUIDE.md#whitelist-dadresses-ip)
- Limitation progressive des échecs de signature
- Index de fichiers et mur conservés chiffrés
- Les avis de workflow en attente sont temporairement lisibles par le serveur jusqu’à leur publication sur le mur ; voir le [guide des webhooks](../moderateurs/WEBHOOKS.md)

## Mise à jour

Le serveur peut télécharger un binaire Linux signé avec `update check` et `update apply`. Arrête le service, sauvegarde la base, applique, puis redémarre. Le détail systemd et le retour à `.prev` sont dans le [guide administrateur](ADMIN-GUIDE.md#mise-à-jour-du-serveur).

```bash
f2f-server -config /etc/f2f/server.json update check
sudo systemctl stop f2f-server
sudo cp /var/lib/f2f/f2f.db /var/lib/f2f/f2f.db.bak
sudo f2f-server -config /etc/f2f/server.json update apply
sudo f2f-server -config /etc/f2f/server.json config sync
sudo systemctl start f2f-server
```

`config sync` est utile si `apply` n’a pas pu écrire `/etc/f2f/server.json`. Le démarrage ajoute aussi les clés manquantes lorsque le fichier est inscriptible. Les clés disparues restent en place.

Pour reconstruire à la main :

```bash
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o f2f-server ./cmd/server
sudo systemctl stop f2f-server
sudo cp f2f-server /usr/local/bin/
sudo systemctl start f2f-server
```

La base SQLite conserve créateurs et bans. Au démarrage, les migrations manquantes sont appliquées.

## Hébergement mutualisé

Une preuve de concept a permis de faire tourner le serveur derrière le site d’un compte mutualisé. Elle est archivée dans `docs/archives/SHARED-HOSTING.md`. Il n’y aura plus de travail dessus. Elle fonctionne, mais elle n’est pas applicable : l’exécution de `f2f-server` n’est pas conforme aux conditions générales de vente de la plupart des fournisseurs d’hébergement mutualisé.
