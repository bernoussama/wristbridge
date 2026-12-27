# Wristbridge

Ask your own AI agent about your Huawei Health data: sleep, heart rate, HRV, stress, blood oxygen, steps, workouts and weight. Wristbridge copies the data into a SQLite file that you keep, and serves it over MCP.

**Unofficial.** This project is not made or approved by Huawei. It talks to Huawei's cloud the way the Huawei Health app does, which Huawei does not document or promise to keep working. It could stop working at any time, and using it may be against Huawei's terms. Use it at your own risk, with your own account only.

It shows what your watch measured. It is not medical advice.

## You need

- A HUAWEI ID, with cloud sync turned on in the Huawei Health app.
- Linux or macOS. macOS has not been tried. `install.sh` downloads [Go](https://go.dev/dl/) if you need it.
- Chrome or Chromium, to sign in.

Accounts sign in through Huawei's Africa and Middle East region. Accounts from other regions have not been tested. If yours is refused, try another region: `./wristbridge huawei:login --region dre` (or `drru`, `cn`).

## Run it on your computer

```sh
git clone https://github.com/bernoussama/wristbridge
cd wristbridge
./install.sh
./wristbridge setup
./wristbridge serve
```

`install.sh` builds `./wristbridge`. If you don't have a recent Go, it downloads one into `.go/` in this folder.

`setup` opens a browser window on Huawei's own sign-in page, so your password goes only to Huawei. Then it prints the command that connects your agent. Run `./wristbridge` from this folder: it keeps its settings in `.env` and its data in `storage/`.

On Windows, install Go 1.27 or later, build with `go build -o wristbridge.exe .` and run `.\wristbridge.exe`. Windows builds but has not been tried. `setup` writes `UTC` there, so set `HUAWEI_TZ` in `.env` to your time zone.

While `serve` runs, it syncs about every half hour. When your agent asks a question and the last sync is more than 5 minutes old, it syncs first. Change that with `HUAWEI_SYNC_AFTER` in `.env` (`15m`, `1h`, or `0` to turn it off). The first data can take a few minutes.

To update, run `git pull`, `./install.sh` and `./wristbridge migrate`, then restart `serve`.

## Test it

After `setup`, with `serve` running:

1. Wait for `synced from Huawei` in the `serve` output. `status=ok` is a full sync. With `partial` or `failed`, the `_warnings` fields say what went wrong.
2. Connect your agent (below) and ask "How did I sleep last night?" and "What was my last workout?"
3. Compare the answers with the Huawei Health app.

If something is wrong, open an issue with your country, your watch, the command you ran and its output. Remove tokens (`hh_...`) and health values first. Never send `.env` or `storage/`.

## Connect a client

On your computer, `setup` creates a token. `./wristbridge mcp:token NAME` creates another, and adding `--sync` lets that token fetch new data on demand. Tokens last 90 days (`--days`). `./wristbridge mcp:revoke NAME` ends every token with that name; `setup` names its token `setup`.

Claude Code:

```sh
claude mcp add --transport http wristbridge http://localhost:8000/mcp --header "Authorization: Bearer TOKEN"
```

Gemini CLI:

```sh
gemini mcp add --scope user --transport http --header "Authorization: Bearer TOKEN" wristbridge http://localhost:8000/mcp
```

Cursor, in `~/.cursor/mcp.json`:

```json
{ "mcpServers": { "wristbridge": { "url": "http://localhost:8000/mcp", "headers": { "Authorization": "Bearer TOKEN" } } } }
```

Then ask something like "How did I sleep this week?"

## On a server

A server keeps syncing when your computer is off. It needs [Docker](https://docs.docker.com/engine/install/) with Compose. Pick how you reach it:

| Way | Use it when | Encrypted |
| --- | --- | --- |
| [Tailscale](#through-tailscale) | Your devices are on your tailnet. Start here. | Yes |
| [A port](#on-a-port) | You trust the network, such as your home network or a VPN. | No |
| [A domain](#on-a-domain) | Web apps must reach it from the internet. | Yes |

### Start it

On the server:

```sh
git clone https://github.com/bernoussama/wristbridge
cd wristbridge
echo "APP_KEY=base64:$(openssl rand -base64 32)" > .env
echo "HUAWEI_TZ=Europe/Paris" >> .env   # your watch's time zone
chmod 600 .env
```

Then add the lines from one of the three sections below to `.env`. `APP_URL` must be the address your clients use: the server refuses requests for any other host name. Start the server:

```sh
docker compose up -d --build
```

### Through Tailscale

The server needs [Tailscale](https://tailscale.com/download), with [HTTPS certificates](https://tailscale.com/kb/1153/enabling-https) turned on for your tailnet. In `.env`, with your machine's name:

```sh
APP_URL=https://your-server.your-tailnet.ts.net
```

After `docker compose up`, share the port with your tailnet. On Linux this may need `sudo`:

```sh
tailscale serve --bg 8000
```

It prints the address, which should match `APP_URL`. `tailscale serve reset` stops sharing.

You can do the same from your own computer without Docker: set `APP_URL` in `.env`, run `./wristbridge serve`, then `tailscale serve --bg 8000`.

### On a port

In `.env`, with the server's address on your network:

```sh
APP_URL=http://192.168.1.10:8000
LISTEN=0.0.0.0:8000
```

Tokens and health data cross the network unencrypted, so don't open this port to the internet. Docker's published ports skip most firewall rules such as `ufw`. To listen on one network only, put its address in `LISTEN`, such as `192.168.1.10:8000`.

### On a domain

You need a domain name that points at the server, with ports 80 and 443 open. In `.env`:

```sh
APP_URL=https://health.example.com
DOMAIN=health.example.com
COMPOSE_PROFILES=https
```

Caddy gets the certificate.

### Sign in

The server has no browser, so sign in on your own computer and pipe the result across. This needs the build from [Run it on your computer](#run-it-on-your-computer), but not `setup`:

```sh
./wristbridge huawei:login --print | ssh you@server 'cd wristbridge && docker compose exec -T web /app/app huawei:import -'
```

The line that passes through this pipe gives access to your account. Don't save it or paste it anywhere.

### Connect to it

Use your `APP_URL` followed by `/mcp`, in one of two ways:

- **With a token:** run `docker compose exec web /app/app mcp:token laptop` on the server, then use the commands under [Connect a client](#connect-a-client) with your address.
- **With only the address,** for apps that sign in themselves (needs HTTPS): run `docker compose exec web /app/app oauth:password`, add the address in the app, and type the password on the page it opens. `oauth:apps` lists and disconnects apps.

To update the server: `git pull && docker compose up -d --build`.

## What the agent gets

| Tool | What it does |
| --- | --- |
| `search_docs` | Lists the `huawei.*` functions, their fields and units, and which dates have data. |
| `run_script` | Runs a short JavaScript function over your data and returns the result, so raw samples stay out of the agent's context. |
| `sync` | Fetches new data now. Only for tokens created with `--sync`. |

Scripts can only read. Each runs in a separate process with no environment, for at most 2 seconds and 64 MB.

## Keep it safe

- Anyone with a token or your password can read all your health data, including where you ran.
- The Huawei sign-in is stored encrypted with `APP_KEY`. The health data itself is not encrypted, so protect the machine.
- What your agent reads is sent to the company that runs its model.

## When your sign-in expires

Huawei ends a sign-in after about six months. Run `huawei:login` again.

## Develop

The tests use made-up data and no Huawei account.

```sh
cp .env.example .env   # only in a fresh clone, before setup
go test ./...          # .go/bin/go if install.sh downloaded Go
```

[MIT licence](LICENSE).
