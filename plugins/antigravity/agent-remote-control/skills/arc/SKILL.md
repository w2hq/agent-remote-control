---
name: arc
description: Dispatch, coordinate, and review tasks on Codex or other execution Agents through Agent Remote Control (ARC).
---

# ARC

1. Prefer the bundled local MCP server `agent-remote-control_local`. Use `guide` for op contracts, `query` for reads, and `act` for changes. If MCP is unavailable, use `arc cli control guide` and `arc cli control <op> --stdin` with JSON arguments. Keep one ARC instance throughout.
2. Read `dispatch_policy` once before choosing an Agent, account, model, effort, or tier, and retain its `criteriaHash` as `knownCriteriaHash` on later reads. Do not hardcode model names; follow live defaults, packs, user-authorized scope, and repository lane rules. Require explicit user authorization before dispatching or resuming Claude Code CLI.
3. Keep browser, GUI, and session-MCP work on the host controller while delegating execution, build/test loops, and independent verification to ARC Agents. If ARC is unavailable after retry, report the failure and wait for confirmation before changing execution strategy.
4. Dispatch normal work with `purpose: "task"` and omit `notify`. ARC sends completion receipts automatically to this Antigravity conversation; end the turn and wait reactively instead of polling in a tight loop. Follow the receipt's `next` action and use bounded waits (`arc cli wait` or `codex_wait`) only when push is unavailable. Use `purpose: "self-test"` for quiet runs. Register `coordination_session` from this conversation for peer messages.
5. For parallel non-overlapping modules without a Swarm board, prepare isolated lanes (using the repository's worktree tool or `git worktree`), dispatch concurrent ARC tasks in one batch, and collect results via automatic receipts or `inbox_wait` instead of spawning extra host sessions.
6. Enforce controller review discipline: inspect the summary view, diff, `completeEvidence`, and `finalResponseFile` (or export via `arc cli control <op> --output-file <path> --stdin`) instead of re-reading every business file; send consolidated rework (1-2 rounds max) in the same task via `codex_send` or `agent_send` with the live `trigger` instead of debugging locally on the controller; dispatch a fresh independent read-only ARC task for cross-review and full regression returning `PASS` or `REWORK`. Handle pending questions through `codex_pending`/`codex_respond` or `agent_pending`/`agent_respond`. On timeout or interruption, resume waiting on the original task/turn instead of redispatching.
7. Record accepted or rework verdicts via `codex_review` or `agent_review`. Report repeatable ARC friction through `ax_report` or `ax_issue_draft`.
