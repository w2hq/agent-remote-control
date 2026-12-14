---
name: swarm-arc
description: Use ONLY when the user explicitly invokes /swarm-arc to run an Antigravity Swarm UI board backed by Agent Remote Control (ARC) execution with lightweight thin-proxy workers and independent verification, without affecting native /swarm.
disable-model-invocation: true
---

# Swarm UI Board with ARC Execution

Run this workflow only when `/swarm-arc` is explicitly invoked. The coordinator splits scopes, dispatches briefs, and lands verified commits; lightweight workers act as thin proxies while ARC execution Agents handle coding, tests, and independent verification. Use native Swarm tools directly without loading `native_swarm/SKILL.md`. Scoped `hooks.json` guards `swarm add` only inside `/swarm-arc` sessions and disarms automatically when switching back to native `/swarm`.

## 1. Discover Policy and Models Once

1. Read ARC `dispatch_policy` once (prefer bundled `agent-remote-control_local` MCP `query`; fallback `arc cli control dispatch_policy --stdin`). Workers must not repeat `guide` or policy discovery.
2. Call `swarm(action:"models")` and pick a reliable lightweight Antigravity worker tier (`flash-low`, `flash-medium`, `carbon-low`, `oss`). Respect explicit user model choices; leave execution Agent models to ARC `dispatch_policy`.
3. Require explicit user authorization before dispatching Claude Code CLI. If ARC is unavailable after retry, finish small wrap-ups natively and pause broad refactors (>= 5 core source files) until ARC recovers.

## 2. Create the Lightweight Board

1. Set the title with `swarm(action:"title", title:"<title>")`.
2. Spawn non-overlapping workers with `swarm(action:"add", name:"<worker>", model:"<lightweight>", workspace:"share", brief:"<brief>")`. Always pass an explicit lightweight `model` for authors, verifiers, and monitors; omitting `model` is blocked.
3. Omit `monitor` by default; add one only when requested or expected to exceed 15 minutes. Print `open_board` on its own line; use `swarm_pane` only as a visual overview.

## 3. Keep Workers as Thin Proxies

Every author or verifier brief must specify:
- Execution path: dispatch via bundled `agent-remote-control_local` MCP `act` (`codex_create` or `agent_create`, `purpose: "task"`, omit `notify` for automatic receipts; fallback `arc cli control` and `arc cli wait`), naming the ARC pack when configured.
- Editable or read-only directories, forbidden paths, verification commands, and commit authorization.
- A `<= 5`-turn limit: never read business source files or run local debug loops on the worker; allow at most one rework via `codex_send`/`agent_send`, then escalate to `@coordinator`.
- Completion handoff: `post_message` `@coordinator [done] <commit SHA + compact summary>` (or `PASS`/`REWORK` + reviewed SHA), then sleep.

Use `[agy-native]` only for browser, GUI, or session-MCP tasks ARC cannot run; still pass an explicit lightweight model.

## 4. Coordinate, Verify, and Land

1. Use `post_message`, `read_board`, `swarm_wait`, and stage-boundary `swarm(action:"status")`; never tight-loop poll.
2. Dispatch a fresh independent read-only verification task against the integration candidate for full regression and an explicit `PASS` or `REWORK` verdict.
3. Land accepted commits per user authorization before `swarm(action:"kill")`, record verdicts via `codex_review`/`agent_review`, and report landed SHAs, evidence, and blockers.
