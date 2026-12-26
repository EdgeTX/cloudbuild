# Public Cloudbuild API

## Supported Targets

### **GET** - /api/targets

This endpoint allows for retrieving the supported targets and build options.
It returns the configured `targets.json` (see [here](../targets.json)).

Each release also includes what it can't build, computed from the
`version_supported` and `values_version_supported` constraints (see the
[README](../README.md#limiting-targets-and-flag-values-to-releases)):

- `exclude_targets`: targets not supported by this release.
- `exclude_flags`: option flag values not supported by this release, as a map
  from flag name to values, e.g. `{"language": ["AR"]}`.

Both are omitted when empty. Clients should hide these for the selected
release; build requests using them are rejected.

#### CURL

```sh
curl -X GET "https://cloudbuild.edgetx.org/api/targets"
```

## Build Job Requests

### **POST** - /api/jobs

This request allows for **creating** build jobs. In case this build job
(uniquely identified by `[commit hash, target, flags]`) already exists,
its current status is returned. If the build job does not exist, it will
be created.

#### CURL

```sh
cat << EOF > body.json
{
  "release": "v2.9.0",
  "target": "x9e",
  "flags": [
	{
	  "name": "sticks",
	  "value": "HORUS"
	}
  ]
}
EOF

curl -X POST -H "Content-Type: application/json" -d @body.json \
     https://cloudbuild.edgetx.org/api/jobs
```

#### Body Parameters

- **body** should respect the following schema:

```json
{
  "release": "v2.9.0",
  "target": "x9e",
  "flags": [
	{
	  "name": "sticks",
	  "value": "HORUS"
	}
  ]
}
```

### **POST** - /api/status

This request allows for **fetching the status** of an existing build jobs.
Build jobs are uniquely identified by `[commit hash, target, flags]`.

#### CURL

```sh
cat << EOF > body.json
{
  "release": "v2.9.0",
  "target": "x9e",
  "flags": [
	{
	  "name": "sticks",
	  "value": "HORUS"
	}
  ]
}
EOF

curl -X POST -H "Content-Type: application/json" -d @body.json \
     https://cloudbuild.edgetx.org/api/status
```

#### Body Parameters

- **body** should respect the following schema:

```json
{
  "release": "v2.9.0",
  "target": "x9e",
  "flags": [
	{
	  "name": "sticks",
	  "value": "HORUS"
	}
  ]
}
```

## Failed Builds

If a build failed, `/api/jobs` and `/api/status` still answer with a job. Its
`status` is `BUILD_ERROR`, and it says why:

``` json
{
  "status": "BUILD_ERROR",
  "error_type": "too_big",
  "error": "The firmware is too big for this radio. Try fewer options or another language."
}
```

- `error` is an English text for users.
- `error_type` is meant for programs, for instance to show a translated text. It
  is missing for some builds that failed before it was introduced.

| `error_type` | Meaning | Built again on request |
|---|---|---|
| `too_big` | the firmware doesn't fit into the radio's flash memory | no |
| `compile_error`, `link_error` | the release can't be built for this target with these flags | no |
| `timeout` | the build took too long | yes |
| `source_missing`, `download`, `disk_full`, `out_of_memory`, `storage`, `internal` | a problem on the server | yes |
| `other` | unknown | yes |

More types may be added. Clients should show `error` for those they don't know.

"Built again on request" means that a new request to `/api/jobs` starts the build
again, up to 3 times in a row. After that, it is possible again an hour after the
last attempt. Requests to `/api/status` never start a build.

Administrators can delete a job with `DELETE /api/job/<id>`, so that the next
request builds it from scratch, for instance after correcting `targets.json`.

## Error Format

All requests will return a JSON formated reply on errors.

Example:
``` json
{
  "error": "option flag not supported: ppm_unit=USE"
}
```
