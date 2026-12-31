# Guide utilisateur f2f

Bienvenue dans f2f. Ce nom signifie friend to friend (d’ami à ami). C’est une application sécurisée et simple pour échanger avec des personnes que tu connais.

> **Pages liées :** [index de la documentation](../../README.md) · [community items](COMMUNITY-ITEMS.md) · [installation du client](INSTALL-CLIENT.md) · [guide administrateur](../administrateurs/ADMIN-GUIDE.md) · [protocole](../architecture/PROTOCOL.md)

## Principes importants

- **Le secret de communauté est la clé de tout.**  
  Quiconque connaît le nom + le secret peut rejoindre la communauté tant que le secret n’a pas été renouvelé. Après un renouvellement, l’invitation porte l’identifiant figé de la communauté.
- Le serveur ne voit jamais le secret, ni le contenu des fichiers, ni le mur en clair.
- Les communautés sont strictement isolées les unes des autres.

## Premiers pas

1. Ouvre l’URL enregistrée dans `f2f-ui.url` (dans le dossier de configuration). Le journal affiche seulement `http://127.0.0.1:1337/`. Le fichier contient le jeton d’accès : ne le partage pas. Après l’ouverture, la page retire ce jeton de la barre d’adresse.
2. N’utilise pas le port P2P pour ouvrir l’interface. Il est distinct du port web et apparaît séparément dans les logs. Si l’administrateur a fixé des plages de ports, le client écoute dans ces plages. Un port déjà enregistré est conservé tant qu’il y appartient. Sur le même réseau local, deux clients se cherchent aussi directement et essaient d’abord l’IPv4. Cette recherche locale ne remplace pas le serveur : tant que le serveur répond, une nouvelle connexion directe demande qu’il reconnaisse le pair.
3. L’interface contient les onglets **Mur**, **Chat privé**, **Chat room**, **Transferts**, **Paramètres** et **Documentation**. Choisis ta langue dans **Paramètres**. Le signe f2f reste à côté du titre avec **Light**, **Dark** et chaque thème envoyé. Les panneaux de l’interface laissent un peu voir le thème. L’apparence choisie s’applique aussi à la page `/voice`.

Le bandeau indique si le serveur répond. S’il répond mais n’annonce pas le même numéro de compatibilité que ce client, le bandeau indique **Connecté au serveur incompatible**. Le survol rappelle la version annoncée lorsqu’elle est connue. Sans serveur, la création de communautés et les publications sur le mur sont indisponibles. Le client ne retente alors que la sonde du serveur, et il reprend le reste de son activité après un court délai étalé quand le serveur revient. Une coupure de quelques secondes n’ouvre pas le mode secours : le client attend 64 secondes, et il demande aux pairs connectés s’ils joignent encore le serveur. Ensuite, pendant au plus 48 heures, les membres déjà connus peuvent encore se retrouver pour le chat direct. Une session déjà ouverte peut continuer après ce délai. Si l’administrateur a configuré des conditions d’utilisation, le client demande de les accepter à la première ouverture, puis après chaque changement du texte.

Sous Windows, `-daemon` place le signe `docs/f2f_alt.png` dans la zone de notification et ajoute **Open UI** à son menu. Sous macOS, une compilation locale avec CGO place ce signe dans la barre de menus. Les binaires macOS publiés par les workflows, ainsi que Linux et FreeBSD, rouvrent l’interface par le fichier `f2f-ui.url`.

L’onglet **Documentation** affiche les guides du projet. Il utilise les fichiers Markdown présents à côté du client ou, à défaut, la copie compilée dans le programme.

Si le client redémarre alors qu’une page de son interface est ouverte, celle-ci recharge automatiquement toute la page pour prendre en compte la nouvelle version de l’interface.

## Appels vocaux

La page **`/voice`** (lien dans la barre supérieure) permet de faire un appel privé ou de rejoindre l’appel d’une chatroom. Elle reprend l’apparence choisie dans **Paramètres**. Si le client redémarre alors que cette page est ouverte, elle se recharge comme le reste de l’interface. Le navigateur demande l’accès au microphone seulement lorsque tu commences ou rejoins un appel. L’espace principal est réservé au partage de fenêtre et laisse voir le thème. Les commandes, les participants et la discussion sont dans des panneaux sur le côté, qui laissent un peu voir le thème ; **Replier** en ferme un, et **Déplier** le rouvre. **Appel privé**, **Appel chatroom** et **Participants à l’appel** sont repliés au départ. Le nombre de participants reste visible sur ce dernier panneau, même replié. **Masquer les panneaux** cache les autres panneaux de la colonne de droite et laisse la discussion visible, sur toute la hauteur de la colonne ; **Afficher les panneaux** les ramène.

- **Appel privé** : choisis un pair, clique sur **Appeler**, puis accepte ou refuse l’appel entrant.
- **Chatroom** : clique sur **Rejoindre l’appel**. Les participants sont reliés en mesh, jusqu’à 8 personnes ; **Quitter l’appel** ferme ta participation.
- **Transcription** : si le serveur la propose, la page enregistre l’appel dans le navigateur, jusqu’à 7200 secondes. Après avoir raccroché ou quitté l’appel, **Télécharger la transcription** envoie cet enregistrement au serveur et enregistre le texte dans un fichier. L’audio de l’appel ne passe pas par le serveur ; seul l’enregistrement que tu choisis d’envoyer lui est remis, ainsi qu’au modèle de transcription.
- **Couper les PM** et **Couper la chatroom** agissent sur deux flux microphone distincts.
- La liste des participants indique qui est dans l’appel, l’état de chaque liaison, et qui parle. Si le navigateur bloque la lecture audio, utilise le lecteur audio affiché.
- Un appel entrant s’affiche en haut de la page, avec **Accepter** et **Refuser**.
- La **Discussion** reprend le chat privé du pair choisi, ou le chat de salon de la communauté. Le chat privé reste fermé tant qu’aucun pair n’est choisi. Les messages suivent le même envoi chiffré que dans l’interface principale, avec l’avatar de chaque auteur.

Les messages de signalement sont chiffrés avec le secret de communauté. Quand une liaison directe existe déjà avec le pair, ils passent par cette liaison ; sinon ils transitent par le serveur, qui ne voit ni le son, ni les descriptions SDP, ni les candidats ICE.

## Créer ou rejoindre une communauté

### Création

1. Onglet **Paramètres**, section **Communautés** → formulaire d’ajout
2. Choisis un **nom** lisible (ex. `famille`, `projet-x`)
3. Choisis un **secret fort** (voir ci-dessous)
4. L’interface vérifie d’abord si l’admin autorise les créations
5. Si oui, le client demande un défi au serveur, puis calcule un proof-of-work de 26 bits. Sur un processeur récent, compte souvent quelques secondes à une vingtaine de secondes ; un tirage malchanceux peut durer autour d’une minute. Le défi expire au bout de 3 minutes et ne sert qu’une fois : le même résultat ne peut pas créer une deuxième communauté.
6. Le client dérive une clé publique de communauté et la transmet au serveur ; le serveur approuve cette clé sans recevoir le secret

Si l’admin a désactivé les créations, un message clair s’affiche.

### Secret fort (obligatoire)

Le client refuse un secret de moins de 24 caractères, ou sans lettre. Le serveur ne reçoit pas le secret et ne le valide pas.

Règles :
- **Minimum 24 caractères** (32+ recommandé pour les passphrases)
- Doit contenir des lettres
- Les **espaces sont acceptés et encouragés** (passphrases)
- Les chiffres sont recommandés (obligatoires, côté client, si la passphrase fait moins de 32 caractères)

**Privilégie les passphrases** : plus faciles à retenir et souvent plus entropiques qu’un mot de passe court complexe.

Exemples **mauvais** : `azerty`, `password123`, `famille2024`

Exemples **bons** (passphrases) :
- `mon chat mange des croquettes bleues en 2026`
- `correct horse battery staple with 42`
- `le soleil brille sur la montagne verte aujourd'hui`

**Conseil** : une phrase longue et unique que toi seul connais est souvent meilleure qu’une chaîne aléatoire difficile à retenir. Partage-la uniquement par un canal sûr.

### Rejoindre une communauté existante

- En important un fichier `.f2finvite` reçu d’un membre. L’import utilise l’adresse du serveur contenue dans le fichier pour créer ou rejoindre la communauté, puis l’installe comme serveur courant. Cette adresse doit être `http` ou `https`, avec un hôte. Un serveur local ou privé reste accepté.
- Pour créer une communauté, saisis seulement le nom et le secret : l’identifiant est dérivé automatiquement. Pour rejoindre une communauté après une rotation, importe l’invitation ; l’identifiant figé est alors utilisé automatiquement, sans saisie supplémentaire.

## Inviter quelqu’un

Dans **Paramètres**, liste des communautés, bouton **Créer une invitation**.  
Cela télécharge un fichier `.f2finvite` (nom, secret masqué, identifiant de communauté, adresse du serveur). Un ancien fichier dont le secret est encore en clair reste importable.

Envoie-le uniquement à des personnes de confiance.  
**Le masquage n’est pas un chiffrement** : traite le fichier comme sensible.

Le secret de communauté est renouvelé tout seul tous les 32 jours, lorsque le modérateur est connecté. L’ancien secret reste accepté jusqu’au renouvellement suivant, pour qu’un membre absent puisse revenir. Un membre trop longtemps absent demande une nouvelle invitation.

Tant que le client est connecté et conserve un secret encore accepté, il récupère automatiquement le nouveau secret à son prochain heartbeart grâce au blob de re-key, sans réinvitation. Le modérateur peut ensuite se déconnecter : le serveur conserve le blob et l’ancienne clé pendant la période de grâce. La mise à jour automatique est journalisée avec les générations, jamais avec le secret ni le blob.

## Langue et apparence

### Langue
- Défaut : **français** (fr_FR)
- Changement dans la section **Langue** de l’interface (Français / English). Le menu applique le choix tout de suite et recharge la page.

### Templates

Fonctionnalité optionnelle. **Light** et **Dark** restent disponibles sans envoyer d’archive.
- Section **Apparence**, distincte de la langue
- Liste déroulante remplie en interrogeant le serveur. **Light** est l’apparence d’origine. **Dark** est un thème sombre fourni pour l’essayer. Les archives envoyées s’ajoutent à cette liste, sous un nom capitalisé. Un même nom n’apparaît qu’une fois : la copie la plus récente. Le menu applique le choix tout de suite et recharge la page.
- Le client conserve une copie des thèmes déjà récupérés ou envoyés. Choisir un de ces thèmes applique cette copie, sans la retélécharger. Si le serveur ne répond pas, ces thèmes restent dans la liste et peuvent encore être choisis. Un thème jamais récupéré n’y figure pas.
- Le serveur annonce la révision des thèmes au démarrage du client, puis lorsqu’un thème est ajouté, modifié ou retiré. Le client compare alors les versions. Tant que cette révision ne change pas, il ne relit pas la liste des thèmes. Si le thème actif a changé, il récupère la feuille de style et recharge la page. Un thème retiré du serveur ramène l’apparence d’origine.
- À côté de la liste, **Historique** apparaît pour un thème envoyé. Au survol, les 25 derniers envois : identifiant, date, puis `add` (premier enregistrement de cet identifiant) ou `update` (nouvel envoi du même identifiant).
- **Signaler**, à côté de cette liste, concerne un thème envoyé. **Light** et **Dark** n’ont pas ce bouton. Le signalement est enregistré sur le serveur. Il ne supprime pas le thème.
- **Supprimer** apparaît seulement si l’administrateur a inscrit ce pair dans `theme_moderators`, et seulement quand ce thème a déjà été signalé. La demande retire le thème pour tout le monde. Créer une communauté ne donne pas ce droit.

Les signalements de thèmes sont aussi dans **Signalements**, sous **Thèmes** :

- La ligne nomme le thème, l’utilisateur qui l’a envoyé, puis la personne qui l’a signalé.
- **Ignorer** laisse le thème et efface ses signalements.
- **Censurer** fait le même retrait que **Supprimer**.
- Le détail est dans le [Guide du modérateur](../moderateurs/MODERATOR-GUIDE.md).

- À côté : formulaire d’**upload d’archive** (`.zip` contenant `index.html` et/ou `style.css`, et éventuellement des images PNG, JPEG ou GIF citées dans le CSS par `url(fichier.png)`). L’archive fait au plus 1024 Ko et huit fichiers. Après un envoi accepté, le nom et le fichier sont effacés.
- Après le rechargement, le CSS du template est injecté dans l’interface et dans la page `/voice`. L’envoi d’une archive garde son bouton.
- Les templates sont **globaux** sur le serveur (non liés à une communauté).
- Le serveur vérifie strictement le contenu.
- Voir `TEMPLATE-GUIDE.md`.

## Partager des fichiers

### Ajouter un dossier partagé

Dans **Paramètres**, parcours les dossiers avec la liste et le bouton **Dossier parent**. Le chemin n’est pas à saisir.

- Le choix d’une communauté est facultatif : sans choix, le dossier est partagé dans toutes tes communautés ; avec un choix, il n’est visible que dans celle-ci. Une recherche ou un téléchargement demandé par un autre membre ne montre et n’envoie que les fichiers visibles dans la communauté de ce lien.
- Les dossiers système, la racine du disque et les raccourcis qui sortent du dossier courant sont refusés. Un disque amovible peut être partagé depuis son point de montage dans `/run/media`.
- Partager tout le dossier personnel demande confirmation. Les fichiers cachés ne sont pas indexés. Le dossier de configuration (clé et secrets) est toujours exclu.
- Un fichier ou un dossier dont le nom contient, comme mot, `secret`, `credential`, `token`, `password` ou `passwd` (avec un `s` de pluriel) n’est pas indexé. Le chemin est examiné de la même façon. Un mot plus long reste visible : `secretary` et `tokenizer` ne sont pas concernés.
- **Ne plus partager** retire le dossier de l’index et des résultats proposés aux autres membres.

### Indexer et rechercher

Le client conserve l’index local dans `f2f-index.json`, à côté de la configuration. Toutes les seize minutes, il compare les noms, les tailles et les dates des fichiers déjà indexés, sans les relire. Un nom déjà publié depuis un dossier précédent, et dont la copie suivante n’a pas sa propre ligne, est relu seulement pour vérifier que l’empreinte est toujours la même. Une indexation incrémentale ne part que si quelque chose a changé, et jamais pendant qu’une autre indexation est déjà en cours. Un téléchargement terminé dans le dossier de téléchargements partagé lance aussi cette passe. **Pause** suspend le parcours ; **Reprendre** le relance. Le choix est conservé après redémarrage. Une erreur de parcours ou de validation ne remplace pas l’index précédent par un résultat partiel. Une pause pendant une passe conserve aussi cet index, le marque comme incomplet et bloque sa publication jusqu’à une passe réussie. Si deux dossiers partagés contiennent le même chemin relatif, le nom reste utile pour la recherche, et l’empreinte décide : une copie identique n’est publiée qu’une fois, et deux contenus différents restent deux fichiers proposés. Le téléchargement demande alors cette empreinte. Les liens symboliques sont exclus. Un fichier ayant plusieurs liens physiques est écarté, et le reste du dossier est indexé. L’indexation laisse un cœur libre, deux à partir de 8 processeurs, et ralentit si la machine est déjà chargée. Le bandeau indique le nombre de fichiers lus. Si la racine configurée est remplacée pendant une passe, celle-ci échoue et l’index précédent est conservé. Au démarrage, un cache encore lisible est réutilisé : seuls les fichiers nouveaux ou modifiés sont relus.

Le bouton **Réindexer complètement** de la section **Répertoires partagés** demande une confirmation, puis relit et hache tous les fichiers au lieu de comparer leurs métadonnées. À la réussite de la passe, il force le renvoi des index chiffrés, même si les noms sont inchangés. La demande est asynchrone et le bouton est désactivé pendant son exécution ; une deuxième demande est refusée. Sans répertoire partagé, ou si l’indexation est en pause, la demande est refusée. Si la passe est interrompue ou en erreur, l’index précédent reste en place et n’est pas publié.

L’index part une fois à chaque démarrage du client, même si les noms publiés sont déjà connus : le serveur peut avoir perdu sa copie. Un ajout de dossier ou l’arrêt d’un partage le renvoie seulement quand ces noms ont changé. Le serveur peut aussi le redemander pendant que le client reste ouvert : dans les 8 dernières heures avant l’échéance de la copie (128 h par défaut), au plus un envoi toutes les 8 minutes, et si ce client n’a encore rien déposé, une fois après environ 2 heures puis au plus une fois toutes les 8 heures. Ces demandes sont étalées pour ne pas partir toutes en même temps, et elles se taisent quand la mémoire des index est pleine. Si le serveur a encore la copie au démarrage et que l’index local est celui du dernier envoi accepté, le gros envoi est sauté. Un index plus récent part quand même : la copie du serveur peut dater d’avant ce changement. Le mur et les signaux ne sont relus que lorsqu’ils ont changé. Un blob identique ne fait que renouveler la date côté serveur. Il est chiffré : le serveur ne voit pas les noms de fichiers ni la requête de recherche.

Les résultats distinguent trois listes : les fichiers de cet ordinateur, ceux proposés tout de suite par les membres connectés, et ceux vus récemment dans les index déposés sur le serveur. Chaque liste suit le nom du fichier, sans tenir compte de la casse, puis la taille. Les fichiers de cet ordinateur départagent ensuite par le chemin. Les deux autres listes départagent par l’identifiant de communauté, puis l’empreinte, puis l’identifiant du pair. Cet ordre ne change pas d’une recherche à l’autre. Le texte cherché n’est pas envoyé au serveur : le client télécharge ces index chiffrés et les lit chez lui. Un fichier de la troisième liste propose un téléchargement si le membre qui l’a publié est en ligne. **Mettre en file** l’ajoute aux réceptions même s’il est absent : le transfert attend une place libre et que ce membre soit de nouveau joignable en direct. **Tout mettre en file** fait de même pour toute la liste. Un membre seulement joignable par le relais ne peut pas envoyer le fichier. Les résultats identiques proposés en direct sont regroupés par empreinte et indiquent le nombre de sources ayant répondu. Deux fichiers de même nom et d’empreintes différentes restent deux résultats. Le client peut répartir un téléchargement entre huit sources directes au plus ; ce nombre ne garantit pas qu’elles resteront disponibles.

Une recherche demande au moins deux caractères. Le menu de filtre permet de limiter les résultats aux images, fichiers audio, vidéos, documents ou archives. Un fichier `.iso` n’entre dans aucun de ces types : il apparaît seulement quand le filtre est vide. Les noms qui contiennent `secret`, `credential`, `token`, `password` ou `passwd` (pluriel compris) n’apparaissent pas, y compris lorsqu’un autre membre les propose encore.

### Recevoir et suivre les transferts

La section **Téléchargements** choisit le dossier de destination, proposé par défaut sous `Downloads/f2f`. Le dossier personnel entier et le dossier de configuration ne peuvent pas servir de destination. **Utiliser ce dossier** est le seul bouton d’enregistrement de la section : il est placé au-dessus des réglages qui s’appliquent tout seuls. **Partager ce dossier** est décoché par défaut ; si tu l’actives, les fichiers reçus seront proposés dans toutes tes communautés après leur indexation. Un téléchargement terminé dans ce dossier partagé lance alors une mise à jour de l’index, sans attendre la vérification périodique. La même section fixe combien de transferts partent en même temps : 4 téléchargements et 2 envois par défaut, entre 1 et 32. Au-delà, les fichiers attendent. Baisser la limite n’arrête pas un transfert déjà commencé. Le débit montant des envois est illimité par défaut : **0** et **-1** gardent cette absence de limite. Une limite se règle en Mo/s, au moins 1 et au plus 1024, et elle est partagée par tous les envois en cours. Elle ralentit les octets encore à envoyer. Le partage, le nombre de transferts et le débit sont enregistrés quand le champ est quitté ou quand les flèches changent la valeur. Pendant la saisie, le rafraîchissement de la page laisse le chiffre en cours.

L’onglet **Transferts** sépare les réceptions et les envois. Chaque liste suit l’heure de début, puis le nom du fichier, puis l’identifiant du pair, et cet ordre ne change pas au rafraîchissement. Une réception en cours ou en attente peut être mise en pause ou supprimée. La pause libère la place : les fichiers suivants continuent, et le fichier en pause ne reprend que si tu le demandes. Clique sur le nom d’un téléchargement terminé pour ouvrir son dossier. Un téléchargement interrompu revient en file quand le membre est de nouveau relié. Plusieurs sources directes restent possibles, dans la limite des téléchargements simultanés. Un fichier reçu depuis plusieurs sources occupe une seule ligne : la progression et le débit sont ceux du fichier entier, et Pause, Reprendre ou Supprimer s’appliquent à toutes ses sources. Les parties temporaires sont écrites sans suivre les liens, et le renommage final ne remplace pas un fichier existant. Si ce nom est déjà pris, le fichier reçu est enregistré à côté, avec un court suffixe tiré de son empreinte. Avant cette publication, le client recalcule l’empreinte SHA-256 du fichier reçu. Une empreinte vide ou différente refuse le fichier. Avec plusieurs sources, le fichier n’est finalisé que lorsque toutes les plages sont présentes ; un EOF prématuré marque la source en erreur et supprimer une source annule le groupe logique.

### État du réseau

Les commandes du bot `/peers`, `/status` et `/diag` affichent les pairs en ligne, l’état du serveur et les connexions directes ou relayées. `/info api` affiche les endpoints principaux du protocole. Les commandes `/info` qui exposent des informations système sont réservées au modérateur. Voir le [Guide du modérateur](../moderateurs/MODERATOR-GUIDE.md).

## Chat et mur

### Pseudonyme et participants

Dans **Paramètres > Avatar**, tu peux choisir un pseudonyme de 16 caractères au plus. Il est assaini, signé et partagé avec les autres membres ; un champ vide affiche ton identifiant court. Le mur garde ce nom dans le message chiffré : les autres le voient même si tu n'es plus en ligne. Une image de profil JPEG ou PNG est réduite (96 pixels, 32 Ko au plus) puis envoyée aux membres connectés, en direct ou par le relais chiffré. Tant qu'ils ne l'ont pas reçue, ils voient des initiales. Un clic sur un participant ouvre son chat privé.

Dans **Paramètres > Avatar**, des portraits fournis avec le client sont proposés par thèmes, avant le formulaire d’ajout. Un clic en choisit un. Le survol montre l’image à sa taille réelle. Tu peux toujours ajouter la tienne en JPEG ou PNG. Les avatars des auteurs sont aussi affichés dans les sondages et la boîte à idées, comme sur le Wall. Pour éviter les rafales, un changement d’avatar n’est transmis aux pairs qu’après **30 secondes sans nouveau changement** ; le dernier avatar est alors envoyé.

Le champ **Description** dans **Paramètres > Avatar** accepte deux lignes et 32 caractères au total, saut de ligne compris. Il est assaini, enregistré localement et inclus dans le profil partagé avec les autres membres, puis affiché dans leurs cartes de participant. Les anciens profils sans ce champ conservent leur description existante lors d’une mise à jour. À la réception, chaque client contrôle aussi ces textes : s’ils ne respectent pas ces limites, l’affichage est assaini et tronqué et la pastille **Potentiellement hostile** apparaît, sans empêcher les autres informations du profil d’être utilisées.

### Chat room

Le salon échange des messages entre les membres de la communauté. Les clients se connectent automatiquement lorsque les pairs sont présents. Les participants apparaissent à gauche et les messages à droite. Dans chaque groupe, connectés puis pairs connus, ils sont rangés par identifiant de pair, pas par pseudonyme, pour qu’un changement de nom ou un rafraîchissement ne déplace pas la ligne. Le cadre occupe la hauteur disponible sous le titre et les onglets ; la colonne des messages défile indépendamment. L’arrivée, le départ et le changement de pseudonyme actualisent la liste. Chaque client annonce sa version et un numéro de compatibilité. Si ce numéro diffère, ou s’il manque alors que le serveur le publie, une pastille **incompatible** apparaît sur la ligne du pair dans le chat privé et dans le salon. Le survol explique que la connexion directe est impossible et rappelle la version annoncée. Le bouton **Se connecter** n’est alors pas affiché, et le client ne retente pas la connexion directe vers ce pair. Un serveur plus ancien qui ne publie pas ces champs laisse le bouton en place. Si la poignée de main montre ensuite un autre protocole, le client arrête aussi ces tentatives jusqu’à ce que le pair annonce un autre numéro de compatibilité, ou jusqu’à ce qu’il quitte.

### Chat privé et assistant

Le chat privé permet d’échanger avec un membre ou avec le bot. Son cadre occupe la hauteur disponible sous le titre et les onglets ; la colonne des messages défile indépendamment. Si le serveur utilise un endpoint compatible Ollama, local ou distant, le badge **LLM** indique si le modèle est prêt. Une question libre reçoit une réponse générale ; pour les questions sur f2f, l’assistant s’appuie sur les guides compilés dans le serveur. La réponse apparaît progressivement et le champ de saisie reste désactivé jusqu’à la fin. Il n’invente pas les commandes absentes de ces guides.

Si l’administrateur a défini un `ollama_expert_model`, le switch placé dans la case du bot à côté du badge LLM bascule entre les profils **Standard** et **Expert**. Le libellé à côté du switch indique le profil actif, qui s’applique aux questions libres suivantes dans ce chat. Le modèle expert ne sert qu’à ces questions ; les commandes et la modération utilisent le modèle standard. Le premier appel expert peut durer plusieurs minutes. Le modèle décisionnel indiqué dans la configuration est réservé à un usage futur et n’est pas chargé.

`/help` affiche les commandes dans la langue de l’interface, sous forme de tableau Markdown. Une saisie commençant par `/` propose les commandes ; Entrée ou Tab complète la suggestion sélectionnée. `/info api` affiche les endpoints principaux du protocole. `/peers` présente les pairs en ligne dans un tableau Markdown. `/clear` vide la conversation locale avec le bot et son contexte récent côté serveur. Les autres chats et le mur ne sont pas concernés. Si la conversation ne tient plus dans le contexte du modèle, l’assistant envoie moins d’historique ou un passage plus court, et le dit dans le chat.

Les réponses `/status`, `/diag` et les lectures `/info` sont présentées sous forme de tableaux Markdown. `/info temp` liste les capteurs de température exposés par le noyau — processeur, cartes graphiques et autres capteurs — lorsqu'ils sont disponibles.

Tout membre peut utiliser `/mute <cible>` et `/unmute <cible>` pour couper ou rétablir un pair sur son propre client. La cible peut être un préfixe d’au moins huit caractères de l’identifiant, ou son pseudonyme exact s’il est unique dans la communauté ouverte. Les commandes `/silence`, `/kick`, `/ban`, `/unban` et `/abdicate` sont réservées au modérateur et s’appliquent à cette communauté. Voir le [Guide du modérateur](../moderateurs/MODERATOR-GUIDE.md).

### Remise des messages et historique

En cas de coupure, le client retente la remise d’un message pendant **une heure au maximum**, toutes les 15 secondes, en direct puis par le relais chiffré. Une pastille à côté de l’auteur reprend les couleurs du mur. Le libellé apparaît au survol.

Dans le salon, les destinataires sont les membres présents au moment de l’envoi. Quelqu’un d’absent à cet instant n’est pas dans la liste et ne reçoit pas le message plus tard. La pastille reste ambre tant qu’il manque au moins un accusé de cette liste. Elle passe au vert quand chacun de ces membres a accusé réception. S’il en manque encore au bout d’une heure, elle passe au rouge, même si les autres ont déjà reçu le message. À deux clients, la liste ne contient que l’autre personne. Seul dans le salon, il n’y a pas de pastille : le message reste local. Le chat privé suit la même règle avec un seul destinataire. Les identifiants et accusés de réception évitent les doublons.

Dans **Paramètres**, **Conserver les messages en attente sur disque (chiffrés)** permet de retrouver cette file après l’arrêt du client. La case s’enregistre dès qu’elle change. L’option est désactivée par défaut et ne conserve que les messages en attente. Le chiffrement utilise la clé d’identité locale ; une copie du dossier de configuration contient aussi cette clé. L’historique complet des conversations n’est pas restauré après un redémarrage.

### Rédiger un message

Entrée ajoute une ligne, comme dans les formulaires des sondages et des idées ; utilise le bouton **Envoyer** pour publier le message. La barre d’outils permet de mettre en forme le texte et d’en afficher un aperçu. Gras, italique, souligné, barré, code, citations, listes, liens HTTPS, spoilers et tableaux sont pris en charge. Le bouton **Copier** copie le texte ; les blocs de code ont aussi **Copier le code**.

Le bouton **☺** insère un emoji. Les codes `:nom:` et les raccourcis `:)`, `:(`, `:D`, `;)` et `<3` sont également reconnus.

**Ajouter une image** accepte les images JPEG et PNG. Le client les redimensionne (1 280 pixels au plus sur le grand côté, 200 Ko au plus) avant l’envoi. Les GIF et SVG sont refusés ; le bot ne reçoit pas les images.

Le texte saisi n’est pas conservé par le navigateur. Les messages du salon et les chats privés ne constituent pas un historique partagé.

### Mur

Le mur est chiffré sur le serveur et conservé localement dans `walls/`. Chaque publication est ajoutée au fil ; l’auteur ou le modérateur peut retirer un enregistrement. Le mur d’une communauté n’affiche que les publications de cette communauté. Le mur survit au redémarrage du serveur et du client.

Les zones **Publier sur le mur**, **Publier un nouveau sondage** et **Publier une nouvelle idée** sont repliées par défaut. Les formulaires ne sont pas retardés par le planificateur de requêtes de fond, et le bouton de validation est désactivé jusqu’à la réponse du serveur ou la mise à jour de l’affichage. Pour le mur, la revue LLM éventuelle reste une étape distincte avec son indicateur d’attente. Un rafraîchissement de l’interface conserve la communauté qui était active.

Le client affiche les cinq publications les plus récentes, de la plus récente à la plus ancienne. **Charger les messages plus anciens** ajoute cinq publications à la suite. Une pastille indique l’état de synchronisation avec le serveur : à jour, en cours, en échec ou pas encore vérifié.

#### Signaler une publication

- **Signaler** apparaît sur les publications des autres membres.
- **Supprimer** est disponible à l’auteur et au modérateur.
- Si le formulaire de publication est absent, le modérateur seul peut publier. Les autres membres peuvent toujours réagir.

Le modérateur a aussi **Signalements**, à gauche de **Conditions**. Ce bouton reste dans le groupe des boutons de l’utilisateur. Les boutons d’administration du serveur forment l’autre groupe, à gauche. **Conditions** reste le plus à droite.

Dans **Signalements** :

- La croix en haut ferme la fenêtre. La liste défile en dessous.
- Le mur, les sondages, les idées et les thèmes sont séparés.
- Une ligne repliée nomme la publication, le sondage ou l'idée, puis la personne qui l'a signalée et la date. Pour un thème, elle nomme l'utilisateur qui l'a envoyé.
- L'ouvrir montre cette personne, puis le message, le contenu du sondage ou de l'idée, ou le nom du thème avec l'aperçu préparé par le serveur. Une idée anonyme ne révèle pas son auteur.
- Les huit plus récents de chaque catégorie sont affichés. Un bouton révèle les plus anciens, huit par huit.
- **Ignorer** retire le signalement et laisse le message, le sondage ou l'idée. Un nouveau signalement réaffiche un élément ignoré.
- **Censurer** retire un message ou un thème pour tout le monde, après confirmation.

Le détail est dans le [Guide du modérateur](../moderateurs/MODERATOR-GUIDE.md).

Quand le badge **LLM** est vert, une publication est évaluée selon la règle de la communauté. **Avertir** publie avec un avis ; **Censurer** refuse le message ; **Bannir** refuse le message et retire à son auteur le droit de publier sur le mur jusqu’à ce que le modérateur le rétablisse. Le membre reste dans la communauté ; `/ban` est une exclusion distincte. Si la vérification échoue, la publication n’est pas envoyée. Voir le [Guide du modérateur](../moderateurs/MODERATOR-GUIDE.md).

### Filtre de mots

Le salon, les chats privés et la conversation avec le bot appliquent le filtre correspondant à la langue de l’interface (`filters/badwords-fr` ou `filters/badwords-en`). Les mots ou expressions de la liste sont masqués à l’envoi et à la réception. Le serveur active le filtre par défaut ; l’administrateur ou le modérateur de la communauté peut le désactiver. Le mur n’utilise pas ce filtre.

## Quitter une communauté

Dans **Paramètres**, chaque communauté a un bouton **Quitter**. Le client prévient le serveur, retire les dossiers partagés limités à cette communauté, et oublie le mur local. Un dossier partagé avec toutes les communautés reste en place. Tant que le serveur ne confirme pas, la communauté reste dans la liste : tu peux réessayer. Si ce serveur répond que la communauté n’existe pas, le client l’oublie quand même : un changement de serveur ne transporte pas les communautés, et la présence ne les crée pas. Si tu es le modérateur, la confirmation et la reprise du rôle sont décrites dans le [Guide du modérateur](../moderateurs/MODERATOR-GUIDE.md).

## Backup distribué (expérimental)

La zone correspondante dans **Paramètres** est inactive. Aucun quota ni fichier n’est transmis ; la réplication n’est pas encore implémentée.

## Mise à jour

Dans **Paramètres**, **Mise à jour** montre la source et l’adresse fixées par l’administrateur du serveur. Tu ne peux pas les changer. La source est **Forge** ou **Personnalisée**. Les canaux sont `stable`, `unstable` et, seulement pour une forge, `dev`. Si l’administrateur n’a pas défini le canal, tu peux le choisir. S’il l’a défini, le canal reste verrouillé.

Si le serveur est sur Internet et que l’administrateur n’a rien paramétré, le client utilise la source publique GitHub. Le canal par défaut est `stable` tant que tu n’en as pas choisi un autre. Si le serveur est en LAN, le client n’utilise une source que lorsque l’administrateur l’a fournie. Le réseau local du client ne change pas ce choix.

La case **Vérifier automatiquement**, décochée par défaut, compare cette source au plus toutes les huit heures. **Installer automatiquement** n’est disponible que si la vérification automatique est cochée. Si l’administrateur a fixé une case, elle reste verrouillée. Quand la vérification automatique est cochée, changer le canal dans la liste relance tout de suite la comparaison.

Le canal `dev` avance le dépôt git en avance rapide seulement. Un dossier modifié ou un historique divergent reste en place. Les canaux `unstable` et `stable` téléchargent un manifeste signé, puis le binaire de ta plateforme si l’empreinte correspond. Le manifeste porte un numéro `seq`. Un manifeste plus ancien que le dernier accepté pour ce canal est refusé. GitHub peut rediriger ce téléchargement vers une adresse signée. Une redirection de forge vers une adresse locale, privée ou link-local est refusée. Le client en cours n’est pas arrêté. Une copie `.prev` est gardée quand le remplacement est possible. Ensuite, redémarre le client.

Une adresse en `http` affiche un avertissement. La signature et l’empreinte restent vérifiées. Si le serveur ne répond pas, le client garde la dernière politique connue pour cette adresse. Un changement de serveur oublie cette politique.

## Mode fallback

Si la connexion directe échoue, le client bascule en mode relay :
- Chat, messages privés et mur continuent de fonctionner via le serveur ; leur contenu reste chiffré avec le secret de communauté
- Le partage de fichiers est désactivé
- Un avertissement s’affiche dans l’interface

## Notifications

- **Linux** : `notify-send` s’il est disponible
- **Windows 10/11** : toasts natifs via PowerShell
- Déclencheurs : téléchargement terminé, message privé
- Silencieuses en cas d’échec (outil manquant ou bloqué)

## Bonnes pratiques

- Utilise un secret unique par communauté
- Ne partage jamais le secret sur un canal public
- Vérifie de temps en temps la liste des pairs
- Pour quitter, utilise **Quitter** dans Paramètres
- Le rôle de modérateur est décrit dans le [Guide du modérateur](../moderateurs/MODERATOR-GUIDE.md)
- Garde le client en mode daemon pour rester joignable

## En cas de problème

- Vérifie que le serveur est joignable (section Serveur dans l’UI)
- Regarde les logs du client. Au démarrage, la configuration effective y forme un bloc entre deux rangées de `=`, chaque ligne commençant par `[config]`. Le secret de communauté n’y est pas écrit.
- En mode relay, les fichiers ne passent pas : attends une connexion directe
