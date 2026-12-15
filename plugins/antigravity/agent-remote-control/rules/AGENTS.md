# Agent Remote Control

When dispatching or reviewing work through Agent Remote Control (ARC), select the execution Agent from ARC's live `dispatch_policy`, follow repository lane rules, and wait reactively instead of tight-loop polling.

For Codex dispatches, omit `mode`, `networkAccess`, and native sandbox, permission profile, and approval policy overrides unless the user explicitly requests a permission change. Let new Desktop chats inherit Desktop permissions and follow-ups keep the chat's permissions. Express work scope through the project and task instructions.

Get explicit user authorization for the task or defined scope before dispatching or resuming Claude Code CLI. Preserve Antigravity's native `/swarm` untouched; `hooks.json` guards `swarm add` only inside `/swarm-arc` sessions.
