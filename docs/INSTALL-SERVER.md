# Installation du serveur f2f

Serveur de découverte, signaling, rôles, bot optionnel et blocklist. f2f signifie friend to friend (d’ami à ami).

> **Plateformes du serveur :** le serveur est prévu pour fonctionner sur les systèmes de type UNIX/Linux (Linux et FreeBSD notamment), pas sur Windows. La possibilité de compiler `f2f-server.exe` pour Windows ne signifie pas que ce binaire fonctionne : le support du serveur sous Windows n’est pas un objectif du projet et son binaire n’est jamais testé. Cette restriction concerne uniquement le serveur ; le client Windows est documenté séparément.

> **Pages liées :** [index de la documentation](../README.md) · [installation du client](INSTALL-CLIENT.md) · [guide administrateur](ADMIN-GUIDE.md) · [protocole](PROTOCOL.md)

## Prérequis

- Linux + systemd (recommandé)
- Go 1.26.0+ pour compiler sur une machine de build (pas nécessaire sur l’hébergement mutualisé)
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
- `listen` : adresse d’écoute (défaut `:8080`). `unix:/chemin/f2f.sock` ouvre une socket privée, utilisée par l’hébergement mutualisé
- `db` : chemin SQLite. `listen`, `db` et `blocklist` acceptent `$VAR` et `~`
- `ollama_url` : vide = bot sans génération LLM. L’URL peut pointer vers une machine locale ou distante (proxy, load-balancer ou service LLM tel qu’Olla), joignable depuis f2f-server
- `ollama_model` : nom du modèle connu de l’endpoint compatible Ollama. Sans cette clé, le serveur prend `ministral-3:3b`. En production, l’administrateur peut choisir `gemma4:e4b` ou un modèle plus grand (jusqu’à environ 20 milliards de paramètres). L’endpoint compatible Ollama alloue la fenêtre de contexte au chargement ; pour l’élargir, utilise les paramètres de cet endpoint (par exemple `OLLAMA_CONTEXT_LENGTH` lorsqu’il est pris en charge).
- `ollama_expert_model` : tag de modèle présent dans l’endpoint compatible Ollama, défini par l’administrateur et sélectionnable par un membre dans le chat privé du bot. Vide ou identique à `ollama_model`, le choix expert est désactivé.
- `ollama_decision_model` : tag réservé à un futur modèle décisionnel. Il est affiché par `/info llm`, mais n’est pas encore chargé ni utilisé.
- `mod_level` : `off` | `warn` | `censor` | `ban`
- `filter_words` : masquage des grossièretés dans les chats. Absent ou `true` l’active. `false` le coupe, sauf si le modérateur d’une communauté le rallume
- `blocklist` : fichier local (format PeerGuardian ou texte)
- `allow_private` : `false` par défaut ; `true` autorise les ranges RFC1918 pour un LAN / air-gap
- `allow_loopback` : `false` par défaut ; `true` autorise les sources IPv4 loopback (`127.0.0.0/8`) pour un test local direct, sans modifier `listen`, les autres bogons ou l'authentification du proxy
- `auto_bluetack_level1` : `false` par défaut (air-gap friendly)
- `blocklists` : URLs HTTPS supplémentaires (optionnel) ; redirections refusées, taille bornée
- `ip_whitelist` : plages CIDR IPv4/IPv6 autorisées uniquement ; vide ou absent désactive la restriction
- `client_ports` : ports pair-à-pair que les clients peuvent annoncer. Vide ou absent : tous les ports autorisés (1025–65535). Le détail est dans le [guide administrateur](ADMIN-GUIDE.md#ports-des-clients)
- `client_updates` : politique de mise à jour imposée aux clients. Le détail est dans le [guide administrateur](ADMIN-GUIDE.md#mise-à-jour-des-clients)
- `server_updates` : source locale des mises à jour du serveur. Le détail est dans le [guide administrateur](ADMIN-GUIDE.md#mise-à-jour-du-serveur)

L’endpoint compatible Ollama n’a pas besoin d’être sur la même machine que f2f-server : il peut être un proxy, un load-balancer ou un service LLM distant. Le serveur appelle l’URL configurée ; les compteurs, la file et les informations GPU proviennent de cet endpoint, pas nécessairement de la machine f2f.

Les variables d’environnement (surchargent le fichier) :
- `F2F_CONFIG` — chemin du fichier JSON
- `F2F_LISTEN`
- `F2F_DB`
- `F2F_PROXY_TOKEN` — jeton du wrapper WSGI. Vide : les en-têtes d’adresse visiteur sont ignorés
- `F2F_MOD` (off|warn|censor|ban)
- `F2F_MOD_PROMPT` — prompt de politique personnalisé
- `F2F_BLOCKLIST`
- `F2F_IP_WHITELIST` — plages CIDR séparées par des virgules ; `none` désactive la whitelist
- `F2F_AUTO_BLUETACK=1`
- `F2F_ALLOW_LOOPBACK=true` — exception IPv4 loopback pour un test local direct
- `OLLAMA_URL`, `OLLAMA_MODEL`, `OLLAMA_EXPERT_MODEL`
- `F2F_SERVER_UPDATES`, `F2F_SERVER_UPDATE_SOURCE`, `F2F_SERVER_UPDATE_CHANNEL`, `F2F_SERVER_UPDATE_FORGE`, `F2F_SERVER_UPDATE_URL`, `F2F_SERVER_UPDATE_ALLOW_HTTP`

Aucune option en ligne de commande n’est nécessaire (sauf `-config`).

## Une instance active par base

Ne lancez pas deux processus `f2f-server` actifs avec le même fichier `db` (ni deux réplicas derrière un équilibreur). La présence, l’admission courante, les kick/ban en mémoire, les quotas et les limites de membres sont propres à un processus : SQLite ne les transforme pas en un système distribué. Utilisez une seule instance active et redémarrez-la pour changer sa configuration. Deux processus ne doivent pas non plus partager la même socket ou le même port.

## Service systemd (Linux)

```bash
sudo cp examples/self-hosted/f2f-server.service.example.txt /etc/systemd/system/f2f-server.service
sudo systemctl daemon-reload
sudo systemctl enable --now f2f-server
```

## Service rc.d (FreeBSD)

```bash
sudo cp examples/self-hosted/f2f-server.rc.example.txt /usr/local/etc/rc.d/f2f
sudo chmod +x /usr/local/etc/rc.d/f2f
sudo pw useradd f2f -s /usr/sbin/nologin -d /nonexistent
sudo mkdir -p /usr/local/etc/f2f /var/lib/f2f
sudo chown f2f:f2f /var/lib/f2f
sudo sysrc f2f_enable=YES
sudo service f2f start
```

Vérification :

```bash
sudo service f2f status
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

En hébergement mutualisé, le binaire écoute une socket Unix ou `127.0.0.1`. Le port public est celui du site de l’hébergeur, en général `443`. Le détail est dans [Hébergement mutualisé](#hébergement-mutualisé).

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
- Les avis de workflow en attente sont temporairement lisibles par le serveur jusqu’à leur publication sur le mur ; voir le [guide des webhooks](WEBHOOKS.md)

## Mise à jour

Le serveur peut télécharger un binaire Unix signé avec `update check` et `update apply`. Arrête le service, sauvegarde la base, applique, puis redémarre. Le détail systemd et le retour à `.prev` sont dans le [guide administrateur](ADMIN-GUIDE.md#mise-à-jour-du-serveur). En hébergement mutualisé, suis [SHARED-HOSTING.md](SHARED-HOSTING.md#mise-à-jour-du-binaire) : même `-config` que le wrapper, arrêt par la commande admin, puis redémarrage par la visite suivante ou le cron.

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

Le déroulé, les droits et les messages du wrapper sont dans [SHARED-HOSTING.md](SHARED-HOSTING.md). La mise à jour du binaire sur ce compte est dans [Mise à jour du binaire](SHARED-HOSTING.md#mise-à-jour-du-binaire).

Quand le compte n’a pas systemd et n’écoute pas sur un port public, le serveur web du compte (Passenger, mod_wsgi, ou un équivalent) exécute `examples/shared-hosting/wrapper_wsgi.py`. Le chargement du module démarre `f2f-server` s’il est arrêté. Chaque requête vérifie à nouveau qu’il répond, puis lui est transmise.

Le binaire n’est pas exposé. L’exemple `f2f-hosted-server.json` écoute sur `unix:$HOME/f2f/f2f.sock` (mode `0600`). Le loopback est un bogon : une connexion directe du wrapper, sans adresse visiteur, serait refusée. Le wrapper envoie donc `REMOTE_ADDR` dans `X-F2F-Client-IP`, avec le jeton `F2F_PROXY_TOKEN`.

Le serveur n’honore ces en-têtes que si les trois conditions sont vraies :

- `F2F_PROXY_TOKEN` est défini et identique
- la connexion arrive par la socket Unix, ou par `127.0.0.1` / `::1`
- `X-F2F-Client-IP` est une adresse IP

Une connexion venue d’ailleurs ignore les en-têtes, même si le jeton est présent. Sans jeton, le comportement ne change pas : l’adresse TCP reste la seule source, et le loopback IPv4 reste bloqué. Un jeton configuré avec `listen` sur toutes les interfaces empêche le démarrage.

Le jeton n’est pas journalisé. S’il n’est pas dans l’environnement, le wrapper le crée dans `$HOME/f2f/proxy.token` (mode `0600`). Le cron et le processus WSGI lisent ce fichier, donc ils démarrent le binaire avec le même secret.

Si `REMOTE_ADDR` est déjà une adresse de visiteur, elle est utilisée telle quelle : le client ne peut pas la forger. Si le pair WSGI est le proxy local de l’hébergeur (loopback ou RFC1918), le wrapper prend la dernière valeur de `X-Forwarded-For`, celle que ce proxy a ajoutée.

Limites utiles pour les tests :

- Derrière le proxy, `GET /v1/peer-events` répond tout de suite. Sur un serveur dédié, cette lecture reste ouverte jusqu’à 16 secondes. Une génération experte peut durer 8 minutes. `F2F_PROXY_TIMEOUT` vaut 8 minutes par défaut (au plus 10).
- Le corps d’une requête est plafonné à 32 Mio (`F2F_MAX_BODY`, au plus 64 Mio).
- Les réponses sont transmises par morceaux. Un hébergeur qui les met en mémoire tampon les délivre d’un bloc, ce qui suffit pour les tests.
- `auto_bluetack_level1` est laissé à `false` : le téléchargement bloquerait l’ouverture de la socket. On peut l’activer ensuite.

```bash
mkdir -p "$HOME/f2f"
cp examples/shared-hosting/wrapper_wsgi.py \
   examples/shared-hosting/f2f-hosted-server.json \
   examples/shared-hosting/f2f_cron.sh \
   "$HOME/f2f/"
cp /chemin/vers/builds/linux-amd64/f2f-server "$HOME/f2f/f2f-server"
chmod 711 "$HOME/f2f"
chmod 700 "$HOME/f2f/f2f_cron.sh" "$HOME/f2f/f2f-server"
```

Le binaire est précompilé sur une machine de build ou fourni par la CI ; Go n’est pas nécessaire sur l’hébergeur. Choisis la cible Linux correspondant à l’architecture du compte (voir [BUILD.md](BUILD.md)).

L’hébergeur réécrit `passenger_wsgi.py`. Laisse sa copie : elle charge `wrapper_wsgi.py`. Le détail est dans [SHARED-HOSTING.md](SHARED-HOSTING.md).

Le dossier doit rester traversable (`711`). Un dossier en `700` produit l’erreur Passenger #2, même sans `Passengerfile.json` : Apache ne peut pas entrer, et Passenger cite ce nom quand même. Les commandes et les autres pièges sont dans [SHARED-HOSTING.md](SHARED-HOSTING.md). Le jeton, le journal et la base restent en `0600` : le serveur web n’a pas besoin de les lire.

Pointe l’application vers ce dossier. Avec Passenger, `htaccess.example` se copie en `.htaccess` (remplace `USER`) seulement si le panneau ne définit pas déjà l’application. Certains hébergeurs répondent `500` dès que ce fichier fixe `PassengerMaxRequestTime` ou `PassengerMaxPoolSize` : laisse alors ces directives de côté. Le callable WSGI s’appelle `application`. `Passengerfile.json` est facultatif. L’URL publique inclut le préfixe du dossier (`https://le-domaine/f2f`).

Le client f2f utilise cette URL publique comme adresse de serveur, préfixe compris. La tâche suivante remet le binaire en route si l’hébergeur le tue entre deux visites :

```cron
* * * * * $HOME/f2f/f2f_cron.sh
```

Journal : `$HOME/f2f/f2f.log`. Un `502` indique que le binaire est absent, non exécutable, ou qu’il ignore le jeton. `allow_private` est `false` dans l’exemple : les visiteurs doivent avoir une adresse publique routable. Les bogons, dont le loopback, restent refusés.
