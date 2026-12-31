# Guide du modérateur

Ce guide décrit ce que voit et règle le modérateur d’une communauté. Le parcours d’un membre (rejoindre, partager, chercher, discuter) reste dans le [Guide utilisateur](../utilisateurs/USER-GUIDE.md).

> **Pages liées :** [index de la documentation](../../README.md) · [guide administrateur](../administrateurs/ADMIN-GUIDE.md) · [protocole](../architecture/PROTOCOL.md) · [templates](../utilisateurs/TEMPLATE-GUIDE.md)

La personne qui crée la communauté en est le modérateur. Il n’y en a qu’un à la fois. L’interface dit **modérateur**. Dans les journaux et dans la base, le rôle enregistré reste `creator`.

Lorsque ton client est connecté, il renouvelle tout seul le secret de la communauté tous les 32 jours. Le serveur refuse un renouvellement plus fréquent. L’ancien secret reste utilisable jusqu’au renouvellement suivant. Ensuite, envoie une nouvelle invitation : elle porte l’identifiant figé et le secret courant. Le serveur ne voit jamais le secret.

## Actions sur un participant

Dans le chat du bot, le modérateur utilise les commandes slash ci-dessous avec le préfixe d’au moins 8 caractères du pair affiché par `/peers`, ou son pseudonyme exact s’il est unique dans la communauté ouverte. Ces commandes agissent sur la communauté ouverte. `/silence`, `/kick`, `/ban`, `/unban` et `/abdicate` demandent une confirmation dans l’interface.

| Commande | Effet |
|----------|-------|
| `/silence <id>` | Pendant 30 minutes, le serveur refuse les messages de chat et de mur du pair. Le délai est en mémoire : un redémarrage du serveur l’oublie. |
| `/kick <id>` | Déconnexion immédiate. Le pair peut revenir. |
| `/ban <id>` | Exclusion durable de la communauté, conservée en base. |
| `/unban <id>` | Rétablit l’accès d’un pair banni. Utilise son préfixe d’identifiant d’au moins 8 caractères ; si plusieurs bannis correspondent, précise davantage. |
| `/abdicate <id>` | Le pair en ligne devient modérateur. Une ligne sur le mur l’annonce. Les actions de ce guide passent avec lui. |

`/peers` affiche le pseudonyme renseigné, l’identifiant court et la version des pairs en ligne. Pour `/unban`, réutilise le préfixe d’identifiant affiché avant le bannissement. Si un préfixe correspond à plusieurs pairs, rallonge-le. Les commandes de modération n’apparaissent dans les suggestions slash que pour le modérateur.

`/mute` et `/unmute` sont disponibles à tous les membres et acceptent aussi un pseudonyme unique. Voir le [Guide utilisateur](../utilisateurs/USER-GUIDE.md).

Le serveur n’accepte ces actions que de la part du modérateur, et jamais contre le modérateur lui-même. Un modérateur banni ne peut plus les utiliser.

## Mur

### Boutons sur un message

- **Signaler** : les autres membres, sur un message qui n’est pas le leur.
- **Supprimer** : l’auteur, et toi sur chaque message.

### Fenêtre Signalements

**Signalements** est à gauche de **Conditions**, dans le groupe des boutons de l’utilisateur. Il apparaît pour le modérateur de communauté, et aussi pour un pair inscrit dans `theme_moderators`. **Conditions** reste le plus à droite. Les boutons d’administration du serveur forment l’autre groupe, à gauche.

- La croix en haut ferme la fenêtre. La liste défile en dessous.
- La fenêtre a quatre parties : **Mur**, **Sondages**, **Boîte à idées** et **Thèmes**.
- Une ligne repliée se lit « Publication de … signalée par … le … : ». Le premier nom est l'auteur.
- Pour un sondage ou une idée, la ligne indique qui a signalé et quand. L'ouvrir montre l'auteur — ou « Idée anonyme » sans révéler son créateur —, le contenu et **Ignorer**.
- Ouvrir une ligne de mur montre l'avatar, le pseudonyme et l'identifiant court de la personne qui a signalé, puis le message avec la même mise en forme que sur le mur.
- Si cette personne n’est pas connue, la ligne le dit. À défaut de pseudonyme ou d’avatar, le client affiche un identifiant court et des initiales.
- La date est l’heure d’enregistrement sur le serveur. Si elle manque, le serveur en cours ne l’envoie pas encore : elle apparaît après son redémarrage.
- Les huit signalements les plus récents de chaque section sont affichés. Un bouton révèle les plus anciens, huit par huit.

### Ignorer ou censurer

La première ligne d’une publication porte les deux actions.

| Action | Effet |
| --- | --- |
| **Ignorer** | Retire ces signalements et laisse le message. Un signalement plus récent le réaffiche. |
| **Censurer** | Retire le message pour tout le monde, après confirmation. |

Le client garde les 50 signalements les plus récents de chaque communauté. Un message de plus de 2 000 caractères est coupé dans cette liste. Le serveur ne reçoit pas la liste : le client la relit dans le mur chiffré qu’il a déjà.

Si la file locale des opérations du mur est pleine, une réaction, un signalement, une suppression ou un ignore est refusé sans modifier la vue locale ; l’utilisateur peut réessayer après le vidage de la file.

La relecture d’un message signalé par l’assistant du serveur se règle sur le serveur (`review_reported`), pas dans le client. Le détail est dans le [Guide administrateur](../administrateurs/ADMIN-GUIDE.md).

## Thèmes

Les thèmes sont globaux : un retrait vaut pour tout le serveur, pas pour une seule communauté. Ignorer ou retirer un thème signalé est réservé aux pairs que l’administrateur a inscrits dans `theme_moderators`. Créer une communauté ne donne pas ce droit. Une liste vide refuse ces actions.

### Signaler et supprimer

Dans **Paramètres**, section **Apparence** :

- **Signaler** concerne un thème envoyé. **Light** et **Dark** n’ont pas ce bouton.
- **Supprimer** n’apparaît que si ton identifiant est dans `theme_moderators`, et seulement si ce thème a déjà été signalé.
- La demande retire le thème pour tout le monde. Sans signalement, le serveur la refuse.

### Lire un signalement de thème

Les lignes sont dans **Signalements**, sous **Thèmes**.

- La ligne repliée se lit « Thème envoyé par … signalé par … le … : ».
- L’ouvrir montre l’utilisateur qui a envoyé le thème, le nom, et l’aperçu préparé par le serveur, aux proportions de l’image.
- Cet utilisateur est le pair qui a signé le dépôt. Un dépôt sans signature est refusé. Un thème déjà stocké avant cette exigence reste « utilisateur inconnu » jusqu’à un nouvel envoi signé.
- Le client garde 50 signalements de thèmes. Les huit plus récents sont affichés ; un bouton révèle les suivants, huit par huit.

| Action | Effet |
| --- | --- |
| **Ignorer** | Efface les signalements et garde le thème. |
| **Censurer** | Même retrait que **Supprimer**. |

### Réserver la publication

Dans **Paramètres**, section **Communautés**, chaque communauté dont tu es modérateur a la case **Seul le modérateur peut publier sur le mur**. Le bouton **i** devant la case en rappelle l’effet. Cocher ou décocher est pris en compte tout de suite : il n’y a pas de bouton Enregistrer.

Cochée :

- le formulaire de saisie disparaît chez les membres ;
- ils peuvent encore réagir aux messages ;
- tu continues de publier, y compris les avis de forge que ton client recopie ;
- les messages déjà présents restent, avec leurs réactions.

Le mur est chiffré. Le serveur ne lit pas les messages à l’intérieur, donc il ne peut pas en retirer un tout seul. Les clients qui ont lu le réglage n’affichent pas une nouvelle publication d’un membre et n’en ajoutent pas. Un client modifié peut encore s’en afficher une chez lui.

## Mémoire des index

Si les index de fichiers occupent 80 % ou plus de la mémoire que le serveur leur réserve, un bandeau te le dit. Les autres membres ne le voient pas.

Dans le chat avec le bot, `/status` présente la version du serveur et les pourcentages CPU, disque, RAM et VRAM disponibles dans un tableau Markdown. Pour toi seul, il ajoute avant les services :

- la mémoire vive du serveur, au même format que la charge et le disque (`ok`, `warn` ou `crit` ; le chiffre n’est écrit qu’en `crit`) ;
- l’espace pris par les index quand ils sont en mémoire.

Près de la limite, le bot rappelle que l’administrateur peut activer les index permanents (`persist_indexes`) pour les sortir de la mémoire vive. Le serveur l’écrit aussi dans ses logs. Les seuils et la configuration sont dans le [Guide administrateur](../administrateurs/ADMIN-GUIDE.md).

`/status` ajoute un résumé SMART lorsque `smartctl` est disponible, ou une ligne « SMART : indisponible » sinon. Les détails par disque sont réservés au créateur et n'exposent ni chemin, ni numéro de série, ni modèle.

Dans les suggestions du chat, `/status` est décrit pour toi comme incluant cette mémoire. `/claim` ne t’est pas proposé tant que tu as déjà le rôle.

Les commandes `/info part`, `/info mem`, `/info gpu`, `/info load`, `/info temp` et `/info llm` ne sont proposées qu’à toi. Elles affichent les partitions, la mémoire, les cartes graphiques, la charge sur 1, 5 et 15 minutes, la durée de fonctionnement, les températures des capteurs, l’état LLM et les tags des modèles configurés, dans des tableaux Markdown. `/info llm` indique aussi le modèle audio, ou « désactivé » tant qu’aucun modèle de transcription n’est nommé. L’adresse de l’endpoint n’y figure pas. `/info api` reste proposé à tous les membres : il reprend les endpoints principaux du protocole.

Une même commande ne peut pas être relancée immédiatement. `/info gpu` essaie `nvtop`, `nvidia-smi`, `amd-smi` et `gpustat` selon leur disponibilité, puis les informations PCI/DRM et NVIDIA du noyau si nécessaire. Le relevé donne les informations GPU disponibles, sans les arguments des processus, les chemins de périphériques ou l’adresse du service d’inférence.

## Quitter et laisser le rôle

**Quitter**, dans la liste des communautés, demande une confirmation quand tu es le modérateur. Avant le départ, le client écrit sur le mur que le rôle est libre. La communauté n’est pas supprimée. Les dossiers partagés limités à cette communauté sont retirés ; un dossier partagé avec toutes tes communautés reste.

Un membre encore présent reprend le rôle dans le chat privé avec le bot :

- `/claim` ;
- ou `/claim` suivi du nom de la communauté affichée.

Un autre nom est refusé, pour ne pas prendre le rôle de la mauvaise communauté. Le premier envoi qui réussit devient modérateur. Sans le bandeau vert du serveur, le rôle ne change pas.

## Avis de forge

Dans la même liste, **Activer les notifications** crée une adresse secrète. GitHub ou Forgejo peut alors faire publier une ligne sur le mur. Le secret de la communauté ne part pas vers la forge. Le mode d’emploi (adresse, Actions, webhook natif, limites) est dans [Webhooks de forge](WEBHOOKS.md).

Ton client recopie les avis sur le mur chiffré. S’il est fermé, ils attendent sur le serveur (16 au plus). La case qui réserve le mur au modérateur ne les bloque pas : c’est ton client qui les publie.

## Modération du mur

La section **Modération du mur** n’apparaît que si tu modères au moins une communauté. Tu y choisis la communauté, un niveau et la règle.

| Niveau | Effet sur le mur, quand le badge LLM est vert |
|--------|--------|
| **Désactivée** | Rien n’est évalué pour cette communauté |
| **Avertir** | Le message est publié, et l’auteur voit un avertissement |
| **Censurer** | Le message n’est pas publié |
| **Bannir** | Le message n’est pas publié et son auteur perd durablement le droit de publier sur le mur. Il reste membre ; rétablis son droit dans les paramètres de la communauté. La commande `/ban` l’exclut de la communauté. |

La règle fait au plus 2 000 caractères. Un texte vide efface la règle de la communauté. Elle n’est pas le secret, et elle n’est pas écrite dans les journaux. Le texte du mur non plus.

Sans `ollama_url` configuré pour le serveur, le formulaire est inactif et l’enregistrement est refusé. Le formulaire dépend de l’adresse configurée, pas de l’état du service.

Le badge **LLM** à côté du bot est vert lorsque le service répond. La relecture d’une publication n’a lieu que dans ce cas. Le bouton d’envoi attend la réponse ; si l’appel échoue, le message n’est pas publié.

Si l’administrateur a défini un niveau plus strict ou une règle dans `mod_prompt`, c’est la règle la plus stricte qui s’applique. Le modèle répond `YES` si le message respecte la règle, `NO` ou `NON` s’il la viole. Seul le premier mot compte ; une réponse floue laisse passer le message.

Sans endpoint compatible Ollama, une relecture de message signalé utilise une courte liste de mots-clés. Le salon et le chat privé utilisent le filtre local du client (`filters/badwords-fr` ou `filters/badwords-en`), selon la langue de l’interface. Voir le [Guide utilisateur](../utilisateurs/USER-GUIDE.md).

Dans la liste des communautés, **Filtrer les grossièretés** concerne les chats, pas le mur. La case est cochée quand le filtre s’applique. Le serveur l’active par défaut, mais ton choix enregistré l’emporte, y compris si l’administrateur a configuré `"filter_words": false`.

Les autres membres appliquent ce réglage. Quand un mot est masqué, une ligne en italique l’indique. Un client modifié peut ignorer la case ; le serveur ne voit pas le texte du salon.

L’avis de départ, l’avis de transfert de rôle et les avis de forge ne sont pas envoyés au modèle. Un avis de forge se supprime comme un autre message du mur. Les faire passer un par un bloquerait la copie : chaque vérification attend la réponse du modèle.

Le mur reste chiffré. Un client modifié peut publier sans cette relecture. Le serveur ne lit pas le message.

### Exemples de règles

**Familial / tout public**
```
Cette communauté est familiale et tout public.
Interdis : contenu sexuel, violence graphique, drogue, insultes, harcèlement.
Autorise : humour léger, discussions quotidiennes, entraide.
Réponds uniquement YES ou NO.
```

**Entre amis (humour large)**
```
Communauté d’amis proches. On peut rire de tout, y compris de l’humour noir et des blagues graveleuses, 
tant que personne n’est personnellement attaqué ou harcelé.
Interdis uniquement : menaces réelles, doxxing, contenu illégal.
Réponds uniquement YES ou NO.
```

**Professionnel / projet**
```
Espace de travail. Ton professionnel et respectueux.
Interdis : hors-sujet excessif, insultes, contenu NSFW, spam.
Autorise : discussions techniques, feedback constructif, humour léger.
Réponds uniquement YES ou NO.
```

**Créatif / art**
```
Communauté artistique. Le nu artistique et les thèmes matures sont acceptés dans un contexte créatif.
Interdis : pornographie explicite non sollicitée, harcèlement, contenu illégal.
Réponds uniquement YES ou NO.
```

**Strict / anti-spam**
```
Tolérance zéro pour le spam, les liens suspects, les majuscules excessives et les messages répétitifs.
Interdis aussi les insultes et le contenu haineux.
Réponds uniquement YES ou NO.
```

### Où les définir

- **Administrateur** : champ `mod_prompt` dans `f2f-server.json` (voir le [Guide administrateur](../administrateurs/ADMIN-GUIDE.md))
- **Modérateur** : **Paramètres**, section **Modération du mur**

## Bonnes pratiques

- Préfère **Silence** ou **Kick** avant un **Ban**, qui reste enregistré.
- **Transférer** à quelqu’un de confiance avant de quitter, si la communauté doit garder un modérateur tout de suite.
- Ne colle pas l’adresse de forge dans un dépôt : elle permet de publier sur le mur.
- Une règle de texte courte et explicite se relit mieux qu’un long règlement.
