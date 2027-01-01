# Installation du client f2f

> **Pages liées :** [index de la documentation](../../README.md) · [guide utilisateur](USER-GUIDE.md) · [appels vocaux](VOICE.md) · [installation du serveur](../administrateurs/INSTALL-SERVER.md)

## Compiler et lancer

Go 1.26.0 ou plus récent est requis pour compiler.

```bash
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o f2f-client ./cmd/client
./f2f-client -daemon
```

L’interface est `http://127.0.0.1:1337/`. L’URL avec le jeton est dans `f2f-ui.url`. `-debug` ajoute les durées HTTP et le détail des messages. Hors debug, le journal n’écrit ni le texte des messages ni le nom des fichiers. Il écrit `connected to` ou `disconnected from` selon la sonde `GET /v1/info`.

| Système | Dossier |
| --- | --- |
| Linux | `~/.config/f2f/` |
| macOS | `~/Library/Application Support/f2f/` |
| Windows | `%AppData%\f2f\` |

`F2F_CLIENT_DIR` force un autre dossier. Ce dossier contient la configuration, l’index, les murs locaux et les thèmes déjà récupérés.

Sous Windows, `-daemon` ajoute une icône et **Open UI**. Sous macOS, seule une compilation locale avec CGO affiche l’icône de la barre de menus. Le binaire publié, compilé sans CGO, se lance sans cette icône.

## Réseau

Le navigateur ne parle qu’au client local. Le client parle au serveur. Les fichiers et le chat direct passent ensuite d’un client à l’autre.

| Port | Règle |
| --- | --- |
| `1337/tcp` | Local seulement. Ne pas l’ouvrir ni le rediriger. |
| port du serveur | Sortie vers `443` avec un proxy TLS, ou `8080` sur un réseau fermé. |
| port pair-à-pair | Entrée et sortie TCP. |
| `37888/udp` | Réseau local seulement. Ne pas le rediriger. |

Si l’administrateur a fixé `client_ports`, ouvre ces ports. Sur la box, redirige le port pair-à-pair et fixe `listen_addr`, par exemple `0.0.0.0:40000`. `public_endpoint` indique l’adresse publique réellement redirigée.

Deux clients du même réseau local se joignent en général sans redirection, si le pare-feu accepte le port pair-à-pair et `37888/udp`. L’annonce locale est signée et ne contient ni secret ni identifiant de communauté. Elle n’admet pas une nouvelle connexion à elle seule.

Le client attend jusqu’à 16 secondes `GET /v1/info` et les autres lectures courtes. Au-delà, le serveur est marqué injoignable.

## Reconnexion

Tant que le serveur répond, une nouvelle session directe exige sa liste fraîche. `known-peers.enc` n’est pas une liste d’admission. `known-members.enc` expire après 24 heures.

Une coupure courte n’ouvre pas le secours : le client attend 64 secondes. Ensuite, pendant au plus 48 heures, l’annuaire de pairs peut encore présenter les membres déjà connus. Le mur attend le serveur.

Si une session se ferme alors que la dernière liste est encore fraîche et contient le pair, le client recompose tout de suite. Une seconde fermeture du même lien dans les 8 secondes reprend le délai de 8 secondes. Le keepalive TCP attend 8 secondes, sonde toutes les 8 secondes, et ferme après 4 sondes sans réponse. Un pair incompatible n’est pas recomposé tant que son numéro de compatibilité n’a pas changé ou que le pair n’a pas quitté.

Si une action reçoit `403` `not a member`, le client renvoie la présence et rejoue l’action une fois. Un bannissement ou un silence n’est pas rejoué.

## Configuration

Dans `f2f-config.json` :

- `server_url` : `http` ou `https`, avec un hôte.
- `communities` : nom, secret, identifiant figé.
- `shared_dirs`, `listen_addr`, `public_endpoint`.
- `voice_ice_servers` : serveurs STUN ou TURN facultatifs. Le détail est dans le [guide des appels vocaux](VOICE.md).

## Démarrage automatique

Sous Linux, un service utilisateur peut lancer `f2f-client -daemon` :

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

Sous Windows, un raccourci vers `f2f-client.exe -daemon` dans le dossier Démarrage suffit.

## Mise à jour

Le serveur publie la source et l’adresse. Tu ne les changes pas. Si le canal n’est pas fixé, tu peux le choisir. Sur un serveur en LAN, le client n’utilise une source que lorsque l’administrateur l’a fournie. **Vérifier automatiquement** compare la source au plus toutes les huit heures. **Installer automatiquement** dépend de cette case. Quand la vérification automatique est cochée, changer le canal relance tout de suite la comparaison.

Les canaux `stable` et `unstable` téléchargent un manifeste signé, puis le binaire si l’empreinte correspond. Le canal `dev` avance le dépôt git en avance rapide seulement. Une adresse `http` affiche un avertissement. Si le serveur ne répond pas, le client garde la dernière politique connue pour cette adresse.

Remplacer le binaire et redémarrer conserve le dossier de configuration.
