# MotoGP Timing

A self-hosted dashboard for comparing lap times, sectors, race gaps, and rider pace. The app uses the public MotoGP results API and the official Analysis PDFs. It runs as a single Go binary with an embedded web interface and needs no MotoGP login.

## Run with Docker

With Docker and Compose installed, clone the repository and run:

```sh
docker compose up -d --build
```

Open [localhost:8787](http://localhost:8787). Compose mounts `./data` at `/data` inside the container. Set `MOTOGP_TIMING_PORT` to change the host port or `MOTOGP_TIMING_HOST_DATA` to use another data directory.

GitHub Actions builds Linux images for amd64 and arm64. The image is `ghcr.io/lancewilhelm/motogp-timing:twilight`. GitHub may require registry credentials depending on the package's visibility. You can also build locally with `docker build -t motogp-timing:local .`.

## Unraid

Under **Docker → Add Container**, use these settings with the [included template](deploy/unraid/my-motogp-timing.xml), or enter them directly.

| Setting | Value |
| --- | --- |
| Name | `motogp-timing` |
| Repository | `ghcr.io/lancewilhelm/motogp-timing:twilight` |
| Network | Bridge |
| Port | Host `8787` → container `8787/tcp` |
| Path | `/mnt/user/appdata/motogp-timing` → `/data`, read/write |

Choose a local Unraid pool for the data directory. If your appdata share uses a single pool, you can bind the pool path directly, for example `/mnt/cache/appdata/motogp-timing`. Open the WebUI at port `8787` on your Unraid server. The app has no sign-in, so keep it on your private network or behind an authenticated proxy.

The image sets `GOGC=400`, which answers requests faster but uses more memory. On a small server, add the variable `GOGC` with the value `100` to go back to Go's default.

## Sync and explore

1. Open **Sync**, choose a season and one or more classes, and check the Grand Prix you want. **Sync all finished** queues the completed weekends for that season.
2. When the sync finishes, open **Explore**. Pick an event, class, and session. Select riders in the timing sheet to highlight them in the charts.
3. Run the same sync again to look for new sessions and late PDFs. The app skips the results and PDFs it already has. Select **Download again even if already stored** to refresh an existing session.
4. Use **Auto**, **Light**, or **Dark** in the header. The browser remembers your choice.

SQLite stores the parsed results and laps. The original classification JSON and PDFs are kept under `/data/raw`. Keep the entire data directory when replacing or backing up the container. You can browse saved sessions when MotoGP is unavailable. Archive coverage and the fields in the PDFs vary by season and class. The dashboard flags discrepancies where it can compare the parsed laps with the official classification.

Automatic sync is off by default. To check the current season periodically, set `MOTOGP_TIMING_AUTO_SYNC=6h` and choose classes with `MOTOGP_TIMING_AUTO_SYNC_CLASSES=MotoGP,Moto2,Moto3`. The first check runs at startup.

## Run from source

Use Go 1.27.4 or newer.

```sh
make test
make build
bin/motogp-timing serve --bind 127.0.0.1:8787 --data ./data
```

Use the command line to import a specific weekend or reprocess PDFs on disk. Stop the server first if it uses the same data directory.

```sh
bin/motogp-timing sync --year 2026 --class MotoGP,Moto2,Moto3 --event VAL --data ./data
bin/motogp-timing reparse --data ./data
```

MotoGP Timing is an unofficial personal project. MotoGP supplies the race data and timing documents. The MIT license applies to the application code.
