# Authentication and security

Clonarr's login settings work like the Security panel in Radarr and Sonarr. Everything below is under **Settings > Security**.

## First run

On the first visit Clonarr asks you to create an admin account. The password needs at least 10 characters and at least two of: upper case, lower case, digits, symbols. Passwords of 16 characters or more skip that rule, so a passphrase like `correct horse battery staple` works. The maximum is 72 characters.

The password is stored as a bcrypt hash in `/config/auth.json`, never in plain text. Logins survive a container restart.

## Login settings

**Authentication**, how you log in:
- **Forms** (default): a login page and a session cookie. The session lasts 30 days by default; you can change that under **Session TTL**.
- **Basic**: the browser's own login popup. Use this when a reverse proxy in front of Clonarr already handles login.
- **None**: no login at all. Anyone who can reach the port has full access, so Clonarr asks for your password before it turns this on. Only use it on a host nothing else can reach.

**Authentication Required**, who has to log in:
- **Disabled for Trusted Networks** (default): devices on your trusted networks go straight in without the login page.
- **Enabled**: everyone logs in, including devices on your own network.

## Trusted networks

By default, trusted means every private address range: your home network, VPN ranges, other containers on the same host, and the machine itself. **Every device in that list gets full access without a password.**

To narrow it, list the networks or devices you want in **Trusted Networks**:
- `192.168.0.0/24`: a whole home network
- `10.0.0.0/24`: a WireGuard tunnel
- `192.168.0.5/32`: one device

To make sure nobody can change this from the web UI, set the `TRUSTED_NETWORKS` environment variable in your Unraid template or Compose file. The field in Settings is then locked, and the list can only be changed by editing the template and restarting.

## API key

Each install has an API key, shown under **Settings > Security**, where you can also generate a new one. Send it as a header:

```
X-Api-Key: <your-key>
```

or as `?apikey=<your-key>` in the URL (this ends up in access logs and browser history, so prefer the header).

Use it for dashboards, Uptime Kuma and scripts. A request with a valid key does not need to log in. For a ready-made [Homepage](https://gethomepage.dev) widget, see [homepage-widget.md](homepage-widget.md).

## Behind a reverse proxy

Behind SWAG, Traefik, Caddy, Authelia or similar:
1. Add the proxy under **Trusted Proxies** (IP, CIDR or hostname), or lock it with the `TRUSTED_PROXIES` environment variable.
2. Make sure the proxy sends `X-Forwarded-For` and `X-Forwarded-Proto`.
3. Choose **Forms** to let Clonarr handle login, or **Basic** if the proxy does.

Clonarr only uses `X-Forwarded-*` headers when the request comes from a trusted proxy, so another container on the same network cannot pretend to be someone else.

### Hosting under a subpath

To reach Clonarr at for example `https://example.com/clonarr`, set **Settings > Advanced > URL Base** to `/clonarr` and restart Clonarr. This works like URL Base in Radarr and Sonarr. You can also set the `URL_BASE` environment variable, which overrides and locks the Settings field.

```nginx
location /clonarr/ {
    proxy_pass http://clonarr-host:6060/clonarr/;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

The URL Base starts with `/` and can contain letters, digits, `-`, `_`, `.` and `~`, with `/` between parts. Leave it empty to use the root path.

With a URL Base set, `/` redirects to it, and `/api/health` answers both at the root and under the base, so healthchecks and links that don't know about the base keep working.

## Lost password

There is no e-mail reset. To start over:
1. Stop the container.
2. Delete `/config/auth.json`. It holds only the login; your profiles, history and settings are stored elsewhere.
3. Start the container and open the web UI. You are asked to create a new admin account.

## Other protections

- **Login attempts are limited:** 5 attempts per minute from the same IP address, on the login, setup and change-password pages. Failed attempts are logged with the source IP, so fail2ban can pick them up.
- **Settings file:** API keys for Radarr, Sonarr and your notification services are stored in `/config/clonarr.json`, readable only by the container user. Protect it like Radarr's own `config.xml`.
- **Cross-site requests:** every request that changes something is protected against requests made from other websites.
- **Webhook addresses are checked:** Discord and Pushover messages cannot be sent to addresses on your own network, even if a webhook name later points there. Gotify, ntfy and Apprise are services you host yourself, so they are not limited this way.
- **Not embeddable:** the web UI cannot be shown inside a frame on another site.

To report a security issue, see [SECURITY.md](../SECURITY.md).
