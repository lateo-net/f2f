# Guide d’élaboration d’un template f2f (expérimental)

> **Expérimental.** Le système de templates est optionnel et peut évoluer.  
> Les templates sont globaux (non liés à une communauté) et strictement sanitizés.

Les templates personnalisent l’apparence de l’interface client.  
Ils sont **globaux** sur le serveur (non liés à une communauté).

## Séparation langue / template

- La **langue** (fr_FR, en_US) contrôle les textes.
- Le **template** contrôle la structure HTML et le CSS.
- Un template peut indiquer une langue préférée, mais le choix de l’utilisateur prime.

## Soumettre un template

### Depuis l’interface client (recommandé)

1. Section **Apparence** (distincte de la section Langue)
2. Sélectionne éventuellement le template actif dans la liste
3. À côté : indique un nom et sélectionne une archive `.zip` contenant :
   - `index.html` (optionnel)
   - `style.css` (optionnel)
4. Clique sur **Uploader une archive**

Le client envoie l’archive au serveur, qui l’extrait et la vérifie.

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

## Validation de l’archive

Le client et le serveur vérifient :

| Contrôle | Limite |
|----------|--------|
| Signature ZIP | doit commencer par `PK` |
| Taille compressée | ≤ 200 Ko |
| Taille décompressée totale | ≤ 500 Ko |
| Nombre de fichiers | ≤ 10 |
| Noms autorisés | uniquement `index.html`, `style.css`, `template.json` |
| Path traversal | `..` et noms cachés rejetés |
| Zip bomb | taille non compressée plafonnée |

Après extraction, le contenu passe par la sanitization HTML/CSS (voir plus bas).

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
| Taille > 100 Ko | — |

### Balises autorisées

`div`, `span`, `p`, `h1`, `h2`, `h3`, `ul`, `ol`, `li`, `a`, `button`, `input`, `label`, `section`, `header`, `footer`, `nav`, `br`, `hr`, `strong`, `em`, `small`, `code`, `pre`

Les liens `<a>` doivent rester relatifs ou des ancres (`#`).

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
