<!--
Copyright (c) 2024-2026 chaunsin
SPDX-License-Identifier: MIT
-->

# GitHub Issue Submission Guidelines for AI & Contributors

> 本规范专门面向使用终端 CLI (`gh`)、GitHub MCP 工具 (`issue_write`) 或自动化脚本向 `chaunsin/netease-cloud-music` 发起 Issue 的 AI Agent 与协同开发者。

---

## 1. 提交前强制自检流程 (Pre-flight Checklist)

在调用任何工具（如 `gh issue create` 或 MCP `issue_write`）创建 Issue 之前，**必须**按顺序完成以下动作：

### 1.1 查重检索 (Deduplication Check)
严禁未搜索直接建单。必须通过 CLI 或 MCP 检索是否已有相同或相关的已开启/已关闭 Issue，并排查是否属于 [README.md](../README.md) 中已声明的官方风控限制（如短信/密码登录风控、刷歌 300 首风控）：
- **CLI 检索**：
  ```bash
  gh issue list --search "<关键错误关键词或功能词>" --state all --limit 10
  ```
- **MCP 检索**：调用 `search_issues` 工具搜索关键词。
- 若已有相同问题，应在其下方补充信息，或在标题与描述中引用关联 Issue。

### 1.2 提取真实系统与运行环境 (Collect Real Environment)
严禁自行编造、假设或直接留空环境信息。对于 Bug 报告，必须在本地获取真实数据并填入：
- **`ncmctl` 版本信息**（CLI 场景）：执行 `ncmctl --version` 获取（包含 Version、Go version、Git commit、OS/Arch、Build time）；
- **Go 版本与提交版本**（SDK 或源码构建场景）：执行 `go version` 与 `git rev-parse --short HEAD` 获取；
- **安装 / 运行方式**：区分预编译二进制、`go install`、源码编译、Docker、青龙面板或 Go SDK；
- **操作系统与架构**：如 `darwin/arm64`、`linux/amd64`、`windows/amd64`。

### 1.3 准备最小复现用例与严格脱敏 (Minimal Repro & Redaction)
- 提供一段最小可复现的 `ncmctl` 命令、配置片段或自包含 Go SDK 代码；
- 若涉及网络接口报错，说明对应的命令/API 方法、返回的状态码（如 HTTP 状态码、网易云 `code` 字段）以及触发阶段；
- **严禁泄露敏感信息**：提交前必须彻底移除 `MUSIC_U`、`__csrf`、`__csrf_token`、完整 `Cookie`/`Set-Cookie`、手机号、密码、验证码、CookieCloud UUID/密码、XEAPI session ID/key、含账号信息的 HAR 抓包及 `--debug` 中的敏感请求/响应正文；切勿上传受版权保护的音频或含个人账号信息的 `.ncm` 文件。

提交内容还应移除 `MUSIC_R_U`、`MUSIC_A`、`x-antiCheatToken`、XEAPI session ID/key、`crypto decrypt --dynamic-key`、`NCMCTL_QINGLONG_LOGIN_*` 环境变量、青龙任务日志，以及 `~/.ncmctl/cookie.json`、`~/.ncmctl/xeapi.yaml`、`~/.ncmctl/anonymous_token`、自定义 `header.yaml` 和代理私钥 `ca.key`（或 `--ca-key` 指定的路径）。`ncmctl proxy` 默认会脱敏常见凭据，使用 `--show-sensitive` 时会关闭该保护。

---

## 2. 工具调用契约 (Tool Calling Contracts)

### 2.1 针对 GitHub CLI (`gh`)
- 本仓库使用 GitHub Issue Forms（`.yml`）。浏览器端提交时使用 `gh issue create --web`，然后在网页中选择对应表单。
- `gh issue create --template` 面向 GitHub CLI 可识别的 Markdown 模板。它不会把本仓库的 YAML Issue Form 转换成终端表单，因此不要使用下面这种命令提交本仓库的 YAML 表单：
  ```bash
  gh issue create --template 1-bug-report.yml
  ```
- 对于 AI、脚本或非交互式场景，先读取对应 YAML 表单，将答案转换为结构化 Markdown，再使用 `--body-file` 提交。标题应保留 `[Bug]`、`[Feature]`、`[Question]` 或 `[Docs]` 前缀，便于仓库 Workflow 在提交者或令牌没有 push 权限、导致创建时标签被忽略时补充类型标签：
  ```bash
  gh issue create --title "[Bug]: <清晰简短的问题概述>" --body-file /tmp/issue_content.md --label "bug"
  ```
- `blank_issues_enabled: false` 只约束 GitHub 网页端的模板入口。通过 CLI 或 API 提交时仍需自行遵循本规范。

### 2.2 针对 GitHub MCP (`issue_write`)
GitHub MCP 工具只接收纯文本参数（`title`, `body`, `labels`），**不会自动加载仓库的表单模板**。
因此在调用 `issue_write` 工具前：
1. **第一步**：读取 [ISSUE_TEMPLATE/](ISSUE_TEMPLATE/) 下对应的模板定义（Bug 读 `1-bug-report.yml`，Feature 读 `2-feature-request.yml`，Question 读 `3-question.yml`，Docs 读 `4-documentation.yml`）；
2. **第二步**：提取模板中定义的字段段落与必填要求，按照结构化小节组织 Markdown 内容并完成脱敏；
3. **第三步**：将拼接完成的结构化 Markdown 字符串作为 `body` 参数传递给 `issue_write`，并附带对应的仓库标签。

---

## 3. 标准 Bug Issue 内容结构 (Standard Issue Body Format)

通过 AI 发起的所有 Bug 报告，其 `body` 必须包含以下 Markdown 小节（对应 `1-bug-report.yml` 表单结构）：

```markdown
### Component / 涉及领域
- CLI (ncmctl) / Go SDK / Docker / 青龙面板（说明具体子命令或 API 包）

### Bug Description / 错误描述
[简明扼要地说明遇到了什么问题、在什么操作流程下触发，或性能/内存异常表现]

### Steps to Reproduce / 重现步骤
1. 登录或初始化配置 ...
2. 执行 `ncmctl ...` 或调用对应 SDK 接口 ...
3. 观察到报错或异常结果 ...

### Minimal Reproduction / 最小复现命令或代码
<!-- CLI 场景提供脱敏后的最小命令 -->
```bash
ncmctl download --level lossless 2161154646
```

<!-- Go SDK 场景提供最小复现代码 -->
```go
package main

import (
    "context"
    "log"
    "os"
    "path/filepath"

    "github.com/chaunsin/netease-cloud-music/api"
    "github.com/chaunsin/netease-cloud-music/api/weapi"
    "github.com/chaunsin/netease-cloud-music/pkg/cookie"
)

func main() {
    ctx := context.Background()
    tmpDir, err := os.MkdirTemp("", "ncmctl-issue-*")
    if err != nil {
        log.Fatal(err)
    }
    defer os.RemoveAll(tmpDir)

    cli, err := api.NewClient(&api.Config{
        HomeDir: tmpDir,
        Cookie: cookie.Config{
            Filepath: filepath.Join(tmpDir, "cookie.json"),
        },
    }, nil)
    if err != nil {
        log.Fatal(err)
    }
    defer func() {
        if closeErr := cli.Close(ctx); closeErr != nil {
            log.Printf("close client: %v", closeErr)
        }
    }()

    w := weapi.New(cli)
    _ = w // 最小复现代码
}
```

### Expected vs Actual Behavior / 预期与实际结果
- **Expected**: [说明期望输出或表现]
- **Actual**: [说明实际报错、返回码或异常现象]

### Environment Information / 环境信息
- **`ncmctl --version` Output (or SDK version/commit)**: `<version / commit>`
- **Install / Runtime Method**: `Prebuilt Binary / go install / Source Build / Docker / QingLong / Go SDK`
- **OS & Arch**: `darwin/arm64` / `linux/amd64` / `windows/amd64`
- **Go Version**: `go1.26.x ...`（SDK 或源码构建时提供）

### Logs or Stack Trace / 错误日志或堆栈追踪
<details>
<summary><b>查看脱敏后的日志与堆栈 / View Sanitized Logs & Stack Trace</b></summary>

```log
[粘贴已移除 MUSIC_U、Cookie、手机号/密码、CookieCloud 凭证、CA 私钥等敏感信息后的日志输出]
```
</details>

### Additional Context / 初步排查与补充信息（可选）
[指出可能相关的内部包，例如 internal/ncmctl、internal/proxy、api/weapi、api/eapi、pkg/crypto、pkg/ncm、pkg/cookie、config 等]
```

---

## 3.1 其他 Issue 类型的内容结构

| 类型 | 标题前缀 | 正文重点 |
| :--- | :--- | :--- |
| 功能建议 | `[Feature]:` | 需求背景、建议方案、预期收益、替代方案与影响范围 |
| 使用咨询 | `[Question]:` | 目标、相关命令/代码/配置、已尝试内容、版本与运行方式 |
| 文档建议 | `[Docs]:` | 文档路径、具体问题、建议修改、对应版本或页面上下文 |

Feature、Question 和 Docs 也必须完成脱敏。接口路径、请求字段和错误码可以保留，Cookie、Token、账号凭证、XEAPI 密钥、青龙登录变量和内部地址应移除。

---

## 4. 标签 (Labels) 选用规范

| 标签 | 适用场景 |
| :--- | :--- |
| `bug` | 软件缺陷、崩溃、报错、接口解析异常、性能或内存异常（对应 `1-bug-report.yml`） |
| `enhancement` | 新功能提案、CLI 参数扩展、新 API wrapper 支持与体验改进（对应 `2-feature-request.yml`） |
| `question` | 使用疑问、配置咨询、Docker/青龙部署排查或 SDK 集成求助（对应 `3-question.yml`） |
| `documentation` | 文档错误、说明缺失、示例过期或 AI Skill 文档问题（对应 `4-documentation.yml`） |
| `needs-more-info` | 关键信息缺失，等待提单者或 AI 补充（由 `issue-validator.yml` 自动管理，标签不存在时 Workflow 会创建） |

> 仓库内还保留 `docker`、`go`、`dependencies`、`feature` 等既有标签，可由维护者按需补充归类。
