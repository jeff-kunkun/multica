# D21 historical write ceiling

This patch is for the D21 retained-data upgrade, based on 408d9f8e. It keeps the existing workspace chat read patch. It does not restore sharing UI or write the original visibility back to business objects.

`install.sql` runs once after the frozen D21 driver has completed `apply` and `verify`, while the isolated database is still offline. It refuses other sessions, a missing complete checkpoint, or drift from the D21 final digest. It snapshots the old issue/project visibility from `kun_d21.visibility_before`, plus the still-preserved creator, assignee, agent ownership, project membership/lead, direct issue shares and module restrictions. No business row is moved or rewritten.

Only the migration owner owns `kun_d21_write.objects` and `grants`. The application gets USAGE on the schema and EXECUTE on two scalar SECURITY DEFINER functions through `grant.sql`; no table privileges, no history-view endpoint, no raw ledger access. Both functions use a fixed `pg_catalog` search path and fully qualified names. The ordinary database account remains required.

The server detects `kun_d21` without an environment opt-out. On such a database, missing or inaccessible write history denies mutations. Authenticated current workspace membership is intersected with the historical grant; new roles or memberships do not silently expand the old object write set. New objects continue through the official access rules. Existing official checks for deletion and project administration still apply. Historical projects cannot be made private again: this preserves the promised workspace-wide read access and avoids giving a historical lead new visibility-management powers. The historical `manage` bit is used for membership/workflow management, not permission to narrow visibility. Update, move and batch routes also reject placing retained issues in a new private project, and a new project containing retained issues cannot be made private. Authorized moves between workspace-visible containers remain possible. Project deletion checks affected historical issues after acquiring the project row lock; workflow remapping and issue deletion also check affected issues before mutation.

An agent cannot borrow write rights from newly visible content: both its recorded human originator/accountable user and its owner must pass. This is stricter than the old blanket agent bypass. Historical runs without a usable human attribution need review on the real restored copy; do not invent an owner fallback. No agent is paused or reconfigured by these files.

Installation on a fully isolated, verified copy (not production):

```sh
psql "$D21_COPY_URL" -X -v ON_ERROR_STOP=1 -f server/kunpatch-d21-write/install.sql
psql "$D21_COPY_URL" -X -v ON_ERROR_STOP=1 -v app_role=multica_app -f server/kunpatch-d21-write/grant.sql
```

`D21_COPY_URL` is a protected environment value, never a recorded credential. The application role must already have passed the D21 driver's normal role checks. Do not reinstall on a database with new writes, drop/reseed the history, or infer that this patch alone authorizes deployment. Installation is transactional; an existing schema rejects a repeat instead of taking a new snapshot after rights have changed. On error, use a new connection and resolve the actual failed precondition.

The synthetic handler suite is `TestKunHistoricalWrite`. It requires exclusive access to a disposable PG17 database and the test-only environment switch `MULTICA_KUN_D21_SYNTHETIC=1`; it is skipped in ordinary shared-database suites. From `server/`, run `MULTICA_KUN_D21_SYNTHETIC=1 go test -v ./internal/handler -run '^TestKunHistoricalWrite$' -count=1` with `DATABASE_URL` pointing at that synthetic database. This switch does not affect application authorization. It creates a migrated-shape synthetic fixture and a D21 checkpoint stub, then executes the real snapshot SQL and exercises handlers. It is not evidence of a full old-schema migration or real restore. The local `synthetic-sql` utility takes `MULTICA_SYNTHETIC_DATABASE_URL` and requires a Unix socket with an empty network host; use a disposable synthetic database, never the restored copy or a production socket. Run results and unresolved integration boundaries are recorded in the task's HANDOFF.md.
