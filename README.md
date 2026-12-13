# Benix 2.0

Benix benchmarks the CPU, memory, storage and network of a Linux VPS. The CLI runs as a regular user. The optional Go server provides an API and a website for sharing results.

## Build and run

Use Go 1.25 or newer.

```sh
CGO_ENABLED=0 go build -o dist/benix ./cmd/benix
CGO_ENABLED=0 go build -o dist/benix-server ./cmd/benix-server
./dist/benix
./dist/benix --profile full --disk-dir /path/to/volume --output results.json
./dist/benix --only cpu --json
```

The default run performs the CPU, memory and disk benchmarks and prints its results locally. Use `--network` with one or more HTTPS download URLs to add network measurements. Configure the points you want to compare and use identical URLs and download limits across runs.

```sh
./dist/benix --only network --network https://example.com/test-file.bin --network-mib 8
./dist/benix --only disk --fio --disk-dir /path/to/volume
```

The CPU test measures SHA-256 with one worker and with the available Go worker count. Memory results include the buffer size. The default disk test uses buffered I/O, so sequential reads may be served from the OS cache. Disk tests create and remove their own temporary files.

`--fio` selects the detailed disk suite using installed fio and a filesystem that supports direct I/O. It runs three 1 GiB sequential write/read pairs and reports each round and the successful-round averages. It reports mean completion latency from a separate 4 KiB random read at queue depth 1. The mixed 50/50 random tests report read and write IOPS and bandwidth for 4 KiB, 64 KiB, 512 KiB and 1 MiB. Each mixed test uses one job, a 256 MiB working set, queue depth 64 and 15 seconds. These mixed settings follow Benix V1 rather than the two-job YABS workload.

## Share reports

```sh
mkdir -m 700 benix-state
./dist/benix-server --db benix-state/benix-v2.sqlite
./dist/benix --api http://127.0.0.1:3001 --upload
./dist/benix --api http://127.0.0.1:3001 --upload --private
```

The server listens on loopback by default. To publish it, terminate TLS at a reverse proxy and pass the final website URL as `--origin`. Apply request-rate limits at the proxy for the report submission route. In production, set `--origin https://benix.app` and route the website and `/api/v2/` through the same HTTPS virtual host to this process. The CLI defaults to `https://benix.app`. Use `--api` to select a different deployment.

`--upload` shares a report publicly. With `--private`, the report is unlisted and anyone with its URL can read it. A locally stored report requires no server.

The v2 API accepts schema 2 at `POST /api/v2/reports`. `GET /api/v2/reports` lists the latest public reports and `GET /api/v2/reports/{id}` retrieves an individual report. The service starts with a fresh SQLite store and does not import reports from the old MySQL database. The Go website renders reports under `/r/{id}`.

For partner links, set `BENIX_ADMIN_KEY` on the server and replace the ordered list with an authenticated `PUT /api/v2/partners`. Send `Authorization: Bearer <key>` and a JSON array of objects containing `name` and an HTTPS `url`. Sending an empty array removes the links. Read the public list at `GET /api/v2/partners` and the sitemap at `/sitemap.xml`.

## Regional network measurements

Pass `--network-auto` to test a Cloudflare edge and discover additional HTTPS test
servers in supported regions. The output separates the measurements by endpoint.
Download and upload are bounded by `--network-mib` (automatic uploads are capped at
2 MiB per endpoint). Latency is HTTP time to response headers. Discovery failure
or an unsupported upload is shown as missing data, with errors where available.
For a YABS-style TCP throughput measurement, install `iperf3` and pass an
iperf3 endpoint you have permission to test:

```sh
benix --only network --iperf3 server.example.net:5201 --json
```

The CLI measures eight TCP streams over ten seconds per direction, runs upload
and download sequentially, and records receiver throughput. Use an IPv4 address
or a bracketed IPv6 address to compare the same address family as a YABS run.
The TCP test does not measure latency. The HTTP payload limit does not apply to
iperf3. At 1 Gbps in both directions, one endpoint can transfer about 2.5 GB.
Results stay local unless `--upload` is supplied.

Use `--provider` and `--location` to add labels to a report.

## V1 web frontend

Build the companion `benix-web` frontend with `VITE_BENIX_V2=1` and point
`BENIX_FRONTEND_DIR` to its `dist` directory when starting `benix-server`.
The React app, report API and install/download routes can use the same HTTPS
origin. If serving the preview installer, add the Linux binaries and their
`SHA256SUMS` to `dist/downloads/` and set the installer download origin for
the deployment. With no frontend directory, the built-in Go pages are served.
