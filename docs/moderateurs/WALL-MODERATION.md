# Modération du mur

> **Pages liées :** [guide du modérateur](MODERATOR-GUIDE.md) · [signalements](REPORTS.md) · [bot](../administrateurs/BOT.md) · [chat](../utilisateurs/CHAT.md)

La section **Modération du mur** n’apparaît que si tu modères au moins une communauté. Tu y choisis la communauté, un niveau et la règle.

| Niveau | Effet, quand le badge LLM est vert |
| --- | --- |
| **Désactivée** | Rien n’est évalué pour cette communauté |
| **Avertir** | Le message est publié, l’auteur voit un avertissement, et le bot crée un signalement pour le modérateur |
| **Censurer** | Le message n’est pas publié |
| **Bannir** | Le message n’est pas publié et l’auteur perd le droit de publier sur le mur. Il reste membre. `/ban` est une exclusion distincte. |

La règle fait au plus 2 000 caractères. Un texte vide l’efface. Elle n’est pas journalisée. Le texte du mur non plus.

Sans `ollama_url`, le formulaire est inactif. Le badge **LLM** est vert lorsque le service répond. Si l’appel échoue, le message n’est pas publié.

Si l’administrateur a défini un niveau plus strict ou une règle dans `mod_prompt`, le plus strict l’emporte. Le modèle répond `YES` si le message respecte la règle, `NO` ou `NON` s’il la viole. Seul le premier mot compte.

Au niveau **Avertir**, un refus du modèle publie quand même le message. Le bot ajoute alors un signalement de cette publication. Ce signalement est signé par le bot et apparaît dans **Signalements**, avec l’avatar du bot. **Ignorer** et **Censurer** s’appliquent comme pour un signalement de membre. Un client plus ancien, ou un serveur sans identité de bot, publie l’avertissement sans créer ce signalement.

Sans endpoint, une relecture de message signalé utilise une courte liste de mots-clés. Le salon et le chat privé utilisent le filtre local du client. Voir le [chat](../utilisateurs/CHAT.md).

**Filtrer les grossièretés** concerne les chats, pas le mur. Le serveur l’active par défaut. Ton choix enregistré l’emporte, y compris si l’administrateur a mis `"filter_words": false`. Un client modifié peut ignorer la case.

L’avis de départ, l’avis de transfert et les avis de forge ne sont pas envoyés au modèle. Un client modifié peut publier sans cette relecture.

## Exemples de règles

**Familial**
```
Cette communauté est familiale et tout public.
Interdis : contenu sexuel, violence graphique, drogue, insultes, harcèlement.
Réponds uniquement YES ou NO.
```

**Entre amis**
```
Communauté d’amis proches. On peut rire de tout, tant que personne n’est personnellement attaqué.
Interdis uniquement : menaces réelles, doxxing, contenu illégal.
Réponds uniquement YES ou NO.
```

**Où les définir**

- Administrateur : `mod_prompt` dans le fichier serveur. Voir [Bot](../administrateurs/BOT.md).
- Modérateur : **Paramètres**, **Modération du mur**.
