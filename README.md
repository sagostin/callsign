# CallSign PBX

A modern, multi-tenant cloud PBX platform built on FreeSWITCH with Vue 3 frontend and Go backend.

[![License](https://img.shields.io/badge/license-GPL--2.0-blue.svg)](LICENSE.md)
[![Go Version](https://img.shields.io/badge/go-1.25+-00ADD8.svg)](https://golang.org)
[![Vue Version](https://img.shields.io/badge/vue-3.5+-4FC08D.svg)](https://vuejs.org)

## Features

**Three Distinct Portals:**
- **User Portal** - WebRTC softphone, voicemail, call history, personal settings
- **Tenant Admin** - Extension management, routing, IVR, queues, devices, reporting
- **System Admin** - Multi-tenant management, SIP profiles, infrastructure monitoring

**Core Capabilities:**
- Complete telephony management (extensions, devices, routing)
- Advanced call features (queues, conferences, IVR, ring groups)
- Texting (SMS/MMS) through the carrier you choose, with shared inboxes
- Fax server with retries, email to fax and fax detection
- Call recording, with transcripts and summaries
- A browser phone that installs as an app and rings while it's closed
- Live operator panel, queue wallboard and call reports
- Several servers: a standby, or tenants spread over servers that share the load
- Device auto-provisioning
- A public API with scoped keys and event webhooks, for billing, property management, CRM and other outside systems

## Screenshots

![Tenant dashboard](docs/screenshots/tenant-overview.png)

| Browser softphone | Operator panel |
|---|---|
| ![Softphone](docs/screenshots/portal-softphone.png) | ![Operator panel](docs/screenshots/tenant-operator-panel.png) |

| Extensions | Visual IVR editor |
|---|---|
| ![Extensions](docs/screenshots/tenant-extensions.png) | ![IVR editor](docs/screenshots/tenant-ivr-form.png) |

| Queues and ring groups | Fax server |
|---|---|
| ![Queues](docs/screenshots/tenant-queues.png) | ![Fax server](docs/screenshots/tenant-fax.png) |

| Call detail records | Reports |
|---|---|
| ![Call detail records](docs/screenshots/tenant-cdr.png) | ![Reports](docs/screenshots/tenant-reports.png) |

| System dashboard | Tenants |
|---|---|
| ![System dashboard](docs/screenshots/system-dashboard.png) | ![Tenants](docs/screenshots/system-tenants.png) |

**[See the full screenshot tour →](docs/SCREENSHOTS.md)** (50+ screens across the user, tenant admin and system admin portals)

## Quick Start

On a server: `./configure.sh` asks a few questions, then builds and starts everything. See the [Trial Checklist](docs/TRIAL_CHECKLIST.md). For development:

```bash
# Clone repository
git clone https://github.com/sagostin/callsign.git
cd callsign

# Settings: .env is for docker compose, api/.env for the API run by hand
cp .env.example .env
cp api/.env.example api/.env
# Fill in the passwords and keys in both

# Start the database
docker compose up -d postgres

# Run the API
cd api && go run .

# Run the UI (new terminal)
cd ui && npm install && npm run dev
```

Access:
- User Portal: http://localhost:5173
- Admin Portal: http://localhost:5173/admin
- API: http://localhost:8080

## Documentation

- **[Screenshot Tour](docs/SCREENSHOTS.md)** - Every portal and feature, screen by screen
- **[ROADMAP](ROADMAP.md)** - What is built, deferred and next
- **[Feature matrix](docs/FEATURE_PARITY_PLAN.md)** - Every feature's status, and the order of work
- **[Product comparison](docs/PRODUCT_COMPARISON.md)** - CallSign next to four commercial phone systems, and what to build next
- **[Architecture](docs/ARCHITECTURE.md)** - System design and technical details
- **[Frontend Guide](docs/FRONTEND.md)** - UI development patterns
- **[API Reference](docs/API_REFERENCE.md)** - REST API documentation
- **[Setup Guide](docs/SETUP_AND_USAGE.md)** - Detailed installation instructions
- **[Trial Checklist](docs/TRIAL_CHECKLIST.md)** - What to try with a real carrier and real phones first
- **[FreeSWITCH Integration](docs/FREESWITCH_INTEGRATION.md)** - Telephony integration

## Project Structure

```
callsign/
├── api/                    # Go backend
│   ├── handlers/          # HTTP handlers
│   ├── models/            # GORM models
│   ├── services/          # Business logic
│   ├── middleware/        # Auth, logging, audit
│   └── router/            # Route definitions
├── ui/                     # Vue 3 frontend
│   ├── src/views/         # Pages
│   ├── src/components/    # Reusable components
│   ├── src/services/      # API client, WebSocket
│   └── src/layouts/       # Portal layouts
├── docs/                   # Documentation
├── install/               # FreeSWITCH and fail2ban on the host
├── docker/                # Docker configs
└── .claude/skills/        # AI assistant context
```

## Tech Stack

| Layer | Technology |
|-------|------------|
| Frontend | Vue 3 + Vite |
| Backend | Go + Fiber |
| Database | PostgreSQL 15 |
| Telephony | FreeSWITCH |
| Logging | Loki + Grafana |
| Analytics | ClickHouse (optional) |

## Development

### Prerequisites

- Go 1.25+
- Node.js 20+
- Docker & Docker Compose
- FreeSWITCH (or use provided Docker config)

### Running Tests

```bash
# Backend
cd api
go test ./...

# Frontend
cd ui
npm test
npm run build
```

[`ui/screens`](ui/screens/README.md) opens every page of a development server and reports common faults, with pictures.

### Contributing

1. Fork the repository
2. Create a feature branch (`git checkout -b feature/amazing-feature`)
3. Commit your changes (`git commit -m 'Add amazing feature'`)
4. Push to the branch (`git push origin feature/amazing-feature`)
5. Open a Pull Request

See [Contributing Guidelines](CONTRIBUTING.md) for details.

## License

GNU General Public License, version 2: see [LICENSE.md](LICENSE.md).

## Support

- **Issues**: [GitHub Issues](https://github.com/sagostin/callsign/issues)
- **Documentation**: [docs/](docs/)

## Acknowledgments

- [FreeSWITCH](https://freeswitch.com/) - Open source telephony platform
- [Fiber](https://gofiber.io/) - Express inspired web framework for Go
- [Vue.js](https://vuejs.org/) - Progressive JavaScript framework
- [Lucide](https://lucide.dev/) - Beautiful icons

---

**Note**: This project is under active development. See [ROADMAP.md](ROADMAP.md) and the [feature matrix](docs/FEATURE_PARITY_PLAN.md) for current status.
