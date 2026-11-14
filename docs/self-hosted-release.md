# Self-hosted desktop distribution

This distribution uses https://ai.ferryway.cc/download for reviewed downloads.
`apps/desktop/src/main/distribution-policy.ts` disables the upstream updater for
both new and existing installations, independent of saved user preferences.
Startup polling, manual checks, download/install IPC and install-on-quit are
blocked. Preferences remain on disk but are reported as disabled. The builder's
`publish: null` also prevents embedding the upstream release feed.

When a self-hosted update feed is implemented, configure and validate its
platform/architecture metadata before enabling the distribution policy. The
current download page must be populated with the accepted release by the
release owner; this patch does not publish any assets.

Completed-task age-based environment deletion defaults to disabled in both the
Go daemon and the desktop child-process environment. An explicit
`MULTICA_GC_COMPLETED_TASK_TTL` duration still opts in; `0` disables the policy.
Restart an existing daemon to load the changed default. Terminal-issue cleanup,
orphan cleanup, artifact cleanup and session retention policies are unchanged.

Focused regression checks:

```sh
pnpm -C apps/desktop exec vitest run src/main/updater.test.ts src/main/updater-preferences.test.ts src/main/daemon-spawn-env.test.ts
pnpm -C apps/desktop typecheck:node
(cd server && go test ./internal/daemon -run 'TestLoadConfig_CompletedTaskTTL|Test.*GC.*Completed|Test.*CompletedTask' -count=1)
```

Release builds must use one accepted source commit and an explicit version for
all CLI, backend, web and desktop packages. Build-validation snapshots are not
release candidates; the D21 data/permission acceptance still applies.
