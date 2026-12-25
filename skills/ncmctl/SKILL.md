---
name: ncmctl
description: >-
  Install, configure, update, use, or troubleshoot ncmctl, the NetEase Cloud Music (网易云音乐) CLI.
  Use for Docker or Qinglong setup, CLI login (Cookie, CookieCloud, QR, SMS), one-off or scheduled
  account tasks (sign, YunBei 云贝, partner, scrobble, share, fansgroup 乐迷团), downloads, cloud uploads,
  NCM-to-MP3/FLAC decoding, shell completion, API debugging (crypto, curl), and HTTP(S) proxy capture.
  Exclude music recommendations, official app support, and repository development.
metadata:
  author: chaunsin
  version: "0.4"
---

# ncmctl

Check `ncmctl --version` and `ncmctl <command> --help` when available. Use the installed version's syntax.
Read only the relevant sections below for defaults, examples, and limitations. Do not assume undocumented flags, prompts, environment variables, exit codes, or protocol support.

## Choose the operation

| Request | Guidance |
| --- | --- |
| Install or upgrade | [Binaries, Go, Docker, Qinglong](references/install-and-login.md#install) · [Upgrade by install method](references/install-and-login.md#upgrade) · [Self-update](references/commands.md#update) |
| Authenticate | [Login methods](references/install-and-login.md#login-methods) · [Logout and local cleanup](references/install-and-login.md#log-out) · [Troubleshooting](references/install-and-login.md#troubleshooting) |
| Configure | [Global flags and runtime paths](references/commands.md#global-flags) · [Complete YAML and environment overrides](references/commands.md#configuration) · [Shell completion](references/commands.md#completion) |
| Run account tasks | [Schedule with task](references/commands.md#task) or run [sign](references/commands.md#sign), [yunbei](references/commands.md#yunbei), [partner](references/commands.md#partner), [scrobble](references/commands.md#scrobble), [share](references/commands.md#share), or [fansgroup](references/commands.md#fansgroup) once |
| Work with audio | [Download](references/commands.md#download) and [cloud upload](references/commands.md#cloud) require login. [NCM decoding](references/commands.md#ncm) needs no login. `ncm --tag` disables tagging. |
| Debug | [crypto](references/commands.md#crypto) runs locally. [curl](references/commands.md#curl) calls a live API method. [proxy](references/commands.md#proxy) monitors a client the user controls. |

Use the same `--home` and `--config` across login and later commands. State defaults to `<home>/.ncmctl/`. Custom YAML must be passed explicitly and does not inherit omitted sections.

## Before suggesting or running commands

Explain relevant network, credential, account, and file effects. Confirm file paths. For `curl`, check the method's login requirements and effects first.
Change accounts, credentials, files, binaries, or trust stores only when explicitly requested. The same applies to starting listeners and services.

- **Inspect** with `yunbei status`, `share status`, or `fansgroup status`. Preview with `share --dry-run`. These require login and contact NetEase.
- **Publish** only when requested. Bare `share`, `yunbei` (all tasks), and `fansgroup` (all joined groups) can leave public notes. `--delete` targets only that run's notes and can fail.
- **Schedule** only requested jobs. `task --runAll` schedules all six indefinitely. Warn about plays, evaluations, likes, follows, reward claims, and account restrictions, especially for `scrobble`.
- **Protect credentials.** Prefer `login cookie -f` with a private file. Cookie and CookieCloud imports can persist after failed validation. Passwords, CookieCloud credentials, and XEAPI keys in flags can appear in shell history and process lists. Redact secrets from HAR files and logs. Global `--debug` logs raw API traffic outside proxy redaction.
- **Limit exposure.** NetEase API and CookieCloud clients skip TLS certificate verification. Use trusted networks and servers. Keep the unauthenticated proxy on loopback with redaction by default. Trust only `ca.crt` on controlled devices. Never install or share `ca.key`.
