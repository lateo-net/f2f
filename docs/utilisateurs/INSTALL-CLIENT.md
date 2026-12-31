# Installation du client f2f

Client f2f (friend to friend, d’ami à ami), multi-communautés.  
Tourne en arrière-plan, UI web sur localhost.

> **Pages liées :** [index de la documentation](../../README.md) · [guide utilisateur](USER-GUIDE.md) · [installation du serveur](../administrateurs/INSTALL-SERVER.md) · [build](../developpement/BUILD.md)

## Prérequis

- Go 1.26.0+ pour compiler
- Aucune dépendance système particulière

## Compilation

```bash
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o f2f-client ./cmd/client
```

`scripts/build.sh` et l’intégration continue gravent la même version (commit, date, `clean` ou `dirty`). Un `go build` ou un `go run` lancé dans le dépôt la lit dans git au démarrage. Un binaire copié hors du dépôt sans ces options journalise `unknown unknown unknown`. Lorsque `GET /v1/info` ou une présence acceptée annonce la version du serveur, le client écrit une fois cette version (`server version`).

La mise à jour du client suit la politique publiée par le serveur. Si le serveur est sur Internet et que l’administrateur n’a rien paramétré, le client utilise la source publique GitHub. Si le serveur est en LAN, une adresse doit être fournie. La source et l’adresse sont en lecture seule dans les paramètres. Si l’administrateur n’a pas défini le canal, le client peut en choisir un. S’il l’a défini, le canal reste verrouillé. Un changement de canal relance la vérification lorsque celle-ci est automatique. L’installation automatique dépend de la vérification automatique. Le détail est dans le guide utilisateur.

## Lancement

```bash
# Terminal
./f2f-client

# Daemon. Sous Windows, une icône apparaît dans la zone de notification.
./f2f-client -daemon

# Diagnostics HTTP vers le serveur (sonde /v1/info et dépôts d’index)
./f2f-client -debug

# Rejoindre une communauté au démarrage
./f2f-client -daemon "amis" "supersecret"
```

- UI : http://127.0.0.1:1337/
- Le journal affiche cette adresse sans jeton. L’URL complète, avec le jeton, est écrite dans `f2f-ui.url`. Après la première visite, la page retire `?token=` de la barre d’adresse.
- Sous Windows, `-daemon` place le signe `docs/f2f_alt.png` dans la zone de notification. Le clic ouvre un menu ; **Open UI** lance la page locale dans le navigateur. Le journal indique seulement `open UI`, sans le jeton.
- Sous macOS, une compilation locale avec CGO place ce signe dans la barre de menus, avec le même menu. Les binaires `f2f-client-darwin-amd64` et `f2f-client-darwin-arm64` publiés par les workflows sont compilés sans CGO : `-daemon` tourne alors sans icône, et la page s’ouvre par `f2f-ui.url`.
- Sous Linux et FreeBSD, `-daemon` laisse le client tourner sans icône. La page s’ouvre par `f2f-ui.url`.
- Au démarrage, la configuration effective forme un bloc entre deux rangées de `=`. Chaque ligne commence par `[config]` : dossier, serveur, écoute pair-à-pair, identité, langue, apparence, communautés (nom et identifiant court, sans le secret), partages, téléchargements, limites, index, cases de mise à jour. Le secret, la clé privée, le jeton de l’interface et l’image d’avatar n’y figurent pas.
- Avant d’écouter, le client lit `GET /v1/info`. Le journal note `connected to` ou `disconnected from` suivi de l’adresse du serveur, seulement quand ce lien ou cette adresse change. Le client attend jusqu’à 16 secondes cette réponse, et les autres lectures courtes vers le serveur. Une seule lecture de la liste des thèmes part à la fois. Le client n’ouvre l’attente `GET /v1/peer-events` que si `GET /v1/info` publie `peer_events_hold`. Sinon le battement relit la liste des pairs. Une réponse plus lente marque le serveur comme injoignable. Si le serveur publie `client_ports`, le port pair-à-pair est choisi dans ces plages. Le port `1337` de l’interface locale ne change pas. Si le serveur est injoignable, l’écoute habituelle est conservée, puis le port est corrigé lorsque les plages deviennent connues.
- Config : `f2f-config.json` dans le dossier de configuration du compte, créé au premier lancement
- `-debug` ajoute les durées et statuts HTTP au journal. En mode debug, le navigateur recharge les avatars et remplace son cache existant afin de forcer leur renouvellement, y compris au lancement suivant sans debug. Les refus d’index affichent aussi un extrait borné de la réponse, sans journaliser l’index lui-même. Les traces de tentative de récupération des sondages et idées sont émises uniquement en mode `-debug`, avec la route, le statut et la durée, jamais les signatures ni les ciphertexts. Le sondage périodique du webhook de forge, `client change POST /v1/community/hook`, n’apparaît aussi qu’avec `-debug`. Les compteurs actifs sont lus dans les en-têtes de présence, sans requête `/count` périodique. Hors mode debug, le journal du client n’écrit pas le texte des messages ni le nom des fichiers transférés : il note `broadcast message from`, `broadcast message to`, `private message from` ou `private message to` pour le chat, et `file send to` ou `file receive from` pour un transfert, suivi de l’identifiant court du pair ou, pour un message de salon envoyé, de la communauté. `-debug` rétablit le détail.

`go run` place son binaire dans un dossier temporaire différent à chaque démarrage. La configuration n’y est plus écrite : un redémarrage conserverait sinon ni les communautés, ni les partages, ni l’identité du pair.

| Système | Dossier |
| --- | --- |
| Linux | `~/.config/f2f/` (ou `$XDG_CONFIG_HOME/f2f`) |
| macOS | `~/Library/Application Support/f2f/` |
| Windows | `%AppData%\f2f\` |

Ce dossier contient `f2f-config.json` (communautés, partages, clé du pair), `f2f-ui.url`, `f2f-index.json`, `f2f-update-policy.json`, `f2f-update-seq.json`, `walls/` et `templates/`. `f2f-update-seq.json` retient le dernier numéro de manifeste accepté pour chaque canal. `f2f-update-policy.json` garde la dernière politique de mise à jour de l’adresse serveur courante. Le dossier `templates/` garde les thèmes déjà récupérés. Un thème déjà présent y est appliqué sans être retéléchargé, et il reste choisissable si le serveur ne répond pas. Au premier lancement, un fichier déjà présent à côté d’un binaire installé, dans le répertoire courant, ou à côté d’un ancien `go run` encore sur le disque, est repris s’il contient au moins une communauté ou un partage. `F2F_CLIENT_DIR` force un autre dossier.

## Réseau et pare-feu

Le navigateur ne parle qu’au client, sur la machine locale. Le client parle au serveur pour se signaler, lire le mur et les index, et échanger des signaux. Les fichiers et le chat direct passent ensuite d’un client à l’autre.

```
  Navigateur ---- 127.0.0.1:1337 ----> Client
                                         |
                                         | port du serveur
                                         | 443, ou 8080 sur un réseau fermé
                                         v
                                      Serveur
                                         ^
                                         | même serveur
                                         |
  Autre client <--- port pair-à-pair ---> Client
       ^                                 |
       |                                 |
       +---- relais via le serveur ------+
            seulement si le lien direct échoue
            le partage de fichiers s’arrête alors
```

### Ports à laisser ouverts

| Port | Où | Règle |
| --- | --- | --- |
| `1337/tcp` | cette machine | Reste local. Ne l’ouvre pas sur le réseau et ne le redirige pas sur la box. |
| port du serveur | sortie vers le serveur | Autorise la sortie TCP vers l’adresse du serveur : `443` avec un proxy TLS, `8080` si le serveur est joint directement. |
| port pair-à-pair | cette machine | Autorise l’entrée et la sortie TCP. Les autres membres s’y connectent pour le chat direct et les fichiers. |
| `37888/udp` | réseau local | Autorise l’entrée et la sortie UDP sur le réseau local seulement. Les clients s’y annoncent pour trouver l’adresse IPv4 ou IPv6 d’un pair voisin. Ne redirige pas ce port sur la box. |

Le port pair-à-pair apparaît dans les logs, ligne `P2P listener`, et dans le bloc `[config]`. Sans plage publiée par le serveur, le système choisit un port supérieur à 1024. Si l’administrateur a fixé `client_ports`, le client écoute dans ces plages : ouvre alors ces ports, pas toute la plage éphémère du système. Les ports inférieurs ou égaux à 1024 sont refusés, même sans plage configurée.

### Box et pare-feu de la machine

- Sur la box, redirige le port pair-à-pair TCP vers cette machine lorsque les autres membres sont sur Internet. Pour que la redirection reste valable, fixe `listen_addr` sur un port, par exemple `0.0.0.0:40000`, et vérifie qu’il appartient aux plages du serveur s’il y en a.
- Sous Linux, ouvre ce port TCP dans le pare-feu de la machine. Exemple avec firewalld, pour la plage `40000-40100` :

```bash
sudo firewall-cmd --add-port=40000-40100/tcp --permanent
sudo firewall-cmd --reload
```

- Sous Windows, autorise `f2f-client` en entrée sur le réseau utilisé. Le port `1337` n’a pas besoin de cette autorisation.
- Deux clients sur le même réseau local se joignent en général sans redirection, si le pare-feu de chaque machine accepte le port pair-à-pair TCP et le port `37888/udp`. Une adresse d’écoute générique (`0.0.0.0` ou `[::]`) ouvre les deux familles lorsque IPv6 est disponible, et reste en IPv4 si IPv6 est indisponible. Sur le réseau local, le client essaie d’abord une adresse IPv4, puis IPv6, puis `public_endpoint` s’il est configuré. Un réseau local strictement IPv4 reste donc utilisable.
- L’annonce locale est signée par la clé du pair. Elle ne contient ni le secret ni l’identifiant de communauté, et elle n’autorise pas à elle seule une nouvelle connexion. Tant que le serveur répond, l’admission reste sa liste fraîche. Une source hors du réseau local est ignorée.
- Le serveur conserve séparément l’endpoint privé signé, l’endpoint public signé lorsqu’il existe, et l’IP source observée (l’IP publique lorsque le serveur est exposé sur Internet). Deux machines derrière le même NAT peuvent donc avoir la même IP publique sans être confondues ; le serveur ne déduit pas leur port P2P public de la connexion HTTP.
- Pour utiliser le fallback public, renseigne `public_endpoint` avec l’adresse et le port réellement redirigés par la box. Sans cette information, le serveur ne peut pas deviner le port public.
- Si le lien direct reste impossible, le chat et le mur passent par le serveur. Le partage de fichiers reste coupé tant que ce lien manque.

### Reconnexion et admission

Le client conserve `known-peers.enc`, un cache local chiffré d’indices d’endpoints. Ce fichier ne constitue jamais une liste d’admission : au démarrage, il ne permet pas à lui seul d’ouvrir une connexion. `known-members.enc` retient pendant 24 heures les pairs déjà observés. Tant que le serveur répond, toute nouvelle session directe, automatique ou manuelle, exige une liste de pairs fraîche et la présence courante du pair. Les indices chiffrés ne sont utilisés que comme repli après cette admission. Si un membre compose juste après avoir rejoint le serveur, le client destinataire relit une fois la liste de cette communauté avant de refuser la connexion. Un pair toujours absent de cette liste fraîche reste refusé.

Pendant une panne du serveur, les sessions P2P déjà établies peuvent continuer. Le client ne les ferme pas simplement parce qu’une actualisation ou une sonde a échoué. Une coupure de quelques secondes n’ouvre pas le mode secours. Le client attend 64 secondes sans réponse du serveur, et il demande aux pairs déjà connectés s’ils joignent encore le serveur. Si un de ces pairs le voit encore, le secours reste fermé. Pendant ces 64 secondes, la dernière liste reste utilisable tant qu’elle a moins de 128 secondes. Ensuite, et pendant au plus 48 heures après la dernière liste réussie, des pairs annuaire élus peuvent encore présenter les membres de cette liste, en commençant par le réseau local. Un pair absent de la dernière liste n’est repris que s’il reste dans la mémoire de 24 heures d’un annuaire connecté. Sans annuaire joignable, seules les sessions déjà ouvertes restent. Après 48 heures, aucune nouvelle session n’est ouverte ; une session encore ouverte peut continuer. Le chat de secours passe par le lien direct. Le mur et la modération attendent le serveur. Si une liste réussie omet une seule fois un pair encore connecté, la session directe reste ouverte. La liste suivante, ou un événement de départ, d’exclusion ou de bannissement, la ferme. Si une session directe se ferme alors que la dernière liste est encore fraîche et que le pair y figure toujours, le client recompose tout de suite, sans attendre le battement suivant. Une seconde fermeture du même lien dans les 8 secondes reprend le délai habituel, pour qu’un pair qui accepte puis referme aussitôt ne soit pas recomposé en boucle. Après un échec de connexion, une nouvelle tentative automatique respecte un délai de backoff de 8 secondes. Un pair dont le numéro de compatibilité diffère, ou dont la poignée de main a montré un autre protocole, n’est pas recomposé tant que ce numéro n’a pas changé ou que le pair n’a pas quitté. Un changement de la seule version affichée ne relance pas la connexion. Les sockets pair-à-pair activent le keepalive TCP : après 8 secondes d’inactivité, une sonde part toutes les 8 secondes, et 4 sondes sans réponse ferment le lien. Redémarrer le client pour appliquer ce comportement.

Après un redémarrage du serveur, la présence tenue en mémoire est vide jusqu’au prochain `POST /v1/presence`. Si une action reçoit `403` et le texte `not a member`, le client renvoie tout de suite la présence de cette communauté, puis rejoue la même action une seule fois. Un bannissement, un silence ou une adresse bloquée ne sont pas rejoués. Tant que le serveur ne répond pas, le client ne renouvelle que la sonde `GET /v1/info`. Il n’envoie plus la présence, la liste des pairs, les index, le mur, les signaux ni le relais, pour ne pas accumuler d’erreurs réseau. Les sessions directes continuent. L’annuaire de pairs ne prend le relais qu’après 64 secondes, si aucun pair connecté ne voit encore le serveur. Dès que la sonde revoit le serveur, chaque client attend un délai stable, tiré de son identifiant et inférieur à 32 secondes, puis reprend la présence et le reste de l’activité serveur. L’annuaire de pairs reste disponible jusqu’à la liste fraîche qui suit ce délai. Redémarrer le client pour appliquer ce comportement.

Le schéma complet, avec les ports du serveur, est dans [Installation du serveur](../administrateurs/INSTALL-SERVER.md#réseau-et-pare-feu).

## Fonctionnalités

- Découverte via serveur centralisé
- Connexions P2P chiffrées + fallback DIAL / relay
- Interface en onglets : Mur, Chat privé, Chat room, Transferts, Paramètres, Documentation. Les panneaux laissent un peu voir le thème. Avec une communauté déjà connue, l’accueil est le Mur. L’onglet Documentation lit les fichiers Markdown du dépôt quand ils sont à côté du programme, et sinon la copie compilée dans le client.
- Le bandeau indique si le serveur répond. S’il répond mais n’annonce pas le même numéro de compatibilité que ce client, le bandeau indique **Connecté au serveur incompatible**. Sans serveur, le mur reste indisponible. Pendant au plus 48 heures, les pairs peuvent encore se retrouver par l’annuaire de secours ; les sessions déjà ouvertes peuvent continuer ensuite. Si l’administrateur a publié des conditions d’utilisation, elles s’affichent une fois avant d’utiliser l’interface, et un bouton à droite du titre permet de les relire.
- Live chat + mur permanent
- Recherche et téléchargement de fichiers
  - Reprise automatique
  - Multi-sources parallèle
  - Score de pairs (préférence aux pairs rapides)
  - Bascule automatique de source
- Assistant bot (si le serveur a un endpoint compatible Ollama, sinon mode basique)
- Modération (modérateur : kick / ban)
- Invitation (bouton → presse-papier)
- Mode relay avec avertissement (fichiers désactivés)

## Configuration

Dans `f2f-config.json` :
- `server_url` : adresse `http` ou `https` avec un hôte. Un hôte local ou privé reste accepté. Une adresse sans schéma, sans hôte, ou avec un identifiant utilisateur, est refusée, y compris à l’import d’une invitation
- `communities` (nom, secret, identifiant figé, et éventuellement le secret précédent pendant la période de grâce)
- `shared_dirs`
- `listen_addr` (écoute pair-à-pair ; le client peut le remplacer par un port des plages publiées par le serveur). Le défaut `0.0.0.0:0` ouvre aussi IPv6 lorsque cette famille est disponible, et l’adresse annoncée sur le réseau local préfère IPv4. Une adresse précise reste limitée à cette adresse. `[::]:0` demande explicitement les deux familles
- `public_endpoint` (facultatif ; `hôte public:port` lorsque la box redirige ce port vers la machine)
- `voice_ice_servers` (facultatif) : serveurs STUN/TURN du navigateur, par exemple `[{"urls":["stun:stun.example.org:3478"]}]`. Les identifiants TURN restent dans ce fichier local et ne sont remis au navigateur que par la route authentifiée `/voice/config`

Le client chiffre les messages de signalement vocal avec une clé dérivée du secret de communauté. Si une session pair directe existe, la signalisation passe par cette session ; sinon elle utilise la file du serveur. Les routes locales `/voice/signals` et `/voice/room` sont réservées à l’interface et exigent son jeton ; le secret de communauté et la clé privée ne sont jamais transmis au navigateur. La page `/voice` implémente les appels PM et le mesh de chatroom, limité à 8 participants, reprend l’apparence choisie dans l’interface, et affiche le chat privé ou le chat de salon déjà chiffré, avec l’avatar de chaque auteur. L’espace principal est réservé au partage de fenêtre et laisse voir le thème ; les commandes, les participants et la discussion sont dans des panneaux latéraux un peu transparents que **Replier** ferme. Appel privé, appel chatroom et participants sont repliés au départ, et le nombre de participants reste visible. **Masquer les panneaux** cache les autres panneaux de la colonne de droite et laisse la discussion visible sur toute la hauteur. La validation de bout en bout avec deux navigateurs réels reste à faire. Lorsque le serveur annonce la transcription, la page garde un enregistrement local pendant l’appel, jusqu’à 7200 secondes ; **Télécharger la transcription** l’envoie ensuite au client local, qui le signe et le transmet au serveur. Le fichier obtenu contient le texte renvoyé.

Les indices de pairs sont stockés séparément dans `known-peers.enc`, chiffrés localement et jamais utilisés comme liste d’admission. La mémoire des pairs observés est dans `known-members.enc` et expire après 24 heures. La dernière liste serveur est dans `directory-epoch.enc`, pour l’annuaire de secours.

## Démarrage automatique

### Linux (systemd user)

`~/.config/systemd/user/f2f-client.service` :

```ini
[Unit]
Description=f2f client

[Service]
ExecStart=%h/bin/f2f-client -daemon
Restart=on-failure

[Install]
WantedBy=default.target
```

```bash
systemctl --user enable --now f2f-client
```

### FreeBSD

```bash
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o f2f-client ./cmd/client
sudo cp f2f-client /usr/local/bin/
# Notifications : pkg install libnotify (optionnel, notify-send)
```

### macOS

Le dossier de configuration est `~/Library/Application Support/f2f/`. Apple Silicon utilise `f2f-client-darwin-arm64`, un Mac Intel `f2f-client-darwin-amd64`. Une compilation locale avec CGO affiche l’icône de la barre de menus. Le binaire publié par les workflows, compilé sans CGO, se lance sans cette icône :

```bash
chmod +x f2f-client-darwin-arm64
./f2f-client-darwin-arm64 -daemon
```

## Windows

Raccourci vers `f2f-client.exe -daemon` dans le dossier Démarrage. L’icône de la zone de notification est le signe f2f et propose **Open UI** pour rouvrir l’interface.

## Mise à jour

Remplacer le binaire et redémarrer.  
Le dossier de configuration (`~/.config/f2f/` sous Linux) est conservé : communautés, partages, identité, murs locaux et thèmes déjà récupérés.
