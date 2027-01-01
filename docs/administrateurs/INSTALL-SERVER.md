# Installation du serveur f2f

Le serveur est prévu pour Linux.

> **Pages liées :** [index de la documentation](../../README.md) · [configuration](CONFIG.md) · [mises à jour](UPDATES.md) · [proxy](PROXY.md) · [installation du client](../utilisateurs/INSTALL-CLIENT.md)

## Prérequis

- Linux et systemd
- Facultatif : endpoint compatible Ollama
- Facultatif, pour les lectures du modérateur : `df` (`/info part`), `free` (`/info mem`), `smartctl` (résumé SMART de `/status`), `nvtop`, `nvidia-smi`, `amd-smi` ou `gpustat` (`/info gpu` ; `nvtop` sert aussi à la VRAM de `/status`)
- Facultatif, pour le contrôle du pare-feu : `firewall-cmd`, `nft`, `iptables` ou `ip6tables`
- Go 1.26.0 ou plus récent, seulement pour une compilation locale

## Binaire signé

Il est recommandé d'utiliser le binaire de la release signée. La signature Ed25519 couvre `manifest.json`. Le manifeste donne l’empreinte SHA-256 de chaque fichier. Les fichiers d’exemple restent ceux du dépôt.

La dernière release `stable` sera servie sous `https://github.com/lateo-net/f2f/releases/latest/download/`. 
> Aucune release stable n’a été publiée à ce jour, utilise la préversion.

La préversion signée `unstable` est disponible sous `https://github.com/lateo-net/f2f/releases/download/unstable/`. 
> Elle correspond à la toute dernière version du code, peut présenter diverses régressions et briser la compatibilité avec les précédentes versions.

| Machine | Fichier |
| --- | --- |
| Linux amd64 | `f2f-server-linux-amd64` |
| Linux arm64 | `f2f-server-linux-arm64` |

Télécharge `manifest.json`, `manifest.json.sig` et le fichier de la machine. Vérifie la signature, puis l’empreinte, avant d’installer le fichier.

Clé publique de release :

```text
-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEANwjDtQKfjjtDscdX1yLEK30fnwR1TaU3iTuku8o5ynk=
-----END PUBLIC KEY-----
```

Avec la préversion `unstable` et un serveur amd64 :

```bash
base=https://github.com/lateo-net/f2f/releases/download/unstable
curl -fsSLO "$base/manifest.json"
curl -fsSLO "$base/manifest.json.sig"
curl -fsSLO "$base/f2f-server-linux-amd64"
cat > f2f-release.pub <<'EOF'
-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEANwjDtQKfjjtDscdX1yLEK30fnwR1TaU3iTuku8o5ynk=
-----END PUBLIC KEY-----
EOF
openssl pkeyutl -verify -pubin -inkey f2f-release.pub -rawin -in manifest.json -sigfile manifest.json.sig
sha256sum f2f-server-linux-amd64
chmod +x f2f-server-linux-amd64
mv f2f-server-linux-amd64 f2f-server
```

`openssl` doit afficher que la signature est vérifiée. L’empreinte doit être celle de `f2f-server-linux-amd64` dans `manifest.json`. Une empreinte ou une signature qui ne correspond pas : n’installe pas le fichier.

## Installer

```bash
sudo useradd -r -s /usr/sbin/nologin f2f
sudo mkdir -p /etc/f2f /var/lib/f2f
sudo chown f2f:f2f /var/lib/f2f
sudo cp f2f-server /usr/local/bin/
sudo cp examples/self-hosted/f2f-server.json /etc/f2f/server.json
sudo cp examples/self-hosted/f2f-server.service.example.txt /etc/systemd/system/f2f-server.service
sudo systemctl daemon-reload
sudo systemctl enable --now f2f-server
```

Adapte `/etc/f2f/server.json` avant le premier démarrage exposé. Les clés sont dans [Configuration](CONFIG.md). `-debug` ou `F2F_DEBUG=1` journalise méthode, chemin, statut et durée. Les jetons de webhook sont masqués.

L’unité d’exemple restreint le processus. Elle lit `/etc/f2f` et n’écrit que dans `/var/lib/f2f`. Si le fichier de configuration n’est pas accessible en écriture, lance `f2f-server config sync` à part.

Différents outils comme `smartctl`, `nvtop`, `nvidia-smi`, `amd-smi` et `gpustat` ouvrent les disques ou les GPU. Dans l’unité d’exemple, `PrivateDevices=true` est en commentaire. Décommenter cette ligne cache ces périphériques au processus : le résumé SMART et la VRAM de `/status`, ainsi que `/info gpu`, indiquent alors que l’information manque. `/info temp` lit les capteurs exposés par le noyau.

> Le serveur fonctionne sans ces outils facultatifs. La commande concernée indique alors que l’information manque.

Vérifie avec `systemctl status f2f-server` et `curl http://127.0.0.1:8080/health`.

## Compilation locale

La compilation locale reste possible. Elle sort de la chaîne signée : le fichier obtenu n’est pas celui du manifeste, et un arbre modifié peut marquer la version `dirty`. Réserve-la au développement et autres tests, ou à une machine où tu acceptes ce risque.

```bash
go build -ldflags="-s -w $(bash scripts/version-ldflags.sh)" -o f2f-server ./cmd/server
```

Installe ensuite ce fichier comme ci-dessus.

## Une unique instance

Ne lance jamais deux processus avec la même base. La présence, les quotas et les sanctions en mémoire appartiennent à un processus.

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

Une preuve de concept est archivée dans `docs/archives/SHARED-HOSTING.md`. Elle fonctionne, mais elle n’est pas applicable : exécuter `f2f-server` ne respecte pas les conditions de la plupart des hébergements mutualisés : pour une installation sur internet, un VPS ou le self-hosting s'imposent.
