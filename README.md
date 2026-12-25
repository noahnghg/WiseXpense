# WiseXpense

A personal money manager that reads your spending like a story: what happened,
why it matters, and the one thing worth doing about it.

It runs **entirely on your own machine** with Docker. There's no hosting, no sign-up
and no login. Your bank data goes into a SQLite file in a local Docker volume.

## What's inside

| Service  | What it is                                                        | URL                      |
| -------- | ----------------------------------------------------------------- | ------------------------ |
| `server` | Go gRPC API: syncs your bank via SimpleFIN, stores, summarizes    | `localhost:50051` (gRPC) |
| `grpcui` | Web UI for calling the API by hand                                | http://localhost:8080    |
| `web`    | Showcase website (Next.js) with **sample data only**              | http://localhost:3000    |
| `cli`    | Command-line client for the API (run on demand)                   | —                        |

```
SimpleFIN Bridge ──► server (Go, gRPC) ──► SQLite (/data volume)
                         │   ▲
            Claude API ◄─┘   └── cli · grpcui · grpcurl
```

## Quick start

You need [Docker Desktop](https://www.docker.com/products/docker-desktop/) (or Docker Engine with Compose v2).

```bash
git clone https://github.com/noahnghg/WiseXpense.git
cd WiseXpense
cp .env.example .env      # optional: works without editing it
docker compose up -d --build
```

Then try it:

```bash
docker compose run --rm cli status
docker compose run --rm cli insights
```

With no keys set the server runs in **demo mode** on generated sample data, so
everything works right away. Add your keys (below) to use your real accounts.

## Setting up keys

All settings live in `.env` (copied from `.env.example`). After you edit it, run
`docker compose up -d` to apply the change.

### 1. Connect your bank (SimpleFIN)

SimpleFIN Bridge gives read-only access to your bank. WiseXpense never sees your
bank login.

1. Go to https://bridge.simplefin.org/simplefin/create, connect your bank, and copy the **Setup Token**.
2. Paste it into `.env`:
   ```
   SIMPLEFIN_SETUP_TOKEN=aHR0cHM6Ly9icmlkZ2Uuc2ltcGxlZmlu...
   ```
3. Run `docker compose up -d`. On first start the server swaps the token for a
   long-lived access URL and saves that in the database. A setup token works only
   once, so you can clear it from `.env` afterwards.

Already have an access URL? Set `SIMPLEFIN_ACCESS_URL` instead.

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
| `GRPC_PORT`     | `50051`   | Host port for the API                                |
| `GRPCUI_PORT`   | `8080`    | Host port for grpcui                                 |
| `WEB_PORT`      | `3000`    | Host port for the showcase site                      |

## Using it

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

`make cli ARGS="insights"` does the same. You can also open http://localhost:8080
to browse and call every RPC from the browser, or use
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

Needs Go 1.26+ and Node 22+.

```bash
make server                        # runs the Go server on :50051, reading .env
cd server && go run ./cmd/wisexpense status
cd client && npm install && npm run dev   # showcase site on :3000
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
  internal/simplefin/      SimpleFIN Bridge client
  internal/store/          SQLite storage
  internal/enrich/         description cleanup, label cache, recurring charges
  internal/insights/       Claude calls (labelling, insights, ask) and rule insights
  internal/demo/           sample data for demo mode
  gen/                     generated protobuf code
client/         Next.js showcase site (static sample data)
```

## Security note

There's no login, so the ports bind to `127.0.0.1` only. Don't expose them to
a network. The SimpleFIN access URL is stored in the SQLite database in the
`wisexpense-data` volume. Treat that volume like a password.

## Stack

Go · gRPC · SQLite · SimpleFIN · Claude API · Docker Compose · Next.js (showcase)

## License

MIT
