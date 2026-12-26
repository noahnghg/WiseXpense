# WiseXpense

A personal money manager that reads your spending like a story: what happened,
why it matters, and the one thing worth doing about it.

It has one user: you. Run it on your own computer with Docker, or host it
privately and open it from your phone. Either way it sits behind your password,
with optional two-factor sign-in, and your bank data stays in a SQLite file
that only your server can read.

## What's inside

One container holds everything:

| Part      | What it is                                                      | Where                                  |
| --------- | --------------------------------------------------------------- | -------------------------------------- |
| Web app   | Overview, transactions, budgets, goals, accounts, settings       | http://localhost:3000                  |
| Server    | Go: syncs your bank via SimpleFIN, stores, summarizes            | same port, under `/api`                |
| gRPC API  | Used by the `wisexpense` command line. No login, so never public | `localhost:50051`                      |
| Showcase  | Public marketing pages with **sample data only**                 | [Vercel](https://wisexpense.vercel.app) |

```
SimpleFIN Bridge ──► server (Go) ──► SQLite (/data volume)
                       │   ▲
          Claude API ◄─┘   ├── web app (login)
                           └── cli (gRPC, local only)
```

## Run it on your computer

You need [Docker Desktop](https://www.docker.com/products/docker-desktop/) (or Docker Engine with Compose v2).

```bash
git clone https://github.com/noahnghg/WiseXpense.git
cd WiseXpense
cp .env.example .env      # then set WISEXPENSE_PASSWORD in it
docker compose up -d --build
```

Open http://localhost:3000 and sign in. Until you connect a bank it shows
generated sample data, so everything works right away.

## Hosting it

The app needs a small server that stays on and a disk that survives restarts,
so it can't run on Vercel. `fly.toml` and the **Deploy** workflow set it up on
[Fly.io](https://fly.io) in Toronto: one small machine (US$2.19 a month in
Fly's cheapest region, and Toronto may differ) and a 1 GB disk (US$0.15).

1. Create a Fly.io account and add a payment card.
2. In the Fly dashboard open **Tokens** and create an organization token.
3. In this repository, go to **Settings → Secrets and variables → Actions** and add:

   | Secret                | Value                                                              |
   | --------------------- | ------------------------------------------------------------------ |
   | `FLY_API_TOKEN`       | the token from step 2                                              |
   | `FLY_APP_NAME`        | a name nobody else uses, like `wx-7f3k2`; it becomes your address  |
   | `WISEXPENSE_PASSWORD` | at least 12 characters, ideally from a password manager            |
   | `ANTHROPIC_API_KEY`   | optional, turns on the Claude features                             |

4. Go to **Actions → Deploy → Run workflow**.
5. Open `https://<your app name>.fly.dev`, sign in, and in **Settings** turn on
   two-factor sign-in, then connect your bank.

Run the workflow again to deploy a new version or a changed password. To use
the command line there: `fly ssh console -a <app> -C "wisexpense status"`.

Any other host that runs a Dockerfile works too. It must terminate https, keep
`/data` on a permanent disk, run a single instance, and expose only port 3000.

## Setting up

### 1. Connect your bank (SimpleFIN)

SimpleFIN Bridge gives read-only access to your bank for US$1.50 a month or
US$15 a year. WiseXpense never sees your bank login.

1. Go to https://bridge.simplefin.org/simplefin/create, connect your bank, and copy the **Setup Token**.
2. In WiseXpense open **Settings**, paste it under **Bank connection**, and press **Connect**.

The server swaps the token for a long-lived access URL and keeps that in its
database. A setup token works only once. You can also set
`SIMPLEFIN_SETUP_TOKEN` or `SIMPLEFIN_ACCESS_URL` in `.env` instead.

> Just want to see live mode? SimpleFIN has a public demo account:
> `SIMPLEFIN_ACCESS_URL=https://demo:demo@beta-bridge.simplefin.org/simplefin`

### 2. Turn on AI (Claude), optional

1. Create an API key at https://platform.claude.com/settings/keys.
2. Add it to `.env`:
   ```
   ANTHROPIC_API_KEY=sk-ant-...
   ```
3. Run `docker compose up -d`.

With a key, Claude cleans up and categorizes your transactions (see below),
writes the insights, and answers `ask`. Without one, keyword rules do the
categorizing and insights. The model defaults to `claude-opus-5-5`; set
`ANTHROPIC_MODEL` to change it.

## How AI enrichment works

Bank descriptions are noisy: `SQ *BLUE BOTTLE COFFEE #0412 SAN FRANCISCO CA`,
`TST* CASA LUPE - SF 412`, `AMZN Mktp US*2K4L19`. Keyword rules miss a lot of
them. After every sync, the server:

1. **Normalizes** each description into a key: it drops processor prefixes,
   store and reference numbers, and filler words. Every Blue Bottle visit then
   shares one key, whatever store number it has.
2. **Checks the cache.** Each key is labelled once and stored, so Claude only
   sees merchants it hasn't seen before. After the first sync, most syncs make
   no model call at all.
3. **Asks Claude about new merchants only**, 40 per call. It sends a fixed
   category list, a strict JSON schema, and your past corrections as examples,
   and gets back a clean merchant name, a category and a confidence.
4. **Applies the labels.** Confident labels replace the rule-based category.
   Below 0.5 confidence, only the cleaned name is used.
5. **Finds recurring charges** (subscriptions, rent, bills) with plain
   arithmetic: the same merchant at a steady interval for a steady amount.

**Your corrections always win.** `categorize "Casa Lupe" Dining` fixes every
past and future transaction from that merchant, and Claude sees it as an example
next time.

**Privacy:** for labelling, Claude gets only descriptions with every digit
replaced by `#`, plus amounts. No account names, balances or dates are sent.
Insights and `ask` send monthly totals and recent transactions.

### Other settings

| Variable        | Default   | Meaning                                              |
| --------------- | --------- | ---------------------------------------------------- |
| `SYNC_INTERVAL` | `6h`      | How often to pull from SimpleFIN (`0` = on start only) |
| `TZ`            | UTC       | Your timezone, e.g. `America/Toronto`                |
| `WEB_PORT`      | `3000`    | Host port for the web app                            |
| `GRPC_PORT`     | `50051`   | Host port for the gRPC API                           |
| `GRPCUI_PORT`   | `8080`    | Host port for grpcui                                 |
| `WISEXPENSE_RESET_2FA` | unset | Set to `1` for one restart if you lose your authenticator |

## Using the command line

```bash
docker compose run --rm cli status                 # mode, last sync, AI on/off
docker compose run --rm cli sync                   # pull fresh data now
docker compose run --rm cli accounts
docker compose run --rm cli transactions -days 7
docker compose run --rm cli transactions -category Dining
docker compose run --rm cli summary -month 2026-11
docker compose run --rm cli insights
docker compose run --rm cli ask "How much did I spend on coffee this month?"
docker compose run --rm cli recurring              # subscriptions and bills
docker compose run --rm cli enrich                 # label new merchants now
docker compose run --rm cli enrich -redo           # relabel all (keeps your fixes)
docker compose run --rm cli categorize "Casa Lupe" Dining
docker compose run --rm cli transactions -raw      # show the bank's raw text
```

`transactions` shows who set each category: `rules`, `claude`, or `user`.

`make cli ARGS="insights"` does the same. You can also run
`docker compose --profile tools up -d` and open http://localhost:8080 to call
every RPC from the browser, or use
[grpcurl](https://github.com/fullstorydev/grpcurl), since server reflection is on:

```bash
grpcurl -plaintext localhost:50051 list
grpcurl -plaintext localhost:50051 wisexpense.v1.WiseXpense/GetInsights
```

The API is defined in [`proto/wisexpense/v1/wisexpense.proto`](proto/wisexpense/v1/wisexpense.proto).

## Common tasks

```bash
docker compose logs -f server      # watch the server
docker compose down                # stop (data is kept)
docker compose down -v             # stop and delete all local data
```

## Developing without Docker

Needs Go 1.27+ and Node 22+.

```bash
make server                        # builds the web app, runs everything on :3000, reading .env
cd server && go run ./cmd/wisexpense status
cd client && npm install && npm run dev   # showcase pages only; the app needs the server
make test                          # Go tests
make proto                         # regenerate Go code after editing the .proto
                                   # (needs protoc, protoc-gen-go, protoc-gen-go-grpc)
```

## Project layout

```
proto/          gRPC API definition
server/         Go module
  cmd/wisexpense-server/   the gRPC server
  cmd/wisexpense/          the CLI
  internal/web/            web app API, sign-in, sessions, two-factor
  internal/simplefin/      SimpleFIN Bridge client
  internal/store/          SQLite storage
  internal/enrich/         description cleanup, label cache, recurring charges
  internal/insights/       Claude calls (labelling, insights, ask) and rule insights
  internal/demo/           sample data for demo mode
  gen/                     generated protobuf code
client/         Next.js, exported to plain files
  app/app/                 the private web app
  app/, app/dashboard/     public showcase (sample data)
```

## Security

- **Sign-in:** one password (12+ characters; the server won't start without it)
  and optional authenticator codes, each usable once. Five wrong attempts block
  that address for 15 minutes.
- **Sessions:** random tokens in `HttpOnly`, `Secure`, `SameSite=Strict` cookies.
  The database keeps only a keyed hash. They end after 30 days, after 7 days
  unused, on sign-out, or when the password changes.
- **Browser:** a strict Content-Security-Policy with no third-party code, and
  requests from other sites are refused.
- **Bank access is read-only.** SimpleFIN cannot move money. If you ever suspect
  a leak, disable the app in SimpleFIN Bridge and change your password.
- **The database is the crown jewel.** It holds your transactions and the
  SimpleFIN access URL, readable by the server process only, and is not
  separately encrypted. Treat the volume, and its backups, like a password.
- **The gRPC API has no login.** It listens on localhost unless you change
  `WISEXPENSE_ADDR`. Don't expose it.

## Stack

Go · gRPC · SQLite · SimpleFIN · Claude API · Docker · Next.js

## License

MIT
