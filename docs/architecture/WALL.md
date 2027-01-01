# Mur, images et community items

> **Pages liées :** [protocole](PROTOCOL.md) · [community items](../utilisateurs/COMMUNITY-ITEMS.md) · [webhooks](../moderateurs/WEBHOOKS.md)

## Mur

Le mur est une chaîne d’ajouts AES-GCM. Les types sont `msg`, `react`, `report`, `delete`, `ignore` et `drop`. Un ajout signe `wall|prev|kind|` et le texte chiffré. `prev` doit être la tête de chaîne, sinon le serveur répond 409.

`GET /v1/wall` lit des pages de 128 enregistrements. Le client concatène les pages depuis l’offset 0. La lecture est limitée à 2 requêtes par seconde et par adresse. L’écriture est limitée à 4 requêtes par seconde et par adresse, et 2 par clé.

Plafonds par défaut : enregistrement 768 Kio, chaîne 48 Mio, 4 096 enregistrements. Le serveur ne déchiffre pas le texte. Un avis `WALL` ne part que sur un lien ouvert pour la même communauté.

Si le mur est réservé, seuls les messages du modérateur sont acceptés. Les réactions restent possibles.

## Images

Un message contient au plus une image JPEG ou PNG, ramenée à 1 280 pixels et 200 Ko. GIF et SVG sont refusés. Le destinataire refait ce contrôle. Le serveur ne voit pas l’image du mur.

## Sondages et idées

Le corps est chiffré, au plus 64 Kio. Un membre non modérateur a au plus 2 éléments actifs d’un même type. Les archives ne sont lues que sur demande explicite. Les votes et réactions sont chiffrés. Le détail d’usage est dans [Community items](../utilisateurs/COMMUNITY-ITEMS.md).

## Modération

`POST /v1/moderate-text` reçoit le texte, au plus 4 096 caractères. Le modèle n’est jugé que sur son premier mot : YES autorise, NO ou NON refuse. Le texte n’est pas journalisé.

Au niveau `warn`, un refus du modèle renvoie aussi un ticket. `POST /v1/wall/bot-report` accepte ce ticket, la preuve du membre, et le signalement chiffré. Le serveur enregistre l’ajout sous l’identité du bot. Le ticket expire après 512 secondes, ne sert qu’une fois, et reste lié à ce membre et à cette communauté. Le serveur ne déchiffre pas le signalement.

## Thèmes et webhooks

Un thème envoyé est global. Le dépôt exige une signature. Les noms Light, Dark et Waste sont réservés aux apparences incluses. Le catalogue garde au plus 256 thèmes. Seul un pair de `theme_moderators` peut ignorer ou retirer un thème déjà signalé.

Le webhook de forge est décrit dans [Webhooks](../moderateurs/WEBHOOKS.md). Le texte d’un avis en attente reste lisible par le serveur jusqu’à sa publication sur le mur.
