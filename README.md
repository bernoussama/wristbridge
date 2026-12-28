# <img src="docs/logo.svg" width="36" height="36" alt=""> Wristbridge

Ask your own AI agent about your Huawei Health data. Wristbridge keeps a local copy and serves it over MCP.

![Watch to Wristbridge on your computer to asking your AI and getting the answer](docs/images/wristbridge-demo.gif)

**Unofficial.** This project is not made or approved by Huawei. It talks to Huawei's cloud the way the Huawei Health app does, which Huawei does not document or promise to keep working. It could stop working at any time, and using it may be against Huawei's terms. Use it at your own risk, with your own account only.

It shows what your watch measured. It is not medical advice.

Wristbridge is a long-running server: it syncs in the background and should stay up. **Docker Compose** is the usual way to run it (`restart: unless-stopped` plus a scheduler). `./install.sh` is for machines without Docker.

![How Wristbridge works: Huawei watch, Wristbridge on your machine, any AI agent](docs/images/how-it-works-flow.png)

![Private by design: raw health history stays local; only the answer leaves](docs/images/how-it-works-sandbox.png)

## Set up with your AI agent

Paste this into Claude Code, Cursor, Codex, or another coding agent:

```
Set up Wristbridge from this repo as a long-running background server.

Use Docker Compose by default (`docker compose up -d --build`) so it stays up
and restarts automatically. Fall back to `./install.sh` plus a background
service (systemd, launchd, or equivalent) only if Docker is not installed.

Ask me where I want to reach it, then pick the matching encrypted setup:
- This computer only: APP_URL=http://localhost:8000
- Cloudflare Tunnel (prefer this if I already have a Cloudflare account):
  point cloudflared at http://127.0.0.1:8000, set
  APP_URL=https://<my-subdomain>, open no inbound ports
- Caddy HTTPS if I have a server and a domain with ports 80/443:
  COMPOSE_PROFILES=https and DOMAIN=...
- Tailscale Serve for private tailnet access: tailscale serve --bg 8000

Write .env (chmod 600) with a strong random APP_KEY
(base64:$(openssl rand -base64 32)), HUAWEI_TZ for my watch, and a matching
APP_URL. Never publish port 8000 unencrypted on the public internet
(LISTEN stays 127.0.0.1:8000 unless I am on a trusted LAN).

Start the stack, wait until http://127.0.0.1:8000/up is healthy, and give me
the one-time setup link from `docker compose logs web | grep setup`.
I will sign in with Huawei and set the password myself. Never ask for or
handle my Huawei credentials.
```

## You need

- A HUAWEI ID, with cloud sync turned on in the Huawei Health app.
- [Docker](https://docs.docker.com/engine/install/) and Compose. Or Linux or macOS without Docker.

## Run it

```sh
git clone https://github.com/bernoussama/wristbridge
cd wristbridge
echo "APP_KEY=base64:$(openssl rand -base64 32)" > .env
echo "HUAWEI_TZ=Europe/Paris" >> .env   # your watch's time zone
chmod 600 .env
docker compose up -d --build
docker compose logs web | grep setup
```

`APP_KEY` is required. `APP_URL` is `http://localhost:8000` unless you set it. The port is only on this computer (`LISTEN=127.0.0.1:8000`) unless you change `LISTEN`. Open the setup link; see [set up in your browser](#set-up-in-your-browser). It keeps running after you close the terminal, and starts again after a reboot unless you stop it (`docker compose down`).

To update: `git pull && docker compose up -d --build`.

Releases are listed at [github.com/bernoussama/wristbridge/releases](https://github.com/bernoussama/wristbridge/releases). Choose **Watch** and then **Releases** there to get one email per release, security fixes included. The home page of your server also says when a newer release exists. Once a day it asks GitHub which release is newest; it sends nothing but that request. Set `UPDATE_CHECK=off` in `.env` to stop that. A build made by hand with `go build` has no name, so it shows `dev` and hears nothing.

### Without Docker

```sh
./install.sh
./wristbridge serve
```

`install.sh` builds `./wristbridge`. If you don't have a recent Go, it downloads one into `.go/` in this folder. macOS has not been tried.

On its first start, `serve` opens the setup in your browser and also prints its link. Set `BROWSER=none` to only print it. Run `./wristbridge` from this folder: it keeps its settings in `.env` and its data in `storage/`.

On Windows without Docker, install Go 1.27.5 or later, build with `go build -o wristbridge.exe .` and run `.\wristbridge.exe serve`. Windows builds but has not been tried. It writes `UTC` as the time zone, so set `HUAWEI_TZ` in `.env` to yours and restart.

To update, run `git pull` and `./install.sh`, then restart `serve`.

## Run it on a server

A server keeps syncing when your computer is off. Use the same Compose commands, and pick how you reach it:

| Way | Use it when | Encrypted |
| --- | --- | --- |
| [Tailscale](#through-tailscale) | Your devices are on your tailnet. Start here. | Yes |
| [A Cloudflare Tunnel](#through-a-cloudflare-tunnel) | You have a Cloudflare account. No inbound ports. | Yes |
| [A port](#on-a-port) | You trust the network, such as your home network or a VPN. | No |
| [A domain](#on-a-domain) | Web apps must reach it from the internet, and ports 80/443 are open. | Yes |

On the server, clone the repo and write `.env` as in [Run it](#run-it). Then add the lines from one of the sections below. `APP_URL` must be the address you open in your browser. Docker refuses requests for any other host name. Without Docker, `serve` writes `APP_ENV=local` into a new `.env`, and the local environment does not check the host name. A `.env` you wrote yourself keeps the check unless it sets `APP_ENV=local`. Start it and get the setup link:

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

### Through a Cloudflare Tunnel

You need a [Cloudflare](https://www.cloudflare.com/) account. Nothing inbound is opened. In `.env`, with the hostname on the tunnel:

```sh
APP_URL=https://health.example.com
```

After `docker compose up`, [install cloudflared](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/downloads/), log in, and point a named tunnel at the local port:

```sh
cloudflared tunnel login
cloudflared tunnel create wristbridge
cloudflared tunnel route dns wristbridge health.example.com
cloudflared tunnel --url http://127.0.0.1:8000 run wristbridge
```

`APP_URL` must match the hostname. `LISTEN` can stay at the default.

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

The setup link leads you through it:

1. **Connect Huawei.** Choose **Sign in with Huawei** and sign in. If Huawei refuses, the page asks for your region.
2. **See your data arrive.**
3. **Create a password.** At least 12 characters.
4. **Add your app.** Pick Claude Code, Cursor or another. The page says when it has connected.

The home page shows your latest data and which apps can read it. It warns you before the Huawei sign-in ends.

If you forget the password, run `docker compose exec web /app/app oauth:password`, or without Docker `./wristbridge oauth:password`.

## Connect a client

Choose **Add an app** on your server's page. It gives you the command or button for your app.

To do it by hand: the MCP address is your server's address followed by `/mcp`, such as `http://localhost:8000/mcp`. Apps that sign in themselves need only that, on `localhost` or HTTPS. Others need a token from **Add an app**, which works for 90 days:

```sh
claude mcp add --transport http wristbridge ADDRESS --header "Authorization: Bearer TOKEN"
gemini mcp add --scope user --transport http --header "Authorization: Bearer TOKEN" wristbridge ADDRESS
```

While the server runs, it syncs about every half hour. When your agent asks a question and the last sync is more than 5 minutes old, it syncs first. Change that with `HUAWEI_SYNC_AFTER` in `.env` (`15m`, `1h`, or `0` to turn it off).

## Test it

1. After connecting Huawei, wait until the page shows your latest data. The first time can take a few minutes.
2. Connect your agent and ask "How did I sleep last night?" and "What was my last workout?"
3. Compare the answers with the Huawei Health app.

If something is wrong, open an issue with your country, your watch, what you did and what the page or the server log said. Remove setup links, tokens (`hh_...`) and health values first. Never send `.env` or `storage/`.

## What the agent gets

| Tool | What it does |
| --- | --- |
| `search_docs` | Lists the `huawei.*` functions, their fields and units, and which dates have data. |
| `run_script` | Runs a short JavaScript function over your data and returns the result. |
| `sync` | Fetches new data now. Only for tokens made with "Let it fetch new data from Huawei" ticked, and for apps you allowed with that box ticked. |

Scripts can only read. Each runs in a separate process with no environment, for at most 2 seconds and 64 MB.

## Keep it safe

- Anyone with the setup link before you set a password, a token, or your password can read all your health data, including where you ran.
- Huawei's sign-in page is shown through this server, so the password you type reaches Huawei through Wristbridge.
- While you sign in to Huawei, Huawei's sign-in pages are shown from Wristbridge's own address. Their scripts can do what Wristbridge's own pages can, such as create a token, so this step trusts Huawei's pages as much as Wristbridge's own.
- The Huawei sign-in is stored encrypted with `APP_KEY`. The health data itself is not encrypted, so protect the machine.
- The answer your agent sees is sent to the company that runs its model.

## When your sign-in expires

Huawei ends a sign-in after about six months. Sign in again on your server's page.

## Develop

The tests use made-up data and no Huawei account.

```sh
cp .env.example .env   # only in a fresh clone, before the first serve
go test ./...          # .go/bin/go if install.sh downloaded Go
```

[MIT licence](LICENSE).
