# errata

[![license](https://img.shields.io/badge/license-MIT-blue)](https://github.com/f-klement/errata/blob/main/LICENSE)
[![release](https://img.shields.io/github/v/release/f-klement/errata?label=release)](https://github.com/f-klement/errata/releases)
[![docker hub](https://img.shields.io/docker/v/fklement/errata?sort=semver&label=docker%20hub&logo=docker&cacheSeconds=3600)](https://hub.docker.com/r/fklement/errata/tags)
[![docker pulls](https://img.shields.io/docker/pulls/fklement/errata?cacheSeconds=21600)](https://hub.docker.com/r/fklement/errata)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-buy%20me%20a%20coffee-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/fklement)

Like errata or find it useful? Offer me a coffee. All features are free either way.

errata checks the claims a repository makes about itself, such as a port in a README against
the port in the config, and prints each claim it finds false with the reason the check was
written. The [README](https://github.com/f-klement/errata/blob/main/README.md) says what it does
and why, and the [handbook](https://github.com/f-klement/errata/blob/main/docs/handbook.md)
teaches it from the first check on. This page covers the image.

## Run it

Mount the repository and make it the working directory:

```bash
docker run --rm -v "$PWD:/repo" -w /repo fklement/errata check
```

It reads `errata.yaml` from the repository root. A minimal one:

```yaml
checks:
  - id: readme-names-the-current-port
    reason: The service moved to port 8443. A README that still says 8080 sends people to nothing.
    scope: repo
    run: [bash, -c, '! grep -n "8080" README.md']
```

This check is a program: it exits 0 when its claim is true and 1 when it is false, and anything
else is unknown, which fails the run. A check can also be a rule that reads values out of files,
or a generated check.

`docker run --rm fklement/errata --help` prints every command, flag and exit code, as
[docs/cli.md](https://github.com/f-klement/errata/blob/main/docs/cli.md) does.
[docs/reference.md](https://github.com/f-klement/errata/blob/main/docs/reference.md) has every key
of `errata.yaml`, and the
[handbook's CI section](https://github.com/f-klement/errata/blob/main/docs/handbook.md#ci) has the
jobs for GitLab CI and GitHub Actions that run this image.

## What is in the image

- `errata`, a static Go binary, on `PATH`.
- Alpine Linux with bash 5.3, so a check can be a bash or POSIX shell script using `grep`, `sed`,
  `awk` and `find`.
- It runs as root, so a CI job can write its report into the workspace. Pass `--user` to
  `docker run` to run it as yourself.

A check that needs another program needs an image that has it:

```dockerfile
FROM fklement/errata:latest
RUN apk add --no-cache git python3 jq
```

## How it is built

A release builds the image with [ko](https://ko.build) from the `kos:` section of
[`.goreleaser.yaml`](https://github.com/f-klement/errata/blob/main/.goreleaser.yaml), from the
public source at its tag: errata as a static binary on top of `bash:5.3-alpine3.24`, pinned by
digest, for `linux/amd64` and `linux/arm64`. The
[GitHub release](https://github.com/f-klement/errata/releases) carries an SPDX SBOM for each
binary.

The [`Dockerfile`](https://github.com/f-klement/errata/blob/main/Dockerfile) builds the same image
with `docker build -t errata .`: the same base images, binary path, user and entrypoint. CI
builds it on every change and refuses a base image that differs from the release's.

## Tags

| Tag | Meaning |
|---|---|
| `latest` | the newest release |
| `X.Y.Z` | one release |
| `X.Y.Z-rc.N` | a release candidate, for trying a release before it ships; `latest` never points at one |

A version tag never changes after it is pushed, so pin one rather than `latest` to choose when you
upgrade. CI cuts and publishes a patch release on its own when a HIGH or CRITICAL vulnerability
with a fix turns up in the last release's image.

## License

MIT, see [LICENSE](https://github.com/f-klement/errata/blob/main/LICENSE).
