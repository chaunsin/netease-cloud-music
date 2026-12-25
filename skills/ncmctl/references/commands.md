---
title: ncmctl Command Reference
description: Current command flags, behavior, safety boundaries, and configuration schema for ncmctl.
version: "0.4.0"
---

# Command Reference

## Contents

- [Getting help](#getting-help)
- [Global flags](#global-flags)
- [task](#task)
- [yunbei](#yunbei)
- [share](#share)
- [fansgroup](#fansgroup)
- [sign](#sign)
- [partner](#partner)
- [scrobble](#scrobble)
- [download](#download)
- [cloud](#cloud)
- [ncm](#ncm)
- [crypto](#crypto)
- [curl](#curl)
- [proxy](#proxy)
- [completion](#completion)
- [Configuration](#configuration)

Login and installation are documented in `install-and-login.md`.

## Getting help

The installed binary is authoritative for its version:

```bash
ncmctl --help
ncmctl COMMAND --help
ncmctl login METHOD --help
ncmctl crypto encrypt --help
ncmctl crypto decrypt --help
```

Do not infer that a value accepted by a generic flag is implemented by every subcommand. The limitations below reflect the current source behavior.

## Global flags

| Flag | Default | Description |
| --- | --- | --- |
| `--debug` | false | Enable verbose logs; API headers and bodies may expose secrets |
| `-c, --config <file>` | none | Load this exact complete YAML file; omitted sections are not merged |
| `--home <dir>` | OS user home | Select the `.ncmctl` state root and substitute this value for `${HOME}` in configured paths |
| `-v, --version` | - | Print build and runtime version information |

Without `--config`, ncmctl uses embedded defaults. It does not automatically read `~/.ncmctl/config.yaml`.

Global `--debug` enables raw API request/response logging outside the proxy redactor. Treat stderr, rolling logs, and redirected output as sensitive.

## task

Run selected account tasks on cron schedules as a long-running service. Login is required.

```bash
# Schedule all six jobs
ncmctl task --runAll

# Schedule selected YunBei tasks at noon
ncmctl task --yunbei --yunbei.task sign,claim

# Explicitly schedule the daily public song challenge
ncmctl task --share

# Schedule only the fans-group job
ncmctl task --fansgroup

# Only sign and scrobble
ncmctl task --sign --scrobble

# Change the scrobble schedule and timezone
ncmctl task --scrobble \
  --scrobble.cron '0 20 * * *' \
  --location Asia/Shanghai
```

| Flag | Default | Description |
| --- | --- | --- |
| `--runAll` | false | Register all six jobs (sign, YunBei, partner, scrobble, daily song challenge, fans group) |
| `--sign` | false | Register the sign job |
| `--yunbei` | false | Register the YunBei task job; runs all tasks unless `--yunbei.task` is set |
| `--partner` | false | Register the partner job |
| `--scrobble` | false | Register the scrobble job |
| `--share` | false | Register the public daily song challenge job |
| `--fansgroup` | false | Register the fans-group missions job |
| `--sign.cron` | `0 10 * * *` | Sign schedule |
| `--yunbei.cron` | `0 12 * * *` | YunBei schedule |
| `--yunbei.task` | empty | YunBei tasks; comma-separated or repeated; defaults to all |
| `--yunbei.title` / `--yunbei.message` | empty | Public YunBei note text overrides |
| `--yunbei.image` | empty | Local image for the public YunBei note |
| `--yunbei.delete` | false | Delete only the public YunBei note created and confirmed by that run |
| `--partner.cron` | `0 18 * * *` | Partner schedule |
| `--scrobble.cron` | `0 18 * * *` | Scrobble schedule |
| `--share.cron` | `0 9 * * *` | Daily song challenge schedule |
| `--share.song-id` | empty | Fixed song ID; empty uses daily recommendations |
| `--share.image` | empty | Fixed local image; empty uses the song cover |
| `--share.title` / `--share.message` | empty | Text overrides |
| `--share.draw` | true | Draw server-reported rewards after publishing |
| `--share.delete` | false | Delete only the new note after lottery; may affect full attendance |
| `--fansgroup.cron` | `30 10 * * *` | Fans-group schedule |
| `--fansgroup.group-id` | empty (joined groups) | Numeric group IDs; comma-separated or repeated; empty auto-lists groups the account has joined |
| `--fansgroup.title` / `--fansgroup.message` | empty | Fans-group note text overrides; a custom message needs at least 10 Unicode characters |
| `--fansgroup.image` | empty | Fixed local image; empty uses the fans-group avatar |
| `--fansgroup.delete` | false | Delete notes published by that run after its mission loop |
| `--sign.automatic` | false | Claim available sign rewards and eligible VIP rewards; increased account risk |
| `--partner.star` | `3,4` | Base evaluation score choices, each 1-5 |
| `--partner.extStar` | `2,3,4` | Extra evaluation score choices, each 1-5 |
| `--partner.extNum` | `random` | Extra evaluation count: `random` (2-7) or 0-15 |
| `--scrobble.num` | 300 | Requested play-log count, 1-300 |
| `-l, --location` | `Asia/Shanghai` | IANA timezone for cron |

Schedules use standard five-field cron syntax. With no task selector and without `--runAll`, the command exits with an error. `--yunbei` runs every registered YunBei task unless `--yunbei.task` narrows the selection. YunBei and fans-group scheduling change account state and keep newly published notes by default. Sign and YunBei share one in-process gate, so overlapping triggers retry three times and then skip instead of running concurrently. Press Ctrl+C or send SIGTERM to stop the service.

## yunbei

Inspect YunBei state or run YunBei tasks. Login is required. `status` is read-only; without `--task`, execution runs all registered tasks.

```bash
ncmctl yunbei status
ncmctl yunbei
ncmctl yunbei --task sign --task claim
ncmctl yunbei --task reserve,listen-indie
ncmctl yunbei --delete
```

`status` includes each entry's server `taskId`, `userTaskId`, `actionType`, and `subAction` for diagnosis. Those values are displayed only; unknown tasks are not routed by their translated name.

Valid task names and their behaviors:

| Task | Behavior |
| --- | --- |
| `sign` | Sign in and claim confirmed eligible consecutive sign-in rewards |
| `claim` | Claim YunBei rewards for completed tasks |
| `reserve` | Reserve the event and claim its reward |
| `view-vip-center` | Report the VIP center browsing action |
| `like-comment` | Like a comment and restore the original state |
| `follow-artist` | Follow an artist and restore the original state |
| `collect-song` | Collect a song into a playlist and restore the original state |
| `like-song` | Like a song and restore the original state |
| `publish-note` | Publish a public image-text note |
| `share-song` | Trigger an external song share |
| `listen-indie` | Play and report indie songs |
| `play-daily-recommend` | Play and report daily recommendations for a long time (currently skipped because the evidence gap is open) |

| Flag | Default | Description |
| --- | --- | --- |
| `-t, --task` | empty (all) | Tasks to run; comma-separated or repeated; defaults to all registered tasks |
| `--title` / `--message` | empty | Public-note text overrides; requires `publish-note` or running all tasks; a custom message needs at least 20 Unicode characters, matching the server rule 「发布一条≥20字的图文笔记」 |
| `--image` | empty | JPEG, PNG, GIF, or WebP regular file up to 20 MiB; content and extension must match, and symlinks are rejected; requires `publish-note` or running all tasks |
| `--delete` | false | Delete only the public note created by this run after task confirmation; requires `publish-note` or running all tasks |

The command loads one server snapshot, executes tasks serially in fixed stages, and confirms every write against refreshed server state. Artist follows and song likes are performed only when the original state is known, then reversed and queried again. Indie listening uses the server's `singleAmount` and a real 30-second wait per song. Daily-recommend playback uses the remaining seconds reported by the task and may run for more than 45 minutes. Cancellation stops new writes and gives compensation and note deletion a bounded cleanup window.

`publish-note` really publishes a public note. The server gates that task on 「发布一条≥20字的图文笔记」, so a note whose trimmed message is shorter than 20 Unicode characters publishes successfully and returns a positive event ID yet never advances the task; the built-in text and the `--message` floor both enforce the 20-character rule. A compliant note does advance it, but the server credits it asynchronously (measured between 3 seconds and 9.5 minutes), so `publish-note` re-reads the task up to 7 times, 15 seconds apart, instead of using the one-second window the other writes get. If the credit still has not appeared after roughly 90 seconds the run exits non-zero with `action succeeded but task state did not change` even though the note counts — verify with `yunbei status` and collect the reward with a separate `--task claim` run, because the same run blocks claiming entries whose credit is unconfirmed. Notes are deleted only when `--delete` confirmed the task in that run, so a note left unconfirmed by this timing gap stays public.

Running without `--task` selects the full local registry, but server availability still controls execution. Entries not present under a stable server task ID are shown as unavailable and skipped; ncmctl does not match translated task names or use fixed comment, playlist, song, or artist IDs. At present this affects comment-like, playlist-collect, and external-share tasks when the server supplies no stable identity. Reserve reward collection also refuses to send if the current response omits `checkToken`. These skips are deliberate safety boundaries, not successful task completion.

`play-daily-recommend` is gated off before its handler runs. Measured on 2026-11-03, its `startplay`/`play` reports to `/weapi/feedback/weblog` all returned `code=200 data=success` while `听音乐30分钟` stayed at `0/1800` for the whole run (still 0 more than three minutes after the report), so the seconds are counted by some other route that has not been evidenced. The run prints `取证未闭环，已跳过` and counts the task as skipped rather than failed, which also avoids tens of minutes of pointless audio fetching and waiting. See spec-004 G9 and Q7 before re-enabling it.

## share

Publish a public song note for the daily song challenge. Login is required. The publish flow changes account state, draws available rewards by default, and keeps the published note by default.

The command accepts one optional positional argument: `status` for a read-only view or `draw` for standalone lottery. Without a positional argument, the full publish flow runs.

```bash
# Read-only daily challenge state
ncmctl share status

# Publish with a specific song
ncmctl share --song-id 1820944399

# Publish with custom note content and a local image
ncmctl share --song-id 1820944399 \
  --title '每日打卡' \
  --message '分享一首今天听到的好歌，推荐给大家' \
  --image ./cover.jpg

# Preview without any account changes
ncmctl share --dry-run

# Publish, draw, then delete the new note
ncmctl share --delete

# Publish without drawing
ncmctl share --draw=false

# Draw existing chances without publishing
ncmctl share draw
ncmctl share draw --count 3
```

| Flag | Short | Default | Description |
| --- | --- | --- | --- |
| `--song-id` | `-s` | 0 (daily recommendations) | Song ID; empty selects a random song from daily recommendations |
| `--image` | `-i` | empty (song cover) | Local image file; empty downloads the song cover to a temporary file |
| `--title` | `-t` | empty (`今日推荐: <song name>`) | Note title override; whitespace-only values are rejected |
| `--message` | `-m` | empty (built-in text) | Note message override; must contain at least 10 Unicode characters after trimming |
| `--draw` | `-d` | true | Draw available rewards after publishing |
| `--delete` | `-D` | false | Delete the note published by this run after lottery; may affect full-attendance eligibility |
| `--dry-run` | - | false | Read state and prepare text without changing account state, uploading, or drawing |
| `--count` | `-n` | 0 (all server-reported chances) | Number of draws, 1–8; used by the publish flow and by `draw` |

### Subcommands

**`share status`**: Read-only view of the daily song challenge state: registration status, activity cycle, published-note count, and available reward chances. Accepts no execution or note-writing flags (`--song-id`, `--image`, `--title`, `--message`, `--draw`, `--delete`, `--dry-run` are all rejected).

**`share draw`**: Consume existing server-reported lottery chances without publishing a new note. Accepts `--count` to limit the number of draws; without it, draws all available chances. Rejects `--dry-run` and `--delete`.

### Publish flow

The full publish sequence:

1. **Load account state**: authenticate, fetch user info and the registration guide.
2. **Register activity**: if not yet registered for the current cycle, the command registers automatically.
3. **Select song**: use `--song-id` if provided; otherwise pick a random song from daily recommendations.
4. **Download or use image**: `--image` selects a local file; otherwise the song cover is downloaded to a temporary file (up to 20 MiB).
5. **Upload image**: upload the image via the event upload endpoint.
6. **Publish note**: publish a public song note via the daily song share endpoint.
7. **Trigger challenge**: notify the server that the daily share action has been performed, then re-read the guide to confirm the note was credited.
8. **Draw rewards**: if `--draw` is true (the default), consume available lottery chances. When a YunBei prize is drawn, it is automatically claimed. Each draw waits 1–5 seconds to reduce risk-control exposure.
9. **Delete note**: if `--delete`, wait 5–14 seconds, then delete only the note published by this run.

`--dry-run` stops after step 3, printing the selected song and prepared text without registering, uploading, publishing, triggering, drawing, or deleting.

Already-published state (`stateCompleted`) skips steps 3–7; `--delete` is silently ignored when no new note was published in this run.

## fansgroup

Inspect or run daily fans-group missions. Login is required. The execution mode reports play logs and share progress, likes fan notes, publishes public image-text notes, and uses heart/unheart actions for the daily speed-up mission. These actions can trigger account risk controls; published notes are kept by default.

```bash
# Auto-list joined groups and show their status (read-only)
ncmctl fansgroup status

# Auto-list joined groups and run outstanding missions
ncmctl fansgroup

# Process multiple groups serially
ncmctl fansgroup --group-id 1872529203038486609,1872529203038486610

# Use custom note content and remove notes published by this run
ncmctl fansgroup -g 1872529203038486609 \
  -t 'My check-in title' \
  -m 'A custom message with at least ten characters' \
  -i ./fansgroup-cover.jpg \
  -d
```

| Flag | Default | Description |
| --- | --- | --- |
| `-g, --group-id` | empty (joined groups) | Numeric fans-group IDs; comma-separated or repeated; empty auto-lists groups the account has joined |
| `-t, --title` | empty (generated title) | Public-note title override; whitespace-only values are rejected |
| `-m, --message` | empty (randomized built-in text) | Public-note message override; after trimming, it must contain at least 10 Unicode characters |
| `-i, --image` | empty (fans-group avatar) | Non-empty local regular file used for the public note; symlinks are rejected |
| `-d, --delete` | false | Delete only notes successfully published by this run, after the mission loop; non-301 delete failures mark the publish mission `partial` without changing the exit code, while a 301 aborts the batch with a non-zero exit |

`status` still requires an authenticated session. It accepts `--group-id` but rejects all note-writing flags (`--title`, `--message`, `--image`, and `--delete`). When `--group-id` is omitted, the command lists the account's joined groups automatically; specify `--group-id` to override. The command does not join groups automatically; groups the account has not joined are skipped.

Groups and missions run serially with random waits between actions. The like mission only targets `A_EV_2_` event note threads (skipping `R_MLOG_` video threads, which `/resource/like` does not support and which trigger code `250` errors). The speed-up flow uses the shared `weapi` song-like endpoint and waits 2–5s before its first write as well as between rounds; it unhearts, hearts, then unhearts a selected song, and if the final cleanup fails, the command reports that a heart may remain. Completed and unknown tasks, verified-unjoined groups, and like or speed-up tasks with no usable candidates are skipped according to server-reported progress. When every mission in a group is skipped without executing any task, final progress is not re-fetched via a duplicate `mission/all` call.

**Group isolation and exit codes (non-session-failure rules)**: for ordinary non-301 failures, a failed group does not block subsequent groups. A group is judged failed only under the non-session-failure D3 rule: it executed at least one mission and every executed result is `failed` (skipped items do not count); an empty mission set, all-skipped results, or a verified-unjoined group counts as group success. Read/precondition failures (non-301) and groups meeting that all-failed rule produce a non-zero exit after the remaining groups have been processed. Ordinary non-301 delete failures alone mark the publish mission `partial` and do not change the exit code. A confirmed `301` session failure is never isolated to a single group and bypasses D3 (see below). Under `ncmctl task --fansgroup`, any failed run — including a `301` session-expiry abort — ends only the current cron round, logs the error (never swallowing it as success), and waits for the next cron trigger without auto-retrying or killing the long-running scheduler process.

**Error messages and BFF validation**: `ResourceLikeResp` and the fans-group responses parse `msg` as well as `message`, and the shared `weapi` song-like responses carry both `message` and `msg`. All non-200 business errors prefer a non-empty `message` and otherwise fall back to `msg`, formatted uniformly as `code=%d message=%q` (so empty text is visible as `""`). Code `301` appends a session-expired / please-log-in-again hint, code `250` appends a risk-control / operation-restricted hint, and other non-200 errors with empty text note that the server returned no error message; the initial session-load `need login` error likewise includes `code` and the error text.

- BFF endpoints such as `mission/all` and `user/group/detail/get` can return outer `code:200` during session expiry or degradation while carrying an unhealthy inner payload (`normal.success=false`, `normal.code=301`, empty `normal.data`, `remainingIntegral=0`) or an empty member detail. The command checks outer `Code` and `Error` (when present), plus inner `Normal.Success` and `Normal.Code` for `mission/all` (healthy means `Success=true` and inner `Code` is null or 200); when `Originality.Data.Title` is non-empty or its inner `Code`/`Message` is present, its inner `Success`/`Code` are checked too. Outer or inner `301` is always treated as session expiry; other non-301 inner failures fail the group precondition with the inner code/message rather than being treated as an empty mission list.
- `Joined=false` (including `fansGroupMemberDetail: null`) triggers one read-only `GetUserInfo` re-check before anything else: if it returns `301` or returns `200` with a missing/invalid profile, the session is treated as expired and circuit-broken; other non-200 codes or transport errors fail only that group's precondition — in both cases the command neither prints the unjoined notice, returns success, nor calls `mission/all`. If the session is confirmed still valid, the group is genuinely unjoined: the command prints the unjoined skip notice, skips successfully (returns nil), and never calls `mission/all` for that group.
- If `Joined=true` but the member detail has a non-zero `userId` that differs from the logged-in `uid`, that is a member-ownership anomaly: the same read-only session re-check runs (expired session → circuit break; valid session → non-301 member-detail precondition failure with no write missions).

**Risk-control `250` (like missions only, no auto-retry)**: `/api/resource/like` and `/api/song/like` are Yidun risk-control endpoints that may return business code `250` (risk control / operation restricted) and then invalidate the server session with `301`.

- Feed returns `250`: the like mission immediately becomes `failed` without sending any like request (reason includes the risk-control cause and server message), and subsequent missions continue.
- A like iteration returns `250`: after printing the error, the command immediately stops the remaining iterations of this like mission — no further sleep and no requests to remaining posts. With 0 prior successes it is `failed`; with >0 prior successes below the target it is `partial`. The reason notes `code=250` risk control, that remaining iterations were stopped, and the server text. Subsequent missions in the group (such as speed-up) still run.
- No automatic retry and no captcha/risk-control bypass is attempted. Non-like endpoints returning `250` are recorded as ordinary non-200 business failures with the full message (including the risk-control hint) under their normal aggregation rules, without a special circuit break. If any interface later returns `301` in the same run — even after earlier `done` tasks — it triggers the `301` global circuit break below with a non-zero exit.

**Session-expiry `301` global circuit break**: any business endpoint with outer `code=301`, an inner `code=301` in the mission list, or a failed read-only `GetUserInfo` re-check on `Joined=false` / member-ownership anomaly marks the session as expired (an internal sentinel recognizable via `errors.Is`). Once confirmed, the command immediately aborts the entire batch: it stops remaining iterations of the current mission and issues no further mission write requests, no further group requests, no further sleeps, no final `mission/all` progress request, and no `--delete` delete requests (if already deleting, it stops further delete waits and requests). On circuit break it still prints the current group's mission-result summary (already-completed missions stay labeled as completed; remaining unexecuted missions are shown as skipped with a reason stating they were aborted due to session expiry and not executed) and an explicit re-login prompt; when `--delete` is enabled and notes published this run remain undeleted, it lists every event ID that was not successfully deleted (including those never attempted). One-shot execution exits non-zero. For background inspection of raw `msg`/`message` and session responses, pass the global `--debug` flag (no short flag; sets logger level to debug and stdout on); `-d` is shorthand for `--delete`, not debug.

**Un-deletion and final-progress safeguards**:

- `--delete` never targets an older note. Publish business failure itself still means no delete, no republish, and a mission result of `failed`/`partial` based on the publish outcome. Non-301 delete failures (transport error or non-301 `code != 200`) are logged per item with their reason (including `msg`) and aggregated into an undeleted ID list; the publish mission is marked `partial` (downgraded from `done`, kept `partial` or `failed` if already so) with the undeleted event IDs in its reason, and the terminal summary shows them prominently. A `301` during deletion stops further delete requests and waits and follows the `301` circuit break with non-zero exit and the full undeleted ID list.
- Final progress (`mission/all` re-read) is best-effort. An outer non-301 non-200 code or transport error only logs a `Warn` and prints a brief fetch-failure notice, returning nil without changing the exit code. An outer or inner `301` triggers the session-expiry circuit break with a non-zero exit and does not print remaining integral. Outer 200 with an unhealthy inner `Normal` (`Success=false` or inner `Code` not null/200) prints a data-abnormality notice and logs `Warn` instead of a misleading zero remaining integral, and is not treated as success.
- The terminal mission-result summary uses localized labels corresponding to `done` (success), `partial` (partial success), `skipped` (skipped), and `failed` (failure) rather than bare English enum strings, appending `(succeeded/target)` counts when the target is greater than 0 and ` — <reason>` when a reason is set.

## sign

Run YunBei and VIP sign-in actions once. Login is required; VIP sign-in does not require an active VIP entitlement.

```bash
ncmctl sign
ncmctl sign --automatic
```

| Flag | Default | Description |
| --- | --- | --- |
| `-a, --automatic` | false | Claim available YunBei and eligible VIP rewards in addition to sign-in |

Automatic reward handling performs more account actions and may increase risk-control exposure.

## partner

Submit music-partner evaluations once. Login and partner eligibility are required.

```bash
ncmctl partner
ncmctl partner --star 3,4 --extra 2,3,4
ncmctl partner --num 5
```

| Flag | Default | Description |
| --- | --- | --- |
| `-s, --star` | `3,4` | Unique base score choices from 1 through 5 |
| `-e, --extra` | `2,3,4` | Unique extra score choices from 1 through 5 |
| `-n, --num` | `random` | Extra evaluation count: `random` (2-7) or 0-15 |

The command reports play events, waits 15-24 seconds per item, and submits evaluations. It changes account state; do not use it as a connectivity test. Failures propagate through the process exit status and through the `task` scheduler log.

## scrobble

Submit play logs to increase the account's listen count. Login is required and the feature has a high risk of account restrictions.

```bash
ncmctl scrobble
ncmctl scrobble --num 200
```

| Flag | Default | Description |
| --- | --- | --- |
| `-n, --num` | 300 | Requested songs, 1-300; the daily total is capped at 300 |

Deduplication and the daily counter are stored in `<home>/.ncmctl/database/badger/`. Deleting the database loses the local history and does not reset NetEase's server-side count. The command may complete fewer songs when the available top-list tracks are already recorded.

## download

Download one or more songs, albums, artists, or playlists. Login is required. A bare numeric input is treated as a song ID; URLs identify song, album, artist, or playlist resources.

```bash
# Song ID or URL
ncmctl download --level hires 1820944399
ncmctl download --level lossless \
  'https://music.163.com/song?id=1820944399'

# Album, artist, or playlist URL
ncmctl download 'https://music.163.com/#/album?id=34608111'
ncmctl download --strict 'https://music.163.com/#/artist?id=33400892'
ncmctl download 'https://music.163.com/playlist?id=593617579'

# Destination and parallelism
ncmctl download --output ./music --parallel 5 1820944399

# Multiple resources in one invocation
ncmctl download 1820944399 \
  'https://music.163.com/playlist?id=593617579'
```

| Flag | Default | Description |
| --- | --- | --- |
| `-o, --output` | `./download` | Output directory |
| `-p, --parallel` | 5 | Concurrent downloads, 1-20 |
| `-l, --level` | `lossless` | Requested quality |
| `--encode-type` | `flac` | Encode type sent to the player endpoint |
| `--immerse-type` | `c51` | Immersive-audio type sent to the endpoint |
| `--strict` | false | Skip a song if the exact requested quality is unavailable |
| `--tag` | true | Compatibility placeholder; download tag writing is not implemented and either boolean value currently has no effect |

Quality names and aliases:

| Quality | Aliases | Nominal level |
| --- | --- | --- |
| `standard` | `128` | 128 kbps |
| `higher` | `192` | 192 kbps |
| `exhigh` | `HQ`, `320` | 320 kbps |
| `lossless` | `SQ` | Lossless |
| `hires` | `HR` | Hi-Res |

The command writes to a temporary file, verifies the server-provided MD5, and then renames the completed file.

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
| `-m, --minsize` | none | Skip smaller files; units include B, KB, and MB variants |
| `-r, --regexp` | none | Regular expression matched against candidate paths |

The current upload limit is 500 MB per file, and directory traversal rejects paths deeper than three levels. The command accepts extensions recognized by the repository's music-extension list, submits local tag metadata, polls conversion up to three times, and publishes the uploaded song to the account.

## ncm

Decode local `.ncm` files without logging in.

```bash
ncmctl ncm '/path/to/file.ncm' --output ./decoded
ncmctl ncm '/path/to/directory' --output ./decoded --parallel 10

# Historical inverted flag: this disables tag writing
ncmctl ncm '/path/to/file.ncm' --tag
```

Every positional path is treated as an input. Set the destination only with `-o`/`--output`; for example, use `ncmctl ncm '/path/to/directory' -o .` to write to the current directory.

A missing path or an explicitly provided non-`.ncm` file returns an error before the output directory is created.

| Flag | Default | Description |
| --- | --- | --- |
| `-o, --output` | `./ncm` | Output directory |
| `-p, --parallel` | 10 | Concurrent decodes, 1-50 |
| `--tag` | false | Despite its name, setting it disables tag writing |

Tags are written by default for supported MP3 and FLAC output. Directory traversal rejects paths deeper than three levels. Existing destination names are preserved by adding a numeric suffix.

## crypto

Inspect supported API encryption formats locally. This is a debugging tool, not an authentication bypass.

```bash
# Encrypt a JSON string or a file containing one JSON object
ncmctl crypto encrypt --kind weapi '{"key":"value"}'
ncmctl crypto encrypt --kind eapi \
  --url /eapi/v3/song/detail '{"c":[]}'
ncmctl crypto encrypt --kind linux '{"method":"POST"}'
ncmctl crypto encrypt --kind weapi request.json \
  --output encrypted.json

# Direct EAPI request decryption (the default EAPI target)
ncmctl crypto decrypt --kind eapi --encode hex 'CIPHERTEXT'

# Direct XEAPI response decryption (the default XEAPI target)
ncmctl crypto decrypt --kind xeapi --encode hex 'CIPHERTEXT'

# Direct XEAPI request form; B decrypts only with the explicit dynamic/session key
ncmctl crypto decrypt --kind xeapi --target request \
  --dynamic-key-encode hex \
  --dynamic-key 00112233445566778899aabbccddeeff \
  'B=...&S=...&R=...'

# HAR defaults to request and response; restrict the path for mixed captures
ncmctl crypto decrypt --url '/xeapi/*' capture.har
```

Parent flags:

| Flag | Default | Description |
| --- | --- | --- |
| `-k, --kind` | `weapi` | Payload mode: `weapi`, `eapi`, `xeapi`, or `linux`; support differs by subcommand |
| `-o, --output` | stdout | Write JSON output to this file |

`encrypt` adds `-u, --url`, which is required for EAPI because the route participates in the digest. XEAPI encryption exists in the Go library but is deliberately not exposed by this command.

`decrypt` adds:

| Flag | Default | Description |
| --- | --- | --- |
| `-e, --encode` | `hex` | Direct response or EAPI ciphertext encoding: `string`, `hex`, or `base64` |
| `-u, --url` | `*` | Path glob used while selecting HAR entries |
| `--target` | `auto` | `auto`, `request`, `response`, or `both`; direct input does not allow `both` |
| `--dynamic-key` | empty | Explicit XEAPI dynamic/session key used to decrypt request `B` |
| `--dynamic-key-encode` | `string` | Dynamic key encoding: `string`, `hex`, or `base64` |

For direct input, `auto` selects an EAPI request or an XEAPI response. Select `--target request` for a URL-encoded XEAPI `B/S/R` form. `R` always yields the public-key version and session ID when valid. `B` additionally needs the exact dynamic/session key; without it, the command writes a `partial` JSON result and exits non-zero. `S` is preserved in `request.params` and its strict Base64 X25519/GCM frame shape is validated, but it cannot be decrypted without the corresponding X25519 private key. The decrypted request is the complete XEAPI envelope; an envelope `body` remains Base64 text.

For HAR input, `auto` selects both request and response. XEAPI is detected from the `/xeapi/` path, and request fields can come from HAR form parameters or the form body. Only the side selected by `--target` is parsed. A request-side failure, including a malformed form or missing field, is recorded in `request.error`; recoverable `R` metadata is retained, remaining responses and entries are still processed, the complete JSON is written, and the command then exits non-zero. HAR structure and response-decryption errors still fail immediately.

Each populated `request.ciphertext` or `response.ciphertext` has a matching `ciphertextEncoding`. Direct hex and Base64 input keeps its representation after surrounding whitespace is removed. Raw `string` input and HAR response bytes are emitted as Base64 so arbitrary binary ciphertext can be reconstructed without JSON UTF-8 replacement.

WEAPI request decryption still requires its unavailable random client key; direct Linux and plain-API decrypt branches are not implemented. `--kind` being accepted by the parent command does not imply support in both subcommands.

HAR files, dynamic/session keys, and decrypted output can contain credentials and personal data. The key is never inferred from HAR response headers or `xeapi.yaml`, and ncmctl does not log its value. Because `--dynamic-key` is a command-line flag, the shell history and process list may still expose it; use only a controlled environment and do not persist or share command output casually.

## curl

Reflectively invoke an exported method from one API wrapper package. This is an ncmctl subcommand, not the system `curl` command.

```bash
# Calls weapi.Api.GetUserInfo; requires an authenticated Cookie
ncmctl curl --kind weapi --data '{}' GetUserInfo

# The flag form overrides the positional method name
ncmctl curl --kind weapi --method GetUserInfo --data '{}'
```

| Flag | Default | Description |
| --- | --- | --- |
| `-m, --method` | positional argument | Exported Go API method name; not an HTTP verb |
| `-d, --data` | `{}` | JSON decoded into that method's request struct; unknown fields fail |
| `-o, --output` | stdout | Write formatted response JSON to this file |
| `-k, --kind` | `weapi` | Wrapper package: `weapi`, `eapi`, `linux`, or `api` |
| `-t, --timeout` | `15s` | Context deadline for the invocation |

The selected endpoint determines login requirements and side effects. Inspect the method before invoking unfamiliar names. Any `--kind` value outside the four listed values is rejected before the API client is created.

## proxy

Monitor HTTP and HTTPS requests from a client the user controls. The command itself does not require a NetEase login.

```bash
# Local-only listener
ncmctl proxy

# Captures to a file; startup and diagnostics remain on stderr
ncmctl proxy > capture.log

# Trusted LAN only: unauthenticated listener
ncmctl proxy --listen 0.0.0.0:9000

# Existing matching CA pair
ncmctl proxy --ca-cert ./ca.crt --ca-key ./ca.key

# Change runtime root and generated CA location
ncmctl --home /srv/ncmctl proxy

# Larger display limit and no redaction: sensitive output
ncmctl proxy --max-body 4MB --show-sensitive

# Explicitly seed XEAPI decryption from canonical persisted state
ncmctl proxy --xeapi-state-file ~/.ncmctl/xeapi.yaml

# Or provide one raw-ASCII session pair (visible in process arguments/history)
ncmctl proxy --xeapi-session-id SESSION_ID \
  --xeapi-session-key '0123456789abcdef'
```

| Flag | Default | Description |
| --- | --- | --- |
| `--listen` | `127.0.0.1:9000` | Explicit proxy host and port |
| `--ca-cert` | generated path | Existing CA certificate; requires `--ca-key` |
| `--ca-key` | generated path | Existing CA private key; requires `--ca-cert` |
| `--max-body` | `1MB` | Per-request/response display limit; forwarding is not truncated |
| `--show-sensitive` | false | Disable credential and personal-data redaction |
| `--xeapi-session-id` | empty | XEAPI session ID of at most 1024 bytes; requires `--xeapi-session-key` |
| `--xeapi-session-key` | empty | Raw ASCII AES key of 16, 24, or 32 bytes; never hex-decoded |
| `--xeapi-state-file` | empty | Explicit canonical `xeapi.yaml` used only to seed the in-memory session cache |

With no CA flags, ncmctl creates and reuses:

- `<home>/.ncmctl/proxy/ca.crt`
- `<home>/.ncmctl/proxy/ca.key`

Install and trust only `ca.crt` on the client device. The command prints its path and SHA-256 fingerprint but does not modify any trust store. Keep `ca.key` private.

The global `--debug` flag adds `TLS_DIAGNOSTIC` records for CONNECT decisions. Records show the CONNECT target, ClientHello SNI when inspected, selected tunnel/MITM action, generated DNS/IP SANs, and `cert_matches_connect` / `cert_matches_sni` results. IP targets first report `action=inspect_sni`; a matching NetEase SNI is MITM'd while its upstream connection stays pinned to the original IP. A CONNECT record describes one underlying tunnel, not every HTTP request carried by it, so requests that reuse an existing tunnel do not produce another `phase=connect` record. Investigate QUIC/HTTP3, direct connections, or another bypass only after confirming that the underlying connection also had no CONNECT record when it was established.

XEAPI startup state is always explicit. `--home` does not make `proxy` discover `<home>/.ncmctl/xeapi.yaml`. A named state file must be a regular YAML file no larger than 1 MiB and contain a complete `session.id` / `session.key`; its public-key section may be absent or expired. Session IDs are limited to 1024 bytes. State-file seeds load first, command-line seeds override the same ID, and different IDs coexist. During capture, each complete valid `X-Encr-Ssid` / `X-Encr-Sskey` response pair replaces the same ID before the response is returned to the client, regardless of HTTP status, body capture, decryption, or output-queue state. The most recently updated 256 sessions remain in memory only and are never written back.

Behavior and limitations:

- NetEase CONNECT/Host domains are captured or MITM'd. For an IP-targeted CONNECT, the proxy boundedly inspects the TLS ClientHello while also observing whether the upstream speaks first, and captures only an exposed matching NetEase SNI while keeping upstream dials pinned to that IP. Upstream-first traffic, a missing or malformed SNI, an ECH case that does not expose the target, or a non-target SNI is replayed byte-for-byte and tunneled without capture.
- HTTP/2 is enabled by default inside HTTPS MITM tunnels. The client-to-proxy and proxy-to-origin TLS legs negotiate `h2` or `http/1.1` independently via ALPN, with HTTP/1.1 fallback during the handshake only and no replay of an established or failed HTTP/2 request. The cleartext proxy listener itself still accepts only HTTP/1.1 requests and CONNECT, not outer h2 or h2c CONNECT.
- Structured content is formatted and recursively redacted by default. A malformed URL query field retains its safely decoded name when possible and uses `[REDACTED]` for its value instead of disappearing; if the parser rejects the whole query, a generic placeholder is shown instead of an empty query. Binary, media, multipart, invalid UTF-8, unsafe unstructured bodies, and every request body with an unknown content length (including finite chunked requests) are summarized.
- Display truncation, decompression, parsing, or redaction failure does not change forwarded bytes.
- EAPI, Linux API, and plain API payloads are decoded when possible; a recovered Linux target URL supplies the logical API path and query shown in the request block.
- A passive proxy cannot recover WEAPI's random request key; WEAPI requests remain `unsupported`.
- For XEAPI, valid `R` exposes the public-key version and session ID, `S` is only validated as a Base64 X25519/GCM frame, and `B` is decrypted only when that session ID matches a known key. The logical method, `/api/...` path, query, content type, and Base64 inner body are then restored and recursively redacted. A missing/unknown key, conflicting values for one `B/S/R` field across duplicates or sources, or another recoverable-field failure is `partial`; an invalid `R` in a complete capture is `failed`; an omitted, truncated, or failed body observation is `partial` rather than a claim that the real request was malformed.
- XEAPI responses are `plaintext` only when the captured bytes are valid JSON. Otherwise only raw-binary traditional EAPI AES-ECB ciphertext is accepted, with bounded inner-gzip expansion; ASCII hex is not guessed. Empty responses are not `plaintext`, and incomplete response observations are `partial`. Non-200 responses follow the same observation path. A newly learned key applies only to subsequent requests and does not retroactively decrypt an earlier request whose `R` carried an empty session ID.
- Session IDs, every outer `R` copy, and `X-Encr-Ssid` / `X-Encr-Sskey` headers are redacted by default. Only `--show-sensitive` exposes sensitive capture fields; startup diagnostics and internal errors never print a session key.
- Certificate pinning, Android user-CA restrictions, QUIC/HTTP3, proxy bypass, Encrypted ClientHello, and WebSocket frames can prevent complete capture.
- Capture output uses a bounded queue. If stdout blocks, `CAPTURE_DROPPED` reports omitted capture blocks rather than delaying real traffic. If stdout returns an error or short write, stderr reports `CAPTURE_OUTPUT_ERROR` once; later capture blocks may also be absent.
- `--listen 0.0.0.0:9000` exposes an unauthenticated proxy. Use it only temporarily on a trusted network.

Press Ctrl+C or send SIGTERM to start bounded shutdown. The command does not wait indefinitely for blocked capture output; a writer that never returns can leave its recorder worker blocked after the proxy command exits.

These proxy-only state sources do not change `crypto decrypt`: that command still reads neither persisted XEAPI state nor HAR response session headers and requires its own explicit `--dynamic-key` for request `B`.

## completion

Generate a completion script locally without logging in or contacting NetEase:

```bash
ncmctl completion bash
ncmctl completion fish
ncmctl completion powershell
ncmctl completion zsh
```

The command writes the script to stdout. Follow `ncmctl completion <shell> --help` for the installed shell-specific setup instructions, and redirect to a file only after confirming the destination.

## Configuration

The intended customization flow is to copy the repository's `config/config.yaml`, edit it, and pass it explicitly:

```bash
ncmctl --config ~/.ncmctl/config.yaml COMMAND
```

The loader reads the exact file, applies `NCMCTL_` environment overrides, and rejects unknown fields or unsupported log formats and levels. Start from the complete schema below because partial files do not inherit omitted sections from the embedded defaults.

Current schema:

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

`log.stdout` is a legacy field name; when true, the configured logger mirrors output to stderr in addition to the rolling file.

The loader rejects unknown fields. There are no top-level `download`, `timeout`, or `output` configuration keys.

Environment variables use the `NCMCTL_` prefix and underscores for nested keys:

```bash
NCMCTL_LOG_LEVEL=debug \
NCMCTL_NETWORK_TIMEOUT=30s \
ncmctl --config ~/.ncmctl/config.yaml COMMAND
```

An explicit `--home` selects the root for `.ncmctl` API state and the generated proxy CA, and supplies the `${HOME}` replacement used by configured log, Cookie, and database paths. Without the flag, ncmctl uses the OS user-home lookup, which commonly derives from the shell environment on Unix.
