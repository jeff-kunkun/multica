package ghsnapshot

import "github.com/multica-ai/multica/server/internal/kunpatch/githubapp"

func kunGitHubEnv(name string) string { return githubapp.Env(name) }
