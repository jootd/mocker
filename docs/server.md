# Servers, settings and accounts

## Run it on a server

You need a server with Docker, and a domain that points to it. Ports 80 and 443 must be open. Mocker needs a domain of its own, not a path on another site.

**1.** Save this as `compose.yaml` and put your domain in both places. [Caddy](https://caddyserver.com) gets the HTTPS certificate and renews it.

```yaml
services:
  mocker:
    image: ghcr.io/jootd/mocker
    restart: unless-stopped
    environment:
      MOCKER_URL: https://mocks.example.com
    volumes:
      - mocker:/app/data
  caddy:
    image: caddy:2
    restart: unless-stopped
    command: caddy reverse-proxy --from mocks.example.com --to mocker:8080
    ports:
      - "80:80"
      - "443:443"
    volumes:
      - caddy:/data
volumes:
  mocker:
  caddy:
```

**2.** Start it, and open the link it prints to create your admin account:

```sh
docker compose up -d
docker compose logs mocker
```

**3.** Invite your team under People in the project menu.

To update: `docker compose pull && docker compose up -d`. The database is copied before an update changes it.

To back up: `docker compose cp mocker:/app/data ./mocker-backup`.

Already have a web server? Forward the domain to Mocker's port, and pass on these headers. Set `MOCKER_URL` to the `https://` address, so that Mocker trusts them, and don't open its own port to the internet. For nginx:

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $remote_addr;
    client_max_body_size 32m;
    # For WebSocket mocks:
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection $http_connection;
}
```

## Settings

| Flag | Variable | |
|---|---|---|
| `--addr` | `ADDR` | Where to listen. The default, `127.0.0.1:8080`, only answers this computer. `:8080` lets others in. |
| `--data` | `MOCKER_DATA` | Folder for the database. Default: `./data` if it holds one, else your user data folder. The path is printed at start. |
| | `MOCKER_PASSWORD` | Sets the first admin's password, for servers and containers. The account is called `admin`, or whatever `MOCKER_USER` says. |
| `--url` | `MOCKER_URL` | The address people open, such as `https://mocks.example.com`. Used in the links Mocker prints and gives to agents. |
| `--no-login` | `MOCKER_NO_LOGIN` | Turns the login off. Only for a computer nobody else can reach. |

## Accounts and tokens

The first start creates the admin. For a team, open People in the project menu and send each person an invite link. Links work once, for 7 days, and need no email server.

- **Members** see and edit all projects. **Admins** also invite and remove people, and can give someone a link for a new password.
- **Access tokens** are for agents and scripts: `Authorization: Bearer mocker_...`. Everyone creates their own under Your account. They stop working when the person is removed.
- If two people edit the same response, the second one is asked before anything is overwritten.

**The mocks themselves are public**, because the apps you test have to call them, so don't put real secrets in a mock.

Locked out? `mocker reset-password NAME` prints a link for a new password. Use the same `--data` as the server. In Docker: `docker exec mocker mocker reset-password NAME`, or `docker compose exec mocker mocker reset-password NAME`.

Mocked HTML pages open in a [sandbox](https://developer.mozilla.org/docs/Web/HTTP/Reference/Headers/Content-Security-Policy/sandbox), so a script in one can't use your login. Their scripts run, but have no cookies or local storage.
