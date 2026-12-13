# f2f

[Français](README-FR.md)

Secure, lightweight, multi-community friend-to-friend application. f2f means friend to friend, not face to face.

Born from nostalgia and inspired by [WASTE](https://waste.sourceforge.net/), but with:

- Centralized discovery (HTTP server)
- Encrypted P2P traffic (AES-256-GCM)
- Background client + localhost web UI
- Strict isolation between communities

## Quick start

```bash
# Server
go run ./cmd/server -config examples/f2f-server.json

# Client
go run ./cmd/client -daemon
# UI: http://127.0.0.1:1337
# Communities and shares: ~/.config/f2f/f2f-config.json
```

## Maturity

The core (presence, chat, wall, files, moderation, blocklist, i18n) is considered **ready for a first lab deployment**.

The **distributed backup** feature is **experimental**: it can declare offers and requests, but does not yet replicate data.

**Git update** is **experimental**. The button stays disabled. A checkbox, off by default, can only compare the declared repository with the local copy.

The **Ollama** integration (bot) and the **UI template system** are also **experimental** and entirely optional.

Before real production use:

- Use strong secrets (18+ characters)
- Set `allow_private` according to the environment (LAN/air-gap vs Internet)
- Put a reverse proxy (Nginx/Caddy) with TLS in front
- Watch logs and `/v1/metrics`

## Documentation

All exported functions and most internal functions have a Go docstring.

| File | Content |
| --- | --- |
| `docs/PROTOCOL.md` | Protocol, isolation, encryption, endpoints |
| `docs/INSTALL-SERVER.md` | Server installation + systemd |
| `docs/INSTALL-CLIENT.md` | Client installation (all OS) |
| `docs/ADMIN-GUIDE.md` | Admin guide (config, moderation, reverse proxy) |
| `docs/USER-GUIDE.md` | User guide (secrets, invitations, best practices) |
| `docs/MODERATOR-GUIDE.md` | Community moderator guide |
| `docs/WEBHOOKS.md` | Wall notices from GitHub or Forgejo |
| `docs/TEMPLATE-GUIDE.md` | UI template creation (global, sanitized) |
| `docs/TODO.md` | Roadmap |
| `examples/f2f-server.json` | Server config example |

## Principles

- The community secret never leaves the clients.
- File index is encrypted and compressed, pushed only at startup or when a directory is added.
- Fast search (trigrams above 20,000 files, priority to fast peers).
- Communities are strictly isolated (CommunityID = SHA-256(name ‖ secret)).
- Works on air-gapped LAN as well as on the Internet.

## License

[YOLO](LICENSE) — do whatever you want.
