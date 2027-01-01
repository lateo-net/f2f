# Limites des templates

> **Pages liées :** [guide des templates](TEMPLATE-GUIDE.md) · [protocole](../architecture/WALL.md)

Le client et le serveur refusent une archive qui dépasse l’une de ces limites.

| Contrôle | Limite |
| --- | --- |
| Signature ZIP | doit commencer par `PK` |
| Taille compressée | ≤ 1024 Ko |
| Taille décompressée totale | ≤ 1024 Ko |
| Nombre de fichiers | ≤ 8 |
| Contenu minimal | `index.html`, `style.css`, ou les deux |
| Noms autorisés | `index.html`, `style.css`, `template.json`, et des images `png`, `jpeg` ou `gif` |
| Une image | ≤ 1024 Ko, 8192 pixels de côté au plus |
| HTML + CSS stockés | ≤ 2048 Ko, images incluses |
| Chemin | `..` et noms cachés rejetés |

Les envois partagent une limite d’une requête par seconde et par adresse, avec une rafale de huit.

## Ingestion

Le serveur rejette notamment `<script>`, `<iframe>`, les gestionnaires d’événements, `javascript:`, `expression()`, `@import`, une image distante, et les échappements CSS `\\…`.

Balises autorisées : `div`, `span`, `p`, `h1`, `h2`, `h3`, `ul`, `ol`, `li`, `a`, `button`, `input`, `label`, `section`, `header`, `footer`, `nav`, `br`, `hr`, `strong`, `em`, `small`, `code`, `kbd`, `samp`, `pre`, `fieldset`, `img`.

Les liens `<a>` restent relatifs, de même origine, ou des ancres `#`.

## API

```bash
curl -X POST http://serveur:8080/v1/templates \
  -H 'Content-Type: application/json' \
  -d '{"name":"Sombre","author":"alice","css":"body { background: #1a1a1a; }"}'
```

Cet exemple n’est pas signé : le serveur le refuse. Le client ajoute `peer_id`, `timestamp`, `signature` et `public_key`. La signature couvre `template-upload|id` sous la portée `templates`.

- Liste : `GET /v1/templates`
- Détail : `GET /v1/template?id=...`
