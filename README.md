# scan

Go service for collecting and scanning Raybet/Stake esports market data.

## Requirements

- Go 1.22+
- CGO-capable C compiler for `github.com/mattn/go-sqlite3`

## Run

```sh
go run ./cmd/scan
```

The service listens on `127.0.0.1:8787` by default.
On startup it loads local `.env` first, then normal environment variables can
override those values.

## Common Configuration

Set these environment variables when needed:

- `SCAN_ADDR`: listen address, default `127.0.0.1:8787`
- `SCAN_DB_PATH`: SQLite path, default `data/scan.db`
- `BZH_EXPORT_JSON_PATH`: standardization export path, default `data/bzh-standardization-production.json`
- `RAYBET_WSS_URL`: Raybet SocketCluster URL, default `wss://incpsocket.esportsworldlink.com/socketcluster/`
- `STAKE_API_KEY`: Stake odds API key
- `STAKE_POLL_SECONDS`: Stake target fixture polling interval, default `3`
- `SCAN_AUTO_COLLECT`: collect on startup, default `false`
- `SCAN_AUTO_REBUILD`: rebuild scan on startup, default `false`

Runtime data under `data/` is ignored by git. Put local exports or databases there on each machine.
Local `.env` files are ignored by git.

## Development Notes

See [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) for the current implementation record, JSON placement, runtime flow, API list, completed work, known gaps, and next steps.
