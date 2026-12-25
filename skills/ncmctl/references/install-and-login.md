---
title: ncmctl Installation and Login Guide
description: Install, upgrade, authenticate, log out, and troubleshoot ncmctl safely.
version: "0.4.0"
---

# Installation and Login Guide

[Install](#install) · [Upgrade](#upgrade) · [Runtime home](#runtime-home) · [Login](#login-methods) · [Logout](#log-out) · [Troubleshooting](#troubleshooting)

## Install

### Prebuilt binary

Extract the [GitHub Releases](https://github.com/chaunsin/netease-cloud-music/releases) archive for the user's OS and architecture. Put `ncmctl` on `PATH` and check `ncmctl --version` and `ncmctl --help`.

### Go install

Both source installation methods require Go 1.26.10 or newer.

```bash
go version
go install github.com/chaunsin/netease-cloud-music/cmd/ncmctl@latest
```

### Clone and install

```bash
git clone https://github.com/chaunsin/netease-cloud-music.git
cd netease-cloud-music
make install
```

### Docker

Use `chaunsin/ncmctl:latest`, `ghcr.io/chaunsin/ncmctl:latest`, or build locally with `make build-image`. Mount the same private directory at `/root` for login and later commands to preserve credentials and the database under `/root/.ncmctl/`.

```bash
docker pull chaunsin/ncmctl:latest
mkdir -p ./data
chmod 700 ./data

# Place a protected Cookie export at ./data/cookie.txt before login.
docker run --rm -it -v "$PWD/data:/root" chaunsin/ncmctl:latest \
  /app/ncmctl login cookie -f /root/cookie.txt

# Only if scheduled sign-in was requested.
docker run -d --name ncmctl-daily --restart unless-stopped \
  -v "$PWD/data:/root" chaunsin/ncmctl:latest /app/ncmctl task --sign
```

### Qinglong

The [Qinglong scripts](https://github.com/chaunsin/netease-cloud-music/blob/master/docs/qinglong.md) alone read `NCMCTL_QINGLONG_*`. The installer uses GitHub Releases via `https://ghproxy.net/`, `https://ghfast.top/`, `https://gh-proxy.com/`, then direct GitHub. It skips downgrades of valid installed semantic versions.

- `NCMCTL_QINGLONG_GITHUB_PROXIES` replaces the space-separated prefixes. An empty value forces direct access.
- `NCMCTL_QINGLONG_MAX_ATTEMPTS` sets attempts per URL for transient failures (default 1, higher values require curl 7.52.0+). Invalid content, checksum failures, or a version mismatch switch routes immediately.

## Upgrade

- **Standalone binary** — [`ncmctl update`](commands.md#update) replaces the current executable. Use `ncmctl update --proxy ""` for direct GitHub access.
- **Go or checkout** — repeat [Go install](#go-install) or check out the desired revision and run `make install`.
- **Docker** — pull the chosen image again and recreate the container with the same mount.

Preserve `<home>/.ncmctl/` and verify `ncmctl --version` in the target environment.

## Runtime home

Use the same [global flags](commands.md#global-flags) for each command, e.g. `ncmctl --home /srv/ncmctl login qrcode`. For a custom Cookie path, pass the complete [configuration](commands.md#configuration) with `--config`. Protect exported files, backups, header overrides, and host mounts separately from ncmctl's private POSIX state files.

## Login methods

Login contacts NetEase and uses the persistent Cookie jar. **Cookie and CookieCloud imports enter the jar before account validation.** Immediate, periodic, or exit writes can persist an invalid session. For tests, isolate `--home` and any custom Cookie path. Check for retained credentials after failure before proposing cleanup.

### Cookie file or string

Export a fresh browser Cookie containing `MUSIC_U`. Prefer a private file over a positional string, which may remain in shell history. `-f` / `--file` wins if both are supplied.

```bash
chmod 600 cookie.txt
ncmctl login cookie -f cookie.txt
ncmctl login cookie --format json -f cookies.json
ncmctl login cookie --format header 'MUSIC_U=...; __csrf=...'
```

For either input, omitting `--format` tries `netscape` (cookies.txt), `json` (Cookie Editor array), then `header` (semicolon-separated pairs). Use `netscape` even if older help misspells it.

### CookieCloud

Log in to the NetEase web player and sync CookieCloud manually first. Use a trusted server and network because HTTPS certificate verification is disabled.

```bash
ncmctl login cookiecloud --uuid '<uuid>' --password '<end-to-end-password>'
```

| Flag | Default | Description |
| --- | --- | --- |
| `-u, --uuid` | required | CookieCloud account UUID |
| `-p, --password` | required | CookieCloud password |
| `-s, --server` | `http://127.0.0.1:8088` | CookieCloud server URL |
| `-t, --timeout` | `30s` | Request timeout |
| `-H, --headers` | none | Comma-separated `key=value` request headers |

CookieCloud credentials and phone passwords require flags. There is no hidden prompt or dedicated credential environment variable. Use a protected Cookie file if exposing arguments in shell history or process listings is unacceptable.

### Phone SMS

`ncmctl login phone '<number>'` sends an SMS and prompts for its code. Avoid repeated sends. For either phone flow, `--countrycode` defaults to `86` (omit `+`). `-t` / `--timeout` defaults to `10m` for network requests and cannot interrupt terminal input.

### Phone password

`ncmctl login phone '<number>' --password '<password>'` uses a nonempty password (`-p`). Omitting it or supplying an empty value sends an SMS.

### QR code

```bash
ncmctl login qrcode --dir ./private-qr --timeout 5m
```

The command prints a QR code and writes `qrcode.png` (new files use mode `0600`). Scan and confirm in the mobile app. Authorization triggers image removal. Check for a leftover file after cancellation, timeout, or failure.

- `-d` / `--dir` defaults to the working directory. `-t` / `--timeout` defaults to `5m`.
- `-l` / `--level` sets error correction (0=7%, 1=15% default, 2=25%, 3=30%).
- `800` means missing, expired, or cancelled. `801` awaits scanning, `802` awaits confirmation, and `803` means authorized.

## Log out

After remote logout succeeds, `ncmctl logout` flushes client state and removes `cookie.json`, `xeapi.yaml`, and legacy `xeapi.json` under `<home>/.ncmctl/`. A custom Cookie path remains. Use `--clear-anonymous-token` only to also remove `anonymous_token`.

```bash
ncmctl --home /srv/ncmctl logout --clear-anonymous-token
```

## Troubleshooting

| Symptom | Check |
| --- | --- |
| Command missing or wrong version | Check `PATH` for the extracted binary, `go env GOBIN`, or `$(go env GOPATH)/bin` when GOBIN is empty. Check `go version` against [Go install](#go-install). |
| Missing `MUSIC_U` or failed login after browser logout | Log in to the web player again and export a fresh Cookie. |
| No matching CookieCloud Cookie | Verify the server, UUID, password, and manual sync of `music.163.com` with `MUSIC_U`. |
| Code `8821` or behavior verification | Stop repeated attempts. Try Cookie or SMS login later. |
| Expired QR code | Start `login qrcode` again and confirm within the timeout. |
| Lost login or Docker permission error | Check the runtime home, configured Cookie path, and ownership and permissions of the shared `/root` mount. |
| Config ignored or rejected | Pass the exact path with `--config` and check the [complete schema](commands.md#configuration) for missing or unknown fields. |
