# Guide utilisateur f2f

Bienvenue dans f2f. Ce nom signifie friend to friend (d’ami à ami). C’est une application sécurisée et simple pour échanger avec des personnes que tu connais.

## Principes importants

- **Le secret de communauté est la clé de tout.**  
  Quiconque connaît le nom + le secret peut rejoindre la communauté.
- Le serveur ne voit jamais le secret, ni le contenu des fichiers, ni le mur en clair.
- Les communautés sont strictement isolées les unes des autres.

## Premiers pas

1. Ouvre l’URL affichée dans les logs ou enregistrée dans `f2f-ui.url` (dans le dossier de configuration). Elle contient un jeton d’accès : ne la partage pas.
2. N’utilise pas le port P2P pour ouvrir l’interface. Il est distinct du port web et apparaît séparément dans les logs.
3. L’interface contient les onglets **Mur**, **Chat privé**, **Chat room**, **Transferts**, **Paramètres** et **Documentation**. Choisis ta langue dans **Paramètres**.

Le bandeau indique si le serveur répond. Sans serveur, la découverte des membres, la création de communautés et les publications sur le mur sont indisponibles. Si l’administrateur a configuré des conditions d’utilisation, le client demande de les accepter à la première ouverture, puis après chaque changement du texte.

Sous Windows et macOS, `-daemon` ajoute **Open UI** au menu de l’icône de notification. Sous Linux et FreeBSD, l’URL des logs ou le fichier `f2f-ui.url` permet de rouvrir l’interface.

L’onglet **Documentation** affiche les guides du projet. Il utilise les fichiers Markdown présents à côté du client ou, à défaut, la copie compilée dans le programme.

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

### Ajouter un dossier partagé

Dans **Paramètres**, parcours les dossiers avec la liste et le bouton **Dossier parent**. Le chemin n’est pas à saisir.

- Le choix d’une communauté est facultatif : sans choix, le dossier est partagé dans toutes tes communautés ; avec un choix, il n’est visible que dans celle-ci.
- Les dossiers système, la racine du disque et les raccourcis qui sortent du dossier courant sont refusés. Un disque amovible peut être partagé depuis son point de montage dans `/run/media`.
- Partager tout le dossier personnel demande confirmation. Les fichiers cachés ne sont pas indexés. Le dossier de configuration (clé et secrets) est toujours exclu.
- **Ne plus partager** retire le dossier de l’index et des résultats proposés aux autres membres.

### Indexer et rechercher

Le client conserve l’index local dans `f2f-index.json`, à côté de la configuration. Il vérifie les changements toutes les cinq minutes par défaut et ne retraite que les fichiers ajoutés, modifiés ou supprimés. **Pause** suspend le parcours ; **Reprendre** le relance. Le choix est conservé après redémarrage.

L’index est envoyé au serveur au démarrage, à l’ajout d’un dossier et quand tu cesses de le partager. Il est chiffré : le serveur ne voit pas les noms de fichiers ni la requête de recherche.

Les résultats distinguent les fichiers locaux et ceux proposés par les membres. Les résultats distants identiques sont regroupés et indiquent le nombre de sources ayant répondu. Le client peut répartir un téléchargement entre huit sources directes au plus ; ce nombre ne garantit pas qu’elles resteront disponibles.

Une recherche demande au moins deux caractères. Le menu de filtre permet de limiter les résultats aux images, fichiers audio, vidéos, documents ou archives.

### Recevoir et suivre les transferts

La section **Téléchargements** choisit le dossier de destination, proposé par défaut sous `Downloads/f2f`. Le dossier personnel entier et le dossier de configuration ne peuvent pas servir de destination. **Partager ce dossier** est décoché par défaut ; si tu l’actives, les fichiers reçus seront proposés dans toutes tes communautés après leur indexation.

L’onglet **Transferts** sépare les réceptions et les envois. Clique sur le nom d’un téléchargement terminé pour ouvrir son dossier. Les téléchargements peuvent reprendre après une interruption et utiliser plusieurs sources.

### État du réseau

Les commandes du bot `/peers`, `/status` et `/diag` affichent les pairs en ligne, l’état du serveur et les connexions directes ou relayées. Les commandes `/info` qui exposent des informations système sont réservées au modérateur. Voir le [Guide du modérateur](MODERATOR-GUIDE.md).

## Chat et mur

### Pseudonyme et participants

Dans **Paramètres**, tu peux choisir un pseudonyme de 32 caractères au plus. Il est signé et partagé avec les autres membres ; un champ vide affiche ton identifiant court. Les membres distants ont un avatar à initiales généré localement. Un clic sur un participant ouvre son chat privé.

### Chat room

Le salon échange des messages entre les membres de la communauté. Les clients se connectent automatiquement lorsque les pairs sont présents. Les participants apparaissent à gauche et les messages à droite. Le cadre occupe la hauteur disponible sous le titre et les onglets ; la colonne des messages défile indépendamment. L’arrivée, le départ et le changement de pseudonyme actualisent la liste.

### Chat privé et assistant

Le chat privé permet d’échanger avec un membre ou avec le bot. Son cadre occupe la hauteur disponible sous le titre et les onglets ; la colonne des messages défile indépendamment. Si le serveur utilise Ollama, le badge **LLM** indique si le modèle est prêt. Une question libre reçoit une réponse générale ; pour les questions sur f2f, l’assistant s’appuie sur les guides compilés dans le serveur. La réponse apparaît progressivement et le champ de saisie reste désactivé jusqu’à la fin. Il n’invente pas les commandes absentes de ces guides.

Si l’administrateur a défini un `ollama_expert_model`, le chat avec le bot propose les profils **Standard** et **Expert**. Le modèle expert ne sert qu’aux questions libres dans ce chat. Les commandes et la modération utilisent le modèle standard ; le premier appel expert peut durer plusieurs minutes. Le modèle décisionnel indiqué dans la configuration est réservé à un usage futur et n’est pas chargé.

`/help` affiche les commandes dans la langue de l’interface. Une saisie commençant par `/` propose les commandes ; Entrée ou Tab complète la suggestion sélectionnée. `/clear` vide la conversation locale avec le bot et son contexte récent côté serveur. Les autres chats et le mur ne sont pas concernés.

Tout membre peut utiliser `/mute <cible>` et `/unmute <cible>` pour couper ou rétablir un pair sur son propre client. La cible peut être un préfixe d’au moins huit caractères de l’identifiant, ou son pseudonyme exact s’il est unique dans la communauté ouverte. Les commandes `/silence`, `/kick`, `/ban`, `/unban` et `/transfer` sont réservées au modérateur et s’appliquent à cette communauté. Voir le [Guide du modérateur](MODERATOR-GUIDE.md).

### Remise des messages et historique

En cas de coupure, le client retente la remise d’un message pendant **une heure au maximum**. Son état apparaît sous le message : en attente, remis ou expiré. Les identifiants et accusés de réception évitent les doublons.

Dans **Paramètres**, **Conserver les messages en attente sur disque (chiffrés)** permet de retrouver cette file après l’arrêt du client. L’option est désactivée par défaut et ne conserve que les messages en attente. Le chiffrement utilise la clé d’identité locale ; une copie du dossier de configuration contient aussi cette clé. L’historique complet des conversations n’est pas restauré après un redémarrage.

### Rédiger un message

Entrée envoie le message ; Maj+Entrée ajoute une ligne. La barre d’outils permet de mettre en forme le texte et d’en afficher un aperçu. Gras, italique, souligné, barré, code, citations, listes, liens HTTPS, spoilers et tableaux sont pris en charge. Le bouton **Copier** copie le texte ; les blocs de code ont aussi **Copier le code**.

Le bouton **☺** insère un emoji. Les codes `:nom:` et les raccourcis `:)`, `:(`, `:D`, `;)` et `<3` sont également reconnus.

**Ajouter une image** accepte les images JPEG et PNG. Le client les redimensionne (1 280 pixels au plus sur le grand côté, 200 Ko au plus) avant l’envoi. Les GIF et SVG sont refusés ; le bot ne reçoit pas les images.

Le texte saisi n’est pas conservé par le navigateur. Les messages du salon et les chats privés ne constituent pas un historique partagé.

### Mur

Le mur est chiffré sur le serveur et conservé localement dans `walls/`. Chaque publication est ajoutée au fil ; l’auteur ou le modérateur peut retirer un enregistrement. Le mur survit au redémarrage du serveur et du client.

Le client affiche les cinq publications les plus récentes, de la plus récente à la plus ancienne. **Charger les messages plus anciens** ajoute cinq publications à la suite. Une pastille indique l’état de synchronisation avec le serveur : à jour, en cours, en échec ou pas encore vérifié.

**Signaler** apparaît sur les publications des autres membres. **Supprimer** est disponible à l’auteur et au modérateur. Si le formulaire de publication est absent, le modérateur seul peut publier ; les autres membres peuvent toujours réagir.

Quand le badge **LLM** est vert, une publication est évaluée selon la règle de la communauté. **Avertir** publie avec un avis ; **Censurer** refuse le message ; **Bannir** refuse le message et retire à son auteur le droit de publier sur le mur jusqu’à ce que le modérateur le rétablisse. Le membre reste dans la communauté ; `/ban` est une exclusion distincte. Si la vérification échoue, la publication n’est pas envoyée. Voir le [Guide du modérateur](MODERATOR-GUIDE.md).

### Filtre de mots

Le salon, les chats privés et la conversation avec le bot appliquent le filtre correspondant à la langue de l’interface (`filters/badwords-fr` ou `filters/badwords-en`). Les mots ou expressions de la liste sont masqués à l’envoi et à la réception. Le serveur active le filtre par défaut ; l’administrateur ou le modérateur de la communauté peut le désactiver. Le mur n’utilise pas ce filtre.

## Quitter une communauté

Dans **Paramètres**, chaque communauté a un bouton **Quitter**. Le client prévient le serveur, retire les dossiers partagés limités à cette communauté, et oublie le mur local. Un dossier partagé avec toutes les communautés reste en place. Tant que le serveur ne confirme pas, la communauté reste dans la liste : tu peux réessayer. Si tu es le modérateur, la confirmation et la reprise du rôle sont décrites dans le [Guide du modérateur](MODERATOR-GUIDE.md).

## Backup distribué (expérimental)

La zone correspondante dans **Paramètres** est inactive. Aucun quota ni fichier n’est transmis ; la réplication n’est pas encore implémentée.

## Mise à jour Git (expérimental)

Dans **Paramètres**, le bouton de mise à jour est désactivé. La case **Vérifier automatiquement**, décochée par défaut, compare le dépôt déclaré à la copie locale au plus toutes les six heures. Elle peut télécharger les objets git manquants pour afficher l’écart, mais ne fusionne pas de changements, ne modifie pas les fichiers de travail et ne reconstruit pas le programme.

La mise à jour du programme depuis Git n’est donc pas proposée dans l’interface. Pour installer une nouvelle version, remplace le binaire et redémarre le client.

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
