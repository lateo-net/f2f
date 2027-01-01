# Guide du modérateur

Ce guide décrit le rôle du modérateur. Le parcours d’un membre est dans le [guide utilisateur](../utilisateurs/USER-GUIDE.md).

> **Pages liées :** [index de la documentation](../../README.md) · [signalements](REPORTS.md) · [modération du mur](WALL-MODERATION.md) · [webhooks](WEBHOOKS.md) · [bot](../administrateurs/BOT.md)

La personne qui crée la communauté en est le modérateur. Il n’y en a qu’un à la fois. L’interface dit **modérateur**. Dans les journaux et la base, le rôle reste `creator`.

Lorsque ton client est connecté, il renouvelle le secret tous les 32 jours. L’ancien secret reste utilisable jusqu’au renouvellement suivant. Ensuite, envoie une nouvelle invitation. Le serveur ne voit jamais le secret.

## Actions sur un participant

Dans le chat du bot, utilise le préfixe d’au moins 8 caractères du pair affiché par `/peers`, ou son pseudonyme exact s’il est unique. Ces commandes agissent sur la communauté ouverte. `/silence`, `/kick`, `/ban`, `/unban` et `/abdicate` demandent une confirmation.

| Commande | Effet |
| --- | --- |
| `/silence <id>` | Pendant 30 minutes, le serveur refuse les messages de chat et de mur. Le délai est en mémoire : un redémarrage l’oublie. |
| `/kick <id>` | Déconnexion immédiate. Le pair peut revenir. |
| `/ban <id>` | Exclusion durable, conservée en base. |
| `/unban <id>` | Rétablit l’accès. Si plusieurs bannis correspondent, précise le préfixe. |
| `/abdicate <id>` | Le pair en ligne devient modérateur. Une ligne sur le mur l’annonce. |

Le serveur n’accepte ces actions que du modérateur, et jamais contre lui-même. `/mute` et `/unmute` sont disponibles à tous les membres. Voir le [chat](../utilisateurs/CHAT.md).

## Mémoire des index

Si les index occupent 80 % ou plus de la mémoire réservée, un bandeau te le dit. Les autres membres ne le voient pas. S’il y a des avertissements de déploiement, le bouton **Avertissements** apparaît dans la barre supérieure, à côté de **Signalements**. Tant qu’il reste des avertissements, ce bouton se distingue et pulse jusqu’à l’ouverture de la fenêtre. La fenêtre les classe en Élevé, Modéré et Faible. Elle signale notamment une écoute hors boucle locale, l’absence de proxy, un port d’écoute non bloqué, un contrôle du pare-feu impossible, `allow_loopback`, `allow_private`, une liste d’adresses vide, des ports pair-à-pair libres, la création autorisée, une transcription sans proxy, une mise à jour HTTP, un endpoint d’inférence hors de la machine, ou `review_reported`. Un réglage attendu sur un LAN fermé reste indiqué, sans être présenté comme une faute. Les autres membres ne voient pas cette fenêtre. `/status` ajoute, pour toi seul, la RAM du serveur et la place des index en mémoire. Près de la limite, le bot rappelle que l’administrateur peut activer `persist_indexes`. Les seuils sont dans [Configuration](../administrateurs/CONFIG.md).

`/status` ajoute un résumé SMART si `smartctl` est disponible, et la VRAM si `nvtop` répond. Les détails par disque n’exposent ni chemin, ni numéro de série, ni modèle.

Les commandes `/info part`, `/info mem`, `/info gpu`, `/info load`, `/info temp` et `/info llm` ne sont proposées qu’à toi. `/info part` utilise `df`, `/info mem` utilise `free`. `/info gpu` essaie `nvtop`, `nvidia-smi`, `amd-smi`, puis `gpustat`, et se rabat sur les informations du noyau. `/info temp` lit les capteurs exposés par le noyau. `/info llm` indique aussi le modèle audio, ou « désactivé ». L’adresse de l’endpoint n’y figure pas. `/info api` reste proposé à tous les membres.

## Quitter et laisser le rôle

**Quitter** demande une confirmation. Avant le départ, le client écrit sur le mur que le rôle est libre. La communauté n’est pas supprimée. Les dossiers limités à cette communauté sont retirés.

Un membre encore présent reprend le rôle avec `/claim`, éventuellement suivi du nom affiché. Un autre nom est refusé. Le premier envoi qui réussit devient modérateur.

## Avis de forge

**Activer les notifications** crée une adresse secrète. Le mode d’emploi est dans [Webhooks de forge](WEBHOOKS.md). Ton client recopie les avis sur le mur chiffré. S’il est fermé, ils attendent sur le serveur, 16 au plus.

## Bonnes pratiques

- Préfère **Silence** ou **Kick** avant un **Ban**.
- Transfère le rôle avant de quitter, si la communauté doit garder un modérateur tout de suite.
- Ne colle pas l’adresse de forge dans un dépôt.
- Une règle de texte courte se relit mieux qu’un long règlement.
