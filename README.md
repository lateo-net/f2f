# f2f

[Français](README-FR.md) · [English](README-EN.md)

Secure friend-to-friend application. f2f means friend to friend, not face to face.\
Centralized discovery, encrypted P2P, multi-community isolation.

Designed to be simple to deploy and usable on both the Internet and air-gapped networks.

## Features

- Background client + localhost web UI (port 1337)
- Live chat, permanent wall, private messages
- File search and resumable multi-source downloads
- Strict community isolation (CommunityID = SHA-256(name ‖ secret))
- Optional Ollama bot for assistance and moderation (**experimental**)
- IP blocklist (bogons by default, private ranges allowed for air-gap)
- i18n (French default, English)
- UI templates (global, sanitized) (**experimental**)

## Quick start

```bash
# Server
go run ./cmd/server -config examples/f2f-server.json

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
| docs/INSTALL-CLIENT.md | Client installation |
| docs/ADMIN-GUIDE.md | Administrator guide |
| docs/USER-GUIDE.md | User guide |
| docs/MODERATOR-GUIDE.md | Community moderator guide |
| docs/WEBHOOKS.md | GitHub and Forgejo wall notices |
| docs/BUILD.md | Build and CI |
| docs/TODO.md | Roadmap |

## Status

Core features are ready for lab testing.\
Distributed backup is experimental.\
Git update is experimental. The settings button stays disabled. Automatic checking is off by default.

## License

[YOLO](LICENSE) — do whatever you want.