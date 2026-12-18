# f2f

[Français](README-FR.md) · [English](README-EN.md) · [Screenshots](docs/SCREENSHOTS.md)

![f2f](docs/f2f_alt.png)

Secure friend-to-friend (f2f) application.\
Centralized discovery, encrypted P2P, multi-community isolation.

Designed to be simple to deploy and usable on both the Internet and air-gapped networks.


## Features

- Background client + localhost web UI (port 1337)
- Live chat, permanent wall, private messages
- File search and resumable multi-source downloads
- Strict community isolation (CommunityID = SHA-256(name ‖ secret))
- Optional Ollama bot for assistance and moderation (**experimental**)
- IP blocklist and optional administrator-configured IPv4/IPv6 CIDR whitelist
- i18n (French default, English)
- UI templates (global, sanitized)

## Quick start

```bash
# Server
go run ./cmd/server -config examples/self-hosted/f2f-server.json

# Client
go run ./cmd/client -daemon
# UI: http://127.0.0.1:1337
# Communities and shares: ~/.config/f2f/f2f-config.json
```

## Documentation

| File | Content |
| --- | --- |
| docs/PROTOCOL.md | Protocol and endpoints |
| docs/INSTALL-SERVER.md | Server installation |
| docs/SHARED-HOSTING.md | Shared hosting (Passenger) and setup pitfalls |
| docs/INSTALL-CLIENT.md | Client installation |
| docs/ADMIN-GUIDE.md | Administrator guide |
| docs/USER-GUIDE.md | User guide |
| docs/MODERATOR-GUIDE.md | Community moderator guide |
| docs/WEBHOOKS.md | GitHub and Forgejo wall notices |
| docs/TEMPLATE-GUIDE.md | UI templates |
| docs/BUILD.md | Build and CI |
| docs/TODO.md | Roadmap |

## Status

Core features are ready for lab testing. The Ollama assistant is experimental and optional. UI templates are optional.\
Distributed backup is inactive; it does not copy data.\
Git update is experimental. Automatic checking is off by default, and the update button stays disabled.

## License

[YOLO](LICENSE) — do whatever you want.
