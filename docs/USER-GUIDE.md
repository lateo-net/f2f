# Guide utilisateur f2f

Bienvenue dans f2f. Ce nom signifie friend to friend (d’ami à ami). C’est une application sécurisée et simple pour échanger avec des personnes que tu connais.

## Principes importants

- **Le secret de communauté est la clé de tout.**  
  Quiconque connaît le nom + le secret peut rejoindre la communauté.
- Le serveur ne voit jamais le secret, ni le contenu des fichiers, ni le mur en clair.
- Les communautés sont strictement isolées les unes des autres.

## Premiers pas

1. Ouvre l’interface : `http://127.0.0.1:1337/?token=...`  
   L’URL complète est :
   - Affichée dans les logs
   - Écrite dans **`f2f-ui.url`**, dans le dossier de configuration du compte (`~/.config/f2f/` sous Linux)
   - Ouverte automatiquement dans le navigateur au premier lancement
   - Sous Windows et macOS, avec `-daemon`, rouverte par **Open UI** dans le menu de l’icône de la zone de notification. Sous Linux et FreeBSD, ce mode ne montre pas d’icône.
2. **Important** : n’utilise **pas** le port P2P (affiché séparément dans les logs).  
   Une requête HTTP sur ce port produit l’erreur « handshake failed / parse hello ».
3. L’interface est découpée en onglets : **Mur**, **Chat privé**, **Chat room**, **Transferts**, **Paramètres**, **Documentation**. S’il n’y a pas d’ancre dans l’adresse, l’accueil est le **Mur** dès qu’une communauté est connue, et **Paramètres** sinon. Une ancre (`#settings`, `#wall`, `#docs`, …) rouvre l’onglet choisi. **Documentation** affiche les guides Markdown (introductions, licence et dossier `docs/`, tableaux et filets compris). Quand le client est lancé depuis le projet, ou installé à côté de ces fichiers, il lit ceux du disque. Sinon il affiche la copie compilée dans le programme. Le serveur n’est pas interrogé pour ça. Le menu reprend le titre de chaque guide, sans répéter le nom du projet, classe ces titres par ordre alphabétique, et distingue les trois présentations. À l’ouverture, la page affichée est `README.md` (Présentation) lorsqu’elle est présente. Un lien vers un autre guide du dépôt, ou vers la licence (`LICENSE`), l’ouvre dans le même onglet.
4. Le titre **f2f** reste au-dessus. Le serveur publie des conditions d’utilisation courtes (l’administrateur peut les remplacer, ou les retirer). Un bouton à droite de ce titre les affiche. La première fois, et après chaque changement du texte, une fenêtre bloque l’interface jusqu’à l’acceptation. Sans conditions, ce bouton n’apparaît pas. En dessous, une ligne réunit le bandeau de connexion, le bandeau d’indexation quand un parcours est en cours, et, sur le mur et les chats, la liste des communautés. Quand la fenêtre est assez large, ces blocs se partagent la ligne à parts égales, et ils gardent la même hauteur que la liste des communautés soit affichée ou non. S’il n’y a plus la place, chacun passe à la ligne. Un texte trop long est coupé ; le survol le montre en entier. Le bandeau de connexion se met à jour en quelques secondes. Sans serveur, les membres ne se trouvent pas, une communauté ne peut pas être créée, et le mur ne peut pas être déposé. L’adresse se règle dans **Paramètres**.
5. Choisis ta langue (Français par défaut), dans **Paramètres**. Les rubriques de cet onglet sont des panneaux à déplier, comme les résultats de recherche. Ceux qui sont ouverts le restent après un changement, y compris quand la page se recharge (langue, apparence). Les boutons **i**, et les boutons de mise en forme du mur, ouvrent une infobulle. Le texte y passe à la ligne, une phrase par ligne. La bulle se place au-dessus ou en dessous du bouton, puis se cale dans la fenêtre : elle n’est pas coupée en bas de page, sur le bord droit, ni dans le chat. Si le texte est trop long pour la place restante, la bulle défile. Échap la ferme.

## Créer ou rejoindre une communauté

### Création

1. Onglet **Paramètres**, section **Communautés** → formulaire d’ajout
2. Choisis un **nom** lisible (ex. `famille`, `projet-x`)
3. Choisis un **secret fort** (voir ci-dessous)
4. L’interface vérifie d’abord si l’admin autorise les créations
5. Si oui, le client demande un défi au serveur, puis calcule un proof-of-work de 26 bits. Sur un processeur récent, compte souvent quelques secondes à une vingtaine de secondes ; un tirage malchanceux peut durer autour d’une minute. Le défi expire au bout de 3 minutes et ne sert qu’une fois : le même résultat ne peut pas créer une deuxième communauté.
6. Le serveur valide le secret et approuve la communauté

Si l’admin a désactivé les créations, un message clair s’affiche.

### Secret fort (obligatoire)

Le client **et le serveur** refusent les secrets trop faibles.

Règles :
- **Minimum 18 caractères** (24+ recommandé pour les passphrases)
- Doit contenir des lettres
- Les **espaces sont acceptés et encouragés** (passphrases)
- Les chiffres sont recommandés (obligatoires si la passphrase fait moins de 24 caractères)

**Privilégie les passphrases** : plus faciles à retenir et souvent plus entropiques qu’un mot de passe court complexe.

Exemples **mauvais** : `azerty`, `password123`, `famille2024`

Exemples **bons** (passphrases) :
- `mon chat mange des croquettes bleues en 2026`
- `correct horse battery staple with 42`
- `le soleil brille sur la montagne verte aujourd'hui`

**Conseil** : une phrase longue et unique que toi seul connais est souvent meilleure qu’une chaîne aléatoire difficile à retenir. Partage-la uniquement par un canal sûr.

### Rejoindre une communauté existante

- En important un fichier `.f2finvite` reçu d’un membre

## Inviter quelqu’un

Dans **Paramètres**, liste des communautés, bouton **Créer une invitation**.  
Cela télécharge un fichier `.f2finvite` (nom, secret, adresse du serveur).

Envoie-le uniquement à des personnes de confiance.  
**Le fichier contient le secret en clair** : traite-le comme sensible.

## Langue et apparence

### Langue
- Défaut : **français** (fr_FR)
- Changement dans la section **Langue** de l’interface (Français / English)

### Templates (expérimental)

Fonctionnalité **expérimentale** et optionnelle.
- Section **Apparence**, distincte de la langue
- Liste déroulante remplie en interrogeant le serveur. **light** est l’apparence d’origine. **dark** est un thème sombre fourni pour l’essayer. Les archives envoyées s’ajoutent à cette liste.
- À côté : formulaire d’**upload d’archive** (`.zip` contenant `index.html` et/ou `style.css`, et éventuellement des images PNG, JPEG ou GIF citées dans le CSS par `url(fichier.png)`)
- Le template sélectionné est appliqué immédiatement (CSS injecté dans l’interface)
- Les templates sont **globaux** sur le serveur (non liés à une communauté)
- Le serveur vérifie strictement le contenu
- Voir `TEMPLATE-GUIDE.md`

## Partager des fichiers

1. Dans **Paramètres**, parcours les dossiers : la liste et le bouton « Dossier parent » suffisent, le chemin n’est pas à saisir.
2. Le menu de communauté est **facultatif**.
   - Aucun choix = partagé avec toutes tes communautés
   - Un choix = visible uniquement dans cette communauté
3. Un dossier du système (par exemple `/etc`, la racine du disque, ou `/home`) est refusé. Un disque branché, monté dans `/run/media` sous ton nom de compte, peut être partagé : ouvre ce dossier, pas un raccourci qui y mène. Un raccourci qui sort de son dossier est refusé, et la liste ne propose pas les raccourcis. Le dossier personnel entier demande une confirmation : elle rappelle que tout fichier non caché, y compris les secrets qui s'y trouvent, devient téléchargeable. L'aide de la section met en garde contre le partage de secrets. Les fichiers et dossiers cachés ne sont pas indexés. Le dossier de configuration (clé et secrets) est toujours refusé. **Ne plus partager** retire le dossier de la liste. Il n’est plus proposé au téléchargement.
4. La section **Téléchargements** choisit le dossier qui reçoit les fichiers pris chez les autres membres. Le dossier proposé est `Downloads/f2f`, dans le dossier personnel. Le parcours en choisit un autre, toujours dans ce dossier personnel. Le dossier personnel entier, le dossier de configuration (clé et secrets) et un dossier hors du compte sont refusés. La case **Partager ce dossier** est décochée par défaut. Cochée, ce dossier est visible dans toutes tes communautés. Les fichiers qui y arrivent sont proposés au prochain passage de l’index, au bout de quelques minutes.
5. Le client surveille les ajouts (toutes les 5 minutes par défaut, paramétrable)
6. L’index local est conservé sur disque (`f2f-index.json`, dans le même dossier que la configuration) et mis à jour de façon **incrémentale** (seuls les fichiers nouveaux, modifiés ou supprimés sont retraités). Pendant ce travail, le bandeau « Indexation en cours » s’ajoute sur la ligne du haut, avec le temps écoulé. **Pause** arrête le parcours au fichier suivant et garde l’index déjà construit. **Reprendre** relance une mise à jour incrémentale. Le choix est mémorisé : un redémarrage ne relance pas une indexation en pause.
7. L’index est poussé au serveur au démarrage, quand tu ajoutes un répertoire, et quand tu cesses de le partager. `/peers`, auprès du bot, liste les pairs en ligne avec l’adresse, l’âge du dernier signal et la version annoncée. `/status`, auprès du bot, commence par la version du serveur, puis la charge et le disque en `ok`, `warn` ou `crit` (le chiffre n’est écrit qu’en `crit`). Ollama est sur sa propre ligne. Les autres services en échec (base, listes de blocage) suivent, sans chemin ni message d’erreur brut. `/info part`, `/info mem`, `/info gpu`, `/info load`, `/info temp` et `/info ollama`, auprès du bot, sont réservées au modérateur : partitions, mémoire, cartes graphiques, charge, température du processeur, modèle de l’assistant. Les lignes de commande des processus et l’adresse du service ne sont pas données. `/diag` décrit ta présence, l’âge des signaux, la latence vers le serveur et le nombre de liaisons directes ou en relais. La mémoire des index n’est montrée qu’au modérateur : [Guide du modérateur](MODERATOR-GUIDE.md).
8. Les recherches interrogent tes fichiers indexés, puis les membres connectés. Le serveur ne voit pas le texte cherché (l’index qu’il stocke est chiffré) : un clic de recherche n’écrit donc rien dans ses logs. Le menu à côté du champ limite le résultat aux images, à l’audio, aux vidéos, aux documents ou aux archives. La recherche est le premier encadré de la page. Les transferts sont le panneau à déplier en dessous, ouvert au départ : réceptions d’un côté, envois de l’autre. Le résultat s’affiche sous le formulaire dans deux panneaux à déplier, du même genre qu’un encadré Sphinx : un titre, un chevron, et la liste en dessous. Le premier est **Sur cet ordinateur** (chaque ligne a **Ouvrir l’emplacement**). Le second est **Proposés par les membres** (chaque ligne a **Télécharger**). Les résultats distants portant le même nom, la même taille et le même hash sont regroupés et affichent le nombre de sources distinctes qui ont répondu. Le téléchargement répartit le fichier entre jusqu’à huit sources connectées directement ; ce nombre indique la disponibilité au moment de la recherche et ne garantit pas que les sources resteront en ligne. Un panneau ouvert le reste au rafraîchissement, et aussi quand de nouveaux résultats arrivent. S’il n’y a encore aucun index et aucun membre connecté, un message le dit au lieu de rester vide. Une recherche compte au moins 2 caractères.
9. Les fichiers identiques (même hash) n’apparaissent qu’une fois
10. L’onglet **Transferts** sépare les réceptions (ce que tu télécharges) et les envois (ce que les autres prennent dans tes dossiers). Les fichiers reçus vont dans le dossier choisi dans **Paramètres**. Les téléchargements sont repris automatiquement et peuvent être multi-sources.

## Chat et mur

- **Pseudonyme** : dans Paramètres, un nom de 32 caractères au plus. Il est envoyé avec la présence, signé, et les autres membres le voient à la place de l’identifiant court. Un champ vide revient à cet identifiant. Le tien s’affiche à la place de « Moi » quand il est défini.
- Dans le chat privé et le salon, **Copier** met le texte du message dans le presse-papier. Le contenu des images n’y entre pas. Chaque bloc de code a en plus **Copier le code** : ce bouton est aussi sur le mur et dans l’aperçu du mur. Le langage écrit sur la première ligne du bloc (`go`, `python`, `js`, …) colore les mots-clés, les chaînes, les nombres et les commentaires. Sans langage, les chaînes, les nombres et les commentaires sont colorés quand même. Un bloc très long n’est coloré que sur son début. La copie reprend le texte d’origine, couleurs en moins. Un message qui ne contient qu’une image n’a pas le bouton du message.
- **Chat room** : messages éphémères entre pairs connectés. Les clients établissent automatiquement une liaison dès qu’un membre est présent dans la communauté. À gauche, les participants connectés (le bot y figure). À droite, les échanges. Le nom et la date sont dans un encadré arrondi, au-dessus du texte du message. Un clic sur un participant ouvre le chat privé. L’arrivée, le départ et le changement de pseudonyme d’un membre mettent cette liste à jour sans attendre le prochain rafraîchissement.
- **Chat privé** : une conversation avec une personne, ou avec le bot. Même disposition : participants à gauche, messages à droite. Le bot n’apparaît pas en dehors des chats. À côté de son nom, **LLM** est vert quand l’endpoint compatible Ollama répond, et gris sinon. Le survol le précise. L’adresse du service n’y figure pas. Quand cet endpoint est configuré, un indicateur tourne le temps que l’assistant prépare sa réponse. Tant qu’il tourne, ce champ n’envoie pas un autre message. C’est un assistant général : une question qui ne concerne pas f2f reçoit une réponse normale. Quand la question porte sur l’application, il s’appuie sur les sections entières des guides compilés dans le serveur qui correspondent : guide utilisateur, installation du client, webhooks, et le guide du modérateur si tu l’es. Le guide administrateur n’est pas envoyé au modèle. S’il n’y a pas de passage pour une question sur f2f, il le dit au lieu d’inventer une commande. Le chat privé, le salon et le mur appliquent la même mise en forme : gras, listes, tableaux, code, citations, liens https, un titre en début de ligne (`#` jusqu’à six), et un filet quand une ligne ne contient que `---`, `***`, `___` ou `=====`. Collée sous une ligne de texte, une ligne de `=====` en fait un titre de niveau 1. Un tableau est une ligne d’en-têtes, une ligne de tirets, puis une ligne par rangée. Le filet seul n’est pas une ligne de tableau. La documentation affiche ces mêmes marques, filet compris. Un `<br>` écrit dans le message, avec ou sans barre de fermeture, est affiché comme un saut de ligne. Dans un bloc de code, il reste visible tel quel. Les autres balises restent du texte. Le texte enregistré reste tel qu’il a été reçu. `/clear` vide seulement la conversation avec le bot, sans y laisser la commande. Le salon, les autres discussions et le mur restent. Le serveur oublie aussi le contexte de ce pair : les échanges récents qui seraient renvoyés au modèle. C’est ce fil qui fait que l’assistant se souvient d’une question précédente quand le modèle est relié. Une réponse déjà en cours de préparation ne réécrit pas ce contexte. Si le serveur ne le confirme pas, la fenêtre est quand même vide et un message demande de réessayer. S’il n’y a pas de passage correspondant, la réponse le dit et renvoie vers `/help` et cet onglet. `/help` suit la langue de l’interface (français ou anglais). Sans endpoint compatible Ollama, un message qui n’est pas une commande ne reçoit que le rappel d’utiliser `/help`. Dans le chat privé et le salon, une saisie qui commence par `/` propose les commandes. Entrée ou Tab complète la ligne surlignée au lieu d’envoyer. Une commande reconnue est envoyée au bot, et la réponse s’ouvre dans le chat privé avec lui. Son avatar est le cercle bleu avec le robot blanc, à côté de son nom et de ses réponses. Ce dessin est inclus dans le programme (icône Robot de Font Awesome Free, CC BY 4.0, Fonticons, Inc.) : il s’affiche sans accès à Internet. L’avatar chargé dans **Paramètres** s’affiche sur tes propres messages (chat et mur) et à côté du formulaire qui le charge. Les commandes et réglages du modérateur sont dans le [Guide du modérateur](MODERATOR-GUIDE.md).
- Si l’administrateur a défini un `ollama_expert_model`, le chat privé avec le bot propose un choix **Standard / Expert**. Le modèle expert sert uniquement aux questions libres envoyées au bot depuis ce chat ; les commandes, la modération et les autres usages restent sur le modèle standard. Le premier appel peut prendre plusieurs minutes si Ollama doit charger le modèle. Le serveur limite les demandes expertes pour protéger ses ressources.
- Dans la liste des participants du chat, les utilisateurs distants sont identifiés par un avatar à initiales généré localement. Les avatars téléversés restent propres à chaque client.
- Lorsqu’un pair ne reçoit pas un message, le client le garde dans une file d’envoi pendant au plus une heure et le renvoie à la reconnexion. Le statut sous le message indique s’il est en attente, remis ou expiré. Les accusés de réception et les identifiants de message évitent les doublons. Cette file ne constitue pas un historique partagé : les conversations reçues restent en mémoire et ne sont pas restaurées après un redémarrage. Dans **Paramètres**, la case **Conserver les messages en attente sur disque (chiffrés)** est décochée par défaut. Activée, elle conserve uniquement cette file, chiffrée avec la clé d’identité locale ; une copie du dossier de configuration contient aussi cette clé.
- **Mur** : stocké chiffré dans la base du serveur, et aussi sur cet ordinateur (`walls/`, à côté de la configuration). Un membre ne peut pas remplacer tout le mur : chaque changement est ajouté, et le modérateur ou l’auteur peut retirer un de ses enregistrements. Un redémarrage du serveur ou du client le conserve. Après une création ou un import d’invitation, l’interface s’y ouvre. Pendant que le client le récupère, un bandeau indique « Chargement du mur… ». Une pastille à côté du titre dit si ce mur correspond au dernier échange avec le serveur : verte s’il correspond, ambre pendant l’échange ou si une modification locale n’est pas encore confirmée, rouge si le dernier échange a échoué, grise tant qu’aucune comparaison n’a eu lieu. Après un nouveau message, elle passe à l’ambre tout de suite et ne redevient verte que lorsque le client a relu la copie du serveur, un court instant plus tard. Le survol précise l’état. Le nom et la date sont dans le même encadré arrondi que dans le chat, au-dessus du texte. Les 50 messages les plus récents sont affichés. **Charger les messages plus anciens** n’apparaît que s’il en reste, et chaque clic en montre 50 de plus.
- Le texte saisi dans le chat privé, le salon et le mur n’est pas conservé par le navigateur, même si l’historique des formulaires est activé.
- Le message se rédige sur plusieurs lignes (Entrée envoie, Maj+Entrée passe à la ligne). Une barre met en forme la sélection, et un aperçu montre le résultat avant l’envoi. Les signes reconnus sont ceux de Discord et Slack : `**gras**`, `*italique*`, `__souligné__`, `~~barré~~`, code entre accents graves, bloc de code, citation `>`, liste `-` ou `1.`, lien `[texte](https://…)`, spoiler entre doubles barres verticales (un clic l’affiche), tableau. Le bouton tableau insère deux colonnes et une ligne. Si des lignes sont sélectionnées, la première est l’en-tête, et un `|` ou une tabulation sépare les colonnes. Vingt lignes et huit colonnes au plus ; le reste du texte suit le tableau. Le texte est enregistré tel quel ; la mise en forme est appliquée à l’affichage.
- Le bouton **☺**, dans le chat privé, le salon et le mur, insère un emoji UTF-8. Un emoji collé dans le message est conservé. On peut aussi écrire un code `:nom:`, par exemple `:lol:`, affiché comme l’emoji correspondant. Un code inconnu reste du texte. Les raccourcis `:)` `:(` `:D` `;)` et `<3` sont aussi reconnus. Dans un bloc de code du mur, le code et le raccourci restent du texte.
- **Ajouter une image**, dans le chat privé, le salon et le mur, ouvre le sélecteur de fichiers. Le bouton pour la retirer n’apparaît qu’une fois l’image prête à l’envoi. L’image est réduite (plus grand côté 1 280 pixels, 200 Ko au plus) puis réenregistrée dans son format : un PNG reste un PNG, un JPEG reste un JPEG. Le fichier d’origine, ses métadonnées et tout contenu ajouté ne partent pas. À l’affichage, elle reste dans le cadre du message. JPEG et PNG sont acceptés. Le GIF et le SVG sont refusés. Chaque membre qui reçoit le message refait cette vérification. L’assistant (le bot) ne reçoit pas d’image.
- Sous chaque message du mur, **☺** ajoute une réaction parmi les emojis de la liste. Chaque réaction affiche l’emoji et le nombre de membres. Un clic sur une réaction ajoute la tienne, ou la retire si c’est déjà la tienne. Un membre ne pose qu’une réaction : un autre emoji remplace la précédente. Le serveur ne voit pas ces comptes : ils font partie du mur chiffré.
- Le salon, le chat privé et la conversation avec l’assistant masquent le fichier du dossier `filters/` qui correspond à la langue de l’interface : `badwords-fr` en français, `badwords-en` en anglais. L’autre fichier n’est pas utilisé. Une ligne est un mot ou une expression. Le mot entier est remplacé par `***` à l’envoi et à la réception. La casse et les accents ne comptent pas. Un mot plus long qui contient le même début n’est pas touché. L’image du message n’est pas modifiée. Quand le texte change, une ligne en italique dit que le message a été modifié et pourquoi. Le serveur active ce filtre par défaut. `"filter_words": false` dans sa configuration le coupe pour tout le monde, sauf si le modérateur de la communauté le rallume. La case du modérateur, dans la liste des communautés, a le dernier mot : elle peut aussi couper le filtre alors que le serveur l’a laissé. Chaque membre applique la liste de sa propre langue. Le dossier est compilé dans le client. Lancé depuis le projet, ou à côté de ce dossier, le client le lit au démarrage : une ligne ajoutée ou retirée est prise en compte au prochain démarrage, sans recompilation. Changer de langue dans Paramètres change la liste tout de suite pour les messages suivants. Un client installé sans le dossier utilise la copie compilée. Le mur n’utilise pas ces listes.
- Quand le badge **LLM** est vert, une publication sur le mur est d’abord évaluée avec la règle de la communauté. Le formulaire montre alors le même indicateur tournant que le chat privé, le temps de la vérification et de l’envoi, et le bouton d’envoi attend. **Avertir** publie et affiche un avis. **Censurer** et **Bannir** refusent le message ; bannir ne retire pas le membre. Si la vérification ne répond pas, le message n’est pas publié. Sans badge vert, le mur part comme avant, sans cet indicateur. Le détail est dans le [Guide du modérateur](MODERATOR-GUIDE.md).
- **Signaler** apparaît sur les messages des autres membres. Il n’apparaît pas sur les tiens. **Supprimer** est disponible pour l’auteur du message et le modérateur.
- Si le formulaire de saisie a disparu, seul le modérateur publie sur ce mur. Tu peux encore réagir aux messages.

Tout membre peut utiliser `/mute <cible>` et `/unmute <cible>` dans le chat du bot pour couper ou rétablir les messages d’un pair sur son propre client. La cible peut être le préfixe d’au moins 8 caractères de son identifiant, affiché par `/peers`, ou son pseudonyme exact s’il est unique dans la communauté ouverte. Le modérateur dispose aussi de `/silence`, `/kick`, `/ban` et `/transfer`, qui acceptent la même cible et s’appliquent à la communauté ouverte. Le silence, l’exclusion, le mur réservé, les avis de forge et la règle de texte sont détaillés dans le [Guide du modérateur](MODERATOR-GUIDE.md).

## Quitter une communauté

Dans **Paramètres**, chaque communauté a un bouton **Quitter**. Le client prévient le serveur, retire les dossiers partagés limités à cette communauté, et oublie le mur local. Un dossier partagé avec toutes les communautés reste en place. Tant que le serveur ne confirme pas, la communauté reste dans la liste : tu peux réessayer. Si tu es le modérateur, la confirmation et la reprise du rôle sont décrites dans le [Guide du modérateur](MODERATOR-GUIDE.md).

## Backup distribué (expérimental)

Fonctionnalité en cours de développement. Dans **Paramètres**, la zone est grisée et inactive : rien n’est copié.

- Tu peux **offrir** un quota (en Go) à une communauté
- Tu peux **demander** la sauvegarde d’un dossier ou d’un fichier local (le champ montre un chemin neutre, du genre `/chemin/vers/un/fichier ou /chemin/vers/un/dossier`)
- L’espace disponible par membre sera affiché plus tard
- Le chiffrement et la réplication effective arriveront dans une prochaine version

## Mise à jour Git (expérimental)

Dans **Paramètres**, le bouton de mise à jour reste grisé : ce bouton ne lance aucun téléchargement. La case **Vérifier automatiquement** est décochée par défaut. Cochée, le client compare le dépôt déclaré à la copie locale, au plus toutes les six heures. Le résultat tient en trois lignes au plus : en avance ou en retard de N commits, puis le dernier message de commit local et celui du dépôt distant. Quand les deux pointent le même commit, une seule ligne de message suffit. Si les commits diffèrent, les objets manquants sont téléchargés dans le dépôt git local, puis la référence temporaire est retirée. Les fichiers, la branche, `origin` et `FETCH_HEAD` ne changent pas. Rien n’est fusionné et le programme n’est pas reconstruit.

Le code sait toutefois mettre à jour un dépôt déclaré (`git_remote`, branche facultative, `main` par défaut). L’adresse proposée est `https://github.com/lateo-net/f2f.git`. Seules les adresses `https://` sont acceptées, sans identifiant, requête ni fragment. Une adresse `git@`, `ssh://` ou `file://` est refusée. Le client ajoute un distant nommé `f2f-update` sans toucher à `origin`, récupère la branche, et ne fusionne qu’en avance rapide. Un historique divergent ou un répertoire de travail modifié est refusé : rien n’est écrasé. Les crochets git, les protocoles `ext` et `file`, et la configuration git globale (réécritures d’URL) sont ignorés. Si le programme est un vrai exécutable, le client est recompilé sur place ; un `go run` ne met à jour que les sources. Le processus n’est pas relancé : il faut redémarrer le client. Une seule mise à jour à la fois, avec deux minutes d’écart.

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
- Le rôle de modérateur est décrit dans le [Guide du modérateur](MODERATOR-GUIDE.md)
- Garde le client en mode daemon pour rester joignable

## En cas de problème

- Vérifie que le serveur est joignable (section Serveur dans l’UI)
- Regarde les logs du client. Au démarrage, la configuration effective y forme un bloc entre deux rangées de `=`, chaque ligne commençant par `[config]`. Le secret de communauté n’y est pas écrit.
- En mode relay, les fichiers ne passent pas : attends une connexion directe
