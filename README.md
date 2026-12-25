<div align="center">

<img src="docs/logo.png" width="180" alt="XM Gatekeeper logo">

# XM Gatekeeper

**Self-hosted verification and anti-spam guard for Ingress Telegram communities.**

[![Release](https://img.shields.io/badge/release-v2.0.1-0ea5e9?style=flat-square)](CHANGELOG.md)
[![Framework](https://img.shields.io/badge/telego-1.14.0-3b82f6?style=flat-square&logo=telegram&logoColor=white)](https://github.com/mymmrac/telego)
[![Database](https://img.shields.io/badge/SQLite-WAL-003b57?style=flat-square&logo=sqlite&logoColor=white)](docs/architecture.md)
[![License](https://img.shields.io/badge/license-MITNC--1.0-22c55e?style=flat-square)](LICENSE)

[Features](#features) · [Preview](#mini-app-preview) · [How It Works](#how-verification-works) · [Administration](#group-administration) · [Quick Start](#quick-start) · [Architecture](#architecture) · [Docs](#documentation)

</div>

---

XM Gatekeeper protects Ingress Telegram supergroups from automated spam and drive-by raiders by combining a **self-hosted Telegram Mini App check** (faction emblem verification + [Cap](https://capjs.js.org/) proof-of-work) with **pre-rendered Ingress picture challenges**, per-group keyword and name filtering, raid mode, and durable SQLite-backed delivery.

Newcomers remain muted until verified, or for approval-gated groups, complete their check privately before admission.

---

## Features

- **Multi-Stage Verification:** Combines a Telegram Mini App faction check and self-hosted Cap proof-of-work browser challenge with a 6-panel (`A–F`) picture challenge supporting both item-label and item-function questions.
- **Zero External CAPTCHA or AI Dependencies:** Runs entirely self-hosted using pre-rendered offline board banks, SHA-256 asset manifest verification, and Telegram `file_id` caching.
- **Direct Joins & Private Join Requests:** Mutes self-joining members in-group until they pass two consecutive picture rounds, or screens join-request applicants privately with a single round after Cap verification.
- **Risk Control & Automated Moderation:** Per-group message keyword filtering (including edits and quoted text/polls) with 3-strike escalation (`1h mute → 24h mute → ban`) plus an instant, in-memory banned-name list (`/bannames`).
- **Raid Protection & Clean Group Chat:** One-command `/raid on` switches new arrivals to manual review; automatically removes join/leave service messages, expires group notices, and sends ban confirmations privately to administrators.
- **Language selection** for the Mini App and picture questions in English, Traditional Chinese and Simplified Chinese.
- **Go backend** with telego, a durable SQLite inbox and restartable verification state. Cap runs its upstream JavaScript SDK through Node.js.

---

## Mini App Preview

<div align="center">
<table>
  <tr>
    <th align="center">Welcome · English</th>
    <th align="center">Faction Check · Resistance draw</th>
    <th align="center">Faction Check · Enlightened draw</th>
    <th align="center">Browser Check · 简体中文</th>
  </tr>
  <tr>
    <td align="center"><img src="docs/screenshots/home.png" width="200" alt="Welcome page with English selected"></td>
    <td align="center"><img src="docs/screenshots/faction.png" width="200" alt="Traditional Chinese faction check that drew the Resistance emblem"></td>
    <td align="center"><img src="docs/screenshots/faction-enlightened.png" width="200" alt="Traditional Chinese faction check that drew the Enlightened emblem"></td>
    <td align="center"><img src="docs/screenshots/cap.png" width="200" alt="Simplified Chinese browser verification with Cap widget"></td>
  </tr>
</table>
</div>

---

## How Verification Works

```mermaid
flowchart LR
    A["New Arrival"] --> B{"Entry Path"}
    B -->|"Added by Admin"| Z["Admitted Immediately"]
    B -->|"Direct Join"| C["Muted in Group"]
    B -->|"Join Request"| D["Private Chat Prompt"]
    C --> E["Mini App: Faction Emblem + Cap PoW (if enabled)"]
    D --> E
    E --> F["Picture Challenge (Panels A–F)"]
    F -->|"Direct Join: 2 in a row"| G["Unmuted in Group"]
    F -->|"Join Request: 1 correct"| H["Join Request Approved"]
    F -->|"Help Requested / Raid Mode"| I["Manual Admin Review (/review)"]
    F -->|"Timeout or Attempts Exhausted"| J["Removed / Request Declined"]
```

### Member Flow

1. **Launch Verification:** Tap **Verify** in the bot's message. Switch languages anytime between **English**, **简体中文**, and **繁體中文**.
2. **Faction & Browser Check** *(when Cap Mini App is enabled)*: Type the English faction name displayed beneath the randomly drawn emblem (**Resistance** or **Enlightened**), then complete the Cap browser check. The Mini App waits until the first picture board is ready before returning the user to Telegram.
3. **Picture Challenge:** Select the matching panel (**A–F**). Where the image bank supports it, the bot asks item-function questions rather than simple item names.

### Entry Paths

| Entry Path | Challenge Location | Passing Requirement |
| --- | --- | --- |
| **Direct group join** | In-group (while muted) | **2** consecutive correct picture answers |
| **Join request** *(Cap enabled)* | Private chat with bot | Cap check + **1** correct picture answer |
| **Added by group administrator** | None | Admitted immediately |

### Challenge Rules

- **Session isolation:** Callback tokens are opaque, expiring, and bound to the newcomer's account; other group members cannot answer on their behalf.
- **Attempts & retries:** A wrong answer consumes an attempt, and retrying resets progress to round one.
- **No penalty for language or skips:** Switching languages or skipping a question preserves the current deadline without spending an attempt.
- **Separate stage deadlines:** The Mini App / Cap stage and the picture stage each have independent deadlines.
- **Escalation & cleanup:** Applicants needing human assistance can tap the **Help** button to enter `/review`. Delivered checks that time out or exhaust attempts can trigger automatic removal or join-request rejection.

---

## Group Administration

### 1. Required Bot Permissions

Promote the bot to **Administrator** in your supergroup with these three permissions:

| Permission | Purpose |
| --- | --- |
| **Ban users** | Mute newcomers during verification, apply strike mutes, and ban/remove failed or flagged users |
| **Invite users via link** | Approve or decline Telegram join requests |
| **Delete messages** | Remove keyword-matched spam, expired notices, and join/departure service messages |

### 2. Onboarding and commands

The group owner runs `/setup` in the group. Send `/group` privately to choose a group. Each management command checks Telegram permissions again.

| Command | Usage |
| --- | --- |
| `/status`, `/audit` | Show guard status and recent activity |
| `/settings` | Show settings. Change them with e.g. `/settings challengeTimeoutSec 90` or `/settings quarantine off` |
| `/review` | Approve, retry or decline a request |
| `/raid on`, `/raid off` | Route new arrivals to manual review or resume automatic checks |
| `/keywords`, `/bannames` | List entries. Append `add <keyword>` or `remove <keyword>` to edit |
| `/ban`, `/mute`, `/unban` | Use a reply, numeric ID or a recently observed and reconfirmed @username. Mute accepts durations such as `2h` |
| `/language`, `/help`, `/whoami` | Set verification language, view help or see your IDs |

The Go version uses text commands for settings and keyword changes. Older button callbacks are incompatible. Finish pending verifications before switching. Some administration replies are English only.

## Quick Start

Upgrading from 1.x? Follow the [migration notes](CHANGELOG.md#200) before replacing the running process.

### Prerequisites

- **Go 1.26.11+ and Node.js 24.12+** (tested runtime)
- A Telegram bot token from [@BotFather](https://t.me/BotFather)
- **Single-process rule:** Run exactly **one** bot process per SQLite database (do not use PM2 cluster mode or share one SQLite file across hosts)

### 1. Install Dependencies & Build the Image Bank

```sh
git clone https://github.com/imisshoenn/xm-gatekeeper.git
cd xm-gatekeeper

npm ci
npm run build
npm run assets:build
npm run boards:build -- assets/board-bank 40
npm run assets:validate
```

> [!IMPORTANT]
> The repository bundles **geometric demo artwork** for development and integration testing; it does **not** provide strong bot protection. For a live Ingress community, supply properly licensed Ingress artwork and build a larger board bank (e.g. 300+ boards). See [assets/README.md](assets/README.md) for manifest schema, provenance, and rebuild instructions.

### 2. Configure Environment

Create a private `.env` file and directories for SQLite storage:

```sh
cp .env.example .env
chmod 600 .env
mkdir -p data
```

Edit `.env` and set your `BOT_TOKEN` along with **absolute paths** for `DATABASE_PATH` and `ASSETS_DIR`:

```dotenv
BOT_TOKEN=123456:replace_with_your_bot_token
DATABASE_PATH=/absolute/path/to/xm-gatekeeper/data/guard.sqlite
ASSETS_DIR=/absolute/path/to/xm-gatekeeper/assets
```

### 3. Verify, Migrate & Start

```sh
npm run typecheck
npm test
npm run migrate
npm start
```

This starts XM Gatekeeper in **long-polling mode** using two picture rounds, ideal for local testing and evaluation.

### Enabling HTTPS Webhook & Cap Mini App (Production)

To enable the **Faction + Cap Mini App** stage, configure a reverse proxy with HTTPS in front of the local Go listener and uncomment all five webhook/Cap variables in `.env`:

```dotenv
WEBHOOK_URL=https://bot.example.com/tg/webhook
WEBHOOK_SECRET=<random-url-safe-secret-min-24-chars>
WEBHOOK_PORT=8788
CAP_PUBLIC_URL=https://bot.example.com/guard/verify
CAP_SECRET=<independent-random-url-safe-secret-min-32-chars>
```

Key requirements:
1. `WEBHOOK_URL` and `CAP_PUBLIC_URL` must share the same HTTPS origin and use distinct non-root paths.
2. `WEBHOOK_SECRET` and `CAP_SECRET` must be independent high-entropy values (e.g., `openssl rand -hex 32`).
3. Reverse-proxy `/tg/` and `/guard/` to `http://127.0.0.1:8788`, keeping the Go listener loopback-only and bypassing CDN caching or interactive proxy bot challenges on these routes.
4. Enable the **Main Mini App** in [@BotFather](https://t.me/BotFather) pointing to `CAP_PUBLIC_URL`, then restart the bot so it refreshes `has_main_web_app`.

For full reverse-proxy rules, PM2 supervision, backups, and rollback procedures, see [docs/deployment.md](docs/deployment.md). Using an AI coding agent to provision your server? Copy the ready-made checklist in [docs/assisted-setup.md](docs/assisted-setup.md).

---

## Architecture

See [architecture](docs/architecture.md) for the Go service, [deployment](docs/deployment.md) for PM2 and backups, [assets](assets/README.md) for offline picture generation and [security](SECURITY.md) for data handling and reporting.

## License & Disclaimer

Source code and original geometric demo artwork are licensed under the [MIT + NO CLAUDE License](LICENSE). See [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for third-party dependencies.

**XM Gatekeeper** is an unofficial community project and is not affiliated with, endorsed by, or sponsored by Niantic Spatial. *Ingress* and its associated artwork are trademarks and property of Niantic Spatial.

Earlier MIT releases and third-party contributions retain their [original MIT terms](LICENSE-MIT) where applicable. See [MITNC-1.0](https://mitnoclaude.org/) for the current project license.
