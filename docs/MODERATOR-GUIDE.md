# Guide du modérateur

Ce guide décrit ce que voit et règle le modérateur d’une communauté. Le parcours d’un membre (rejoindre, partager, chercher, discuter) reste dans le [Guide utilisateur](USER-GUIDE.md).

La personne qui crée la communauté en est le modérateur. Il n’y en a qu’un à la fois. L’interface dit **modérateur**. Dans les journaux et dans la base, le rôle enregistré reste `creator`.

## Actions sur un participant

Dans le chat du bot, le modérateur utilise les commandes slash ci-dessous avec le préfixe d’au moins 8 caractères du pair affiché par `/peers`, ou son pseudonyme exact s’il est unique dans la communauté ouverte. Ces commandes agissent sur la communauté ouverte. `/silence`, `/kick`, `/ban` et `/transfer` demandent une confirmation dans l’interface.

| Commande | Effet |
|----------|-------|
| `/silence <id>` | Pendant 30 minutes, le serveur refuse les messages de chat et de mur du pair. Le délai est en mémoire : un redémarrage du serveur l’oublie. |
| `/kick <id>` | Déconnexion immédiate. Le pair peut revenir. |
| `/ban <id>` | Exclusion durable de la communauté, conservée en base. |
| `/transfer <id>` | Le pair en ligne devient modérateur. Une ligne sur le mur l’annonce. Les actions de ce guide passent avec lui. |

`/peers` affiche les identifiants courts utilisables comme cible. Si un préfixe correspond à plusieurs pairs, rallonge-le. Les commandes de modération n’apparaissent dans les suggestions slash que pour le modérateur. `/mute` et `/unmute` acceptent aussi un pseudonyme unique et sont disponibles à tous les membres ; leur fonctionnement est décrit dans le [Guide utilisateur](USER-GUIDE.md).

Le serveur n’accepte ces actions que de la part du modérateur, et jamais contre le modérateur lui-même. Un modérateur banni ne peut plus les utiliser.

## Mur

Sur chaque message, le modérateur a **Supprimer**. Les autres membres ont **Signaler** sur les messages qui ne sont pas les leurs.

La relecture d’un message signalé par l’assistant du serveur se règle sur le serveur (`review_reported`), pas dans le client. Le détail est dans le [Guide administrateur](ADMIN-GUIDE.md).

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

`/status`, dans le chat avec le bot, commence par la version du serveur. Il ajoute pour toi seul, avant la ligne des services :

- la mémoire vive du serveur, au même format que la charge et le disque (`ok`, `warn` ou `crit` ; le chiffre n’est écrit qu’en `crit`) ;
- à la ligne suivante, l’espace pris par les index quand ils sont en mémoire.

Près de la limite, le bot rappelle que l’administrateur peut activer les index permanents (`persist_indexes`) pour les sortir de la mémoire vive. Le serveur l’écrit aussi dans ses logs. Les seuils et la configuration sont dans le [Guide administrateur](ADMIN-GUIDE.md).

Dans les suggestions du chat, `/status` est décrit pour toi comme incluant cette mémoire. `/claim` ne t’est pas proposé tant que tu as déjà le rôle.

`/info part`, `/info mem`, `/info gpu`, `/info load`, `/info temp` et `/info ollama` ne sont proposées qu’à toi. Elles lisent les partitions, la mémoire, les cartes graphiques, la charge sur 1, 5 et 15 minutes, la durée de fonctionnement, la température du processeur, et l’état du modèle. Une même commande ne peut pas être relancée tout de suite. Le relevé d’une carte donne le modèle, la température, l’utilisation et le nom des programmes, pas leurs arguments. L’adresse du service d’inférence n’est pas écrite.

## Quitter et laisser le rôle

**Quitter**, dans la liste des communautés, demande une confirmation quand tu es le modérateur. Avant le départ, le client écrit sur le mur que le rôle est libre. La communauté n’est pas supprimée. Les dossiers partagés limités à cette communauté sont retirés ; un dossier partagé avec toutes tes communautés reste.

Un membre encore présent reprend le rôle dans le chat privé avec le bot :

- `/claim` ;
- ou `/claim` suivi du nom de la communauté affichée.

Un autre nom est refusé, pour ne pas prendre le rôle de la mauvaise communauté. Le premier envoi qui réussit devient modérateur. Sans le bandeau vert du serveur, le rôle ne change pas.

## Avis de forge

Dans la même liste, **Activer les notifications** crée une adresse secrète. GitHub ou Forgejo peut alors faire publier une ligne sur le mur. Le secret de la communauté ne part pas vers la forge. Le mode d’emploi (adresse, Actions, webhook natif, limites) est dans [Webhooks de forge](WEBHOOKS.md).

Ton client recopie les avis sur le mur chiffré. S’il est fermé, ils attendent sur le serveur (20 au plus). La case qui réserve le mur au modérateur ne les bloque pas : c’est ton client qui les publie.

## Modération du texte

La section **Modération du texte** n’apparaît que si tu modères au moins une communauté. Tu y choisis la communauté, un niveau et la règle.

| Niveau | Effet sur le mur, quand le badge LLM est vert |
|--------|--------|
| **Désactivée** | Rien n’est évalué pour cette communauté |
| **Avertir** | Le message est publié, et l’auteur voit un avertissement |
| **Censurer** | Le message n’est pas publié |
| **Bannir** | Le message n’est pas publié. Le membre reste. L’exclusion d’un pair reste le bouton **Ban** |

La règle fait au plus 2 000 caractères. Un texte vide efface la règle de la communauté. Elle n’est pas le secret, et elle n’est pas écrite dans les journaux. Le texte du mur non plus.

Sans `ollama_url` sur le serveur, le formulaire est inactif et l’enregistrement est refusé. Le badge **LLM** à côté du bot, vert seulement quand le service répond, est un autre indicateur : le formulaire dépend de l’adresse configurée, pas de ce badge. La relecture d’une publication n’a lieu que lorsque ce badge est vert. Le bouton d’envoi attend la réponse. Si l’appel n’aboutit pas, le message n’est pas publié.

Si l’administrateur a défini un niveau plus strict, ou une règle dans `mod_prompt`, c’est le plus strict des deux qui s’applique. Le modèle doit répondre par un seul mot : YES si le message respecte la règle, NO s’il la viole (NON est aussi compris). Seul ce premier mot compte. Une réponse floue laisse passer le message, et la consigne lui demande de ne pas inventer d’interdiction absente de la règle. Sans endpoint compatible Ollama, une relecture de message signalé retombe sur une courte liste de mots-clés. Le salon et le chat privé ne passent pas par cette règle : chaque client masque le fichier `filters/badwords-fr` ou `filters/badwords-en` selon la langue de son interface, comme décrit dans le [Guide utilisateur](USER-GUIDE.md).

Dans la liste des communautés, **Filtrer les grossièretés** concerne ce masquage, pas le mur. La case est cochée quand le filtre s’applique. Le serveur l’active par défaut. Ton choix est enregistré et l’emporte : tu peux couper le filtre alors que le serveur l’a laissé, ou le rallumer alors que l’administrateur l’a coupé (`"filter_words": false`). Les autres membres appliquent ce choix. Quand un mot est masqué, le message gagne une ligne en italique qui le dit. Un client modifié peut ignorer la case : le serveur ne voit pas le texte du salon.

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

- **Administrateur** : champ `mod_prompt` dans `f2f-server.json` (voir le [Guide administrateur](ADMIN-GUIDE.md))
- **Modérateur** : **Paramètres**, section **Modération du texte**

## Bonnes pratiques

- Préfère **Silence** ou **Kick** avant un **Ban**, qui reste enregistré.
- **Transférer** à quelqu’un de confiance avant de quitter, si la communauté doit garder un modérateur tout de suite.
- Ne colle pas l’adresse de forge dans un dépôt : elle permet de publier sur le mur.
- Une règle de texte courte et explicite se relit mieux qu’un long règlement.
