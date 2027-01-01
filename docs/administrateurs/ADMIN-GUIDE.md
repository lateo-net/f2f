# Guide administrateur f2f

Ce guide s’adresse à la personne qui exploite le serveur.

> **Pages liées :** [index de la documentation](../../README.md) · [installation](INSTALL-SERVER.md) · [configuration](CONFIG.md) · [mises à jour](UPDATES.md) · [proxy](PROXY.md) · [bot](BOT.md)

## Rôle

- Déployer le serveur de découverte et de signalisation.
- Régler la politique globale, la blocklist et les journaux.
- L’administrateur ne voit ni les secrets de communauté, ni les fichiers, ni le mur en clair.

Le renouvellement du secret est fait par le client du modérateur, au plus tous les 32 jours. Le serveur conserve les clés publiques courante et précédente, plus un blob opaque.

## Commandes

Les options `-config` et `-debug` précèdent la sous-commande.

```text
f2f-server help
f2f-server ls
f2f-server ps
f2f-server rm <community-id> --yes [--force]
f2f-server stop
f2f-server reload
f2f-server update check
f2f-server update apply
f2f-server update rollback
f2f-server config sync
f2f-server config show
f2f-server config safety
f2f-server metrics
```

`config show` affiche les valeurs actives dans un tableau ASCII, après le fichier, les variables et les normalisations. Le jeton de proxy y figure seulement comme défini ou absent. `config safety` reprend, dans un tableau ASCII, les avertissements de déploiement montrés au modérateur. `metrics` imprime aussi des tableaux ASCII. Ces commandes ne démarrent pas le serveur. `config show`, `config safety` et `metrics` n’écrivent pas le JSON.

`rm` exige `--yes`, et `--force` si des membres sont actifs. Le point d’administration écoute seulement en boucle locale, avec un jeton dans un fichier `0600` à côté de la base. Ce jeton n’est pas journalisé.

`SIGTERM`, `SIGHUP` et l’interruption arrêtent le serveur. Derrière un proxy local, `SIGHUP` est ignoré.

## Sécurité

- 8 échecs de signature verrouillent progressivement l’adresse, de 5 minutes à 24 heures.
- L’index et le mur sont stockés chiffrés. Le serveur ne conserve pas le secret.
- Un avis de forge en attente reste lisible jusqu’à sa publication. Voir [Webhooks](../moderateurs/WEBHOOKS.md).
- `ip_whitelist` limite les adresses sources. Derrière un proxy local, `F2F_PROXY_TOKEN` autorise la lecture de `X-F2F-Client-IP`.
- Place le serveur derrière un proxy TLS. Le détail est dans [Proxy](PROXY.md).
- `allow_hooks`, `allow_transcribe` et `allow_files` coupent les webhooks de forge, la transcription, et la recherche avec le partage de fichiers. Le modérateur ouvre **Avertissements** dans la barre supérieure : tant qu’il reste des avertissements, le bouton se distingue et pulse jusqu’à l’ouverture de la fenêtre. La fenêtre classe par gravité l’écoute, le proxy, le pare-feu, les adresses, les ports, la création, la transcription, les mises à jour, l’endpoint d’inférence et `review_reported`.

## Journaux

```bash
journalctl -u f2f-server -f
```

Le bloc de démarrage commence chaque ligne par `[config]`. Le serveur journalise arrivées, départs, changements d’adresse ou de pseudonyme, et la réception d’un index. Il n’écrit ni secret, ni texte de mur, ni prompt de modération. Un changement de version ou de compatibilité est journalisé au plus une fois toutes les 32 secondes pour un même pair.

Les rechargements fréquents du mur sont limités à une ligne par adresse, communauté et minute. Au défaut de 4 096 enregistrements, `wall reload spam` apparaît au-delà de 72 lectures par minute. Les échantillons de métriques de plus de 30 jours sont purgés toutes les 6 heures.

## Sauvegarde

Arrête le serveur avant de copier la base. En mode WAL, `f2f.db-wal` et `f2f.db-shm` complètent `f2f.db` tant qu’il tourne.

```bash
sudo systemctl stop f2f-server
sudo cp /var/lib/f2f/f2f.db /var/lib/f2f/f2f.db.bak
sudo systemctl start f2f-server
```

La base conserve créateurs, bans, restrictions de publication, paramètres, thèmes et mur chiffré. Les migrations s’appliquent au démarrage.

## Dépannage

| Problème | Piste |
| --- | --- |
| Les clients ne voient pas les pairs | `curl http://127.0.0.1:8080/health` |
| Le bot ne répond pas | Vérifier `OLLAMA_URL` et l’endpoint |
| Trop de verrouillages | Vérifier les horloges |
| Air-gap | Laisser `auto_bluetack_level1` à `false` et utiliser un fichier local |
