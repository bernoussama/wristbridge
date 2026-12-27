# Wristbridge

Ask your own AI agent about your Huawei Health data: sleep, heart rate, HRV, stress, blood oxygen, steps, workouts and weight. Wristbridge copies the data into a SQLite file that you keep, and serves it over MCP.

**Unofficial.** This project is not made or approved by Huawei. It talks to Huawei's cloud the way the Huawei Health app does, which Huawei does not document or promise to keep working. It could stop working at any time, and using it may be against Huawei's terms. Use it at your own risk, with your own account only.

It is a reading of what your watch measured, not medical advice.

## You need

- A HUAWEI ID whose Health app syncs to the cloud.
- [Go](https://go.dev/dl/) 1.27 or later.
- Chrome or Chromium, to sign in.

Accounts sign in through Huawei's Africa and Middle East region. Accounts from other regions have not been tested. If yours is refused, try another region: `./wristbridge huawei:login --region dre` (or `drru`, `cn`).

## On your computer

```sh
go build -o wristbridge .
./wristbridge setup
./wristbridge serve
```

On Windows, build with `go build -o wristbridge.exe .` and run `.\wristbridge.exe`. Windows builds but has not been tried. `setup` writes `UTC` there, so set `HUAWEI_TZ` in `.env` to your time zone.

`setup` opens a browser window on Huawei's own sign-in page, so your password goes only to Huawei. Then it prints the command that connects your agent. Run `./wristbridge` from this folder: it keeps its settings in `.env` and its data in `storage/`.

While `serve` runs, it syncs about every half hour. The first data can take a few minutes.

## Connect a client

`setup` creates a token. `./wristbridge mcp:token NAME` creates another, and `--sync` lets it fetch new data. Tokens last 90 days (`--days`). `./wristbridge mcp:revoke NAME` ends every token with that name; `setup` names its token `setup`.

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

Do this to reach your data from your phone or from web apps. You need a server with Docker and a domain name that points at it, with ports 80 and 443 open.

1. On the server, clone this repository and write `.env` with `DOMAIN`, `APP_KEY` and `HUAWEI_TZ` (see the top of [compose.yaml](compose.yaml)).
2. Start it:

   ```sh
   docker compose up -d --build
   ```

3. Sign in from your own computer, which has the browser:

   ```sh
   ./wristbridge huawei:login --print | ssh you@server 'cd wristbridge && docker compose exec -T web /app/app huawei:import -'
   ```

   The line that passes through this pipe gives access to your account. Don't save it or paste it anywhere.

4. Connect a client, one of two ways:
   - **With a token:** `docker compose exec web /app/app mcp:token laptop`, then use the commands above with `https://your-domain/mcp`.
   - **With only the address**, for apps that sign in themselves: set a password with `docker compose exec web /app/app oauth:password`, add `https://your-domain/mcp` in the app, and type the password on the page it opens. `oauth:apps` lists and disconnects apps.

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

## Sign-in expired

Huawei ends a sign-in after about six months. Run `huawei:login` again.

## Develop

```sh
cp .env.example .env
go test ./...
```

[MIT licence](LICENSE).
