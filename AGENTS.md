# Repository Instructions

Multica is a task management platform where people and agents collaborate on issues. These instructions apply to all coding agents working in this repository.

## 本仓库是什么（我们的 fork，先读这一节）

- 这是官方 [multica-ai/multica](https://github.com/multica-ai/multica)（派工单给 AI 岗的平台）的公开 fork，默认分支 `kun`。属游戏线项目，owner（kkunkunya）维护。
- 生产：服务器 `ai-multica`，地址 `ai.ferryway.cc`，对应 Multica 工作区「wd-game生产」。不要直接动生产；改动先在 dev 验证，上线要 owner 同意。
- 生产跑的版本：已于 2026-12-20（UTC 06:14，停机约 40 秒）升到官方 v0.17.0 之上的补丁版，`/health` 的 commit = `76a3c2e2e5903dd31f13c0706a88158793b4aec9`，源码分支 `kun-patches-v0.17.0`（官方 v0.17.0 整树之上 17 个补丁提交加修复提交，只读历史，不要往里提交；升级下一版时从官方 tag 另起新分支）。镜像 `ghcr.io/kkunkunya/multica-{backend,web}:sha-76a3c2e2…`。升级前的旧版 `0.9.0-kun.20261114.1`（提交 `7ddb48cd`，分支 `kun-v0.9-prod`）已退役，只作回退用。`kun` 和 `kun-main` 是旧分叉线，与生产不是同一份源码。
- 我们相对官方的补丁：见 [PATCHES.md](PATCHES.md)（17 个补丁，当前叠在官方 v0.17.0 上；原先叠在 v0.9.0 上）。默认保留，怕影响同事；只有官方已有同等功能或查实生产无人使用才可删，删时写依据。
- 镜像构建：由 [kkunkunya/multica-image-builder](https://github.com/kkunkunya/multica-image-builder) 代为构建（本仓库 Actions 已停用）。
- 凭据只写名字：生产 API 令牌在 Bitwarden 条目 `GAME_PROD_WD_PROD_MULTICA_KUN_TOKEN`。值不进仓库、聊天、日志。服务器登录凭据（root@159.138.120.238）：Bitwarden main 里的条目 `AI_MULTICA_ROOT_KEY`（SSH 私钥；只写名字，值绝不写）。

### 跟官方更新的步骤（v0.17.0 已上线；方案细节见 Orca 条目 322、308，以条目为准；下面的备份和回退是 12-20 升级时用过的做法，下次升级照此演练）

1. 谁做：运维 Worker 做同步和演练；是否上线、是否新增保留补丁由 owner 定。
2. 从官方 tag 起新分支 `kun-patches-<官方版本>`，补丁逐个 cherry-pick，提交说明写补丁编号、为什么、影响谁。官方已有同等功能才删我们的补丁，并在 PATCHES.md 写依据。不要整体 merge 官方进 `kun`（试过，303 个文件冲突、迁移全撞号）。
3. 先 dev 后生产：先在临时实例演练，dev 验证通过再上生产，生产选在凌晨低峰（北京时间周日凌晨）。
4. 备份和回退（方案已在云机的生产数据副本上演练，细节见 308 报告 /tmp/r308-final.txt；**生产已于 2026-12-20 升级，没有退回；记录见 /tmp/r308-upgrade.txt 与条目 308**）：
   - 备份放哪：云机 `~/backups/multica-r308-20261219T173659Z/`（全库 dump、globals.sql、configs.tgz、docker-state.txt，12-19 17:36 UTC 快照）；服务器 `/root/backups/multica-r308-20261219T173659Z/`（只放 configs.tgz 和 globals.sql，服务器盘放不下全库）。窗口里另做「除 task_message 数据外」的回滚 dump（约 310MB）：`pg_dump -Fc -Z3 --exclude-table-data=task_message`，放服务器 `/root/backups/<日期>/`（写生产，需 owner 点头）。29GB 附件卷升级不碰，不备份；要保险就窗口前一周用限速 rsync 拉到云机（方案见 308 第三轮第 7 节，未启动）。
   - 12-20 升级时的实际备份：服务器 `/root/backups/r308-upgrade-20261220/`（`pre-upgrade.dump`，不含 task_message 数据，310MB，附 .sha256、toc.txt、counts-before.txt）；云机 `~/backups/pre-upgrade-r308-20261220.dump` 已拷齐。旧版回退用的覆盖文件 `override-old.yml`、新版 `override-new.yml` 在服务器 `/root/r308-upgrade/`。
   - **以后每次升级的做法（不要用镜像自带入口自动迁移）**：生产后端用低权限库账号 `multica_app`（非表属主、无 CREATE），新镜像入口脚本 `entrypoint.sh` 会自己跑 `./migrate up`，实测报「permission denied for schema public」后端起不来。所以：① 后端入口覆盖为 `/app/server`（直接起服务，与旧镜像一致）；② 迁移用新镜像里的 `./migrate up`，以高权限账号 `multica` 单独跑（一次性容器，网络 `multica_default`）；③ 迁移新建的表不会授权给 `multica_app`，迁移后必须补授权（`grants.sql`：public 全部表 SELECT/INSERT/UPDATE/DELETE，`schema_migrations` 只读，序列 SELECT/USAGE，函数 EXECUTE；并设 `ALTER DEFAULT PRIVILEGES`；不给 CREATE，不改成高权限账号跑服务）；④ 用 `override-new.yml` 叠在原 5 个 compose 文件之后重建 backend/frontend，只动这两个容器。前面「窗口内顺序」里的「入口自动 migrate up」以此处为准。
   - 旧镜像必须留：服务器 `multica-final-{server,web}:0.9.0-kun.20261114.1`，另有 `/opt/d21-release` 的镜像 tar 和旧 CLI；不 prune。上线用镜像 `ghcr.io/kkunkunya/multica-{backend,web}:sha-76a3c2e2e5903dd31f13c0706a88158793b4aec9`（分支 `kun-patches-v0.17.0` 的最终提交）。
   - 回退顺序（前一级不行才走下一级，每级之后都做：登录、写一条评论、等一次定时任务看用量、读任务运行消息、`/health`）：**① 旧镜像顶回 → ② 原地降级 → ③ 带空 task_message 的 dump 还原 → ④ 云机快照**。
   - ① 旧镜像顶回（约 2 分钟，估计）：compose 镜像改回旧 tag 并重建，不动库。**实测**（云机副本，旧服务端是同源码 7ddb48cd2 自行编译，非生产镜像；旧网页未起）：已升级库上登录、读写评论、旧 daemon 跑完任务、用量写入均通过。
   - ② 原地降级（副本实测约 6 分钟，生产估计 10–20 分钟）：`task_message` 不动，其余对象全删后用回滚 dump 还原（`pg_restore -L` 清单去掉 task_message 的表/主键/索引/外键），再删孤儿行、重建外键。降级前必须先做并校验取证 dump；步骤和命令见 308 报告第五轮运行手册。降级后实测：历史 1054 条消息完整，新建任务能写入并读回 task_message。
   - ③ 带空 task_message 的 dump 还原（副本实测 77 秒，生产估计 10–20 分钟）：停 backend → 现库改名 `multica_failed` → 新建库 `pg_restore -j2` → 起旧镜像。代价：历史任务运行消息明细为空，旧 task_message（约 6.4GB）留在 `multica_failed`，拷回约需 +5.9GB 磁盘（生产不够）。
   - ④ 云机快照（最后手段，约 2–3 小时，估计）：用云机全库 dump 整库还原；窗口前的数据会缺，窗口前一天重做增量。
   - 升级后新数据去向：① 全保留；② 普通表和用量丢失（只在取证 dump 里），task_message 历史保留、新任务的消息被当孤儿删除；③ 全留在 `multica_failed`；④ 丢失（若先改名则在 `multica_failed`）。附件卷四种都不动，升级后新上传的文件会成为无主文件。
   - 窗口内顺序（**需 owner 书面批准后才执行**，批准同时覆盖：停/换/起容器、quarantine、迁移、写回滚 dump，以及触发判据时按下面顺序自行回退；预计不可用 10–20 分钟，建议周日北京 03:20–04:20，日期等 owner 定）：做回滚 dump → 停 backend（留 postgres）→ 执行 quarantine → 换新镜像并启动（入口自动 `migrate up`）→ 重新应用 `server/kunpatch-schema/*.sql`（幂等，保险）→ 验证：`/health` 的 commit=sha、假邮箱账号密码登录、wd-game生产 工单列表、写一条评论、触发一次定时任务、日志导出 200。
   - 判据：上线后 30 分钟内 /health 异常、登录失败、数据库报错刷屏、daemon 全部离线超 5 分钟，任一出现先走 ① 旧镜像顶回；① 不行走 ② 原地降级；再不行依次走 ③ 带空 task_message 的 dump 还原、④ 云机快照（不要跳过 ② 直接走 ③，否则线上 task_message 历史会为空）。
   - 磁盘：服务器根盘剩约 6.8G（93%）；上线预计再用约 1.4G，②/③ 再 +1G 会越过 95%，上线前先腾 1–2GB（清理需 owner 点头）。窗口前要做 SSH 只读预检（15 项，见 308 第三轮第 5 节；第 15 项统计私有项目数及其下聊天数，不再是 0 当天告诉 PM）。
   - 预检第 14 项（登录白名单，条目 343b；只写「设了/没设」，不写值）：`docker exec` 看后端容器环境里 `ACCESS_ALLOWED_EMAILS` 有没有设。设了：逐个核对密码账号（wd-game生产 3 个假邮箱同事、`MULTICA_PASSWORD_AUTH_EMAIL` 的启动账号、其余 `user_password_credential` 里的人）是否被覆盖（精确地址或 `*@域名`）。**设了且漏了任何密码账号 → 升级不开始，先解决**（把地址加进该变量后重启后端；副本实测：不覆盖时登录返回 200 但之后每个 API 都 403，加进去即恢复）。没设：记「没设」即可。
   - 预检第 15 项（注册开关，条目 343b；只写「设了/没设」和效果）：核对 `ALLOW_SIGNUP`（默认开，只有等于 `false` 才关）、`ALLOWED_EMAILS` / `ALLOWED_EMAIL_DOMAINS`、`DISABLE_WORKSPACE_CREATION`、`WORKSPACE_CREATION_ALLOWED_EMAILS`、`MULTICA_SIGNUP_TOTP_SECRET` 各设没设，并核对 `GET /auth/password-config` 的 `signup_totp_required` 是 true。升级后同样再核一次，开关效果不得比升级前更宽。
5. 数据库注意：生产库有 262 条旧 kun 分叉迁移（编号 469–774，与官方 0.10–0.16 编号撞号但名字不同）。处理方案（在生产 dump 的副本上实测，官方 v0.17.0 迁移约 12 秒，生产预计 1–3 分钟）：这 262 条保留在 `schema_migrations` 里不删不回写（官方 migrate 对多出的版本号不报错）；旧分叉的 87 张遗留表和多余列原样留着，何时清理由 owner 定。官方迁移前必须先跑两处冲突处理（脚本在仓库 `docs/kun/upgrade-v0.17.0-quarantine.sql`，要在新镜像首次启动前执行，因为容器入口会自动 `migrate up`）：① 旧表 `chat_task_supplement`（78 行）连索引、约束改名为 `kun_legacy_chat_task_supplement`，避开官方 661 迁移的同名表；② 28 张 `origin_type='issue_draft'` 的工单，先把 (id, origin_type, origin_id) 存进 `kun_legacy_issue_origin`，再置 NULL，否则违反官方 668 迁移的校验约束。之后官方迁移从 942 条走到 1137 条（新增 195 条）。以后每次升官方版本都要先在副本上演练，新迁移可能再撞旧表名。
6. 补丁的表和列只放 `server/kunpatch-schema/`（幂等 SQL），不新增官方编号的迁移（这个目录和 `server/kunpatch-d21-write/` 目前只在 `kun-v0.9-prod` 分支里，升级时随补丁带到新分支）。每次同步后更新 PATCHES.md。
7. 构建后把源码 bundle 推回仓库（这次生产的源码只在旧机器上，补推才有现在的分支）。

> 旧的 `KUN-FORK.md` 描述的是旧同步流程（merge 官方进 `kun`），升级到 v0.17.0 前以本节为准；`KUN-FORK.md` 待 322/308 收口后更新。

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

响应式 Web/Desktop 页面按 375 / 768 / 1280 三档做真实浏览器核验；先复用共享移动外壳的返回栈、安全区、44px 触控区和窄屏承载，再处理页面族自己的问题。静态 CSS 推断不能替代截图证据，当前盘点入口见 [DENE-1277 报告](docs/evidence/DENE-1277/report.html)。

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

工作单住 Multica Issues，用 `multica` CLI。代码 PR 走 GitHub（`jeff-kunkun/multica`）：标题带 identifier，关单写 `Closes DENE-N`。不要再开 GitHub issue。

仓库只留两条长期分支：`kun`（团队魔改主线兼**测试线**，功能分支从 `kun` 切出、PR 打回 `kun`）和 `kun-main`（Kun 的主力线，另有自己的规矩，两条线互不合并）。原 `main` 镜像和 `release` 发布线已删，留底在 `archive/main`、`archive/release` 标签；上游同步直接拉官方仓库，正式版从已发过测试版的 `kun` 提交打 tag。Desktop 双通道发版（`vX.Y.Z-test.N` 走测试通道、`vX.Y.Z` 走正式通道）与上游同步流程见 `KUN-FORK.md`。

发版（Actions 停用期间，细则见 `docs/kun/desktop-release.md`）：backend/web 镜像由 `kkunkunya/multica-image-builder` 出到 ghcr.io/kkunkunya（生产服自动跟），Desktop 走本机兜底，两边不要同时手工打；Linux CLI 包（守护进程同一个二进制）由发版人从 tag 本机交叉编译 linux amd64/arm64，两种命名加 `checksums.txt`，等 Desktop 上传开始后追加到同一个 Release；测试版 CLI 包 `multica update` 不会自动拿到（只看正式版 latest），服务器按版本号直链下载替换。

魔改功能只要需要 Agent 做超过一步，就收成一条由服务端校验的命令（例：收口 `multica issue close`、交棒 `multica issue handoff`、建计划 `multica plan propose`、推进阶段 `multica issue stage advance`，见 DENE-858）。简报只写动词和决策表，不让 Agent 背多步仪式。

魔改功能按「三面齐」交付：服务端能力、Web/Desktop 界面、`multica` CLI 三处都能用，且都走同一个服务端接口和校验，不在某一面另写一份规则。界面要让人看得到、改得了，权限不足或被禁用时要说明原因；CLI 要让 Agent 不开浏览器就能查和改，`--help` 能查到用法，`--output json` 能拿到结果。Agent 需要主动调用的命令，要同步写进 `multica-platform` skill，改法见 `/multica`。某一面确实不该有（例如纯内部调度），在 PR 描述里写明缺哪一面、为什么缺；以后要补的，开票跟进，不默默省略。

每个魔改新能力按"像 MCP 一样自描述"的标准交付，最低标准与收尾清单以[智能体可读契约](docs/kun/agent-readable-capabilities.md)为准；沿用现有全景、能力地图和 Bot 入门入口。

收口带 `--knowledge` 时，声明的记忆位置必须出现在本次交付的改动里：先把 AGENTS.md / CONTEXT.md / docs 改动提交到任务分支再 `multica issue close`；聊天做了实事就用 `multica chat sediment` 合进主线并记一笔（主线取 `multica.mainline` 配置、远端默认分支或唯一的 main/master，不看项目目录当前分支；无远端的仓库就地合入，有远端的必须远端主线已收到——推送或带 `--pr`），提交说明带票号或 `Chat <id>`（DENE-1661、DENE-1668）。

往 Agent 简报（`server/internal/daemon/execenv` 渲染的运行时规则）里加内容前，先过三问：服务端能校验吗（能就做进命令）、只在某个动作时才用到吗（放 `--help` 或 skill）、每回合都变吗（放回合消息）；三问都过才进简报，且不得突破体积测试的上限，细则见 [ADR-0007](docs/adr/0007-context-injection-principles.md)。

前端改动必须同时交代手机端：Web/Desktop 的改动要在手机网页（390px 宽）下能用、能关、内容不被截断，HTML 预览稿和自测截图都附手机版；`apps/mobile` 原生 App 有同一屏或同一入口时一起改，不改就在 PR 描述里写明缺哪一面、为什么缺。

通用带选项提问是跨三面的共享契约：服务端 `/api/asks` 负责校验和回答状态，Web/Desktop 的任务动态、聊天、收件箱与 CLI `multica ask` 复用同一对象和接口；新增提问入口要同步更新 `server/internal/service/builtin_skills/multica-platform/references/asks.md`。

## 项目记忆入口

- 领域词汇表：[CONTEXT.md](CONTEXT.md)
- 文档索引：[docs/README.md](docs/README.md)
- 架构决定：[docs/adr/](docs/adr/)
- 证据索引：[docs/evidence/INDEX.md](docs/evidence/INDEX.md)
- 跨工作区变化摘要或活动运行：读[紧凑读取协议](docs/kun/fast-access.md)及[验证边界](docs/evidence/INDEX.md#compact-cross-workspace-reads)。
- 当前移动端适配盘点：[docs/evidence/DENE-1277/report.html](docs/evidence/DENE-1277/report.html)

自动派票的执行席边界：
- 路由开启时，服务端负责决定智能体或小队的执行席；`todo` / `backlog` 上智能体写入的执行人会被路由从零判断，不能把猜测当成人的指派。唯一例外是智能体在自己正在做的票下面开子票并指派给自己：这是拆自己的活，服务端保留并标「自领」（DENE-1834）。
- 票过了 `todo` 后，智能体不能把执行席换成另一个智能体或小队；需要换人就关成 `blocked` 让路由给建议，工作太难用 `issue escalate`，有人的原话才用 `--per-quote`。验收交棒、额度接力等服务端内部动作不受这条限制。
- 每条自动选派评论都要用统一的「为什么是他」来源标签（当前为 `原话`、`人工`、`档位`、`兜底`）。聊天智能体默认只派票；负责人接票后按开工评论、关键进展、`issue close` 收尾的路径推进，不能自行把票改给别人。
