# Wristbridge

Ask your own AI agent about your Huawei Health data: sleep, heart rate, HRV, stress, blood oxygen, steps, workouts and weight. Wristbridge copies the data into a SQLite file that you keep, and serves it over MCP.

**Unofficial.** This project is not made or approved by Huawei. It talks to Huawei's cloud the way the Huawei Health app does, which Huawei does not document or promise to keep working. It could stop working at any time, and using it may be against Huawei's terms. Use it at your own risk, with your own account only.

It shows what your watch measured. It is not medical advice.

## You need

- A HUAWEI ID, with cloud sync turned on in the Huawei Health app.
- One of these: Linux or macOS for your own computer, or a server with [Docker](https://docs.docker.com/engine/install/) and Compose.

## Run it on your computer

```sh
git clone https://github.com/bernoussama/wristbridge
cd wristbridge
./install.sh
./wristbridge serve
```

`install.sh` builds `./wristbridge`. If you don't have a recent Go, it downloads one into `.go/` in this folder. macOS has not been tried.

On its first start, `serve` prints a setup link. Open it, then [set up in your browser](#set-up-in-your-browser). Run `./wristbridge` from this folder: it keeps its settings in `.env` and its data in `storage/`.

On Windows, install Go 1.27 or later, build with `go build -o wristbridge.exe .` and run `.\wristbridge.exe serve`. Windows builds but has not been tried. It writes `UTC` as the time zone, so set `HUAWEI_TZ` in `.env` to yours and restart.

To update, run `git pull` and `./install.sh`, then restart `serve`.

## Run it on a server

A server keeps syncing when your computer is off. Pick how you reach it:

| Way | Use it when | Encrypted |
| --- | --- | --- |
| [Tailscale](#through-tailscale) | Your devices are on your tailnet. Start here. | Yes |
| [A port](#on-a-port) | You trust the network, such as your home network or a VPN. | No |
| [A domain](#on-a-domain) | Web apps must reach it from the internet. | Yes |

On the server:

```sh
git clone https://github.com/bernoussama/wristbridge
cd wristbridge
echo "APP_KEY=base64:$(openssl rand -base64 32)" > .env
echo "HUAWEI_TZ=Europe/Paris" >> .env   # your watch's time zone
chmod 600 .env
```

Then add the lines from one of the three sections below to `.env`. `APP_URL` must be the address you open in your browser: the server refuses requests for any other host name. Start it and get the setup link:

```sh
docker compose up -d --build
docker compose logs web | grep setup
```

To update it: `git pull && docker compose up -d --build`.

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

### On a port

In `.env`, with the server's address on your network:

```sh
APP_URL=http://192.168.1.10:8000
LISTEN=0.0.0.0:8000
```

Your password, tokens and health data cross the network unencrypted, so don't open this port to the internet. Docker's published ports skip most firewall rules such as `ufw`. To listen on one network only, put its address in `LISTEN`, such as `192.168.1.10:8000`.

### On a domain

You need a domain name that points at the server, with ports 80 and 443 open. In `.env`:

```sh
APP_URL=https://health.example.com
DOMAIN=health.example.com
COMPOSE_PROFILES=https
```

Caddy gets the certificate.

## Set up in your browser

The setup link leads you through three steps:

1. **Connect Huawei.** Open Huawei's sign-in page from there, sign in, and copy the address of the page it ends on. Paste it back. If Huawei refuses your account, choose another region.
2. **Create a password.** At least 12 characters.
3. **Connect your agent.** Copy the MCP address, or create a token.

The same pages show when data last synced, renew the Huawei sign-in, and revoke tokens or disconnect apps.

If you forget the password, run `./wristbridge oauth:password`, or on a server `docker compose exec web /app/app oauth:password`.

## Connect a client

Your MCP address is your server's address followed by `/mcp`. On your own computer it is `http://localhost:8000/mcp`.

**Apps that sign in themselves** need only that address. They open a page where you type your password. This needs `localhost` or HTTPS. In Claude Code:

```sh
claude mcp add --transport http wristbridge ADDRESS
```

Then run `/mcp` in Claude Code to sign in.

**Apps that take a token:** create one on your server's page. It works for 90 days.

```sh
claude mcp add --transport http wristbridge ADDRESS --header "Authorization: Bearer TOKEN"
gemini mcp add --scope user --transport http --header "Authorization: Bearer TOKEN" wristbridge ADDRESS
```

Cursor, in `~/.cursor/mcp.json`:

```json
{ "mcpServers": { "wristbridge": { "url": "ADDRESS", "headers": { "Authorization": "Bearer TOKEN" } } } }
```

Then ask something like "How did I sleep this week?"

While the server runs, it syncs about every half hour. When your agent asks a question and the last sync is more than 5 minutes old, it syncs first. Change that with `HUAWEI_SYNC_AFTER` in `.env` (`15m`, `1h`, or `0` to turn it off).

## Test it

1. After connecting Huawei, wait until the page says `Synced`. The first time can take a few minutes.
2. Connect your agent and ask "How did I sleep last night?" and "What was my last workout?"
3. Compare the answers with the Huawei Health app.

If something is wrong, open an issue with your country, your watch, what you did and what the page or the server log said. Remove setup links, tokens (`hh_...`) and health values first. Never send `.env` or `storage/`.

## What the agent gets

| Tool | What it does |
| --- | --- |
| `search_docs` | Lists the `huawei.*` functions, their fields and units, and which dates have data. |
| `run_script` | Runs a short JavaScript function over your data and returns the result, so raw samples stay out of the agent's context. |
| `sync` | Fetches new data now. Only for tokens created with `--sync`. |

Scripts can only read. Each runs in a separate process with no environment, for at most 2 seconds and 64 MB.

## Keep it safe

- Anyone with the setup link before you set a password, a token, or your password can read all your health data, including where you ran.
- The Huawei sign-in is stored encrypted with `APP_KEY`. The health data itself is not encrypted, so protect the machine.
- What your agent reads is sent to the company that runs its model.

## When your sign-in expires

Huawei ends a sign-in after about six months. Sign in again on your server's page.

## Develop

The tests use made-up data and no Huawei account.

```sh
cp .env.example .env   # only in a fresh clone, before the first serve
go test ./...          # .go/bin/go if install.sh downloaded Go
```

[MIT licence](LICENSE).
