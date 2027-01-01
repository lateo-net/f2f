# Guide utilisateur f2f

f2f signifie friend to friend. C’est une application pour échanger avec des personnes que tu connais.

> **Pages liées :** [index de la documentation](../../README.md) · [communautés](COMMUNITIES.md) · [fichiers](FILES.md) · [chat et mur](CHAT.md) · [appels vocaux](VOICE.md) · [installation du client](INSTALL-CLIENT.md)

## Principes

- Le secret de communauté est la clé. Quiconque connaît le nom et le secret peut rejoindre la communauté tant que le secret n’a pas été renouvelé.
- Le serveur ne voit ni le secret, ni le contenu des fichiers, ni le mur en clair.
- Les communautés sont isolées les unes des autres.

## Premiers pas

1. Ouvre l’URL enregistrée dans `f2f-ui.url`, dans le dossier de configuration. Le journal affiche seulement `http://127.0.0.1:1337/`. Ce fichier contient le jeton d’accès : ne le partage pas. La page retire ensuite le jeton de la barre d’adresse.
2. N’utilise pas le port pair-à-pair pour ouvrir l’interface. Il est distinct du port web.
3. Les onglets sont **Mur**, **Chat privé**, **Chat room**, **Transferts**, **Paramètres** et **Documentation**. La langue se choisit dans **Paramètres**. **Light**, **Dark**, **Waste** et les thèmes envoyés s’appliquent aussi à la page `/voice`.

Le bandeau indique si le serveur répond. S’il répond avec un autre numéro de compatibilité, il affiche **Connecté au serveur incompatible**. Sans serveur, la création de communautés et le mur sont indisponibles. Une coupure de quelques secondes n’ouvre pas le mode secours : le client attend 64 secondes. Ensuite, pendant au plus 48 heures, les membres déjà connus peuvent encore se retrouver pour le chat direct.

Si l’administrateur a publié des conditions d’utilisation, le client demande de les accepter à la première ouverture, puis après chaque changement du texte.

Sous Windows, `-daemon` place le signe f2f dans la zone de notification, avec **Open UI**. Sous macOS, une compilation locale avec CGO place ce signe dans la barre de menus. Les autres binaires rouvrent l’interface par `f2f-ui.url`.

L’onglet **Documentation** lit les guides Markdown à côté du client, ou la copie compilée dans le programme. Si le client redémarre, une page déjà ouverte se recharge.

## Où lire la suite

| Sujet | Guide |
| --- | --- |
| Créer, rejoindre, inviter, quitter | [Communautés](COMMUNITIES.md) |
| Partager, chercher, télécharger | [Fichiers](FILES.md) |
| Chat, mur, pseudonyme, filtre | [Chat et mur](CHAT.md) |
| Appel privé, chatroom, transcription | [Appels vocaux](VOICE.md) |
| Sondages et idées | [Community items](COMMUNITY-ITEMS.md) |
| Apparence | [Templates](TEMPLATE-GUIDE.md) |
| Installer, réseau, mise à jour | [Installation du client](INSTALL-CLIENT.md) |

## Mode relais

Si la connexion directe échoue, le chat, les messages privés et le mur continuent par le serveur. Leur contenu reste chiffré. Le partage de fichiers s’arrête, et l’interface l’indique.

## En cas de problème

- Vérifie que le serveur est joignable.
- Le journal du client écrit la configuration effective au démarrage, sans le secret de communauté.
- En mode relais, attends une connexion directe pour les fichiers.
