# Guide d’élaboration d’un template f2f

Les templates personnalisent l’apparence de l’interface et de la page `/voice`. Ils sont globaux sur le serveur et strictement filtrés.

> **Pages liées :** [index de la documentation](../../README.md) · [limites](TEMPLATE-LIMITS.md) · [signalements](../moderateurs/REPORTS.md) · [protocole](../architecture/WALL.md)

La langue contrôle les textes. Le template contrôle le CSS. Le choix de l’utilisateur prime sur une langue préférée.

## Créer une archive

Des archives d’exemple sont dans `examples/themes/`. **Light**, **Dark** et **Waste** restent les apparences incluses. Les noms Light, Dark et Waste sont réservés : un envoi sous l’un de ces noms est refusé.

1. Place `style.css`, et si besoin `index.html`, dans un dossier.
2. Cite les images par leur seul nom de fichier, par exemple `url(fond.jpg)`.
3. Compresse le dossier en `.zip`. Un nom caché est refusé.
4. Dans **Paramètres**, **Apparence**, saisis un nom, choisis l’archive, puis envoie-la.

L’interface et `/voice` n’appliquent que la feuille de style. Le HTML est vérifié et conservé, mais il n’est pas injecté. Au moment de l’envoi, chaque image citée est intégrée dans le CSS.

Le nom d’image commence par une lettre ou un chiffre. L’extension est `.png`, `.jpg`, `.jpeg` ou `.gif`.

## Choisir et envoyer

La liste vient du serveur. **light** est l’apparence d’origine. **dark** est un thème sombre inclus. **waste** est un thème inclus. Le client garde une copie des thèmes déjà récupérés. Tant que la révision des thèmes ne change pas, il ne relit pas la liste.

Le nom est capitalisé mot par mot. Deux dépôts du même nom ne laissent que le plus récent. `light`, `dark` et `waste` restent. Un thème déjà envoyé sous le nom Waste est masqué, puis retiré, au profit de l’apparence incluse. **Historique** montre au plus 25 lignes `add` ou `update` pour un thème envoyé.

## Signaler

**Signaler** est à côté de la liste, pour un thème envoyé. Le serveur garde l’identifiant du membre et la date, au plus 32 membres par thème. Le signalement ne retire pas le thème.

Le dépôt est signé. Le catalogue garde au plus 256 thèmes. Le détail des limites et des règles d’ingestion est dans [Limites des templates](TEMPLATE-LIMITS.md).

## Images et boutons

Pour un fond, place le fichier dans l’archive :

```css
body { background: url(fond.png) center / cover; }
```

Au moment de l’envoi, `fond.png` devient une adresse `data:`. Un SVG, une adresse `https://`, ou un fichier absent sont refusés.

Les boutons d’action utilisent `action-button` avec `action-secondary`, `action-primary`, `action-danger` ou `action-report`. Les groupes utilisent `action-row`.

La classe `attention` marque un contrôle qui a encore des éléments à consulter. Le bord et le pulse suivent `--attention`. Sans cette variable, ils suivent `--bot-switch-active`, puis le bleu de Light. Le fond et le texte restent ceux du thème.

## Bonnes pratiques

- Préférer le CSS.
- Garder le HTML minimal.
- Tester localement avant d’envoyer.
