# Installation du serveur f2f

Le serveur est prévu pour Linux.

> **Pages liées :** [index de la documentation](../../README.md) · [configuration](CONFIG.md) · [mises à jour](UPDATES.md) · [proxy](PROXY.md) · [installation du client](../utilisateurs/INSTALL-CLIENT.md)

## Prérequis

- Linux et systemd
- Go 1.26.0 ou plus récent pour compiler
- Facultatif : endpoint compatible Ollama, et `smartctl` pour `/status`

## Installer

```bash
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o f2f-server ./cmd/server
sudo useradd -r -s /usr/sbin/nologin f2f
sudo mkdir -p /etc/f2f /var/lib/f2f
sudo chown f2f:f2f /var/lib/f2f
sudo cp f2f-server /usr/local/bin/
sudo cp examples/self-hosted/f2f-server.json /etc/f2f/server.json
sudo cp examples/self-hosted/f2f-server.service.example.txt /etc/systemd/system/f2f-server.service
sudo systemctl daemon-reload
sudo systemctl enable --now f2f-server
```

Vérifie avec `systemctl status f2f-server` et `curl http://127.0.0.1:8080/health`.

Adapte `/etc/f2f/server.json` avant le premier démarrage exposé. Les clés sont dans [Configuration](CONFIG.md). `-debug` ou `F2F_DEBUG=1` journalise méthode, chemin, statut et durée. Les jetons de webhook sont masqués.

## Une instance

Ne lance pas deux processus avec la même base. La présence, les quotas et les sanctions en mémoire appartiennent à un processus.

## Réseau

Le serveur ne relaie pas les fichiers.

| Port | À ouvrir |
| --- | --- |
| `443/tcp` | Oui, si un proxy termine le TLS. |
| `8080/tcp` | Seulement sur un réseau fermé, sans proxy. En production, il reste sur `127.0.0.1`. |
| `80/tcp` | Seulement pour obtenir un certificat Let’s Encrypt. |
| `11434/tcp` | Non. L’endpoint Ollama reste local ou sur un réseau d’administration. |
| port pair-à-pair des clients | Oui, entre clients, dès qu’ils ne sont pas tous sur le même réseau local. |

Sans `client_ports`, le client laisse le système choisir un port supérieur à 1024. Pour n’ouvrir qu’une plage connue, fixe `client_ports` puis ouvre ces ports. Le détail côté client est dans [Installation du client](../utilisateurs/INSTALL-CLIENT.md).

## Mise à jour

Arrête le service, sauvegarde la base, applique, puis redémarre. Le détail est dans [Mises à jour](UPDATES.md).

## Hébergement mutualisé

Une preuve de concept est archivée dans `docs/archives/SHARED-HOSTING.md`. Elle fonctionne, mais elle n’est pas applicable : exécuter `f2f-server` ne respecte pas les conditions de la plupart des hébergements mutualisés.
