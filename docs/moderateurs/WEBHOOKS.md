# Webhooks de forge

GitHub et Forgejo peuvent publier une ligne sur le mur d’une communauté. Le secret de la communauté ne part pas dans le workflow. Seul le modérateur active l’adresse. L’administrateur peut couper ces webhooks avec `allow_hooks`. Les boutons disparaissent alors, et une adresse déjà créée cesse de recevoir des avis.

> **Pages liées :** [index de la documentation](../../README.md) · [guide du modérateur](MODERATOR-GUIDE.md) · [protocole](../architecture/WALL.md)

## Activer l’adresse

1. Ouvre **Paramètres**, dans la liste des communautés dont tu es le modérateur.
2. **Activer les notifications** affiche une adresse. C’est un secret, au même titre que le secret de la communauté. Ne la commite pas dans un dépôt.
3. **Nouvelle adresse** invalide l’ancienne. Les avis déjà en attente restent.
4. **Désactiver les notifications** oublie l’adresse et les avis en attente.
5. Si le serveur a déjà une adresse mais pas cet ordinateur (autre machine, ou rôle reçu par transfert), **Nouvelle adresse** en crée une. L’ancienne cesse de fonctionner.

Le client du modérateur recopie chaque avis sur le mur chiffré, au plus toutes les 30 secondes, tant que le bandeau du serveur est vert. La ligne est précédée de ⚙.

## Envoyer un texte

C’est l’appel à utiliser dans GitHub Actions et dans Forgejo Actions. `F2F_HOOK_URL` est l’adresse affichée, rangée dans les secrets du dépôt.

```yaml
- name: Mur f2f
  if: failure()
  run: |
    curl -fsS -X POST "$F2F_HOOK_URL" \
      -H 'Content-Type: application/json' \
      -d '{"text":"Échec du build sur main"}'
```

Le champ `text` fait au plus 500 caractères. Le corps de la requête fait au plus 64 Ko.

## Webhook natif

On peut aussi donner cette adresse à la forge, sans écrire le `curl`. Le type de contenu est JSON.

| Forge | Où | Événements utiles |
| --- | --- | --- |
| GitHub | Réglages du dépôt, Webhooks | Workflow runs, Releases |
| Forgejo | Réglages du dépôt, Webhooks | `workflow_run`, `release` |

Ce qui est publié :

- un `workflow_run` dont la conclusion est `failure` devient `Échec du workflow {nom} sur {branche}` ;
- un `release` dont l’action est `published` ou `created` devient `Nouvelle version {tag}` ;
- une URL n’est ajoutée que si elle est en `https`, courte, sans espace et sans identifiant ;
- les autres conclusions, les autres actions de release, et les autres événements (push, étoile, succès) répondent 204 et ne sont pas mis en file, pour que la forge ne recommence pas l’envoi ;
- un corps qui n’est pas du JSON répond 400.

Le texte libre (`{"text":"…"}`) reste le moyen de choisir soi-même la phrase, y compris pour un build réussi.

## Limites

- 16 avis acceptés par communauté et par heure. Au-delà, la forge reçoit 429 et rien n’est ajouté. Le compteur est en mémoire : un redémarrage du serveur le remet à zéro.
- 16 avis en attente au plus. Les plus anciens sont écartés.
- Environ 30 essais ratés par minute et par adresse IP. Un jeton deviné au hasard répond 404, puis 429.
- Le serveur voit le texte de l’avis jusqu’à ce que le client du modérateur le copie sur le mur chiffré. Il n’écrit ni le jeton ni ce texte dans ses logs. Il ne garde que l’empreinte SHA-256 du jeton.
- Si le client s’arrête entre la récupération de l’avis et sa publication, l’avis est perdu. S’il est fermé, les avis attendent dans la limite des 16.

## Ce qui ne transite pas

Le secret de la communauté, les noms de fichiers et le mur déjà chiffré ne sont pas envoyés à la forge. L’adresse du webhook ne permet pas de lire le mur ni de rejoindre la communauté.
