# Communautés

> **Pages liées :** [guide utilisateur](USER-GUIDE.md) · [index de la documentation](../../README.md) · [guide du modérateur](../moderateurs/MODERATOR-GUIDE.md)

## Créer

1. Dans **Paramètres**, section **Communautés**, ouvre le formulaire d’ajout.
2. Choisis un nom lisible et un secret fort.
3. Si l’administrateur autorise les créations, le client demande un défi au serveur et calcule une preuve de travail. Le défi expire au bout de 3 minutes et ne sert qu’une fois.
4. Le serveur reçoit la clé publique de communauté, jamais le secret.

Si les créations sont interdites, l’interface le dit.

## Secret

Le client refuse un secret de moins de 24 caractères, ou sans lettre. Le serveur ne le reçoit pas.

- 32 caractères ou plus sont recommandés pour une phrase.
- Les espaces sont acceptés.
- Les chiffres sont obligatoires, côté client, si la phrase fait moins de 32 caractères.

Une phrase longue et unique vaut mieux qu’un mot de passe court. Partage-la seulement par un canal sûr. Exemples à éviter : `azerty`, `password123`.

## Rejoindre

Importe le fichier `.f2finvite` reçu d’un membre. L’import utilise l’adresse du serveur contenue dans le fichier, puis l’installe comme serveur courant. Cette adresse doit être `http` ou `https`, avec un hôte.

Pour créer, saisis le nom et le secret : l’identifiant est dérivé. Après un renouvellement du secret, importe l’invitation : elle porte l’identifiant figé.

## Inviter

Dans **Paramètres**, **Créer une invitation** télécharge un fichier `.f2finvite`. Le nom, le secret, l’identifiant de communauté, l’adresse du serveur et la somme de contrôle y sont masqués. Un ancien fichier, y compris un fichier dont le secret est encore en clair, reste importable.

Le masquage n’est pas un chiffrement. Envoie le fichier seulement à des personnes de confiance.

Le secret est renouvelé tous les 32 jours, lorsque le modérateur est connecté. L’ancien secret reste accepté jusqu’au renouvellement suivant. Un client encore muni d’un secret accepté récupère le nouveau tout seul. Un membre trop longtemps absent demande une nouvelle invitation.

## Quitter

Dans **Paramètres**, **Quitter** prévient le serveur, retire les dossiers partagés limités à cette communauté, et oublie le mur local. Un dossier partagé avec toutes les communautés reste. Tant que le serveur ne confirme pas, la communauté reste dans la liste. Si le serveur répond que la communauté n’existe pas, le client l’oublie quand même.

Si tu es le modérateur, la confirmation et la reprise du rôle sont dans le [guide du modérateur](../moderateurs/MODERATOR-GUIDE.md).
