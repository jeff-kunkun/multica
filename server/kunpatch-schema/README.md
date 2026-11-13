# kunpatch-schema

本地补丁需要的表/列。规则（见 multica-v090-upgrade/patches/README.md）：

- 官方迁移（server/migrations）一个不加；补丁的结构只放这里，每个补丁一个文件 `NN-slug.sql`。
- 必须幂等：`CREATE TABLE IF NOT EXISTS`、`ADD COLUMN IF NOT EXISTS`，新列可空或有默认值。
- 在官方 `migrate up` 之后由 `db/apply-patch-schema.sh` 按文件名顺序执行。
