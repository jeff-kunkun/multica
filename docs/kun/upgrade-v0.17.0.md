# 跟官方更新与 v0.17.0 升级记录

本页从 [AGENTS.md](../../AGENTS.md) 抽离，记录生产（`ai-multica` / `ai.ferryway.cc`）于 2026-12-20（UTC 06:14，停机约 40 秒）升至官方 v0.17.0 补丁版（`kun-patches-v0.17.0`，commit `76a3c2e2e5903dd31f13c0706a88158793b4aec9`）的演练、备份、回退、预检与数据库冲突处理；补丁明细见 [PATCHES.md](../../PATCHES.md)。

## 跟官方更新的步骤（v0.17.0 已上线；方案细节见 Orca 条目 322、308，以条目为准；下面的备份和回退是 12-20 升级时用过的做法，下次升级照此演练）

1. 谁做：运维 Worker 做同步和演练；是否上线、是否新增保留补丁由 owner 定。
2. 从官方 tag 起新分支 `kun-patches-<官方版本>`，补丁逐个 cherry-pick，提交说明写补丁编号、为什么、影响谁。官方已有同等功能才删我们的补丁，并在 [PATCHES.md](../../PATCHES.md) 写依据。不要整体 merge 官方进 `kun`（试过，303 个文件冲突、迁移全撞号）。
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
5. 数据库注意：生产库有 262 条旧 kun 分叉迁移（编号 469–774，与官方 0.10–0.16 编号撞号但名字不同）。处理方案（在生产 dump 的副本上实测，官方 v0.17.0 迁移约 12 秒，生产预计 1–3 分钟）：这 262 条保留在 `schema_migrations` 里不删不回写（官方 migrate 对多出的版本号不报错）；旧分叉的 87 张遗留表和多余列原样留着，何时清理由 owner 定。官方迁移前必须先跑两处冲突处理（脚本在仓库 [docs/kun/upgrade-v0.17.0-quarantine.sql](upgrade-v0.17.0-quarantine.sql)，要在新镜像首次启动前执行，因为容器入口会自动 `migrate up`）：① 旧表 `chat_task_supplement`（78 行）连索引、约束改名为 `kun_legacy_chat_task_supplement`，避开官方 661 迁移的同名表；② 28 张 `origin_type='issue_draft'` 的工单，先把 (id, origin_type, origin_id) 存进 `kun_legacy_issue_origin`，再置 NULL，否则违反官方 668 迁移的校验约束。之后官方迁移从 942 条走到 1137 条（新增 195 条）。以后每次升官方版本都要先在副本上演练，新迁移可能再撞旧表名。
6. 补丁的表和列只放 `server/kunpatch-schema/`（幂等 SQL），不新增官方编号的迁移（这个目录和 `server/kunpatch-d21-write/` 目前只在 `kun-v0.9-prod` 分支里，升级时随补丁带到新分支）。每次同步后更新 [PATCHES.md](../../PATCHES.md)。
7. 构建后把源码 bundle 推回仓库（这次生产的源码只在旧机器上，补推才有现在的分支）。

> 旧的 [KUN-FORK.md](../../KUN-FORK.md) 描述的是旧同步流程（merge 官方进 `kun`），升级到 v0.17.0 前以本节为准；[KUN-FORK.md](../../KUN-FORK.md) 待 322/308 收口后更新。
