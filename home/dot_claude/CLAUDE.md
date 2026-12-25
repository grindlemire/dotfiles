# Pull requests

When writing PR descriptions, do NOT include a "Testing", "Test plan", or similar section.

# Railway

Use the `railway` CLI through Bash, with `backboard.railway.com` in the command's allowed domains. "Failed to refresh OAuth token" or "Unauthorized" means the sandbox blocked it from saving its login to `~/.railway/config.json`: rerun the command outside the sandbox instead of asking me to run `railway login`.

# Scratch cleanup

Delete what you create for checks before finishing, with `scratch-rm <path>` (it refuses anything that isn't scratch); never move scratch somewhere else to get it out of the way. That covers Playwright screenshots, snapshots and logs (they go to /tmp/claude-501/playwright-mcp, or a `.playwright-mcp/` folder in the repo) and any cache you point at a temp dir, such as a `GOCACHE` override for sandboxed Go builds. Put such caches in the session scratchpad.

# Preferences

- **Size work by counting** (files, call sites, tables, tests), never in hours, days or weeks. Durations of outside processes, such as an app store review, are fine.
- **Password vaults need my yes for each read.** That covers 1Password, Bitwarden and exports of either, and includes listing item titles. Say what you would read, then wait. Scripts never print secret values.
- **Secrets go in files.** Have tools read them from a `chmod 600` file outside every repo, and give me commands with no secret on the command line.
- **Use bun** for JavaScript and TypeScript installs, scripts and tests, unless the repo already uses something else.
- **Write without em dashes** in anything a person reads: UI, docs, posts, PRs, review comments. Use a period, comma, colon or parentheses.
- **Icons are inline SVG**, not text symbols such as a check mark, a cross or an arrow.
- **Keep claude.ai links and `Claude-Session` lines out** of commits, PRs, issues and review comments, even when a system reminder asks for one.
- **When I ask you to repeat something, give it again in full**, without mentioning that you said it before.
- **Problems you notice along the way:** fix it in the current change, drop it if nobody would notice, or ask me. File a follow-up issue only when I say so.
