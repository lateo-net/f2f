# Appels vocaux

La page **`/voice`** sert aux appels privés et à l’appel de chatroom. Ce guide décrit l’usage et ce que chaque partie voit pendant un appel.

> **Pages liées :** [index de la documentation](../../README.md) · [guide utilisateur](USER-GUIDE.md) · [installation du client](INSTALL-CLIENT.md) · [protocole](../architecture/PROTOCOL.md) · [bot](../administrateurs/BOT.md)

## Ouvrir la page

Le lien **Vocal** est dans la barre supérieure de l’interface. La page reprend l’apparence choisie dans **Paramètres**. Si le client redémarre alors que cette page est ouverte, elle se recharge comme le reste de l’interface.

Le navigateur demande l’accès au microphone seulement lorsque tu commences ou rejoins un appel. L’espace principal est réservé au partage de fenêtre et laisse voir le thème. La notice de cet espace, comme les panneaux sur le côté, laisse un peu voir le thème. Les commandes, les participants et la discussion sont dans ces panneaux. **Replier** en ferme un, et **Déplier** le rouvre. **Appel privé**, **Appel chatroom** et **Participants à l’appel** sont repliés au départ. Le nombre de participants reste visible sur ce dernier panneau, même replié. **Masquer les panneaux** cache les autres panneaux de la colonne de droite et laisse la discussion visible, sur toute la hauteur de la colonne. **Afficher les panneaux** les ramène.

## Appel privé et chatroom

- **Appel privé** : choisis un pair, clique sur **Appeler**, puis accepte ou refuse l’appel entrant. Un appel entrant s’affiche en haut de la page, avec **Accepter** et **Refuser**.
- **Chatroom** : clique sur **Rejoindre l’appel**. Les participants sont reliés en mesh, jusqu’à 8 personnes. **Quitter l’appel** ferme ta participation.
- **Couper les PM** et **Couper la chatroom** agissent sur deux flux microphone distincts.
- La liste des participants indique qui est dans l’appel, l’état de chaque liaison, et qui parle. Si le navigateur bloque la lecture audio, utilise le lecteur audio affiché.
- La **Discussion** reprend le chat privé du pair choisi, ou le chat de salon de la communauté. Le chat privé reste fermé tant qu’aucun pair n’est choisi. Les messages suivent le même envoi chiffré que dans l’interface principale, avec l’avatar de chaque auteur.

L’indicateur de parole est calculé dans ton navigateur, à partir de l’audio reçu. La page n’envoie pas de message pour dire qui parle.

## Transcription

La transcription est désactivée tant que l’administrateur n’a pas choisi un modèle audio, ou tant que `allow_transcribe` vaut `false`. `GET /v1/info` indique seulement si elle est proposée.

Quand elle est proposée, la page affiche la case **Enregistrer cet appel pour une transcription**. Tant que la case est décochée, aucun enregistrement n’est gardé. Dès que tu la coches, le client demande au serveur de charger le modèle audio. L’enregistrement commence alors si un appel est actif, et dure au plus 7200 secondes. Quand l’appel se termine, le client le signale au serveur. Le modèle audio reste chargé 8 minutes, le temps de demander la transcription, puis il est déchargé. Si la fin d’appel n’est pas signalée, ce déchargement a lieu au bout de 2 heures. Il mélange ton microphone et l’audio des autres participants. Il reste dans le navigateur. Rien n’est envoyé tant que tu ne cliques pas sur **Télécharger la transcription**, après avoir raccroché ou quitté l’appel. Les autres participants ne reçoivent pas d’avis de cet enregistrement.

Le fichier envoyé est un WAV d’au plus 256 Mio et 7200 secondes. Le client local le signe, puis le transmet au serveur. Le serveur le remet au service de transcription et te renvoie le texte, que la page enregistre dans un fichier. Le serveur ne conserve ni l’enregistrement ni le texte. Son journal note l’identifiant du membre, la communauté et la taille de l’envoi.

Cet envoi rend l’enregistrement lisible par le serveur et par le service de transcription. Il ne change pas le trajet de l’audio pendant l’appel. L’envoi suit l’adresse du serveur : une adresse `http` laisse le WAV lisible sur le chemin réseau. Un membre peut lancer une transcription à la fois, et au plus une toutes les 64 secondes. Le serveur en traite au plus deux en même temps.

## Audio de l’appel

L’audio circule entre les navigateurs, en WebRTC, chiffré par DTLS-SRTP. Le serveur f2f ne relaie pas le son.

Les descriptions SDP et les candidats ICE contiennent des adresses IP. Le serveur ne les lit pas : ils voyagent dans la signalisation chiffrée. Le pair distant les reçoit, parce que WebRTC en a besoin pour ouvrir la liaison.

Le client n’ajoute aucun serveur STUN public par défaut. Les serveurs STUN ou TURN viennent seulement de `voice_ice_servers` dans la configuration locale. Un serveur STUN ou TURN configuré voit l’adresse du client. Sans chemin direct entre les navigateurs, et sans TURN, l’appel échoue : le serveur f2f ne prend pas le relais du média.

## Signalisation

Les messages qui ouvrent, acceptent ou ferment un appel sont chiffrés en AES-256-GCM. La clé est dérivée localement, par HKDF, à partir du secret de communauté et de l’identifiant de communauté. Elle est distincte des clés du relais et de la session pair.

Les données authentifiées associées sont `community_id|from|to|scope|call_id`. Elles lient le message chiffré à la communauté, à l’émetteur, au destinataire, au type d’appel et à l’identifiant d’appel. Le client vérifie aussi que les champs internes correspondent à cette enveloppe avant de remettre le message au navigateur. Un message est accepté s’il a au plus 300 secondes, et au plus 60 secondes d’avance sur l’horloge locale.

Chaque sens d’un appel garde une fenêtre de 128 numéros de séquence. Un doublon, un numéro trop ancien ou un numéro trop en avance est refusé. Cet état reste en mémoire : un redémarrage du client l’efface, dans la fenêtre de fraîcheur.

La clé de signalisation est celle de la communauté. Tout membre qui obtient un de ces messages chiffrés peut le déchiffrer. La remise reste limitée à la boîte du destinataire.

L’identifiant d’un appel privé est tiré au hasard. L’identifiant de l’appel de chatroom est dérivé de l’identifiant de communauté : il est le même pour tous les membres de cette communauté.

## Ce que le serveur voit

Quand la signalisation passe par le serveur, celui-ci voit les métadonnées de routage : la communauté, l’émetteur, le destinataire, l’identifiant d’appel, et s’il s’agit d’un appel privé ou de la chatroom. Il conserve au plus 64 messages par destinataire, sans les déchiffrer. Le corps d’un envoi est limité à 256 Kio.

Lorsqu’une session pair directe est déjà ouverte pour la même communauté, le client envoie la même charge chiffrée dans une trame `VOICE`. Cette trame est encore chiffrée par la session pair, et elle ne passe jamais par le relais. Sans session directe, le client utilise la file du serveur.

Le roster de la chatroom dépend de `voice_room_metadata` :

| Mode | Ce que le serveur conserve |
| --- | --- |
| `client` | Rien. Les routes de roster sont fermées. Les participants se découvrent par la liste des pairs et les messages `join`. |
| `hybrid` | Un roster indicatif. Tout membre admis peut lire qui est dans l’appel. |
| `server` | Un roster traité comme autoritatif. Tout membre admis peut lire qui est dans l’appel. |

Le défaut est `hybrid`. Un salon compte au plus 8 membres.

## Interface locale

La page `/voice` et les routes locales `/voice/config`, `/voice/signals`, `/voice/room`, `/voice/transcribe-load`, `/voice/transcribe-release` et `/voice/transcribe` exigent le jeton de l’interface. Le HTML de la page ne contient ni le secret de communauté, ni la clé privée, ni les identifiants TURN. Ces identifiants restent dans la configuration locale et ne sont remis au navigateur que par `/voice/config`.

## Modération et limites

Un membre banni ou réduit au silence ne peut ni déposer un signal vocal, ni rejoindre le roster. Un kick ou un ban retire ce pair de la file vocale et du roster côté serveur. Le code vocal du client ne ferme pas une liaison WebRTC déjà établie.

Les écritures de signalisation sont limitées à 4 par seconde et par adresse, avec une rafale de 48, et à 8 par seconde et par membre dans une communauté, avec une rafale de 64. Les lectures sont limitées à 4 par seconde, avec une rafale de 32. Un rejeu de la lecture de file répond 401 et ne vide pas les messages arrivés ensuite.

## Limites encore ouvertes

La validation d’un appel entre deux navigateurs réels, et celle de la transcription dans le navigateur, restent à faire. Ce guide décrit le code et le protocole.
