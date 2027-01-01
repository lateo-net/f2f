# Signalements

> **Pages liées :** [guide du modérateur](MODERATOR-GUIDE.md) · [modération du mur](WALL-MODERATION.md) · [templates](../utilisateurs/TEMPLATE-GUIDE.md)

## Mur

**Signaler** apparaît sur les publications des autres membres. **Supprimer** est disponible à l’auteur, et à toi sur chaque message.

Quand la modération du mur est au niveau **Avertir** et que le bot juge une publication problématique, il crée lui-même un signalement. La ligne indique le bot, avec son avatar. Le détail du niveau est dans [Modération du mur](WALL-MODERATION.md).

**Signalements** est à gauche de **Conditions**. Il apparaît pour le modérateur, et aussi pour un pair inscrit dans `theme_moderators`. Tant qu’il reste des signalements, le bouton se distingue et pulse jusqu’à l’ouverture de la fenêtre.

- La fenêtre a quatre parties : **Mur**, **Sondages**, **Boîte à idées** et **Thèmes**.
- Une ligne repliée nomme l’auteur, la personne qui a signalé et la date. Une idée anonyme ne révèle pas son créateur.
- Les huit signalements les plus récents de chaque section sont affichés. Un bouton révèle les suivants, huit par huit.

| Action | Effet |
| --- | --- |
| **Ignorer** | Retire ces signalements et laisse l’élément. Un signalement plus récent le réaffiche. |
| **Censurer** | Retire un message ou un thème pour tout le monde, après confirmation. |

Le client garde les 50 signalements les plus récents de chaque communauté. Le serveur ne reçoit pas cette liste : le client la relit dans le mur chiffré.

La relecture d’un message signalé se règle sur le serveur (`review_reported`). Le détail est dans [Bot](../administrateurs/BOT.md).

## Thèmes

Les thèmes sont globaux. Ignorer ou retirer un thème signalé est réservé aux pairs de `theme_moderators`. Créer une communauté ne donne pas ce droit.

Dans **Paramètres**, **Apparence** :

- **Signaler** concerne un thème envoyé. **Light**, **Dark** et **Waste** n’ont pas ce bouton.
- **Supprimer** n’apparaît que si ton identifiant est dans `theme_moderators`, et seulement si ce thème a déjà été signalé.

Le dépôt est signé. Un thème stocké avant cette exigence reste « utilisateur inconnu » jusqu’à un nouvel envoi signé. L’aperçu est préparé par le serveur. **Ignorer** garde le thème. **Censurer** le retire.

## Réserver la publication

Dans **Paramètres**, **Communautés**, la case **Seul le modérateur peut publier sur le mur** s’applique tout de suite.

- Le formulaire de saisie disparaît chez les membres.
- Ils peuvent encore réagir.
- Tu continues de publier, y compris les avis de forge.
- Les messages déjà présents restent.

Le mur est chiffré. Le serveur ne peut pas en retirer un message tout seul. Un client modifié peut encore s’en afficher un chez lui.
