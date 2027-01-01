# Fichiers

> **Pages liées :** [guide utilisateur](USER-GUIDE.md) · [index de la documentation](../../README.md) · [installation du client](INSTALL-CLIENT.md)

## Partager des fichiers

L’administrateur peut désactiver la recherche et le partage avec `allow_files`. Le client livré l’indique alors, et un dossier déjà partagé peut encore être retiré.

Dans **Paramètres**, parcours les dossiers avec la liste et **Dossier parent**.

- Sans communauté choisie, le dossier est partagé dans toutes tes communautés. Avec un choix, il n’est visible que dans celle-ci. Une recherche ou un téléchargement demandé par un autre membre ne montre et n’envoie que les fichiers visibles dans la communauté de ce lien.
- Les dossiers système, la racine du disque et les raccourcis qui sortent du dossier sont refusés. Un disque amovible peut être partagé depuis `/run/media`.
- Partager tout le dossier personnel demande confirmation. Les fichiers cachés, les liens symboliques et le dossier de configuration ne sont pas indexés.
- Un nom ou un chemin qui contient, comme mot, `secret`, `credential`, `token`, `password` ou `passwd` n’est pas indexé. `secretary` et `tokenizer` restent visibles.
- **Ne plus partager** retire le dossier de l’index et des résultats proposés aux autres membres.

Le client vérifie les dossiers partagés toutes les seize minutes, en comparant noms, tailles et dates, sans relire un fichier inchangé. Une passe en erreur ou en pause conserve l’index précédent et bloque sa publication. **Pause** et **Reprendre** sont conservés après redémarrage. **Réindexer complètement** relit tous les fichiers, puis renvoie les index chiffrés. Un téléchargement terminé dans le dossier de téléchargements partagé lance aussi cette passe.

L’index part au démarrage, puis seulement si les noms publiés ont changé. Il est chiffré : le serveur ne voit ni les noms ni la recherche.

## Chercher

Une recherche demande au moins deux caractères. Le filtre limite les résultats aux images, fichiers audio, vidéos, documents ou archives. Un fichier `.iso` apparaît seulement quand le filtre est vide.

Trois listes sont affichées : les fichiers de cet ordinateur, ceux proposés par les membres connectés, et ceux vus récemment dans les index déposés sur le serveur. Chaque liste suit le nom, sans tenir compte de la casse, puis la taille. Le texte cherché n’est pas envoyé au serveur. Un membre seulement joignable par le relais ne peut pas envoyer le fichier. Un fichier volumineux, par exemple une image ISO, reste proposé.

**Mettre en file** attend une place libre et le retour du membre. **Tout mettre en file** fait de même pour la liste. Le client peut répartir un téléchargement entre huit sources directes au plus.

## Télécharger

**Paramètres**, section **Téléchargements**, choisit le dossier de destination, par défaut `Downloads/f2f`. Le dossier personnel entier et le dossier de configuration sont refusés. **Partager ce dossier** est décoché par défaut.

La même section fixe les transferts simultanés : 4 téléchargements et 2 envois par défaut, entre 1 et 32. Le débit montant est illimité par défaut. Une limite se règle en Mo/s, de 1 à 1024.

L’onglet **Transferts** sépare réceptions et envois. Une réception peut être mise en pause ou supprimée. Un fichier reçu depuis plusieurs sources occupe une seule ligne : Pause, Reprendre et Supprimer s’appliquent à toutes ses sources. Si le nom est déjà pris, le fichier est enregistré à côté. L’empreinte SHA-256 est vérifiée avant publication.

## Réseau

`/peers`, `/status` et `/diag` affichent les pairs, l’état du serveur et les connexions. `/info api` affiche les endpoints principaux. Les autres lectures `/info` sont réservées au modérateur.
