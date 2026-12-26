# EdgeTX CloudBuild

EdgeTX CloudBuild is an open-source EdgeTX firmware build service.

It is not meant to be run directly connected to the internet, but instead be behind a
proxy that will only allow the following endpoint prefixes toward the public interface:
- `/api/*`: public and authenticated endpoints.

If you are using the local file system storage (not recommended in production), you will need
to allow the download URL as well:
- `/firmwares/*`

The administrative UI is accessible from the root endpoint `/`. The static content endpoints are
**not** authenticated.

## Public API

The public API is documented [here](doc/PublicAPI.md).


## Build and run locally

It is possible to use this tool from command line as well.

### Prerequisites

Linux operating system with:
- `docker` (including `docker-compose` plugin).
- `git` (required only to checkout this repository).

### Setup

First clone this repository:

```shell
git clone https://github.com/EdgeTX/cloudbuild.git
```

Then you will need to configure some things:

```shell
# Create config from templates
cp api.env.example api.env
cp worker.env.example worker.env
```

For a quick test, all you need to edit is external URL (as it will be seen by web client)
and the directory in which the firmwares are stored.

```env
EBUILD_STORAGE_PATH=/home/rootless/src/static/firmwares
EBUILD_DOWNLOAD_URL=http://localhost:3000/firmwares
```

### Build container image

The runtime container image can be built with:

```shell
docker compose build api
```

### Run the containers

#### On the very first start

Start the API, which also creates the database:

```shell
docker compose up -d api
```

Workers only talk to the API, and need a token for that:

```shell
docker exec -it cloudbuild-api-1 ./ebuild auth create --worker worker
AccessKey: [some access key]
SecretKey: [very secret key]
```

Write it into `worker.env`:

```env
EBUILD_WORKER_TOKEN=[some access key]-[very secret key]
```

Then proceed to the next step to start the workers as well.

#### After the first time

Then the rest of the stack can be run all together:

```shell
docker compose up -d --scale worker=2
```

You can increase the number of workers if you want to build more firmwares in parallel.


## Using S3 compatible storage

To offload serving the firmware files to a S3 compatible storage, a few configuration
parameters need to be set additionally in the environment file (`api.env`):

```env
# Common settings for all provider
EBUILD_STORAGE_TYPE: S3
EBUILD_S3_ACCESS_KEY: myAccessKey
EBUILD_S3_SECRET_KEY: super-secret-key

# These settings depend on the provider:
EBUILD_S3_URL: https://s3.super-provider.com
EBUILD_S3_URL_IMMUTABLE: true

# Public download URL prefix (object key is appended to create download link)
EBUILD_DOWNLOAD_URL: https://bucket.s3.super-provider.com
```

## Generating a token to access the UI

To be able to use the administrative UI, a token must be generated for every user:

```shell
docker exec -it cloudbuild-api-1 ./ebuild auth create [some name]
AccessKey: [some access key]
SecretKey: [very secret key]
```

The token can be later removed:

```shell
docker exec -it cloudbuild-api-1 ./ebuild auth remove [Access Key]
token [Access Key] removed
```

## Database

Only the API uses the database, which is a SQLite file. New columns and tables
are added when the API starts:

```env
EBUILD_DATABASE_DSN=file:/var/lib/cloudbuild/cloudbuild.db
# Optional: a consistent copy, written at start and then once a day
EBUILD_DATABASE_BACKUP=/var/backups/cloudbuild/cloudbuild.db
```

The folder has to exist and be writable, because SQLite creates more files next
to the database.

Other programs on the same system can use the database at the same time, but not
through a network share or a folder shared with a virtual machine: SQLite's
locks don't work there. Use the backup file for these cases, and don't copy the
database file itself while it is in use. `./ebuild db backup [file]` writes a
backup at any time.

### Moving from Postgres

Postgres is not supported any more. Commit `465ab20` is the last version that can
copy a Postgres database to SQLite. All workers have to use the API already (see
below). Then:

1. Check out this commit and build it.
2. Stop the API, so that nothing changes meanwhile.
3. Run `./ebuild db migrate`, and then
   `./ebuild db copy file:/var/lib/cloudbuild/cloudbuild.db`, both still with the
   Postgres settings. This compares every row, and leaves the new database empty
   if anything is wrong. Postgres is only read from.
4. Change `EBUILD_DATABASE_DSN` and start the API in the current version.

## Workers

A worker gets its jobs from the API, and sends the firmware and the build log
back. It needs neither access to the database nor to the firmware storage, and
its configuration should not contain any of these credentials:

```env
EBUILD_API_URL=http://api:3000
EBUILD_WORKER_TOKEN=[Access Key]-[Secret Key]
```

A worker token can't be used for the administrative UI, and the other way
around. Workers are told apart by the name of their token and by their host
name, so at least one of both has to be different for each worker.

A job that is not finished 20 minutes after a worker got it is given up. If a
worker is restarted during a build, the job goes back into the queue.

### Updating from workers with database access

Update the API first. It continues to work with old workers, so they can be
changed one by one: create a token, replace the database and storage settings
with the two settings above, then start the new version.

## Limiting functions to host names

If the API is available under several host names, the administrative functions
and the ones for workers can be limited to one of them each. This way a proxy
can require an additional login for the former, and not expose the latter:

```env
EBUILD_ADMIN_HOST=dashboard.example.org
EBUILD_WORKER_HOST=api.internal
```

## Metrics

The API serves metrics for Prometheus at `/metrics`. This path has no
authentication, so don't make it public.

| Metric | Labels | Meaning |
| --- | --- | --- |
| `build_request_total` | `release`, `target`, `outcome` | requests: `ready` (already built), `new`, `pending`, `retry` or `failed` |
| `firmware_delivered_total` | `release`, `target` | answers with a download link |
| `build_request_option_total` | `option`, `value` | chosen options, like the language |
| `build_request_country_total` | `country` | needs `platform: cloudflare` in `config.yaml` |
| `build_request_client_total` | `client` | `buddy` (web), `buddy_app` (desktop), `companion`, `browser` or `other` |
| `build_request_os_total` | `os` | `windows`, `macos`, `linux`, `android`, `ios`, `chromeos` or `unknown` |
| `build_request_rejected_total` | `reason` | requests for something that can't be built |
| `build_request_sources` | `window` | different addresses in the last `24h`, `7d` and `30d` |
| `build_result_total` | `release`, `target`, `result` | `success`, or why the build failed |
| `build_wait_seconds` | | time until a build starts |
| `build_duration_seconds` | `version` | duration of successful builds |
| `build_lost_total` | | builds given up because the worker is gone |
| `firmware_files`, `firmware_bytes` | | stored firmware |
| `http_request_duration_seconds` | `route` | time to answer a request |

To see them on the "Metrics" page of the dashboard, collect them with Prometheus
or VictoriaMetrics, and tell the API where this server is:

```env
EBUILD_METRICS_URL=http://localhost:8428
```

Only admins can use the page, and only queries get through to the server. The
"Home" page also shows the free disk space if the server collects the metrics of
Prometheus' [node exporter](https://github.com/prometheus/node_exporter).

EdgeTX Buddy downloads the firmware as soon as it gets the link, so
`firmware_delivered_total` is close to the number of downloads.

The number of different addresses is an estimate (HyperLogLog, about 1% off).
Neither the metrics nor the data stored for them contain any addresses. IPv6
addresses count once per /64 network.

A build fails for one of these reasons:

- `too_big`, `compile_error`, `link_error`: the firmware can't be built with
  these options.
- `source_missing`: a repository or commit was not found. With a local Git
  mirror, it is often a new submodule that has to be added to the mirror.
- `download`, `disk_full`, `out_of_memory`, `timeout`, `storage`, `internal`:
  a problem of the server or the network.
- `other`: see the log of the build.

## Using a local Git mirror

To speed up builds, it is possible to use a local mirror by changing
the repository URL:
```env
EBUILD_SRC_REPO=http://local-mirror:8080/EdgeTX/edgetx
```

[cloudbuild-mirror](https://github.com/EdgeTX/cloudbuild-mirror) can be
used as a local mirror. It also supports automatic refreshing of the
targets (see next section).

With this configuration only, the submodules will still be fetched from `http://github.com`,
as the full URL is encoded into the respective `.gitmodules` files. Fortunately, Git offers
a simple to override this with [insteadOf](https://git-scm.com/docs/git-config#Documentation/git-config.txt-urlbaseinsteadOf).

Just mount this file into the workers at `/etc/gitconfig`:
```
[url "http://local-mirror:8080"]
  insteadOf = https://github.com
```

## Running builds in microVMs

By default, the build scripts run in a container inside the worker's container.
They are downloaded code, and shouldn't get at the worker's token or into the
network. For better isolation, every build can run in its own
[libkrun](https://github.com/libkrun/libkrun) microVM instead:

```env
EBUILD_BUILD_ISOLATION=microvm
# CPUs per build, at most 16 (default: all)
EBUILD_BUILD_CPUS=4
# Memory and disk per build in MiB (these are the defaults)
EBUILD_BUILD_MEMORY=4096
EBUILD_BUILD_DISK=6144
```

The microVM only gets the source code, on a disk that is deleted afterwards. It
has no network and no credentials, and runs under another user than the worker.

In this mode the worker is not run in a container, but directly as a user:

- The user must not be root, needs access to `/dev/kvm` (group `kvm`) and
  subordinate IDs in `/etc/subuid` and `/etc/subgid`.
- `podman`, `git` and `mkfs.ext4` have to be installed.
- The podman runtime `krun` has to support the annotation `krun.disks`, which is
  not part of crun yet. [build-crun-krun](https://github.com/raphaelcoeffic/build-crun-krun)
  builds a version that does.
- Each worker needs its own user, because it removes all containers and build
  folders it finds when it starts.

Example for a systemd service in `/etc/systemd/system/cloudbuild-worker.service`:

```ini
[Service]
User=cloudbuild-worker
WorkingDirectory=/opt/cloudbuild
EnvironmentFile=/etc/cloudbuild/worker.env
Environment=HOME=/var/lib/cloudbuild-worker
# Keep podman's processes and files inside this service
Delegate=yes
PrivateTmp=yes
RuntimeDirectory=cloudbuild-worker
RuntimeDirectoryMode=0700
Environment=XDG_RUNTIME_DIR=/run/cloudbuild-worker
ExecStart=/opt/cloudbuild/ebuild run worker

[Install]
WantedBy=multi-user.target
```

This also needs `~/.config/containers/containers.conf` for that user:

```toml
[engine]
cgroup_manager = "cgroupfs"
events_logger = "file"
```

## Refresh targets automatically from URL

It is also possible to fetch `targets.json` from a URL instead of a local
file. In that case, the targets are refreshed automatically (defaults to 5 minutes interval).

```env
# Use cloudbuild mirrored repository as the source for targets.json
EBUILD_TARGETS=http://local-mirror:8080/gitweb.cgi?p=EdgeTX/cloudbuild.git;a=blob_plain;f=targets.json;hb=HEAD
# This is the default refresh interval in seconds
EBUILD_TARGETS_REFRESH_INTERVAL=300
```

## Limiting targets and flag values to releases

Some radios, options and option values only exist in some EdgeTX releases.
In `targets.json` they can be limited with
[semver constraints](https://github.com/Masterminds/semver#checking-version-constraints),
checked against each release's version (`sem_ver` if set, e.g. `nightly`):

| Field | On | Limits |
|---|---|---|
| `version_supported` | a target | the target |
| `version_supported` | a flag | the whole flag, i.e. every value in that definition |
| `values_version_supported` | a flag | individual values, as a map from value to constraint |

```json
"targets": {
  "newradio": { "description": "Example New Radio", "version_supported": ">= 3.0.0-0" }
},
"flags": {
  "power_led_blue": {
    "build_flag": "POWER_LED_BLUE",
    "values": ["YES", "NO"],
    "version_supported": "< 3.0.0-0"
  }
},
"tags": {
  "colorlcd": {
    "flags": {
      "language": {
        "values": ["AR", "CN"],
        "values_version_supported": { "AR": ">= 3.0.0-0" }
      }
    }
  }
}
```

- A flag's `version_supported` and `values_version_supported` can be
  combined: a value is supported only if both allow the release. Keys of
  `values_version_supported` must be listed in `values`.
- Flags are defined globally and per tag. A constraint only applies to the
  definition it's in, so a flag defined in several places is limited in
  each.
- Build requests that use an unsupported target, flag or value for the
  requested release are rejected.
- The API exposes the result per release as `exclude_targets` and
  `exclude_flags`, so clients can hide what a release can't build. A flag
  with all its values excluded is dropped by clients.

**Use `-0` on the version in constraints** (`>= 3.0.0-0`, `< 3.0.0-0`)
when pre-releases should follow the same rule as releases. A constraint
without a pre-release part never matches pre-releases, so if pre-releases
are listed in `releases`:

- `>= 3.0.0` excludes `v3.0.0-rc1`; `>= 3.0.0-0` includes it.
- `< 3.0.0` also excludes `v2.12.6-rc1`; `< 3.0.0-0` includes 2.x
  pre-releases and excludes 3.0 ones.

`-0` is the lowest possible pre-release, so `3.0.0-0` sits just before every
3.0 pre-release. This only matters for releases with a pre-release version:
`nightly` uses `sem_ver` (e.g. `v3.0.0`), which isn't one.
