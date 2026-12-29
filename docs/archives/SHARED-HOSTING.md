# Hébergement mutualisé

> **Archive.**  
> Ce texte décrit une preuve de concept fonctionnelle. Il n’y aura plus de travail sur cette méthode de déploiement qui n’est pas applicable puisque l’exécution de `f2f-server` n’est pas conforme aux conditions générales de vente de la plupart des fournisseurs d’hébergement mutualisé.  
> La présente documentation est conservée pour référence.  
> Le serveur actuel conserve le reverse proxy local (`proxy_token`, socket Unix, en-tête `X-F2F-Proxy`, ignorance de `SIGHUP` derrière ce frontal). Il n’inclut plus la réponse immédiate de `peer-events` ni la mesure de `wrapper.pid`.

Ce guide décrit le déploiement de f2f sur un compte sans `systemd` et sans port public,
qui utilise par exemple [Passenger](https://www.phusionpassenger.com/).

Les configurations et exemples fournis sont **indicatifs et non testés** ; adaptez-les à votre environnement et validez-les avant utilisation.

> **Note :** Le serveur web reste exposé par l’hébergeur. Le binaire f2f est joint uniquement
> en local, par une socket Unix ou `127.0.0.1`.

## Sommaire

- [Principe](#principe)
- [1. Installer les fichiers](#1-installer-les-fichiers)
- [2. Configurer f2f](#2-configurer-f2f)
- [3. Configurer Passenger](#3-configurer-passenger)
- [4. Programmer le redémarrage](#4-programmer-le-redémarrage)
- [Mise à jour du binaire](#mise-à-jour-du-binaire)
- [5. Vérifier le déploiement](#5-vérifier-le-déploiement)
- [Lire les journaux](#lire-les-journaux)
- [Messages courants](#messages-courants)

## Principe

Le wrapper WSGI de l’hébergeur charge `wrapper_wsgi.py`. Celui-ci :

1. vérifie si `f2f-server` est disponible ;
2. démarre le binaire avec le jeton de proxy si nécessaire ;
3. transmet chaque requête HTTP au serveur local ;
4. ajoute l’adresse du visiteur au transit avec `X-F2F-Client-IP`.

Le détail du jeton est documenté dans [Installation du serveur](../administrateurs/INSTALL-SERVER.md).

```text
Navigateur
    |
    | HTTPS :443
    v
Passenger / hébergeur
    |
    | socket Unix ou 127.0.0.1
    v
f2f-server
```

### Configuration réseau attendue

| Élément | Valeur recommandée |
| --- | --- |
| Adresse publique | `https://le-domaine/f2f` |
| Écoute f2f | Socket Unix `unix:$HOME/f2f/f2f.sock` |
| Jeton proxy | `proxy.token`, lu depuis le même compte |
| Port public | Celui du site, généralement `443` |
| Port `8080` | Inutile depuis Internet |

## 1. Installer les fichiers

Sur une machine de build, produis le binaire pour l’architecture de l’hébergeur
(par exemple `linux-amd64` ou `linux-arm64`, voir [BUILD.md](../developpement/BUILD.md)) :

```bash
scripts/build.sh linux-amd64
# ou : scripts/build.sh linux-arm64
```

Puis, sur le compte d’hébergement, copie les fichiers et le binaire précompilé :

```bash
mkdir -p "$HOME/f2f"
cp examples/archives/shared-hosting/wrapper_wsgi.py \
   examples/archives/shared-hosting/f2f-hosted-server.json \
   examples/archives/shared-hosting/f2f_cron.sh \
   "$HOME/f2f/"
cp /chemin/vers/builds/linux-amd64/f2f-server "$HOME/f2f/f2f-server"
chmod 711 "$HOME/f2f"
chmod 700 "$HOME/f2f/f2f_cron.sh" "$HOME/f2f/f2f-server"
```

Go n’est pas nécessaire sur l’hébergeur. Utilise le binaire précompilé pour
l’OS et l’architecture du compte, copiés depuis une machine de build ou les
artifacts CI, et vérifie qu’il est exécutable et compatible avec l’hébergeur.

### Chargeur Passenger

`passenger_wsgi.py` est parfois affiché sous le nom `passenger.py` dans le panneau.
Ne modifiez pas ce chargeur : certains hébergeurs le régénèrent.

- Conservez `wrapper_wsgi.py` comme chargeur principal.
- Copiez `passenger_wsgi.py` uniquement si aucun chargeur n’existe déjà.
- Après une modification de `wrapper_wsgi.py`, redémarrez l’application Python
  depuis le panneau ou créez le fichier de redémarrage :

```bash
touch "$HOME/f2f/tmp/restart.txt"
```

Le chargeur généré exécute `wrapper_wsgi.py` avec un chemin relatif. Cette forme
convient lorsque le répertoire courant Passenger est `~/f2f`. La copie fournie
construit son chemin depuis `__file__` et ne dépend pas du répertoire courant.

> **Attention :** Rendre `wrapper_wsgi.py` exécutable ne sert à rien : Passenger l’importe avec
> `PassengerPython` (`/usr/bin/python3`). Seul `f2f-server` doit être exécutable.

## 2. Configurer f2f

Partir de `examples/archives/shared-hosting/f2f-hosted-server.json`.
Le champ principal est `listen` :

```json
"listen": "unix:$HOME/f2f/f2f.sock"
```

`127.0.0.1:8080` est aussi accepté. `:8080`, `0.0.0.0:8080` et `[::]:8080`
ne sont pas autorisés dès qu’un jeton proxy existe.

Gardez les valeurs suivantes adaptées à l’hébergement mutualisé :

```json
"allow_private": false,
"allow_loopback": false,
"auto_bluetack_level1": false
```

`allow_loopback` doit rester `false` dans cette intégration. Ne l'activez pas avec ce wrapper : il est conçu pour transmettre l'adresse du visiteur et laisser le serveur rejeter les identités loopback non authentifiées.

`auto_bluetack_level1: true` peut retarder l’ouverture de la socket au démarrage
et provoquer une erreur de délai dans le wrapper.

### Variables Passenger

Ces variables peuvent être définies dans le panneau Passenger :

| Variable | Exemple | Usage |
| --- | --- | --- |
| `F2F_HOME` | `~/f2f` | Répertoire principal |
| `F2F_BIN` | `~/f2f/f2f-server` | Binaire |
| `F2F_CONFIG` | `~/f2f/f2f-hosted-server.json` | Configuration |
| `F2F_LOG` | `~/f2f/f2f.log` | Journal |
| `F2F_DEBUG` | `1` | Diagnostic temporaire |

Sans ces variables, le wrapper cherche
`$HOME/f2f/f2f-hosted-server.json` et écrit
`$HOME/f2f/f2f.log`.

Utilisez des chemins commençant par `~/` ou contenant `$HOME`. Un chemin relatif
comme `f2f-server.json` est résolu depuis le répertoire courant de Passenger,
pas depuis `~/f2f`.

> **Prudence :** `GO_BIN`, `GO_CONFIG`, `GO_CWD`, `GO_HOST`, `GO_LOG` et `GO_PORT`
> ne sont pas lus par cette intégration. Réglez l’écoute dans `listen`.

Pour diagnostiquer temporairement les requêtes, définissez `F2F_DEBUG=1`,
redémarrez l’application, puis retirez la variable après le diagnostic.

## 3. Configurer Passenger

Le callable WSGI doit s’appeler `application`. Le fichier de démarrage est
`wrapper_wsgi.py`. L’exemple `htaccess.example` peut être copié en `.htaccess`
dans le dossier public lorsque le panneau ne définit pas déjà l’application.

### Emplacement public

Pour `~/f2f`, si `~/public_html/f2f` est le dossier public, l’application est
joignable avec :

```text
https://le-domaine/f2f
```

L’URL du client doit inclure ce préfixe.

### Droits de traversée

Apache doit pouvoir traverser le dossier du compte :

```bash
chmod 711 "$HOME/f2f"
chmod o+x "$HOME"
```

Ne changez pas l’ensemble des fichiers à `711`. Les droits recommandés sont :

| Élément | Mode |
| --- | --- |
| Répertoire `~/f2f` | `711` |
| Binaire et script cron | `700` |
| Configuration, journal, base, jeton | `600` |
| `Passengerfile.json` | `644`, s’il existe |

> **Attention :** Un dossier `700` provoque souvent `Passenger error #2` avec
> `Permission denied (errno=13)`, même si `Passengerfile.json` est absent.
> Apache ne peut alors pas traverser le chemin.

Ne créez pas `Passengerfile.json` seulement pour faire disparaître le message.
Il peut remplacer la configuration du panneau ou du `.htaccess`.

### Directives Apache

Certains hébergeurs répondent `500` dès que `.htaccess` contient
`PassengerMaxRequestTime` ou `PassengerMaxPoolSize`. Laissez ces directives
hors du fichier sur cet hébergement.

Si elles sont acceptées, une génération expert via un endpoint compatible Ollama peut être limitée avec :

Cet endpoint peut être distant ; le délai de requête inclut alors l’acheminement vers le proxy ou le load-balancer.

```apache
PassengerMaxRequestTime 480
```

Un seul processus Python sert normalement une requête à la fois. Le paramètre
`GET /v1/peer-events` doit donc répondre immédiatement derrière ce proxy.

## 4. Programmer le redémarrage

La tâche cron est inutile si le wrapper WSGI est en place. 
Elle permet de relancer f2f si le processus est interrompu :

```cron
* * * * * $HOME/f2f/f2f_cron.sh
```

Le script utilise le même chemin de jeton que le wrapper. Sans tâche cron,
la première visite suivante redémarre tout de même le binaire, après
l’attente de démarrage (`F2F_START_TIMEOUT`, 20 secondes par défaut).

## Mise à jour du binaire

Le binaire à remplacer est `$HOME/f2f/f2f-server`, ou `F2F_BIN` s’il est défini. Le wrapper Python n’est pas dans le manifeste signé : une mise à jour du wrapper reste une copie à part.

Utilise le même fichier de configuration que le wrapper. Sans `F2F_CONFIG`, c’est `$HOME/f2f/f2f-hosted-server.json`. Si le compte utilise déjà un autre nom, par exemple `$HOME/f2f/f2f-server.json`, garde ce fichier. Un autre `-config` lit une autre politique, et `apply` peut croire que le serveur est arrêté alors qu’il tourne encore.

Le compte doit pouvoir sortir en HTTPS vers la forge. `apply` a besoin d’une release signée qui contient déjà les binaires serveur Linux. Si le manifeste publié ne liste que les clients, `apply` s’arrête avec `binaire absent pour cette plateforme`.

`update check` peut tourner pendant que le site répond. `update apply` et `update rollback` refusent tant que le serveur répond encore.

```bash
cd "$HOME/f2f"
./f2f-server -config "$HOME/f2f/f2f-hosted-server.json" update check
./f2f-server -config "$HOME/f2f/f2f-hosted-server.json" stop
cp "$HOME/f2f/f2f.db" "$HOME/f2f/f2f.db.bak"
./f2f-server -config "$HOME/f2f/f2f-hosted-server.json" update apply
./f2f-server -config "$HOME/f2f/f2f-hosted-server.json" config sync
```

Adapte `-config` au fichier du compte. `stop` passe par le endpoint admin local et arrête proprement la base WAL. `pkill -x f2f-server` arrête aussi le processus, de façon moins propre.

La commande écrit le nouveau binaire, conserve l’ancien sous `.prev`, et ne redémarre pas le processus. Elle demande ensuite au nouveau binaire d’ajouter les paramètres manquants dans le JSON. `config sync` refait cette écriture si besoin. Les clés disparues restent dans le fichier. Ne relance pas `./f2f-server` à la main : sans `F2F_PROXY_TOKEN`, le wrapper répond `502` et le texte `f2f-server ignore le jeton proxy`. La prochaine visite, le chargement Passenger, ou le cron relance le binaire avec le jeton. Vérifie ensuite `https://le-domaine/f2f/health`.

Le serveur détaché survit à l’arrêt de l’application Python. `update apply` refuse tant que ce processus répond encore. Arrête-le avec `stop` avant de remplacer le binaire.

Entre l’arrêt et `apply`, une visite ou le cron peut relancer l’ancien binaire. `apply` refuse alors avec `arrête le serveur avant de remplacer le binaire`. Arrête-le à nouveau et réapplique tout de suite.

Sauvegarde la base avant `apply` : les migrations s’appliquent au démarrage, et un ancien binaire peut refuser une base déjà migrée. Pour revenir en arrière, arrête le serveur, lance `update rollback`, puis restaure `f2f.db.bak` si le nouveau binaire a déjà migré la base. `rollback` remet `.prev` seulement si le schéma n’a pas changé. Le détail est dans le [guide administrateur](../administrateurs/ADMIN-GUIDE.md#mise-à-jour-du-serveur).

## 5. Vérifier le déploiement

Depuis votre machine :

```bash
curl -si https://le-domaine/f2f/health
python3 examples/archives/shared-hosting/debug_wsgi.py https://le-domaine/f2f
```

Interprétez les réponses ainsi :

| Réponse | Source |
| --- | --- |
| `ok` | `f2f-server` |
| Texte brut autre que `ok` | Wrapper WSGI |
| HTML `Passenger error` | Apache ou Passenger, avant Python |
| `502` | Binaire absent, non exécutable ou jeton incompatible |

Le script de diagnostic vérifie :

- `GET /v1/info` ;
- la transmission du préfixe public ;
- `POST /v1/presence` avec un corps invalide ;
- la réponse `400 bad public key`, qui confirme que le corps traverse le wrapper.

Une page HTML, un `404` ou une réponse vide sur `/v1/info` indique généralement
un mauvais préfixe ou une application mal montée. Lancez le script depuis la
machine qui rencontre l’échec. Cette sonde ne teste pas l’accès aux ports P2P.

> **Attention :** Interrompez tout `curl` bloqué sur `/health` et déposez une nouvelle copie du
> wrapper avant de retenter. Un ancien wrapper peut lire le corps même quand
> `Content-Length` est absent ; Passenger ne ferme pas l’entrée d’un `GET`.

### Processus déjà lancé

Avant de laisser Passenger démarrer f2f, arrêtez toute copie lancée à la main :

```bash
pkill -x f2f-server
```

Après l’arrêt, la prochaine requête doit démarrer le binaire avec le jeton.
Deux processus ne peuvent pas utiliser la même socket ou le même port. Ne lancez
pas non plus deux instances actives avec le même `db` : la présence et les
limites d’admission sont propres à chaque processus (voir
[INSTALL-SERVER.md](../administrateurs/INSTALL-SERVER.md#une-instance-active-par-base)).

### Comportement derrière le proxy

Le serveur honore `X-F2F-Client-IP` uniquement lorsque les trois conditions sont
réunies :

- `F2F_PROXY_TOKEN` est défini et correspond au jeton transmis ;
- la connexion arrive par la socket Unix ou depuis `127.0.0.1` / `::1` ;
- `X-F2F-Client-IP` contient une adresse IP valide.

Sans jeton, les en-têtes d’adresse visiteur sont ignorés. Avec un jeton, ils ne
sont pas lus depuis une connexion extérieure.

Le jeton n’est jamais enregistré dans les journaux. S’il n’est pas déjà dans
l’environnement, le wrapper le crée dans `~/f2f/proxy.token` avec le mode `600`.
Le cron et le processus Passenger doivent pouvoir lire ce fichier.

Le wrapper refuse les requêtes avec `Transfer-Encoding` et les corps
`POST`, `PUT`, `PATCH` ou `DELETE` sans `Content-Length` (réponse `411`),
ainsi que les lectures incomplètes. Il ne vide ni ne tronque silencieusement
une requête. L'en-tête interne `X-F2F-Proxy`, utilisé pour le probe de santé,
n'est pas transmis au visiteur.

Les limites utiles pour un hébergement mutualisé sont :

- `F2F_PROXY_TIMEOUT` : délai maximum du proxy, 8 minutes par défaut ;
- `F2F_MAX_BODY` : taille maximale du corps, 32 Mio par défaut ;
- `auto_bluetack_level1: false` : évite le téléchargement au démarrage ;
- `allow_private: false` : refuse les adresses privées et bogons des visiteurs.

Les réponses sont transmises en morceaux. Un hébergeur qui les met en mémoire
tampon les délivre seulement en fin de traitement ; c’est suffisant pour les
sondes, mais peut attendre plus longtemps pour les appels ouvrant une lecture.

## Lire les journaux

Le journal est `F2F_LOG`, sinon `$HOME/f2f/f2f.log`.

Le wrapper écrit son pid dans `wrapper.pid`, mode `0600`, dans le répertoire de l’application. Le serveur lit ce fichier, ou son processus parent, pour mesurer le frontal. Il ne parcourt pas `/proc`.

Le wrapper démarre `f2f-server` par un double fork. Le serveur n’est plus un enfant de Passenger : son parent devient le processus 1, ou le récupérateur de l’hébergeur. La ligne `f2f server pid=… parent=…` du journal le montre. Arrêter l’application Python ne suffit plus à arrêter le serveur. Avant de remplacer le binaire, utilisez `./f2f-server -config … stop`.

| Ligne | Signification |
| --- | --- |
| `gateway: …` | Erreur produite par le wrapper |
| `starting …/f2f-server` | Démarrage du binaire |
| `f2f server pid=… parent=…` | Pid du serveur, pid parent, et version |
| `[config] listen …` | Configuration lue par f2f |
| `[config] forwarded client IP on` | Jeton proxy accepté |
| `database …` | Chemin SQLite réellement ouvert |
| `peer … joined` | Présence reçue |
| `index received` | Index accepté |
| `resources: server … \| wrapper …` | RSS et CPU du serveur Go et du wrapper Python |
| `ignoring hangup` | `SIGHUP` reçu derrière le proxy ; le serveur continue |
| `shutdown: …` | Signal qui arrête le serveur |
| `f2f server stopped` | Le serveur a quitté la boucle d’écoute |

`gateway:` affiche la même phrase que le corps HTTP renvoyé.
Si aucune ligne `[config] listen` n’apparaît, le binaire n’a pas démarré.

### Erreurs SQLite courantes

Une ligne contenant `sqlite … unable to open database file (14)` peut indiquer :

- un chemin qui désigne déjà un dossier ;
- une base inaccessible ou non inscriptible ;
- `f2f.db-wal` ou `f2f.db-shm` qui n’est pas un fichier ordinaire.

Réappliquez les droits aux fichiers SQLite :

```bash
chmod 600 "$HOME/f2f/f2f.db" \
  "$HOME/f2f/f2f.db-wal" \
  "$HOME/f2f/f2f.db-shm"
```

## Messages courants

| Réponse du wrapper | Diagnostic et action |
| --- | --- |
| `Configuration f2f illisible.` | `F2F_CONFIG` est absent, illisible ou contient un JSON invalide |
| `Avec le jeton proxy, listen doit être une socket unix ou 127.0.0.1, pas toutes les interfaces.` | Remplacez `:8080`, `0.0.0.0:…` ou `[::]:…` dans `listen` |
| `Le wrapper ne contacte qu'une socket locale.` | `listen` pointe vers une adresse publique ; utilisez une socket Unix ou le loopback |
| `Adresse d'écoute illisible.` | `listen` n’est ni `unix:…` ni `hôte:port` |
| `Binaire f2f-server absent ou non exécutable.` | Vérifiez `F2F_BIN`, le fichier compilé et son mode |
| `f2f-server ne répond pas. Voir le journal à côté du binaire.` | Le processus a démarré, mais la socket n’a pas répondu à temps |
| `f2f-server ignore le jeton proxy.` | Arrêtez le processus lancé à la main puis réessayez |
| `Jeton proxy illisible.` | Vérifiez `proxy.token` et son mode `600` |
| Page HTML `Passenger error #2`, errno 13 | Apache ne peut pas traverser un dossier ; appliquez `chmod 711 "$HOME/f2f"` |

### Réponses HTTP limites

- f2f renvoie `rate limit` en texte brut après dépassement de ses quotas.
- Un `429` HTML dont l’en-tête `server` appartient à l’hébergeur est produit
  par cet hébergeur, pas par f2f.
- Une réponse `429` peut aussi provenir du proxy lorsque plusieurs lectures
  démarrent en parallèle ; les clients récents évitent cette surcharge.
- Le serveur peut limiter les dépôts d’index à quatre, puis un toutes les
  30 secondes.
