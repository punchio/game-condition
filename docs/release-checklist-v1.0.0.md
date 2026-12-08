# `v1.0.0` 发布检查清单

本清单用于准备 `github.com/punchio/game-condition` 的首个正式标签发布，不代表发布已经完成。

## 发布信息

| 字段 | 值 |
| --- | --- |
| 标签 | `v1.0.0` |
| 目标分支 | `main` |
| GitHub Release 标题 | `game-condition v1.0.0：泛型实例键与生产级运行期增强` |
| 发布说明 | `docs/release-notes-v1.0.0.md` |
| GitHub Release 类型 | Latest（非预发布版本） |

泛型实例键 API 相对早期未打标签的提交属于源码级破坏性变更。由于 `v1.0.0` 是首个正式标签，无需为旧主版本提供兼容过渡发布。

## 1. 已完成的本地准备

- [x] `Counter`、`Manager` 与 `NewManager` 已支持 `InstanceKey comparable`。
- [x] `Query` 精确索引已改为私有不可变只读访问器（`HasIndex` / `ExactValue` / `IndexLen` / `ForEachIndex` / `IndexValues`），`Schema`、`AccState` / `MemoryCounter`、`StateRecord`、`Eval` / `Has`、队列超限熔断与倒序区间校验均已实现并补齐单测。
- [x] 已通过单元测试与 Fuzz 测试覆盖字符串键与可比较结构体键、反序列化脏数据防御、溢出保护及核心不变量。
- [x] 现有测试与基准测试已统一使用 `uint64` 键，非回调热路径保持 `0 allocs/op`。
- [x] 公开示例、包级文档、设计文档、迁移指南与发版说明已同步更新。
- [x] 本地单元测试、示例测试、`go vet`、格式检查与 `git diff --check` 均已通过。
- [x] 全部基准测试已完成单次迭代冒烟验证（不作为性能对比结论）。
- [x] 已明确记录本地竞态检测状态：Windows 本地环境缺少 gcc，未在本地运行 `-race`。

## 2. 复核差异并重跑本地门禁

暂存前复核完整变更（包含未跟踪文件）：

```bash
git status --short
git diff
git diff --check
```

执行最终本地门禁检查：

```bash
files="$(gofmt -l .)"
if [ -n "$files" ]; then
  printf '未格式化文件:\n%s\n' "$files"
  exit 1
fi

go test -count=1 ./...
go vet ./...
go test -run '^Example' -count=1 -v .
go test -run '^$' -bench . -benchtime 1x -count=1 .
```

- [ ] 变更仅包含预期的实现、测试、示例与文档文件。
- [ ] 不包含内部草稿或临时规划文件。
- [ ] 格式检查、单元测试、示例测试、`go vet`、基准冒烟与空白符检查全部通过。
- [ ] 发布说明与本检查清单均已纳入待发布文件。

## 3. 提交并推送 `main`

显式暂存复核后的文件，确认无误后提交并推送：

```bash
git diff --cached --check
git diff --cached --stat
git commit -m "feat: support generic instance keys"
git push origin main
```

- [ ] 提交包含完整变更与发布材料。
- [ ] 未使用强制推送更新 `main`。
- [ ] `git status --short --branch` 显示工作区干净且与 `origin/main` 同步。

## 4. 确认 CI 全绿后再打标签

打开推送提交对应的 [CI 工作流](https://github.com/punchio/game-condition/actions/workflows/ci.yml)：

- [ ] Go 1.22.x 任务通过格式检查、`go vet ./...` 与 `go test -race -count=1 ./...`。
- [ ] Go stable 任务通过格式检查、`go vet ./...` 与 `go test -race -count=1 ./...`。
- [ ] 通过的 CI 运行确属即将打标签的精确提交。

任一任务失败或对应的不是目标提交时，严禁打标签。

## 5. 创建并推送标签

确认远程尚无同名标签后，对已通过 CI 的 `main` 提交打附注标签并推送：

```bash
git switch main
git pull --ff-only origin main
git ls-remote --tags origin v1.0.0
git tag -a v1.0.0 -m "game-condition v1.0.0"
git push origin v1.0.0
```

执行 `git tag` 前，`git ls-remote --tags origin v1.0.0` 必须无输出。

- [ ] 附注标签 `v1.0.0` 指向已通过 CI 的提交。
- [ ] 未使用强制推送发布标签。

## 6. 发布 GitHub Release

打开 [创建新 Release](https://github.com/punchio/game-condition/releases/new) 并填写：

- **标签：** `v1.0.0`
- **目标分支：** `main`
- **标题：** `game-condition v1.0.0：泛型实例键与生产级运行期增强`
- **正文：** 复制 `docs/release-notes-v1.0.0.md` 中从 `## 核心亮点` 到 `## 验证情况` 的内容
- **设为最新 Release：** 勾选
- **预发布版本：** 不勾选

- [ ] 正文包含破坏性变更说明与迁移指南链接。
- [ ] 正文未虚称本地已通过 `-race` 检测。
- [ ] 发布目标为 `v1.0.0` 标签而非未打标签的提交。

## 7. 验证已发布的版本

发布后检查以下地址：

- Release 页面：<https://github.com/punchio/game-condition/releases/tag/v1.0.0>
- Go 文档页面：<https://pkg.go.dev/github.com/punchio/game-condition>

验证 Go 模块代理能够正常解析该版本：

```bash
go list -m github.com/punchio/game-condition@v1.0.0
```

- [ ] GitHub Release 可见且标记为 Latest。
- [ ] 标签与 Release 均指向预期提交。
- [ ] Release 中的迁移指南链接可正常访问。
- [ ] 模块版本可正常解析（必要时等待代理与文档索引刷新）。
