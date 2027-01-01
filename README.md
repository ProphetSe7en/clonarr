# Clonarr

![GitHub Release](https://img.shields.io/github/v/release/ProphetSe7en/clonarr?label=latest) ![GitHub last commit](https://img.shields.io/github/last-commit/ProphetSe7en/clonarr/main?label=last%20commit)

Sync, build and manage quality profiles and custom formats for Radarr and Sonarr, powered by TRaSH-Guides. Everything happens in the browser: no YAML, no command line.

Start from a TRaSH-Guides profile or build your own, change what you want, preview exactly what will be written, and sync it to as many Radarr and Sonarr instances as you run. Clonarr keeps the profiles up to date when the guide changes, and can tell you, or fix it, when someone edits a profile directly in Radarr or Sonarr.

Clonarr also works on the library itself: it can rename your files to match your naming scheme, search your library for better releases a few at a time, and show what your library holds on an Overview page.

![Clonarr preview](docs/images/clonarr-preview.gif)

New to Clonarr? The [Getting Started guide](docs/GETTING-STARTED.md) walks you from a fresh install to a synced profile.

## Features

The menu has three parts: **Library** (your library and what you sync to it), **Tools** and **Clonarr** (the app itself). It sits in a sidebar by default, or in a bar along the top if you prefer (Settings > Display).

### Overview

- **Overview:** what your library holds per instance, in cards: totals, what is missing, resolution, source, HDR and Dolby Vision, audio, files below the minimum score, recent Upgrade Search runs, and when automatic rename runs next. Pick which cards you see.

### Profiles

- **Add Profiles:** every TRaSH-Guides quality profile as a card, with what you get from it. **Use this profile** opens it in the profile editor.
- **Profile editor:** see every custom format and score the profile uses, change scores, cutoff, language and upgrade settings. **Customize this profile** also lets you add guide custom formats that are not part of the profile, or remove ones that are. Your changes are stored on the sync rule; the guide profile itself is never changed.
- **Dry-run:** shows what will be created, updated or left alone before anything is written to Radarr or Sonarr.
- **Manage Profiles:** all your sync rules per instance, with status, auto-sync switch and actions. Export a rule to a file and import it into another Clonarr.
- **Clone:** copy a profile, with all your changes, to the same instance under a new name or to another instance of the same type. If the name is already taken there, choose to update that profile (with a preview first) or give the copy another name.
- **History:** every sync is recorded with what changed (custom formats, scores, qualities, settings), and you can roll back to an earlier state.
- **Compare and adopt:** compare a profile that already exists in Radarr or Sonarr with a TRaSH-Guides profile, see what is missing, wrong or extra, and take it over as a Clonarr sync rule.

### Custom Formats

- **Browse:** every TRaSH-Guides custom format by category, with descriptions and conditions. **+ Add to Arr** sends a single custom format to an instance.
- **Your own custom formats:** create, import or clone one, and sort them into your own categories. They show up in the profile editor under **My custom formats**.
- **In use:** the custom formats Clonarr manages on an instance, which profiles use them, and which have a guide update or a change made in Radarr or Sonarr.

### Media Management

- **Quality Definitions:** the guide's file sizes per quality, or your own values, with optional auto-sync.
- **Quality sizes on Sonarr v5:** Sonarr v5 keeps sizes on each quality profile, so the profile editor gets a **Quality size** tab: follow the size set the guide names for the profile, pick a set, or use your own values.
- **Naming:** the guide's folder and file naming schemes, including Plex, Emby and Jellyfin variants. Each naming format can be kept in sync automatically.
- **Rename:** check which files and folders would get a new name under your naming scheme, pick what to rename, and rename it through Radarr or Sonarr. Every old name is logged. Rename can also run daily, weekly or monthly; changes that need a look first are left for you.
- **Upgrade Search:** search your library for better releases a few at a time, until everything has been searched, then start over. Filter by cutoff, missing, tags and more, see the next run before it happens, run it now or every few hours, and follow each grab until it imports. Only one instance searches at a time, so your indexers are not searched twice at once.

### Keeping things up to date

- **Auto-sync** (Settings > Auto-sync): Clonarr checks for guide updates on a schedule (every 24 hours by default). You choose what happens when something changed: **Apply automatically**, **Just notify me** so you can review it first, or **Wait before applying** for a delay you set. Checking for edits made directly in Radarr or Sonarr is opt-in on the same page. Auto-sync can be paused per instance.
- **Notifications:** Discord, Gotify, Pushover, ntfy and Apprise. For each one you pick which events it gets: sync success and failure, cleanup, guide updates, the weekly changelog, changes made directly in Radarr or Sonarr, naming updates, Upgrade Search runs and automatic rename runs.

### Tools

- **Maintenance:** back up and restore custom formats and profiles, and clean up an instance: duplicate and unused custom formats, scores left on formats Clonarr does not sync, orphaned scores, unused quality profiles, and bulk delete with a keep list.
- **Advanced** (off by default, Settings > Advanced):
  - **Profile Builder:** build a profile from scratch, or import Recyclarr YAML, TRaSH JSON or a Clonarr export.
  - **Scoring Sandbox:** paste release names, or search through Prowlarr, and see which custom formats match and what each release scores against a profile.
  - **CF Group Builder:** group custom formats that belong together, mark which are required, and link the group to quality profiles.

### Clonarr

- **Instances:** as many Radarr and Sonarr instances as you like. The switch at the top moves between Radarr and Sonarr; each page has its own instance picker.
- **Local source:** read the guide data from a folder of your own instead of the TRaSH-Guides repository, so your own score edits are never overwritten.
- **Display:** system, light or dark theme, UI size, content alignment and navigation style. Times are shown in your own locale.
- **Security:** login, trusted networks and proxies, API key, and hosting under a subpath. See [Authentication and security](docs/AUTHENTICATION.md).
- **Backup & Restore:** backups of each instance and of Clonarr itself, on a schedule or by hand, kept in `/config/backups` and restored with a preview of what changes.

## Quick start

### Unraid

Search for **clonarr** in the Apps tab and click Install. The web UI is at `http://your-unraid-ip:6060`, settings are stored in `/mnt/user/appdata/clonarr`. To update, use **Force Update** on the container in the Docker tab.

### Docker

```bash
docker run -d \
  --name clonarr \
  --restart unless-stopped \
  -p 6060:6060 \
  -v /path/to/config:/config \
  -e TZ=Europe/Oslo \
  ghcr.io/prophetse7en/clonarr:latest
```

### Docker Compose

```yaml
services:
  clonarr:
    image: ghcr.io/prophetse7en/clonarr:latest
    container_name: clonarr
    restart: unless-stopped
    ports:
      - "6060:6060"
    environment:
      - TZ=Europe/Oslo
      - PUID=99
      - PGID=100
    volumes:
      - ./clonarr-config:/config
```

### First run

1. Open `http://your-host:6060`. On the first visit you create an admin account.
2. Add your Radarr and Sonarr instances under **Settings > Instances** (URL and API key).
3. Go to **Profiles > Add Profiles**, pick a profile and click **Use this profile**.

The TRaSH-Guides data is downloaded on first start and refreshed every 24 hours. **Pull**, at the bottom of the sidebar, fetches updates right away.

## Configuration

### Environment variables

| Variable | Default | Description |
|----------|---------|-------------|
| `TZ` | `UTC` | Container time zone |
| `PUID` | `99` | User ID for file ownership |
| `PGID` | `100` | Group ID for file ownership |
| `PORT` | `6060` | Web UI port inside the container |
| `CONFIG_DIR` | `/config` | Where settings, profiles and history are stored. If you change it, mount that path as a volume. |
| `DATA_DIR` | `${CONFIG_DIR}/data` | Where the TRaSH-Guides data is kept. Usually left as is. |
| `URL_BASE` | *(empty)* | Path prefix for hosting under a subpath, such as `/clonarr`. Can also be set in Settings > Advanced > URL Base; when set here, it overrides and locks that field. |
| `TRUSTED_NETWORKS` | *(empty)* | Lock **Trusted Networks** from the container side. Comma-separated IPs or CIDRs. When set, the field in Settings cannot be changed from the web UI. |
| `TRUSTED_PROXIES` | *(empty)* | Lock **Trusted Proxies** from the container side. IPs, CIDRs or hostnames. Only needed behind a reverse proxy. |

All variables are optional.

### Volumes and ports

| | |
|---|---|
| `/config` | Settings, profiles, sync history and the TRaSH-Guides data |
| `6060` | Web UI |

The container has a healthcheck that checks that the web UI answers.

## How it works

Clonarr downloads the [TRaSH-Guides](https://github.com/TRaSH-Guides/Guides) repository and reads its custom formats, quality profiles, custom format groups and scores. What you sync is sent to Radarr and Sonarr through their own API. Your sync rules live in `/config/clonarr.json`, and each profile you build is a JSON file in `/config/profiles/`.

Always run a **Dry-run** first when you try something new, and keep backups of your Radarr and Sonarr settings. Clonarr is tested against real instances, but it writes to them, so use it with care.

## Support

- **Discord:** [#clonarr](https://discord.com/channels/492590071455940612/1495685561552207913) on the [TRaSH-Guides Discord](https://trash-guides.info/discord), under Community Apps.
- **Bugs and feature requests:** [GitHub issues](https://github.com/prophetse7en/clonarr/issues).
- **Security issues:** see [SECURITY.md](SECURITY.md).

## Acknowledgments

- **[TRaSH-Guides](https://trash-guides.info/):** all custom formats, quality profiles, scores and naming schemes. Clonarr is a front end for their work.
- **[Recyclarr](https://github.com/recyclarr/recyclarr):** Clonarr imports Recyclarr YAML configs, including include files.
- **[Notifiarr](https://notifiarr.com/):** inspiration for the sync rules and the profile sync workflow.
- **[riyu963's scripts](https://github.com/riyu963/Scripts):** the rename and upgrade search logic is based on them, used with permission.
- **[Radarr](https://radarr.video/) and [Sonarr](https://sonarr.tv/):** the API Clonarr syncs through, and the release parser the Scoring Sandbox uses.

## Development

Clonarr is developed with active AI assistance (Claude, Anthropic) under human direction. Design decisions, code review, testing against real Radarr and Sonarr instances, and releases are done by ProphetSe7en. Issues and pull requests are reviewed by a person. See [Development notes](docs/DEVELOPMENT.md) for working on the code.

## Sponsoring

Clonarr is free and open source. If you like it and want to support its development, you can sponsor it on [GitHub Sponsors](https://github.com/sponsors/ProphetSe7en) or [Ko-fi](https://ko-fi.com/prophetse7en), once or monthly. Thank you either way.

## License

[MIT](LICENSE)
