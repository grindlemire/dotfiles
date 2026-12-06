# Pull requests

When writing PR descriptions, do NOT include a "Testing", "Test plan", or similar section.

# Railway

Use the `railway` CLI through Bash for Railway work (status, logs, deployments, variables), with `backboard.railway.com` in the command's allowed domains. The CLI refreshes its own login by writing `~/.railway/config.json`, which the sandbox blocks, so a sandboxed call fails with "failed to refresh OAuth token" and then "Unauthorized" once the token expires; rerun it outside the sandbox rather than asking for `railway login`. The Railway MCP server held a stale token and kept failing with Unauthorized, so it was removed.

# Scratch cleanup

Delete what you create for checks before finishing, with `scratch-rm <path>` (it refuses anything that isn't scratch); never move scratch somewhere else to get it out of the way. That covers Playwright screenshots, snapshots and logs (they go to /tmp/claude-501/playwright-mcp, or a `.playwright-mcp/` folder in the repo) and any cache you point at a temp dir, such as a `GOCACHE` override for sandboxed Go builds. Put such caches in the session scratchpad.
