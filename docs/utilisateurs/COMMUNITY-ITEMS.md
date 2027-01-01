# Community items : sondages et boîte à idées

> **Pages liées :** [index de la documentation](../../README.md) · [guide utilisateur](USER-GUIDE.md) · [protocole](../architecture/WALL.md) · [signalements](../moderateurs/REPORTS.md)

Les community items sont des sondages et des idées attachés à une communauté. Leur corps est chiffré par le client avec la clé de communauté ; le serveur stocke le ciphertext et les métadonnées nécessaires, sans déchiffrer ni journaliser le texte. Les articles affichent l’avatar du posteur lorsqu’il est connu, comme les posts du Wall. Les idées anonymes conservent un avatar générique et ne révèlent pas leur auteur.

Une pastille à côté du titre de **Sondages** et de **Boîte à idées** dit si la liste affichée correspond au dernier échange avec le serveur : verte s’il correspond, ambre pendant l’échange ou si une modification locale n’est pas encore confirmée, rouge si le dernier échange a échoué, grise tant qu’aucune comparaison n’a eu lieu. Le survol précise l’état.

## Sondages

### Créer un sondage

Tout membre peut proposer un sondage. Il contient une question et deux à seize options distinctes, saisies une par ligne. Un membre non modérateur a au plus deux sondages actifs ; le modérateur n'a pas cette limite.

Exemple :

```text
Question : quelle activité pour samedi ?
Options :
- randonnée
- cinéma
- lecture
```

### Voter

Choisis une option. Un nouveau vote remplace ton vote précédent ; `vote = -1` le retire. Les votes sont chiffrés par le client : le serveur ne voit ni ton choix ni les résultats en clair.

### Archiver ou supprimer

Le créateur et le modérateur courant peuvent archiver ou supprimer un sondage. Les archives sont conservées chiffrées côté serveur et ne sont relues que sur demande explicite. Un sondage archivé n'accepte plus de nouveau vote.

## Boîte à idées

### Partager une idée

Une idée peut avoir un titre facultatif et peut être publiée anonymement. Sans titre explicite, le client utilise la première phrase ou le premier paragraphe comme titre. Un membre non modérateur a au plus deux idées actives ; le modérateur n'a pas cette limite.

Exemple :

```text
Titre : ressources pour la communauté
Idée : réunir des liens utiles pour les nouveaux membres.
```

### Réagir à une idée

Choisis un emoji pour réagir ; choisir un autre emoji le remplace, et désactiver la réaction le retire. Les réactions sont chiffrées par le client.

## Archives, signalements et confidentialité

Les archives ne sont téléchargées que lorsque tu demandes explicitement de les consulter. Un membre peut signaler un élément qui ne lui appartient pas, y compris une idée anonyme ; le signalement ne contient ni le corps ni une explication. Le modérateur retrouve ces signalements dans la fenêtre **Signalements** en haut de l'écran, sous **Sondages** ou **Boîte à idées**. La ligne se replie et **Ignorer** efface les signalements sans supprimer l'élément.

Si `community_items` est désactivé par l'administrateur, les sondages et la boîte à idées ne sont pas disponibles. Le Bot LLM peut expliquer leur fonctionnement, mais il ne liste pas les éléments actifs et ne vote pas à ta place : utilise les onglets **Sondages** et **Boîte à idées**.
