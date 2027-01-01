# Mises à jour

> **Pages liées :** [guide administrateur](ADMIN-GUIDE.md) · [configuration](CONFIG.md) · [installation](INSTALL-SERVER.md)

## Clients

Le serveur publie seulement la politique. Il ne sert pas les binaires.

- Sans `client_updates`, un serveur Internet utilise GitHub, `https://github.com/lateo-net/f2f`. Le canal reste libre ; le client utilise `stable` tant que l’utilisateur n’a rien choisi.
- Sur un serveur en LAN (`allow_private`), la forge par défaut est ForgeJo et l’adresse reste vide. Les mises à jour attendent cette adresse.
- `source` vaut `forge` ou `custom`. `custom` n’accepte qu’une adresse privée ou LAN.
- `channel` omis laisse le choix entre `stable`, `unstable` et `dev`. Une valeur présente verrouille le canal. `dev` demande `forge`.
- `http` exige `"allow_http": true`. La signature et l’empreinte restent exigées.
- `auto_check` et `auto_install` omis laissent le choix, décoché par défaut. `auto_install` demande `auto_check`.
- `"enabled": false` coupe les mises à jour.

`GET /v1/info` publie cette politique. Le client garde la dernière politique valide si le serveur ne répond plus, pour la même adresse.

## Source personnalisée

Une source `custom` lit un serveur de fichiers, sans forge. Recopie ces deux clés dans le JSON du serveur. Le même fragment est dans `examples/self-hosted/f2f-updates-custom.json`.

```json
{
  "client_updates": {
    "enabled": true,
    "source": "custom",
    "forge": "",
    "url": "https://192.168.1.8/f2f",
    "allow_http": false
  },
  "server_updates": {
    "enabled": true,
    "source": "custom",
    "channel": "stable",
    "forge": "",
    "url": "https://192.168.1.8/f2f",
    "allow_http": false
  }
}
```

Prérequis :

- `forge` reste vide. Le canal `dev` est réservé à `forge`. Pour les clients, `stable` et `unstable` restent disponibles.
- L’adresse est `https`, ou `http` avec `"allow_http": true`. Elle n’a ni identifiant, ni requête, ni fragment, et tient en 300 caractères.
- L’hôte est une adresse privée, locale, ou sur un préfixe de la machine qui télécharge. Un nom doit résoudre uniquement vers de telles adresses. Une redirection suit la même règle.
- Les clients et le serveur doivent joindre cette adresse. Le serveur de communauté ne sert pas ces fichiers.
- Le serveur de fichiers publie `{url}/stable/` et `{url}/unstable/`. Chaque dossier contient `manifest.json`, `manifest.json.sig`, et les binaires nommés dans le manifeste, à côté du manifeste.
- Le manifeste est celui d’une release signée. La clé publique est dans le client et le serveur. La signature, l’empreinte, et un numéro `seq` plus récent que le dernier accepté restent exigés. Un binaire peut atteindre 64 Mio.

## Serveur

La politique `server_updates` est locale. Elle n’est pas publiée par `GET /v1/info`. Le canal par défaut est `stable`. `dev` est refusé. Il n’y a pas d’installation automatique.

```bash
f2f-server -config /etc/f2f/server.json update check
sudo systemctl stop f2f-server
sudo cp /var/lib/f2f/f2f.db /var/lib/f2f/f2f.db.bak
sudo f2f-server -config /etc/f2f/server.json update apply
sudo systemctl start f2f-server
```

- Arrête le serveur avant `apply` ou `rollback`.
- Sauvegarde la base avant `apply`. Un ancien binaire peut refuser une base déjà migrée.
- `update apply` vérifie la signature et l’empreinte, conserve l’ancien binaire en `.prev`, et ne redémarre pas le serveur.
- `update rollback` remet `.prev` seulement si le schéma n’a pas changé. Sinon, restaure aussi la sauvegarde.
- L’unité systemd d’exemple ne peut pas remplacer `/usr/local/bin/f2f-server`. Lance `apply` hors du service.
- Un binaire lancé par `go run` est refusé.
- Un manifeste plus ancien que le dernier numéro accepté est refusé.

Les variables correspondantes commencent par `F2F_CLIENT_UPDATE_` et `F2F_SERVER_UPDATE_`.
