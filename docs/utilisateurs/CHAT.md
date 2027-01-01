# Chat et mur

> **Pages liées :** [guide utilisateur](USER-GUIDE.md) · [index de la documentation](../../README.md) · [guide du modérateur](../moderateurs/MODERATOR-GUIDE.md)

## Profil

Dans **Paramètres > Avatar**, le pseudonyme fait au plus 16 caractères. Un champ vide affiche l’identifiant court. Une image JPEG ou PNG est réduite à 96 pixels et 32 Ko. Des portraits fournis sont proposés avant l’ajout d’une image personnelle. Un changement d’avatar part (en p2p) après 30 secondes sans nouveau changement.

La description accepte deux lignes et 32 caractères. À la réception, un profil hors limites est assaini et marqué **profil ajusté**.

## Salon et chat privé

Le salon relie les membres présents. Les participants sont rangés par identifiant de pair. Un pair dont le numéro de compatibilité diffère porte la pastille **incompatible** : la connexion directe n’est pas tentée. Un pair dont la version annoncée se termine par `dirty` porte la pastille **dirty**. Le survol précise que le binaire a été construit depuis un arbre Git modifié, et que cette annonce n’est pas vérifiée.

Le chat privé parle à un membre ou au bot. Si un endpoint compatible Ollama est configuré, le badge **LLM** indique si le modèle est prêt. Le profil **Expert** n’apparaît que si l’administrateur l’a défini. `/help` liste les commandes. `/clear` vide seulement la conversation avec le bot.

Tout membre peut utiliser `/mute` et `/unmute`. Les commandes de modération sont réservées au modérateur.

## Remise

En cas de coupure, le client retente un message pendant une heure. Dans le salon, seuls les membres présents à l’envoi sont destinataires. La pastille passe au vert quand chacun a accusé réception, et au rouge s’il en manque encore au bout d’une heure.

**Conserver les messages en attente sur disque** retrouve cette file après l’arrêt. L’option est désactivée par défaut. L’historique des conversations n’est pas restauré.

## Rédiger

Entrée ajoute une ligne. **Envoyer** publie. Gras, italique, souligné, barré, code, citations, listes, liens HTTPS, spoilers et tableaux sont pris en charge. **Ajouter une image** accepte JPEG et PNG, redimensionnés à 1 280 pixels et 200 Ko. Les GIF, les SVG et les images envoyées au bot sont refusés.

## Mur

Le mur d’une communauté n’affiche que ses publications. Il est chiffré sur le serveur. Le client montre les cinq plus récentes ; **Charger les messages plus anciens** en ajoute cinq.

- **Signaler** apparaît sur les publications des autres membres.
- **Supprimer** est disponible à l’auteur et au modérateur.
- Si le mur est réservé, seul le modérateur publie. Les réactions restent possibles.

Le détail des signalements est dans [Signalements](../moderateurs/REPORTS.md). La règle de publication est dans [Modération du mur](../moderateurs/WALL-MODERATION.md). Quand le badge **LLM** est vert, une publication peut être avertie, censurée, ou refusée avec retrait du droit de publier. Au niveau **Avertir**, le message est publié et le bot le signale au modérateur. Si la vérification échoue, le message n’est pas envoyé.

## Filtre de mots

Le salon, les chats privés et le bot masquent les mots de la liste de mots interdits. La liste active correspond à la langue de l’interface. Le serveur active ce filtre par défaut. Le modérateur peut le changer pour sa communauté. Le mur n’utilise pas ce filtre.

## Notifications

Un téléchargement terminé ou un message privé peut notifier : `notify-send` sous Linux, toast sous Windows. L’échec de l’outil reste silencieux.
