# Reverse proxy

Le serveur écoute par défaut sur `:8080`. En production, place-le derrière un proxy TLS, et fais écouter f2f sur `127.0.0.1:8080`.

> **Pages liées :** [guide administrateur](ADMIN-GUIDE.md) · [installation](INSTALL-SERVER.md)

Les exemples `examples/self-hosted/nginx.conf`, `examples/self-hosted/Caddyfile` et `examples/self-hosted/f2f-server-proxy.json` sont indicatifs. Valide-les avec `nginx -t` ou `caddy validate`.

| Environnement | Proxy |
| --- | --- |
| Internet | Caddy, certificat Let’s Encrypt |
| Air-gap ou LAN fermé | Nginx, certificats de l’entité |

## Règles communes

- Termine le TLS au proxy.
- N’expose pas `8080` directement.
- Réponds 403 sur `/v1/metrics`, `/v1/alert` et `/v1/blocklist/update`.
- Transmets `X-F2F-Proxy-Token` et `X-F2F-Client-IP`. Remplace le jeton d’exemple.
- Garde la lecture ouverte assez longtemps pour une transcription : l’exemple Nginx utilise 64 minutes.
- En air-gap, laisse `auto_bluetack_level1` à `false`.

## Nginx et SELinux

L’exemple active le TLS et, si besoin, un certificat client. Sur une distribution Red Hat en SELinux enforcing :

```bash
sudo semanage fcontext -a -t cert_t "/etc/pki/srv-certs(/.*)?"
sudo restorecon -Rv /etc/pki/srv-certs
sudo setsebool -P httpd_can_network_connect on
```

Les certificats et la clé privée sont en `cert_t`, la clé en mode `600`. Si le proxy écoute sur un port non standard, marque ce port `http_port_t`.

## Caddy

Caddy obtient et renouvelle le certificat. Le fichier d’exemple refuse les routes locales, puis transmet le reste vers `127.0.0.1:8080`.
