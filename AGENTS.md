# Repository Instructions

Multica is a task management platform where people and agents collaborate on issues. These instructions apply to all coding agents working in this repository.

## 本仓库是什么（我们的 fork，先读这一节）

- 官方 [multica-ai/multica](https://github.com/multica-ai/multica) 的公开 fork，默认分支 `kun`，游戏线项目，owner（kkunkunya）维护。
- 生产：服务器 `ai-multica`（`ai.ferryway.cc`，工作区「wd-game生产」）。勿直接动生产；改动先在 dev 验证，上线需 owner 同意。
- 生产版本：`kun-patches-v0.17.0`（官方 v0.17.0 之上 17 补丁，**只读勿提交**；commit `76a3c2e2e5903dd31f13c0706a88158793b4aec9`，镜像 `ghcr.io/kkunkunya/multica-{backend,web}:sha-76a3c2e2…`）；旧版 `kun-v0.9-prod`（`7ddb48cd`）仅作回退；`kun` 与 `kun-main` 是旧分叉线，与生产不是同一份源码。
- 相对官方的补丁：见 [PATCHES.md](PATCHES.md)（17 个补丁）。默认保留；仅官方已有同等功能或查实生产无人使用时可删，删时写依据。
- 镜像构建：由 [kkunkunya/multica-image-builder](https://github.com/kkunkunya/multica-image-builder) 代建（本仓库 Actions 已停用）。
- 凭据只写名字、值绝不进仓库/聊天/日志：生产 API 令牌见 Bitwarden `GAME_PROD_WD_PROD_MULTICA_KUN_TOKEN`；服务器（`root@159.138.120.238`）SSH 私钥见 Bitwarden main `AI_MULTICA_ROOT_KEY`。

### 跟官方更新的步骤

从官方 tag 另起 `kun-patches-<版本>` 逐个 cherry-pick 补丁（勿整棵 merge 官方进 `kun`），先 dev 后生产；v0.17.0 升级记录、备份/回退顺序、预检清单与数据库冲突处理见 [docs/kun/upgrade-v0.17.0.md](docs/kun/upgrade-v0.17.0.md)（旧 [KUN-FORK.md](KUN-FORK.md) 同步流程已过期）。

## Scope and Reading Order

- Before changing `apps/mobile/`, also read [apps/mobile/AGENTS.md](apps/mobile/AGENTS.md), even if your tool does not load nested instructions automatically. Platform-specific sections below apply only to the named platform.
- For naming, translations, or Chinese UI/docs copy, read [conventions.mdx](apps/docs/content/docs/developers/conventions.mdx) and [conventions.zh.mdx](apps/docs/content/docs/developers/conventions.zh.mdx).
- Maintain shared rules here and mobile-specific rules in the mobile file. `CLAUDE.md` files only import them. Update instructions in the same change that alters the referenced workflow or boundary; do not add incident timelines, dependency version lists, or duplicate rules.

## Sharing Rules and Package Boundaries

| Location | Responsibility and constraints |
| --- | --- |
| `server/` | Go backend; Chi, sqlc, WebSocket |
| `packages/core/` | Headless logic, API client, Query hooks, shared Zustand stores. No UI libraries, `react-dom`, `localStorage`, or `process.env`; use `StorageAdapter` for persistence. |
| `packages/ui/` | UI primitives and shared styles. No business logic or `@multica/core` imports. |
| `packages/views/` | Shared web/desktop pages and business components. No store definitions, `next/*`, or `react-router-dom`; use `NavigationAdapter`, `useNavigation()`, and `<AppLink>`. |
| `apps/web/` | Next.js routes/layouts and web-only UI. Framework APIs stay here; shared navigation adapters live in `apps/web/platform/`. |
| `apps/desktop/` | Electron and desktop-only UI/state. Application navigation goes through `apps/desktop/src/renderer/src/platform/`. |
| `apps/mobile/` | Independent Expo/React Native client: owns UI, state, hooks, providers, i18n, build, and release. Shares core types and pure utilities, including platform-independent schemas. |
| `apps/docs/` | Fumadocs documentation site |

- Dependency direction is `views -> core + ui`; core and ui remain independent. Shared packages export raw TypeScript compiled by consuming apps.
- Extract logic used by both web and desktop into the appropriate shared package. Keep framework/Electron APIs in the app layer; inject platform-specific UI through props/slots.
- Wire shared features into both web routes and the desktop router or overlay. Reuse existing guards/providers such as `DashboardGuard` in `packages/views/layout/`.
- Each workspace declares its directly imported external dependencies. Use `catalog:` for shared dependencies; mobile pins Expo/React Native dependencies in its own manifest.

## Development and Verification

Use `Makefile`, workspace `package.json` files, and `pnpm-workspace.yaml` for current commands and versions. See [CONTRIBUTING.md](CONTRIBUTING.md) for setup and worktree operations.

- Use the checkout's managed environment: `make up`, `make status`, `make down`. `make down` preserves data; `make destroy` removes the environment and its data.
- Worktrees share PostgreSQL but have isolated databases/ports. Use the environment scripts and `.env.worktree`; do not copy the main checkout's `.env` or manually create a database through an assumed PostgreSQL instance.
- Regenerate sqlc with `make sqlc` after SQL changes.
- Allocate a migration with `make migration-new NAME=...`: it takes the next number after the latest on `origin/kun` (never after your branch's local files) and creates the empty up/down pair; run `make migration-lint` before opening the PR. A migration must keep the previous release working against the new schema (expand, then contract); one that cannot says `-- zero-downtime: unsafe` in its up file. See `docs/kun/migration-numbering.md`.
- Run the narrowest useful checks while iterating, then broaden when risk warrants it. Report what actually ran and any skipped checks.
- Use names, types, and tests to express behavior. Keep comments for non-obvious rationale and constraints; remove superseded plans and incident narratives when updating code. Preserve tool directives and mixed-version contracts.

Run these from the repository root:

| Scope | Checks |
| --- | --- |
| Frontend excluding mobile | `pnpm typecheck`, `pnpm lint`, `pnpm test` |
| Go backend | `make test` |
| End-to-end | `pnpm exec playwright test` |
| Combined web/backend verification | `make check` |
| Mobile | Commands in [apps/mobile/AGENTS.md](apps/mobile/AGENTS.md#verification) |

Root frontend commands and `make check` do not verify mobile. Docs-only changes can use link/reference checks and `git diff --check`; state that code tests were not run.

## State Rules

- TanStack Query owns API/server data. Zustand owns client state such as filters, drafts, modals, and tab layout; persist only durable preferences/drafts/layout, not server data or ephemeral UI state.
- Web/desktop shared stores live in `packages/core/`. Desktop platform stores remain in desktop; mobile stores remain in mobile. Do not define stores in `packages/views/`.
- On web/desktop, workspace identity is route-driven; platform mirrors exist only for request headers, storage namespaces, and reconnects. React Context is for platform plumbing, not a second server-state store.
- Among stores, only auth/workspace stores may call `api.*` directly; other server interactions belong in queries/mutations.
- Workspace-scoped query keys include `wsId`; account-level keys remain account-scoped. Hooks needing workspace context accept `wsId` unless guaranteed to run under its provider. The same scoping holds for persisted preferences: one that belongs to the person, not the workspace, is keyed by user id on `defaultStorage` and never parked in a workspace draft — a workspace-scoped copy makes two workspaces disagree about the same user's last choice.
- Zustand selectors return stable references; use shallow comparison for allocated objects/arrays.
- WebSocket events patch or invalidate Query caches, not server payloads in Zustand. Clearing client-owned pointers is allowed with one responder and a self-initiated guard when this client can cause the event.
- Optimistic field patches require a predictable result, rare failure, trivial rollback, and staying on the current screen. Snapshot before patching, roll back on failure, and invalidate uncertain projections on settle.
- Create/delete/leave and confirmation flows await the server before navigation or cleanup; do not optimistically delete entities. Exceptions: the existing workspace-leave race noted under Desktop Rules, and mobile inbox mark-read as documented in its instructions.
- Message sends use visible pending state and retry on failure.

## 工作单（本 fork）

- 工作单住 Multica Issues（用 `multica` CLI），代码 PR 走 GitHub（`jeff-kunkun/multica`）：标题带 identifier，关单写 `Closes DENE-N`，不再开 GitHub issue。
- 长期分支只留 `kun`（功能分支由此切出、PR 打回）与 `kun-main`（互不合并）；分支与 Desktop 双通道规则见 [KUN-FORK.md](KUN-FORK.md)，Actions 停用期间的发版细则（镜像、Desktop 兜底与 Linux CLI 包）见 [docs/kun/desktop-release.md](docs/kun/desktop-release.md)。
- 魔改功能按「三面齐」交付（服务端、Web/Desktop、`multica` CLI 共用同一接口与校验，确需省略的在 PR 说明），需要 Agent 多步完成的动作收成服务端校验的单条命令（如 `multica issue handoff`），并满足[智能体可读契约](docs/kun/agent-readable-capabilities.md)（`--help`、`--output json`、同步 `multica-platform` skill）。
- 往 Agent 简报（`server/internal/daemon/execenv`）加内容前，先过 [ADR-0007](docs/adr/0007-context-injection-principles.md) 三问且不破体积上限测试。
- 前端改动须同步交代手机端：Web/Desktop 响应式改动优先复用共享移动外壳，按 375（手机网页）/ 768 / 1280 三档做真实浏览器截图核验（盘点见 [DENE-1277 报告](docs/evidence/DENE-1277/report.html)）；`apps/mobile` 有同屏或同入口时一起改，不改须在 PR 说明原因。

## 项目记忆入口

- 领域词汇表：[CONTEXT.md](CONTEXT.md)
- 文档索引：[docs/README.md](docs/README.md)
- 架构决定：[docs/adr/](docs/adr/)
- 证据索引：[docs/evidence/INDEX.md](docs/evidence/INDEX.md)
- 跨工作区变化摘要或活动运行：读[紧凑读取协议](docs/kun/fast-access.md)及[验证边界](docs/evidence/INDEX.md#compact-cross-workspace-reads)。
