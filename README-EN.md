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
- Ollama assistant (**experimental**) and UI templates

## Quick start

```bash
# Server
go run ./cmd/server -config examples/self-hosted/f2f-server.json

# Client
go run ./cmd/client -daemon
# UI: http://127.0.0.1:1337
# Communities and shares: ~/.config/f2f/f2f-config.json
```

## Maturity

The core (presence, chat, wall, files, moderation, blocklist, i18n) is considered **ready for a first lab deployment**.

The **distributed backup** feature is **experimental**: it can declare offers and requests, but does not yet replicate data.

**Git update** is **experimental**. The button stays disabled. A checkbox, off by default, can only compare the declared repository with the local copy.

The **Ollama** integration (bot) is **experimental** and optional. UI templates are optional.

Before real production use:

- Use strong secrets (24+ characters)
- Set `allow_private` according to the environment (LAN/air-gap vs Internet)
- Put a reverse proxy (Nginx/Caddy) with TLS in front
- Watch logs and `/v1/metrics` (local connection)

## Documentation

| File | Content |
| --- | --- |
| `docs/PROTOCOL.md` | Protocol, isolation, encryption, endpoints |
| `docs/INSTALL-SERVER.md` | Server installation + systemd |
| `docs/SHARED-HOSTING.md` | Shared hosting (Passenger) and setup pitfalls |
| `docs/INSTALL-CLIENT.md` | Client installation (all OS) |
| `docs/ADMIN-GUIDE.md` | Admin guide (config, moderation, reverse proxy) |
| `docs/USER-GUIDE.md` | User guide (secrets, invitations, best practices) |
| `docs/MODERATOR-GUIDE.md` | Community moderator guide |
| `docs/WEBHOOKS.md` | Wall notices from GitHub or Forgejo |
| `docs/TEMPLATE-GUIDE.md` | UI template creation (global, sanitized) |
| `docs/BUILD.md` | Build and CI |
| `docs/TODO.md` | Roadmap |
| `examples/self-hosted/f2f-server.json` | Server config example |

## Principles

- The community secret never leaves the clients.
- File index is encrypted and compressed, pushed only at startup or when a directory is added.
- Fast search (trigrams above 20,000 files, priority to fast peers).
- Communities are strictly isolated (CommunityID = SHA-256(name ‖ secret)).
- Works on air-gapped LAN as well as on the Internet.

## License

[YOLO](LICENSE) — do whatever you want.
