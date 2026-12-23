# Repository Development Guide

本文是本仓库面向编码代理和贡献者的开发指南。`AGENTS.md` 是指向本文件的符号链接；请修改 `CLAUDE.md` 这一份事实来源，不要把两份文件改成彼此独立的副本。

## 项目概述

本仓库提供网易云音乐 Go API 客户端和命令行工具 `ncmctl`，主要包含登录、每日任务、音乐下载、云盘上传、NCM 文件解密、API 加解密调试和 HTTP(S) 监控代理。

当前最低 Go 版本以 `go.mod` 为准。

## 核心原则

****在代码架构设计、编写、修改、检查代码时,你需要遵守包括但不限于以下规则:****

1. **YAGNI**: 这东西真的有必要存在吗？如果只是推测需要，那就直接省略，一句话说明就好。
2. **澄清问题**: 当思考过后碰到模糊、不清楚、潜在问题需要澄清提问，而不是忽略或自作主张应交给用户做出选择。
3. **简单至上(Simplicity)**: 代码可以只写一行吗？可以用一个方法实现么？可以使用一个文件么？能则使用最小原则。
4. **代码可读性(Readability)**: 应注重阅读速度，而不是打字速度
5. **高内聚低耦合**: 强相关的放在一起，减少不必要的依赖和嵌套，减少单次、浅包装调用方法，缩短方法调用路径，避免过度封装、与方法抽象。
6. **单一职责(SRP)**: 一个模块、类、方法只做一件或一类事情，职责划分清晰。
7. **能否复用**: 编写代码前先查看代码库中已有的辅助函数、通用函数、类型、变量或模式、API接口、数据表。重复实现功能是最低效做法。
8. **使用标准库**: 标准库能做到吗？能则用它就行了。如果已安装的依赖项可以解决问题，那就用它,几行代码就能解决的问题，千万别添加新的依赖项。
9. 删除胜于添加，乏味胜于聪明。删除之前需要保证没有关联使用，有效的注释内容不能随意删除，代码可以删除，已有的功能不能随意删除。
10. **快速失败(Fail Fast)**: 禁止吞掉异常，要提前暴露错误，显示错误优于隐式错误；只能在无法继续返回错误的清理或异步边界记录日志。
11. **为维护者编程**: 机器可运行的代码不是目的，而是未来的自己、同事、Agent，甚至几年后的维护者都能快速理解和安全修改的代码。
12. **从根源解决问题**: 当出现bug错误要从根源解决问题，不能采用临时代码、补丁方式去处理。

## 常用命令

构建、安装、格式化、lint、测试与 Docker 相关命令以 [Makefile](Makefile) 为准，运行以下命令查看全部目标、说明及常用变量：

```bash
make help
```

### golangci-lint 操作谨记

- 统一通过 `make` 目标操作（首次缺失或版本不匹配时先执行 `make lint-install`），不要直接调用未校验版本的全局 `golangci-lint`。
- 代码检查与修复优先使用 `make lintfix`（底层执行锁定版本的 `golangci-lint run --fix`），它在进行 lint 检查的同时能自动修复一部分代码风格与静态检查问题；运行后先检查 `git diff` 确认自动修复符合预期且未混入无关改动，再根据输出报告检查并手动修复剩余的 lint 错误或警告（优先从根源修复，真实问题不用 `nolint` 掩盖），直至复查达到 0 issues。
- 不得为消除 lint 报错而随意修改 `.golangci.yaml` 规则文件（升级版本或经用户明确确认调整规则除外）：出现代码 lint 问题时优先修改代码解决；仅当确认属于误报或有充分理由必须保留现状时，才在对应代码行或声明处使用 `//nolint:<linter> // <原因说明>` 注释做最小范围抑制，必须写明具体 linter 名称与原因（`nolintlint` 已强制 `require-specific` 和 `require-explanation`），禁止裸写 `//nolint` 或在文件级大范围抑制。
- `make fmt`、`make lintfix` 和 `make check` 可能修改源码，执行后检查 `git diff`。
- 升级版本时同步调整 `.golangci-version` 和 `.golangci.yaml`，并通过 `make lint` 验证（勿为压制诊断擅自放宽 `.golangci.yaml`）。

### CI 检查范围

- PR、分支推送和手动触发执行测试与 lint。
- 推送 `v*` 标签时，测试与 lint 通过后执行 GoReleaser 和 Docker 镜像发布。
- Docker 镜像工作流由 `ci.yml` 调用，避免 PR 直接触发镜像登录。
- Issue 提交规范见 `.github/ISSUE_GUIDELINES.md`，Issue 内容校验由 `.github/workflows/issue-validator.yml` 负责。

### 测试安全边界

- 优先从与改动对应的离线包开始，例如 `go test ./api ./pkg/crypto ./internal/ncmctl ./internal/proxy`、`go test -race ./internal/proxy`、`go test -run TestName ./path/to/package`。
- `make test` 与 `go test ./...` 不会启用真实网络测试；仅在用户明确允许相应副作用后，才可运行以下真实测试：
  - `api/*` 真实接口：`make test-live`，或单测 `NCMCTL_RUN_LIVE_TESTS=1 go test -count=1 -v -run '^TestYunBeiInSign$' ./api/eapi`
  - `example/` 集成示例（`-tags=integration`，可能修改账号或本地文件）：`go test -tags=integration -v -run TestWeapiLoginByQrcode ./example/`
- 若没有权限运行真实网络测试，完成离线包测试、`make lint`（适用时）和 `git diff --check`，并在结果中明确未验证的边界。

## 仓库导航

- `internal/ncmctl/`：Cobra 命令、参数校验和命令编排。
- `internal/proxy/`：HTTP(S) 转发、MITM、捕获、解析与脱敏。
- `api/`、`pkg/crypto/`：接口封装、请求传输和协议加解密。
- `pkg/cookie/`、`pkg/database/`、`pkg/log/`、`config/`：配置与运行数据持久化。
- `pkg/ncm/`：NCM 解析、解密和音频标签。
- `.golangci-version`、`.golangci.yaml`、`Makefile`、`.github/workflows/lint.yml`：锁定版本与规则的 lint 工具链入口。
- `.github/ISSUE_TEMPLATE/`、`.github/ISSUE_GUIDELINES.md`、`.github/workflows/issue-validator.yml`：Issue 表单、提单规范与内容校验入口。
- `.claude/skills/ncmctl-dev/`：按任务加载的开发流程与专题约束。
- `skills/ncmctl/`：面向最终用户的安装和使用说明，不承载仓库开发约定。
- `testdata`：测试调试相关内容，**AI禁止读取此目录文件，除非用户明确允许才能访问。**

## 测试与代码风格

- 测试使用 Go 惯例 `*_test.go`，断言统一复用 `github.com/stretchr/testify/assert` 和 `require`。
- 测试文件就近放在被测代码所属目录与包内（接口测试按协议归属分别放在 `api/eapi`、`api/weapi` 等对应子包中），禁止将多个子包/协议的测试混放在父级包目录下。
- 网络协议、加密和编码优先添加固定输入/固定输出的黄金向量，并覆盖畸形输入、边界长度和错误传播。
- 并发测试避免依赖时间碰运气；使用 channel、context、fake transport 或 `httptest` 建立可控同步点。
- 不提交凭据、Cookie、真实手机号、CA 私钥、抓包敏感正文、下载音乐或生成的运行文件。
- 保留现有 SPDX/版权头格式。注释说明原因、协议约束或不直观的并发行为，不重复代码字面意思。

## 完成检查

1. 编译通过
2. 测试用例 + race 可通过，0 问题
3. 通过 `make lint` 检测 0 issues。
