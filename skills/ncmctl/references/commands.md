---
title: ncmctl Command Reference
description: Current command flags, behavior, safety boundaries, and configuration schema for ncmctl.
version: "0.4.0"
---

# Command Reference

## Contents

- [Getting help](#getting-help) · [Global flags](#global-flags) · [Configuration](#configuration) · [Install and login](install-and-login.md)
- [task](#task) · [yunbei](#yunbei) · [share](#share) · [fansgroup](#fansgroup) · [sign](#sign) · [partner](#partner) · [scrobble](#scrobble)
- [download](#download) · [cloud](#cloud) · [ncm](#ncm)
- [crypto](#crypto) · [curl](#curl) · [proxy](#proxy) · [update](#update) · [completion](#completion)

## Getting help

Check `ncmctl --help` or the most specific command, e.g. `ncmctl login cookie --help` or `ncmctl crypto decrypt --help`. A shared flag can list values that only some subcommands implement.

## Global flags

| Flag | Effect |
| --- | --- |
| `-v, --version` | Print build and runtime details. |
| `--debug` | Log raw API headers and bodies outside proxy redaction. Protect stderr, rolling logs, and redirected output. |
| `-c, --config` | Load one [complete YAML file](#configuration). Otherwise use embedded defaults, even if `~/.ncmctl/config.yaml` exists. |
| `--home` | Set the state root and substitute `${HOME}` in configured paths. Defaults to the OS user home. |

### Default paths under `<home>/.ncmctl/`

| Data | Files or directory |
| --- | --- |
| Credentials and sessions | `cookie.json`, `xeapi.yaml`, `anonymous_token` |
| Optional API header overrides | `header.yaml` |
| Badger database and rolling log | `database/badger/`, `log/ncm.log` |
| Proxy CA certificate and private key | `proxy/ca.crt`, `proxy/ca.key` |

## task

This long-running scheduler requires login. Choose one or more jobs explicitly. With no selector it fails, and `--runAll` schedules all six, including public posts, rewards, and high-risk play logs. Stop with Ctrl+C or SIGTERM.

```bash
ncmctl task --sign --scrobble
ncmctl task --yunbei --yunbei.task sign,claim
ncmctl task --fansgroup
ncmctl task --scrobble --scrobble.cron '0 20 * * *' --location Asia/Shanghai
```

Use five-field cron and an IANA time zone (`-l` / `--location`, default `Asia/Shanghai`). Follow each job link for defaults, limits, and side effects. Job options alone do not enable a job.

| Selector | Schedule flag and default | Job options |
| --- | --- | --- |
| [`--sign`](#sign) | `--sign.cron` = `0 10 * * *` | `--sign.automatic` |
| [`--yunbei`](#yunbei) | `--yunbei.cron` = `0 12 * * *` | `--yunbei.task`, `--yunbei.title`, `--yunbei.message`, `--yunbei.image`, `--yunbei.delete` |
| [`--partner`](#partner) | `--partner.cron` = `0 18 * * *` | `--partner.star`, `--partner.extStar` (extra scores), `--partner.extNum` (extra count) |
| [`--scrobble`](#scrobble) | `--scrobble.cron` = `0 18 * * *` | `--scrobble.num` |
| [`--share`](#share) | `--share.cron` = `0 9 * * *` | `--share.song-id`, `--share.title`, `--share.message`, `--share.image`, `--share.draw`, `--share.delete` |
| [`--fansgroup`](#fansgroup) | `--fansgroup.cron` = `30 10 * * *` | `--fansgroup.group-id`, `--fansgroup.title`, `--fansgroup.message`, `--fansgroup.image`, `--fansgroup.delete` |

- `--yunbei` selects all registered tasks unless narrowed with `--yunbei.task`. The `--yunbei.*` flags require `--yunbei` or `--runAll`. Both `--yunbei.task` and `--yunbei=false` conflict with `--runAll`.
- `--share.delete` requires `--share.draw=true` (the default). All three publishing jobs keep their notes by default.
- Sign and YunBei run one at a time in a process. Triggers for the same busy job skip immediately. The other job retries three times at 30-second intervals, then skips. Job failures are logged and the scheduler waits for the next trigger.

## yunbei

Use `ncmctl yunbei status` without execution flags to read balance, sign-in and task state. It also shows `taskId`, `userTaskId`, `actionType`, and `subAction`. Login is required for both modes.

```bash
ncmctl yunbei status
ncmctl yunbei --task sign --task claim
ncmctl yunbei --task reserve,listen-indie
ncmctl yunbei --task publish-note --delete
```

Bare `ncmctl yunbei` selects **all** registered tasks. Narrow with `-t` / `--task` (comma-separated or repeated). Execution is serial and checks server progress. Unknown entries are displayed and skipped. A translated task name never authorizes a write.

| Task | Behavior |
| --- | --- |
| `sign` | Sign in and claim confirmed consecutive sign-in rewards. |
| `claim` | Claim rewards for completed tasks. |
| `reserve` | Reserve an event and collect its reward when the server provides `reqId` and `checkToken`. |
| `view-vip-center` | Report a VIP center visit. |
| `follow-artist`, `like-song` | Temporarily follow an artist or like a song only when the original state is known, then restore and verify it. |
| `like-comment`, `collect-song`, `share-song` | Comment likes, playlist collection, and external shares are skipped without a stable server identity. |
| `publish-note` | Publish a public image-text note, kept by default. |
| `listen-indie` | Fetch bounded audio samples, wait 30 seconds per song and report using the server's `singleAmount`. |
| `play-daily-recommend` | Currently skipped (`取证未闭环，已跳过`). Successful play reports did not advance listening time. |

Only a selection including `publish-note` accepts note flags. A custom `--title` cannot be whitespace. A trimmed `--message` needs at least 20 Unicode characters for credit. `--image` requires a regular JPEG, PNG, GIF, or WebP file up to 20 MiB with matching content and extension. Symlinks are rejected.

Publication and credit are separate. The command checks up to seven times at 15-second intervals. After about 90 seconds, `action succeeded but task state did not change` means a nonzero exit even though the note may be public. Credit can arrive minutes later. Check `ncmctl yunbei status` before retrying. Once credited, use `ncmctl yunbei --task claim` if requested.

The same run cannot claim an unconfirmed entry. Even with `--delete`, only notes created and confirmed in that run qualify for deletion. Cancellation stops new work and allows bounded cleanup for reversals and deletions.

## share

All modes require login. `status` and `draw` both reject `--dry-run` and `--delete`.

| Command | Effect |
| --- | --- |
| `ncmctl share status` | Read registration, cycle, note count, and available draws. |
| `ncmctl share --dry-run` | Read state, select a song and preview text without registration, upload, publication, draws, or deletion. |
| `ncmctl share draw --count 3` | Consume up to three existing chances without publishing. |
| `ncmctl share` | Register if necessary, upload an image, publish a public note, trigger the challenge, confirm credit, and draw rewards. The note stays public by default. |

```bash
ncmctl share --song-id 1820944399 --image ./cover.jpg --title '每日打卡' \
  --message '分享一首今天听到的好歌，推荐给大家' --draw=false
```

| Flag | Default and limits |
| --- | --- |
| `-s, --song-id` | Random daily recommendation. Supply a positive song ID to override. |
| `-i, --image` | Temporary song cover download up to 20 MiB. A local file must be regular, nonempty, and not a symlink. |
| `-t, --title` | `今日推荐: <song name>`. Whitespace-only titles fail validation. |
| `-m, --message` | Built-in text. Overrides need at least 10 Unicode characters after trimming. |
| `-d, --draw` | Enabled by default for publishing. Use `--draw=false` to keep chances. |
| `-n, --count` | Limit draws to 1–8 in either draw or publish mode. Omit to use available chances up to eight. |
| `-D, --delete` | Off by default. Delete only the newly confirmed note after 5–14 seconds, **before** drawing. May affect full attendance. |

If already credited, the command skips publication and ignores deletion, but can still draw. If deletion fails, drawing does not proceed. Draws wait 1–5 seconds between attempts, stop when chances run out, and automatically claim YunBei prizes.

## fansgroup

Login is required. `ncmctl fansgroup status` is read-only and accepts group selection only. Bare `ncmctl fansgroup` runs outstanding missions for **all joined groups**. It never joins new groups.

```bash
ncmctl fansgroup status --group-id 1872529203038486609,1872529203038486610
ncmctl fansgroup -g 1872529203038486609 -t 'My check-in title' \
  -m 'A custom message with at least ten characters' -i ./cover.jpg --delete
```

| Flag | Default and limits |
| --- | --- |
| `-g, --group-id` | All joined groups. Supply numeric IDs, comma-separated or repeated. |
| `-t, --title` | Generated title. Whitespace-only overrides fail validation. |
| `-m, --message` | Randomized text. Overrides need at least 10 Unicode characters after trimming. |
| `-i, --image` | Group avatar. A local file must be regular, nonempty, and not a symlink. |
| `-d, --delete` | Keep notes by default. When enabled, delete only this run's successful publications after the group's missions. Use global `--debug` for sensitive diagnostics. |

Groups and missions run serially with random waits. Execution reports plays and shares, likes fan notes, publishes public notes, and changes song likes. Completed or unknown missions and like or speed-up missions without candidates are skipped.

- Likes target eligible `A_EV_2_` note threads and skip `R_MLOG_` videos. Speed-up waits 2–5 seconds before and between rounds, then unhearts, hearts, and unhearts a song. This can remove a prior heart or leave a heart if cleanup fails.
- A failed publication triggers no automatic repost or deletion. Only positive event IDs can be deleted. Duplicate IDs from repeated text earn no new progress and are recorded only once.

### Interpret results

The localized summary shows `done`, `partial`, `skipped`, or `failed` with counts and reasons when available. Business errors show the code and `message`, falling back to `msg`. Check the summary even when the exit code is zero.

| Observation | Outcome |
| --- | --- |
| **Session expired (301)** | An outer or inner 301 aborts the entire batch, including pending waits, writes, groups, progress refreshes, and deletions. One-shot execution exits nonzero. Completed work stands, remaining missions are marked skipped, and `--delete` lists all outstanding event IDs. Reauthenticate before retrying. |
| **Risk control (250)** | On feed lookup no likes are sent. During a like loop remaining attempts stop immediately. No successes means `failed`, some means `partial`. Other missions continue. Elsewhere 250 follows normal error handling. Do not retry automatically or attempt to bypass verification. |
| Missing membership or mismatched user ID | One read-only `GetUserInfo` check precedes mission access. A 301 or 200 with invalid profile means session expiry. With a valid session, unjoined groups skip successfully and ownership mismatches fail the group. Other check errors fail only that group. |
| Outer 200 with invalid mission data | `mission/all` requires `normal.success=true` with null or 200 code, also for `originality` when its title, code, or message is present. Invalid initial data fails the group. A failed final refresh warns and omits points unless it signals session expiry. All-skipped groups need no refresh. |
| Incomplete cleanup | Ordinary delete failures list undeleted IDs, mark an otherwise successful publication `partial`, and alone leave the exit code unchanged. A 301 stops even an in-progress cleanup. |

Ordinary group failures allow later groups to run. A failed prerequisite or a group with at least one executed mission and **all executed missions failed** causes a nonzero final exit. Skips do not count toward that test. Empty and all-skipped groups succeed. Under `task --fansgroup`, even a 301 ends only that round. The scheduler logs it and waits for the next trigger.

## sign

`ncmctl sign` performs YunBei and VIP sign-in once. Login is required even though VIP sign-in needs no active entitlement. `-a` / `--automatic` also claims available YunBei and eligible VIP rewards, increasing account risk.

## partner

`ncmctl partner` requires login and partner eligibility. It logs plays, waits 15–24 seconds per item and submits evaluations. Never use it as a connectivity check. Failures cause a nonzero exit or appear in scheduler logs.

```bash
ncmctl partner --star 3,4 --extra 2,3,4 --num 5
```

| Flag | Default | Description |
| --- | --- | --- |
| `-s, --star` | `3,4` | Unique base score choices from 1 through 5 |
| `-e, --extra` | `2,3,4` | Unique extra score choices from 1 through 5 |
| `-n, --num` | `random` | Extra evaluations, randomly 2–7 or a fixed 0–15 |

## scrobble

`ncmctl scrobble` submits play logs and carries a **high risk of account restrictions**. Login is required. Use `-n` / `--num` for 1–300 songs (default and daily cap 300), e.g. `ncmctl scrobble --num 200`.

Fewer new tracks may be available after deduplication. Deleting `<home>/.ncmctl/database/badger/` loses local history and the daily counter without resetting the server count.

## download

Login is required. Supply one or more numeric song IDs or song, album, artist, or playlist URLs. Files are renamed from temporary paths after server-provided MD5 verification.

```bash
ncmctl download --level hires 1820944399
ncmctl download --strict -l lossless -o ./music -p 5 \
  'https://music.163.com/playlist?id=593617579' 'https://music.163.com/#/album?id=34608111'
```

| Flag | Default | Description |
| --- | --- | --- |
| `-o, --output` | `./download` | Output directory |
| `-p, --parallel` | 5 | Concurrent downloads, 1-20 |
| `-l, --level` | `lossless` | Requested quality |
| `--encode-type` | `flac` | Encode type sent to the player endpoint |
| `--immerse-type` | `c51` | Immersive-audio type sent to the endpoint |
| `--strict` | false | Skip a song if the exact requested quality is unavailable |
| `--tag` | true | Compatibility flag. Neither value writes tags. |

| Quality | Aliases | Nominal level |
| --- | --- | --- |
| `standard` | `128` | 128 kbps |
| `higher` | `192` | 192 kbps |
| `exhigh` | `HQ`, `320` | 320 kbps |
| `lossless` | `SQ` | Lossless |
| `hires` | `HR` | Hi-Res |

## cloud

Upload exactly one local music file or recursively scan one directory. Login is required and uploads modify the account's cloud disk.

```bash
ncmctl cloud '/path/to/music.mp3'
ncmctl cloud '/path/to/music/'
ncmctl cloud --parallel 5 --minsize 1MB \
  --regexp '.*\.flac$' '/path/to/music/'
```

| Flag | Default | Description |
| --- | --- | --- |
| `-p, --parallel` | 3 | Concurrent uploads, supported range 1-10 |
| `-m, --minsize` | none | Skip smaller files (B, KB, MB, and variants) |
| `-r, --regexp` | none | Regular expression matched against candidate paths |

The current upload limit is 500 MB per file, and directory traversal rejects paths deeper than three levels. The command accepts extensions recognized by the repository's music-extension list, submits local tag metadata, polls conversion up to three times, and publishes the uploaded song to the account.

## ncm

Decode one or more local files or directories to MP3 or FLAC without login. Every positional path is an input. Set the destination with `-o` / `--output` (default `./ncm`, use `-o .` for the current directory).

```bash
ncmctl ncm '/path/to/file.ncm' -o ./decoded
ncmctl ncm '/path/to/directory' --output ./decoded --parallel 10
```

- `-p` / `--parallel` accepts 1–50 concurrent decodes (default 10). Scans are limited to three levels.
- Tags are written by default and may fetch cover art from the metadata URL when embedded art is missing. **`--tag` disables tag writing.**
- Missing paths and explicit non-`.ncm` files fail before output directory creation. Name collisions get a numeric suffix.

## crypto

Debug local payloads without login. `-k` / `--kind` defaults to `weapi`. JSON goes to stdout unless `-o` / `--output` names a file. Protect HAR files, keys, and decoded output.

### encrypt

Supply one JSON object or a file containing it. Supported kinds are `weapi`, `eapi`, and `linux`. EAPI requires the route (`-u` / `--url`) for its digest. The CLI does not expose XEAPI encryption.

```bash
ncmctl crypto encrypt --kind weapi '{"key":"value"}'
ncmctl crypto encrypt --kind eapi \
  --url /eapi/v3/song/detail '{"c":[]}'
ncmctl crypto encrypt --kind linux '{"method":"POST"}'
ncmctl crypto encrypt --kind weapi request.json \
  --output encrypted.json
```

### decrypt

```bash
ncmctl crypto decrypt --kind eapi --encode hex 'CIPHERTEXT'
ncmctl crypto decrypt --kind xeapi --encode hex 'CIPHERTEXT'
ncmctl crypto decrypt --kind xeapi --target request \
  --dynamic-key-encode hex \
  --dynamic-key 00112233445566778899aabbccddeeff \
  'B=...&S=...&R=...'
ncmctl crypto decrypt --url '/xeapi/*' capture.har
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `-e, --encode` | `hex` | Direct ciphertext in `string`, `hex`, or `base64` form |
| `-u, --url` | `*` | Path glob to restrict HAR entries |
| `--target` | `auto` | `request`, `response`, or HAR-only `both` |
| `--dynamic-key` | empty | Explicit XEAPI request key for `B` |
| `--dynamic-key-encode` | `string` | Key supplied as `string`, `hex`, or `base64` |

- **Direct input** defaults to an EAPI request or XEAPI response. For a URL-encoded XEAPI `B/S/R` form select `--target request`. Valid `R` yields the public-key version and session ID. The CLI preserves `S` in `request.params` and only validates its Base64 X25519/GCM framing. The envelope's inner `body` remains Base64.
- **Key limits** — missing the matching key for `B` yields `partial` JSON and a nonzero exit. The command neither logs the key nor reads it from `xeapi.yaml` or HAR headers. Arguments can expose it. WEAPI requests need an unavailable random key. Direct Linux and plain API decryption are unsupported.
- **HAR** defaults to both sides and parses only selected sides. `/xeapi/` paths identify XEAPI. Request fields may come from form parameters or the body. Recoverable XEAPI request errors populate `request.error`, retain available `R` metadata and allow remaining responses and entries to be written before a nonzero exit. Invalid HAR structure or response decryption errors stop immediately.
- **Output** pairs each request or response `ciphertext` with `ciphertextEncoding`. Direct hex and Base64 retain their representation after trimming. Raw strings and HAR response bytes become Base64.

## curl

`ncmctl curl` calls an exported Go API method. Inspect the method's login requirements and effects before invoking it. Both examples require an authenticated Cookie.

```bash
ncmctl curl --kind weapi --data '{}' GetUserInfo
ncmctl curl --kind weapi --method GetUserInfo --data '{}'
```

| Flag | Default | Description |
| --- | --- | --- |
| `-m, --method` | positional argument | Exported Go method name overriding the positional value |
| `-d, --data` | `{}` | JSON for the method's request struct. Unknown fields fail validation. |
| `-o, --output` | stdout | Formatted JSON destination |
| `-k, --kind` | `weapi` | Only `weapi`, `eapi`, `linux`, and `api` pass validation before client creation |
| `-t, --timeout` | `15s` | Overall call deadline |

## proxy

Monitor HTTP(S) traffic only from clients the user controls. Login is unnecessary. Set the client's HTTP and HTTPS proxy to the listener (default `127.0.0.1:9000`). Capture goes to stdout and diagnostics to stderr.

```bash
ncmctl proxy
ncmctl proxy > capture.log
ncmctl proxy --ca-cert ./ca.crt --ca-key ./ca.key
ncmctl proxy --xeapi-state-file ~/.ncmctl/xeapi.yaml
```

| Flag | Behavior |
| --- | --- |
| `--listen` | Unauthenticated host and port. Expose `0.0.0.0:9000` only temporarily behind a firewall on a trusted LAN. |
| `--ca-cert`, `--ca-key` | Supply an existing matching pair together or reuse/generate `<home>/.ncmctl/proxy/ca.crt` and `ca.key`. |
| `--max-body` | Display up to `1MB` per request or response by default. Forwarding is unaffected. |
| `--show-sensitive` | Disable default redaction. Credentials and identifiers can appear in terminal output and files. |
| `--xeapi-state-file` | Explicit initial session from a regular `xeapi.yaml` file up to 1 MiB. |
| `--xeapi-session-id`, `--xeapi-session-key` | Supply together. ID up to 1024 bytes, key exactly 16, 24, or 32 raw ASCII bytes without hex decoding. Arguments may expose the key. |

The proxy prints the CA path and SHA-256 fingerprint and never changes the trust store. Trust only `ca.crt` on the controlled client and remove trust when no longer needed. Never install, share, or commit `ca.key`.

### Missing traffic

- `ncmctl --debug proxy` adds `TLS_DIAGNOSTIC` records with CONNECT target, inspected ClientHello SNI, tunnel/MITM choice, certificate DNS/IP SANs, `cert_matches_connect` and `cert_matches_sni`. Check tunnel creation first. Requests reusing it produce no new `phase=connect` record.
- Matching NetEase CONNECT/Host names are captured. IP targets start with `action=inspect_sni`. Only an exposed matching NetEase SNI permits interception, keeping upstream pinned to the original IP. Upstream-first traffic, absent, malformed, hidden or unrelated SNI are tunneled unchanged.
- The outer listener accepts HTTP/1.1 and CONNECT only. Inside HTTPS tunnels both TLS legs independently negotiate HTTP/2 or HTTP/1.1 via ALPN. Fallback happens only during handshake. Failed HTTP/2 requests are never replayed.
- Also check certificate pinning, Android user-CA restrictions, QUIC/HTTP3, direct connections, proxy bypass, Encrypted ClientHello, and WebSocket frames.

### Capture output

- Structured data is recursively redacted. Malformed query fields keep safely decoded names with `[REDACTED]` values where possible. A rejected query gets a placeholder. Binary, media, multipart, invalid UTF-8, unsafe unstructured bodies and unknown-length requests (including chunked requests) are summarized. Display, decompression, parsing, or redaction errors leave forwarded bytes unchanged.
- EAPI, Linux and plain API payloads are decoded when possible. Linux target URLs supply the displayed logical path and query. WEAPI requests remain `unsupported` because their random key is unavailable.
- A blocked stdout can fill the queue and cause `CAPTURE_DROPPED`. A short write or output error triggers `CAPTURE_OUTPUT_ERROR` once on stderr. Later blocks may be missing. Ctrl+C or SIGTERM starts bounded shutdown even if a recorder worker remains blocked.

### XEAPI sessions and results

Startup sessions are opt-in. `--home` never loads a state file implicitly. A file needs `session.id` and `session.key` even if its public-key section is absent or expired. A flag pair overrides the same ID. Other IDs coexist.

Valid `X-Encr-Ssid` / `X-Encr-Sskey` response pairs update the in-memory cache before forwarding regardless of status, body capture, decoding, or output queue. Only the latest 256 sessions are retained, with no disk writes or retroactive decoding. IDs, all outer `R` copies and session headers are redacted by default. Diagnostics and internal errors omit keys. [crypto decrypt](#decrypt) uses its own explicit key.

| Observation | Interpretation |
| --- | --- |
| Complete request | Valid `R` identifies version and session. `S` gets framing validation only. A matching key for `B` restores the logical method, `/api/...` path, query, content type, and Base64 inner body for recursive redaction. |
| `partial` | Missing key, conflicting duplicate `B/S/R` values, another recoverable field error, or an omitted, truncated, or unreadable body. |
| `failed` | Invalid `R` in a complete request. |
| Response, including non-200 | Only valid JSON is `plaintext`. Otherwise expect raw binary EAPI AES-ECB ciphertext with bounded inner gzip expansion. No ASCII hex guessing. Empty bodies are never plaintext and incomplete captures are `partial`. |

## update

`ncmctl update` replaces the current executable with the latest GitHub release without a NetEase login. It skips equal or newer installed semantic versions. A branch name such as `master` permits reinstallation. An installed version check that times out stops the update.

The default route tries the built-in mirrors before GitHub. Pass `--proxy ""` for direct GitHub access only, or supply space-separated HTTPS prefixes to replace the mirror list. Paths are allowed. User information, query strings, fragments, and empty ports are rejected. Redirects omit the `Referer` header to keep private proxy paths out of subsequent requests.

The updater gets the checksum and archive through the same route, verifies SHA-256, and runs the candidate with `--version` before replacing the file. Only use mirrors you trust. Ctrl+C cancels the operation before replacement begins.

If cleanup fails after replacement, the command reports the installed version and returns an error. Check `ncmctl --version` before retrying. On Windows, the updater removes any previous `.old` backup only after the new binary is in place. A failure to delete the backup produces a warning.

## completion

`ncmctl completion <shell>` writes a script to stdout locally without login. Choose `bash`, `fish`, `powershell`, or `zsh`. Add `--no-descriptions` to omit completion descriptions. Consult `ncmctl completion <shell> --help` and confirm the destination before redirecting.

## Configuration

Start with the full `config/config.yaml` below. Pass it explicitly using `--config`. Missing sections are never merged from defaults. Unknown fields (including top-level `download`, `timeout`, or `output`) and unsupported log formats or levels fail validation.

```yaml
version: "1.0"
log:
  app: ncm
  format: text
  level: info
  stdout: false
  rotate:
    filename: "${HOME}/.ncmctl/log/ncm.log"
    maxsize: 100
    maxage: 7
    maxbackups: 3
    localtime: true
    compress: true
network:
  debug: false
  timeout: 60s
  retry: 3
  cookie:
    filepath: "${HOME}/.ncmctl/cookie.json"
    interval: 3s
database:
  driver: badger
  path: "${HOME}/.ncmctl/database/badger/"
```

`log.stdout: true` also sends logs to **stderr**. [`--home`](#global-flags) supplies `${HOME}` in the log, Cookie, and database paths.

With an explicit config, override fields with `NCMCTL_` variables using underscores between nested keys.

```bash
NCMCTL_LOG_LEVEL=debug \
NCMCTL_NETWORK_TIMEOUT=30s \
ncmctl --config ~/.ncmctl/config.yaml COMMAND
```
