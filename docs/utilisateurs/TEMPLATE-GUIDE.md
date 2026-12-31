# Guide d’élaboration d’un template f2f

Les templates personnalisent l’apparence de l’interface client et de la page `/voice`.  
Ils sont **globaux** sur le serveur (non liés à une communauté) et strictement filtrés.

> **Pages liées :** [index de la documentation](../../README.md) · [guide utilisateur](USER-GUIDE.md) · [guide du modérateur](../moderateurs/MODERATOR-GUIDE.md) · [protocole](../architecture/PROTOCOL.md)

## Séparation langue / template

- La **langue** (fr_FR, en_US) contrôle les textes.
- Le **template** contrôle la structure HTML et le CSS.
- Un template peut indiquer une langue préférée, mais le choix de l’utilisateur prime.

## Créer une archive

Des archives prêtes à envoyer sont dans `examples/themes/`. Elles servent d’exemple. Elles ne font pas partie des thèmes fournis avec le client : **Light** et **Dark** restent les deux apparences incluses.

Pour en préparer une :

1. Crée un dossier. Place-y `style.css`, et si besoin `index.html`.
2. Ajoute les images à côté de ces fichiers. Dans le CSS, cite-les par leur seul nom de fichier, par exemple `url(fond.jpg)`.
3. `template.json` est facultatif. Le nom enregistré est celui saisi dans le formulaire, pas celui de ce fichier.
4. Compresse le contenu du dossier dans une archive `.zip`. Seuls les noms autorisés sont acceptés. Un dossier dans l’archive ne change rien : seul le nom du fichier compte. Un nom caché est refusé.
5. Dans **Paramètres**, section **Apparence**, saisis un nom, choisis l’archive, puis envoie-la.
6. Après un envoi accepté, choisis le thème dans la liste. La page se recharge et applique le CSS.

L’interface et la page `/voice` n’appliquent que la feuille de style. Le HTML est vérifié et conservé, mais il n’est pas injecté dans la page. Au moment de l’envoi, chaque image citée est intégrée dans le CSS. Le navigateur ne va donc rien chercher ailleurs.

Le nom du fichier image commence par une lettre ou un chiffre, puis seulement des lettres, des chiffres, un point, un tiret ou un souligné. L’extension est `.png`, `.jpg`, `.jpeg` ou `.gif`.

## Soumettre un template

### Depuis l’interface client (recommandé)

1. Section **Apparence** (distincte de la section Langue)
2. La liste est remplie depuis le serveur. **light** est l’apparence d’origine du client (aucun CSS ajouté). **dark** est un thème sombre inclus pour essayer la fonction. Le choix s’applique tout de suite et recharge la page. Le client garde une copie des thèmes déjà récupérés ou envoyés : choisir un de ces thèmes applique cette copie, sans la retélécharger. Si le serveur ne répond plus, ces thèmes restent sélectionnables. Le serveur annonce la révision des thèmes au démarrage et lors d’un ajout ou d’un retrait. Le client compare alors les versions. Tant que cette révision ne change pas, il ne relit pas la liste. Si le thème actif a changé, il récupère la feuille de style puis recharge la page.
3. À côté : indique un nom et sélectionne une archive `.zip` contenant :
   - `index.html` (optionnel)
   - `style.css` (optionnel)
   - des images `png`, `jpeg` ou `gif` (optionnel), référencées par leur nom de fichier
4. Clique sur **Uploader une archive**. Après un envoi accepté, le nom et le fichier sont effacés.

Le client envoie l’archive au serveur, qui l’extrait et la vérifie. Le nom est capitalisé, mot par mot (`nuit bleue` devient `Nuit Bleue`). Deux dépôts du même nom ne laissent qu’une entrée, la plus récente, affichée avec cette capitale. Chaque enregistrement incrémente une version monotone ; la sauvegarde du thème, son historique et l’invalidation de l’aperçu sont transactionnels. Le client demande alors au serveur de supprimer l’autre avec une signature couvrant la liste des identifiants ; une suppression anonyme est refusée et une copie déjà modifiée par un autre dépôt n’est pas supprimée. `light` et `dark` restent, affichés `Light` et `Dark`. Un tiret ne sépare pas deux mots : le libellé garde ce tiret.

À côté de la liste, **Historique** apparaît pour un thème envoyé. Au survol, chaque ligne est `identifiant date add` ou `identifiant date update`. `add` est le premier enregistrement de cet identifiant. `update` est un nouvel envoi du même identifiant. Seules ces lignes sont conservées, au plus 25 : l’ancienne feuille de style reste supprimée. Les thèmes inclus, Light et Dark, n’affichent pas ce mot.

### Signaler un thème

**Signaler** est à côté de la liste, pour un thème envoyé. **Light** et **Dark** ne se signalent pas.

- Le serveur garde l’identifiant du membre et la date. Il ne garde pas une copie de la feuille de style pour ce signalement.
- Au plus 32 membres sont enregistrés par thème.
- Le signalement ne retire pas le thème.

### Ce que voit le modérateur

**Supprimer** n’est proposé que si l’administrateur a inscrit ce pair dans `theme_moderators`, et seulement si le thème a déjà été signalé. Sans signalement, le serveur refuse la suppression. Créer une communauté ne donne pas ce droit.

Dans **Signalements**, sous **Thèmes** :

- La ligne repliée se lit « Thème envoyé par … signalé par … le … : ».
- L’ouvrir montre l’utilisateur qui a envoyé le thème, le nom et l’aperçu préparé par le serveur. La feuille de style n’est pas affichée.
- **Ignorer** efface ces signalements et garde le thème.
- **Censurer** est le même retrait que **Supprimer**.

L’aperçu est un JPEG dont le plus grand côté fait au plus 480 pixels, aux proportions de l’image. Le serveur le crée au dépôt, puis toutes les 24 heures pour chaque thème qui n’en a pas encore. **Light** et **Dark** n’en ont pas.

### Qui a envoyé le thème

Le client signe le dépôt. Le serveur enregistre ce pair comme l’utilisateur qui a envoyé le thème, une seule fois. Le champ `author` reste un libellé libre. Un dépôt sans signature est refusé. Le catalogue garde au plus 256 thèmes envoyés. Un nouvel envoi du même identifiant reste accepté lorsque le catalogue est plein.

Le nettoyage d’un doublon de nom est une autre demande : il retire la copie plus ancienne, pas un thème signalé.

### Via l’API

```bash
curl -X POST http://serveur:8080/v1/templates \
  -H 'Content-Type: application/json' \
  -d '{
    "name": "Sombre",
    "author": "alice",
    "preferred_lang": "fr_FR",
    "css": "body { background: #1a1a1a; color: #eee; }",
    "html": "<div class=\"header\"><h1>f2f</h1></div>"
  }'
```

Cet exemple n’est pas signé : le serveur le refuse. Le client ajoute `peer_id`, `timestamp`, `signature` et `public_key`. La signature couvre `template-upload|id` sous la portée `templates`, où `id` est l’identifiant de la page déjà nettoyée.

## Limites acceptées

Le client et le serveur refusent une archive qui dépasse l’une de ces limites.

| Contrôle | Limite |
|----------|--------|
| Signature ZIP | doit commencer par `PK` |
| Taille compressée | ≤ 1024 Ko |
| Taille décompressée totale | ≤ 1024 Ko |
| Nombre de fichiers | ≤ 8 |
| Contenu minimal | `index.html`, `style.css`, ou les deux |
| Noms autorisés | `index.html`, `style.css`, `template.json`, et des images `png`, `jpeg` ou `gif` |
| Une image | ≤ 1024 Ko, 8192 pixels de côté au plus, fichier décodable |
| HTML + CSS stockés | ≤ 2048 Ko, images incluses |
| Chemin | `..` et noms cachés rejetés |
| Nom d’image | lettre ou chiffre au début, 49 caractères au plus avant l’extension |

Huit fichiers couvrent la page, la feuille de style, le manifeste et cinq images. Une image JPEG se compresse peu dans le zip : la limite de l’archive est donc la même que celle du contenu décompressé. Après intégration, le texte stocké peut atteindre le double, parce que l’image devient du base64.

Les envois d’archive et les contrôles d’image partagent une limite d’une requête par seconde par adresse, avec une rafale de huit, vérifiée avant la lecture du corps de la requête.

Après extraction, le contenu passe encore par les règles de sécurité ci-dessous.

## Récupérer

- Liste : `GET /v1/templates`
- Détail : `GET /v1/template?id=...`

## Règles de sécurité (ingestion)

Le serveur **rejette** tout template contenant :

| Interdit | Exemple |
|----------|---------|
| Balises dangereuses | `<script>`, `<iframe>`, `<object>`, `<embed>`, `<form>`, `<svg>` |
| Gestionnaires d’événements | `onclick=`, `onerror=`, `onload=` |
| URLs actives | `javascript:`, `vbscript:`, `data:text/html` |
| CSS dangereux | `expression()`, `behavior:`, `@import` |
| Balises hors whitelist | Tout ce qui n’est pas dans la liste ci-dessous |
| Taille > 2048 Ko | HTML et CSS une fois les images intégrées |
| Image distante | `url(https://…)`, SVG, `data:` autre qu’un PNG, JPEG ou GIF |
| Échappements CSS | les séquences `\\…` sont refusées ; les commentaires ne peuvent pas masquer une URL active |

Les liens `<a>` sont validés aussi sous forme non entre guillemets. Les échappements
HTML dans une cible de lien sont décodés avant le contrôle ; seuls les liens relatifs,
de même origine ou les ancres `#` sont acceptés.

### Balises autorisées

`div`, `span`, `p`, `h1`, `h2`, `h3`, `ul`, `ol`, `li`, `a`, `button`, `input`, `label`, `section`, `header`, `footer`, `nav`, `br`, `hr`, `strong`, `em`, `small`, `code`, `kbd`, `samp`, `pre`, `fieldset`, `img`

Les liens `<a>` doivent rester relatifs ou des ancres (`#`).

## Images

Le client applique la feuille de style à l’interface et à la page `/voice`. Le signe en haut de ces pages fait partie du client : **Light**, **Dark** et un thème envoyé le laissent visible. La feuille de style ne le remplace pas. Pour un fond ou une puce, place le fichier dans l’archive et écris dans `style.css` :

```css
body { background: url(fond.png) center / cover; }
```

Au moment de l’envoi, `fond.png` est remplacé par une adresse `data:`. Le navigateur ne va donc rien chercher ailleurs. Un SVG, une adresse `https://`, ou un fichier absent sont refusés. Une balise `<img src="fond.png">` dans `index.html` est intégrée de la même façon ; l’interface n’injecte aujourd’hui que le CSS.

## Classes de boutons partagées

Les boutons d’action standard utilisent `action-button` avec une variante `action-secondary`, `action-primary`, `action-danger` ou `action-report`. Les groupes d’actions utilisent `action-row`. Conservez ces classes dans les templates personnalisés : deux boutons portant le même libellé visible doivent avoir la même variante, quel que soit leur emplacement. Les contrôles spécialisés (onglets, icônes, avatar, options de vote) conservent leurs propres classes. Si vous personnalisez les couleurs, définissez les variantes dans `style.css` plutôt que de modifier les sélecteurs de position. La classe réutilisable `hover-border` change uniquement la couleur de la bordure au survol ou au focus, sans épaisseur ni arrière-plan ; elle est réservée aux options de sondage pour l’instant.

## Bonnes pratiques

- Préférer le CSS pour les thèmes (plus sûr et plus simple).
- Garder le HTML minimal.
- Tester localement avant de soumettre.
- Indiquer une `preferred_lang` si le template contient du texte en dur.

## Langues

Fichiers embarqués :
- `internal/i18n/locales/fr_FR.json` (défaut)
- `internal/i18n/locales/en_US.json`

L’utilisateur choisit la langue dans l’interface (Paramètres).
