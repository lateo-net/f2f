# Index, recherche et téléchargement

> **Pages liées :** [protocole](PROTOCOL.md) · [guide fichiers](../utilisateurs/FILES.md)

## Index

Le client chiffre son index avec une clé dérivée du secret, après compression gzip. Le serveur ne stocke que le blob. Les copies expirent après 128 heures par défaut.

L’index part au démarrage. Ensuite, il ne repart que si les noms publiés ont changé, ou si le serveur le redemande par `X-F2f-Index-Refresh`. Tant que la mémoire des index est haute ou pleine, cette demande n’est pas envoyée.

Un blob fait au plus 32 Mio par défaut. `GET /v1/index` est limité à 2 requêtes par seconde. `POST` est limité à une requête toutes les 30 secondes, et un remplacement à un par minute et par membre. `allow_files` à `false` fait répondre `403` `file sharing disabled` sur ces deux lectures.

Les clients comparent leurs dossiers toutes les 16 minutes. Un nom qui contient `secret`, `credential`, `token`, `password` ou `passwd` n’est pas indexé. Le dédoublonnage utilise le SHA-256 du fichier entier.

## Recherche

La requête fait entre 2 et 64 caractères. Une réponse contient au plus 256 fichiers, triés par nom, taille, puis empreinte. Un pair répond au plus une fois toutes les 4 secondes. Le texte cherché n’est pas envoyé au serveur. La recherche n’écarte pas un fichier à cause de sa taille.

## Téléchargement

Un fichier peut être lu en parallèle depuis plusieurs pairs, par plages. Les pairs rapides sont préférés. L’écriture ne suit pas les liens et ne remplace pas un fichier existant. L’empreinte est recalculée avant publication.
