# Hébergement mutualisé

Ce guide couvre un compte sans systemd et sans port public, par exemple o2switch avec Passenger. Le serveur web charge `examples/shared-hosting/wrapper_wsgi.py`. Le chargement du module démarre `f2f-server` s’il est arrêté. Chaque requête vérifie à nouveau qu’il répond, puis lui est transmise.

Le binaire n’écoute pas sur Internet. Il écoute sur une socket Unix privée, ou sur `127.0.0.1`. Le wrapper lui envoie l’adresse du visiteur dans `X-F2F-Client-IP`, avec le jeton `F2F_PROXY_TOKEN`. Le détail du jeton est dans [INSTALL-SERVER.md](INSTALL-SERVER.md).

Les fichiers d’exemple sont dans `examples/shared-hosting/`.

## 1. Déposer les fichiers

```bash
mkdir -p "$HOME/f2f"
cp examples/shared-hosting/wrapper_wsgi.py \
   examples/shared-hosting/f2f-hosted-server.json \
   examples/shared-hosting/f2f_cron.sh \
   "$HOME/f2f/"
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o "$HOME/f2f/f2f-server" ./cmd/server
chmod 711 "$HOME/f2f"
chmod 700 "$HOME/f2f/f2f_cron.sh" "$HOME/f2f/f2f-server"
```

`passenger_wsgi.py` (parfois affiché `passenger.py` dans le panneau) est le chargeur que l’hébergeur écrit lui-même. Ne le remplace pas : une routine du compte le remet à sa copie. Le fichier à tenir à jour est `wrapper_wsgi.py`. Le chargeur généré l’exécute avec un chemin relatif (`wrapper_wsgi.py`), ce qui convient quand le répertoire courant de Passenger est `~/f2f`.

Copie `examples/shared-hosting/passenger_wsgi.py` seulement si le compte n’en a pas encore. Cette copie construit le chemin depuis `__file__`, donc elle ne dépend pas du répertoire courant. Si l’hébergeur la réécrit, le chargeur relatif reprend la main et `wrapper_wsgi.py` reste celui qui démarre le binaire.

La compilation se fait pour le système du compte. Un binaire copié depuis un autre ordinateur, ou un binaire sans bit d’exécution, produit `Binaire f2f-server absent ou non exécutable.`

Piège. Rendre `wrapper_wsgi.py` exécutable ne change rien. Passenger le charge avec `PassengerPython` (`/usr/bin/python3`). Le shebang n’est pas utilisé. Seul `f2f-server` doit être exécutable, et ce contrôle n’a lieu qu’une fois Python réellement importé.

## 2. Écrire la configuration JSON

Pars de `f2f-hosted-server.json`. Le champ qui décide si le wrapper accepte de démarrer est `listen` :

```json
"listen": "unix:$HOME/f2f/f2f.sock"
```

`127.0.0.1:8080` est aussi accepté. `$HOME` et `~` sont développés de la même façon par le wrapper et par `f2f-server`.

Piège. Un JSON repris d’un serveur local contient souvent `"listen": ":8080"`. Dès que le jeton proxy existe, le wrapper répond en texte brut :

```text
Avec le jeton proxy, listen doit être une socket unix ou 127.0.0.1, pas toutes les interfaces.
```

Remplacer le wrapper ne change pas cette règle. Le binaire Go refuse aussi de démarrer avec un jeton et une écoute sur toutes les interfaces. Le port `8080` du compte n’est de toute façon pas joignable depuis Internet : `https://le-domaine:8080/health` ne teste pas l’application.

`auto_bluetack_level1` reste à `false`. Un téléchargement de blocklist au démarrage retarde l’ouverture de la socket, et le wrapper conclut que le binaire ne répond pas.

## 3. Variables du panneau

| Nom | Exemple |
| --- | --- |
| `F2F_HOME` | `~/f2f` |
| `F2F_BIN` | `~/f2f/f2f-server` |
| `F2F_CONFIG` | `~/f2f/f2f-server.json` |
| `F2F_LOG` | `~/tmp/f2f.log` |
| `F2F_DEBUG` | `1` (temporaire) |

Sans ces variables, le wrapper cherche `$HOME/f2f/f2f-hosted-server.json` et écrit `$HOME/f2f/f2f.log`.

Pour tracer temporairement les requêtes HTTP traitées par f2f, définis `F2F_DEBUG=1` dans l’environnement Passenger, puis redémarre l’application. Le journal affiche méthode, chemin, statut et durée sans paramètres de requête; retire la variable après le diagnostic.

Piège. `GO_BIN`, `GO_CONFIG`, `GO_CWD`, `GO_HOST`, `GO_LOG` et `GO_PORT` ne sont pas lues. L’hôte et le port ne se règlent pas dans le panneau : ils sont dans `listen`. Un chemin relatif (`f2f-server.json`) est résolu depuis le répertoire courant de Passenger, pas depuis `~/f2f`. Utilise des chemins qui commencent par `~/`.

`Configuration f2f illisible.` veut dire que le fichier désigné par `F2F_CONFIG` est absent, illisible, ou que son JSON est invalide (fichier vide, virgule finale, commentaire). La cause exacte n’est pas recopiée dans le journal.

## 4. Créer l’application Passenger

Le callable s’appelle `application`. Le fichier de démarrage est `wrapper_wsgi.py`. `htaccess.example` le désigne avec `PassengerStartupFile`, donc Passenger n’a pas besoin du chargeur généré.

Piège. o2switch réécrit `passenger_wsgi.py` après une modification. Le fichier revenu en arrière est le chargeur d’origine : il charge `wrapper_wsgi.py`, il ne contient pas les correctifs. Les droits `711`, l’arrêt d’un `./f2f-server` lancé à la main et la lecture du corps seulement quand `Content-Length` est présent vivent dans `wrapper_wsgi.py`. Après avoir redéposé ce fichier, redémarre l’application Python depuis le panneau (ou `touch "$HOME/f2f/tmp/restart.txt"`) : Passenger garde l’ancien module en mémoire tant que le processus n’a pas été relancé.

L’application peut être définie par le panneau o2switch ou par `.htaccess` (`htaccess.example`). `Passengerfile.json` est facultatif. L’URL publique reprend le dossier : pour `~/f2f`, le client et les essais `curl` utilisent `https://le-domaine/f2f`.

Apache doit pouvoir traverser `~/f2f` avant de lancer Python :

```bash
chmod 711 "$HOME/f2f"
```

Si `Passengerfile.json` existe, il doit être lisible (`chmod 644`). `$HOME` doit aussi laisser passer Apache (`chmod o+x "$HOME"` quand `ls -ld "$HOME"` n’a pas de `x` pour les autres). Le dossier du compte est en général déjà en `755`.

Piège. `Passenger error #2` avec `Permission denied (errno=13)` ne prouve pas que `Passengerfile.json` existe. Sans le droit d’entrer dans le dossier, l’ouverture de n’importe quel nom à l’intérieur échoue de la même façon, fichier présent ou non. `ls` par le titulaire du compte montre alors un dossier vide de ce fichier, et Passenger cite quand même son chemin. Un dossier en `700` suffit. Ne crée pas ce fichier pour faire taire le message : un JSON vide remplacerait la configuration du panneau ou du `.htaccess`.

Le wrapper ancien exécute `chmod 700` sur `~/f2f` dès que Python démarre, donc aussi quand il répond ensuite `503` à cause de `listen`. La requête suivante retombe sur l’erreur #2. Le wrapper actuel laisse le dossier en `711`. Dépose-le avant de refaire un essai, puis seulement :

```bash
chmod 711 "$HOME/f2f"
```

Le jeton (`proxy.token`), le journal et la base restent en `0600`. Apache n’a pas à les lire.

Certains hébergeurs répondent `500` dès que `.htaccess` fixe `PassengerMaxRequestTime` ou `PassengerMaxPoolSize`. Laisse ces directives de côté : le panneau garde alors ses valeurs. Une génération experte peut durer 8 minutes ; si l’hébergeur accepte `PassengerMaxRequestTime`, `htaccess.example` propose 480 secondes.

Piège. Un seul processus Python sert une requête à la fois. Derrière le proxy, `GET /v1/peer-events` répond tout de suite, et `GET /v1/info` publie `peer_events_hold: false`. Le client n’ouvre alors pas cette attente : le battement de 4 secondes relit `GET /v1/peers`. Un serveur plus ancien, sans ce champ, est traité de la même façon. Un ancien client qui redemande l’événement dès la réponse reçoit `429` `rate limit` et attend. Le client n’ouvre aussi qu’une lecture de `GET /v1/templates` à la fois. Un ancien client ouvrait une attente de 20 secondes par communauté et, tant que la liste des thèmes n’était pas revenue, la page en redemandait une toutes les deux secondes, avec `POST /v1/templates/reports`. L’hébergeur répond `429` à ce qui dépasse, sans que f2f écrive une ligne. La présence qui est passée n’est plus renouvelée : 96 secondes plus tard le pair disparaît (`peer … left … (timeout)`). `GET /health` et parfois `GET /v1/info` trouvent encore un créneau, donc le client alterne `connected to` et `disconnected from` l’adresse du serveur, sans que le journal du binaire bouge. Le client attend jusqu’à 16 secondes `GET /v1/info` ; une réponse plus lente, ou coupée par l’hébergeur, marque `disconnected`. Un `429` d’index traité par f2f serait `rate limit` : pour un téléchargement, après huit lectures très rapides ; pour un envoi, après quatre dépôts, puis un toutes les 30 secondes. `file index refused` dans ce journal est un refus de mémoire, pas ce quota. Chaque démarrage envoie l’index une fois, sauf si le serveur détient déjà cette même liste. Un index local plus récent est envoyé même si une copie plus ancienne est encore là. Ensuite, un client qui reste ouvert ne le renvoie que si le serveur le demande sur la présence : près de l’échéance, ou de temps en temps quand aucun index n’est déposé. Près de l’échéance, cette demande reste un seul POST au plus toutes les 8 minutes. Sans index déposé, c’est au plus un POST toutes les 8 heures, décalé d’un pair à l’autre. Les deux restent soumis au même quota, et ils s’arrêtent quand la mémoire des index est pleine. Le mur et les signaux ne sont plus relus à vide : la présence dit s’ils ont changé.

## 5. Premier essai

Depuis ta machine :

```bash
curl -si https://le-domaine/f2f/health
python3 examples/shared-hosting/debug_wsgi.py https://le-domaine/f2f
```

Une réponse en `text/plain` est le wrapper. `ok` vient de `f2f-server`. Une page HTML `Passenger error` est Apache, avant Python. Le corps utile d’une erreur du wrapper est la même phrase que la ligne `gateway:` du journal.

Le script sonde aussi `GET /v1/info`, la vérification HTTP réellement utilisée au démarrage par le client, puis envoie `{}` à `POST /v1/presence`. La réponse attendue est `400 bad public key` : elle confirme que le corps traverse le wrapper sans créer de présence (une entrée de rejet peut apparaître dans le journal). Une page HTML, un `404`, ou du JSON absent sur `/v1/info` indique que la route publique ou son préfixe n’est pas transmis comme prévu. Lance le script depuis la machine où le client échoue. Si les trois tests HTTP passent, vérifie ensuite les ports P2P entrants : ce script ne teste pas leur accessibilité.

Piège. Un wrapper qui lit le corps quand `Content-Length` est absent ne revient pas : Passenger ne ferme pas l’entrée d’un `GET /health`. Le `curl` reste ouvert jusqu’au délai du proxy (8 minutes). Pendant ce temps, les `POST` du client, qui ont une taille, passent et peuvent recevoir `429`. Interromps le `curl` et dépose le wrapper corrigé.

Piège. Un `429` en HTML, avec un en-tête `server` de l’hébergeur, est écrit par l’hébergeur. f2f répond `rate limit` en texte brut, et seulement après huit requêtes d’index très rapprochées. Lancer `f2f-server` à la main dans un terminal ne reçoit pas l’URL publique : ce processus n’écoute que sur `listen`. Son terminal reste vide, y compris pour une requête traitée. Une vraie arrivée d’un client écrit `peer … joined`, puis `index received` quand l’index est accepté.

Arrête le binaire lancé à la main avant de laisser le wrapper en démarrer un. Les deux se disputent la même socket ou le même port. Un `f2f-server` démarré dans le terminal n’a pas `F2F_PROXY_TOKEN`. Le wrapper le voit, le jeton est refusé, et la réponse est `f2f-server ignore le jeton proxy`. Une ancienne copie du wrapper ne tuait que le processus dont la commande était le chemin absolu du binaire : `./f2f-server` restait en place.

```bash
pkill -x f2f-server
```

Le `curl` suivant laisse le wrapper en démarrer un avec le jeton. Dans le journal, la ligne attendue est `[config] forwarded client IP on for the local reverse proxy`.

## 6. Lire le journal

Le journal est `F2F_LOG`, sinon `$HOME/f2f/f2f.log`.

- `gateway: …` vient du wrapper. La phrase après les deux-points est le corps HTTP renvoyé au client.
- `starting …/f2f-server` précède le démarrage du binaire.
- `[config] listen …` est écrit par le binaire une fois qu’il a lu le JSON. Tant que cette ligne est absente, le binaire n’a pas démarré.
- `database …` est le chemin SQLite réellement ouvert. `sqlite … unable to open database file (14)` veut dire que ce chemin est un dossier, que `f2f.db` n’est pas lisible et inscriptible, ou que `f2f.db-wal` n’est pas un fichier ordinaire. `chmod 600` sur `f2f.db`, `f2f.db-wal` et `f2f.db-shm` rétablit l’accès du compte.

Piège. Un essai manuel (`./f2f-server -config …`) écrit dans le terminal, pas dans `f2f.log`. Le journal du wrapper ne se remplit que lorsque Passenger importe le module.

## 7. Cron

La tâche est facultative pour le premier démarrage. Elle relance le binaire si l’hébergeur le tue entre deux visites. Sans elle, la visite suivante le redémarre aussi, au prix de l’attente de démarrage (`F2F_START_TIMEOUT`, 20 secondes par défaut).

```cron
* * * * * $HOME/f2f/f2f_cron.sh
```

## Messages du wrapper

| Réponse | Sens |
| --- | --- |
| `Configuration f2f illisible.` | `F2F_CONFIG` absent, illisible, ou JSON invalide |
| `Avec le jeton proxy, listen doit être une socket unix ou 127.0.0.1, pas toutes les interfaces.` | `listen` vaut `:8080`, `0.0.0.0:…` ou `[::]:…` |
| `Le wrapper ne contacte qu'une socket locale.` | `listen` est une adresse IP publique |
| `Adresse d'écoute illisible.` | `listen` n’est ni `unix:…` ni `hôte:port` |
| `Binaire f2f-server absent ou non exécutable.` | `F2F_BIN` introuvable ou sans bit d’exécution |
| `f2f-server ne répond pas. Voir le journal à côté du binaire.` | Le processus a été lancé et la socket n’a pas répondu à temps |
| `f2f-server ignore le jeton proxy. Il faut un binaire récent, démarré avec F2F_PROXY_TOKEN.` | Le processus déjà en écoute n’a pas le jeton. Souvent celui lancé à la main (`./f2f-server`). `pkill -x f2f-server`, puis un nouvel essai |
| `Jeton proxy illisible.` | `proxy.token` existe et ne se laisse pas lire |
| Page HTML `Passenger error #2`, errno 13 | Apache ne peut pas entrer dans le dossier (`700`), même si `Passengerfile.json` est absent |
