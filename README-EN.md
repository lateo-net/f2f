# f2f

[Français](README-FR.md)

![f2f](docs/f2f_alt.png)

Secure, lightweight, multi-community friend-to-friend (f2f) application.

Born from nostalgia and inspired by [WASTE](https://waste.sourceforge.net/), but with:

- Centralized discovery (HTTP server)
- Encrypted P2P traffic (AES-256-GCM)
- Background client + localhost web UI
- Private chat, group chat, wall, and file sharing
- Strict isolation between communities
- IP blocklist and administrator-configured IPv4/IPv6 CIDR whitelist
- Assistant using an Ollama-compatible endpoint (**experimental**) and UI templates

## Quick start

```bash
# Server
go run ./cmd/server -config examples/self-hosted/f2f-server.json

# Client
go run ./cmd/client -daemon
# UI: http://127.0.0.1:1337
# Communities and shares: ~/.config/f2f/f2f-config.json
```

> The server is intended for Linux. Forge workflows publish the Linux servers. Windows, FreeBSD, and macOS clients remain separate targets.

## Maturity

The core (presence, chat, wall, files, moderation, blocklist, i18n) is considered **ready for a first lab deployment**.

The integration with an **Ollama-compatible endpoint** (bot, local or remote) is still considered **experimental**. It is and will remain optional.

Client **updates** follow the policy set by the server administrator. The automatic check and automatic install boxes stay off by default, unless the administrator sets them. The mechanism remains **experimental** at this stage.

**Voice** is **experimental**.

The **distributed backup** feature is not yet available: declaring offers and requests is implemented, but data replication is not.

Before real production use:

- Use strong secrets (24+ characters)
- Set `allow_private` according to the environment (LAN/air-gap vs Internet)
- Put a reverse proxy (Nginx/Caddy) with TLS in front
- Watch logs and `/v1/metrics` (local connection)

## Documentation

The [documentation index](README.md) contains all the guides. The main pages are:

- [User guide](docs/utilisateurs/USER-GUIDE.md)
- [Communities](docs/utilisateurs/COMMUNITIES.md)
- [Files](docs/utilisateurs/FILES.md)
- [Chat and wall](docs/utilisateurs/CHAT.md)
- [Voice calls](docs/utilisateurs/VOICE.md)
- [Client installation](docs/utilisateurs/INSTALL-CLIENT.md)
- [Server installation](docs/administrateurs/INSTALL-SERVER.md)
- [Administrator guide](docs/administrateurs/ADMIN-GUIDE.md)
- [Server configuration](docs/administrateurs/CONFIG.md)
- [Build and CI](docs/developpement/BUILD.md)
- [TODO](docs/developpement/TODO.md)

## Principles

- The community secret never leaves the clients.
- File index is encrypted and compressed, pushed only at startup or when a directory is added.
- Fast search (trigrams above 20,000 files, priority to fast peers).
- Communities are strictly isolated (CommunityID = SHA-256(name ‖ secret)).
- Works on air-gapped LAN as well as on the Internet.

## License

[YOLO](LICENSE) — do whatever you want.
