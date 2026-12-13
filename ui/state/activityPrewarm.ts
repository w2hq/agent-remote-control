import type { AgentActivitySnapshot } from '../types';
import { readOnlyBrowser } from '../browserMode';
import { isTaskId } from './taskProjection';
import { refreshTaskExecution, taskExecution, taskCachedText, taskExecutions } from './taskExecution';
import { timelineReadsPending } from './timelineRead';
import { agentPanel } from './overviewPanels';

// Why: activity snapshots already arrive over the existing subscription. Warm only
// a cold, observed live turn, without starting another poller.
const PREWARM_INTERVAL_MS = 5000;
const MAX_REMEMBERED_TURNS = 128;
const MAX_WARMED_EXECUTIONS = 128;
let attempted = new Set<string>();
let lastStart = -Infinity;
let inFlight: Promise<void> | undefined;

export function resetActivityPrewarm() {
  attempted = new Set();
  lastStart = -Infinity;
}

export function prewarmActivity(snapshot: AgentActivitySnapshot, now = performance.now()): Promise<void> | undefined {
  if (
    readOnlyBrowser ||
    document.hidden ||
    agentPanel.get()?.session ||
    inFlight ||
    timelineReadsPending() ||
    now - lastStart < PREWARM_INTERVAL_MS
  )
    return;
  const active = new Set(snapshot.activeAgents);
  for (const [agent, data] of Object.entries(snapshot.agents)) {
    if (!active.has(agent)) continue;
    for (const session of data.sessions) {
      const turn = session.turnId;
      if (
        !isTaskId(session.id) ||
        !turn ||
        !session.timeline ||
        session.source === 'transcript' ||
        session.phase === 'idle' ||
        session.phase === 'interaction' ||
        session.interaction ||
        session.relationKind ||
        session.turnEndedAt ||
        !session.recentContent?.length
      )
        continue;
      const key = JSON.stringify([agent, session.id, turn]);
      if (
        attempted.has(key) ||
        taskExecution(agent, session.id)?.turnId === turn ||
        taskCachedText(agent, session.id, turn).length
      )
        continue;
      if (!taskExecution(agent, session.id) && Object.keys(taskExecutions.get()).length >= MAX_WARMED_EXECUTIONS)
        continue;
      attempted.add(key);
      if (attempted.size > MAX_REMEMBERED_TURNS) attempted.delete(attempted.values().next().value!);
      lastStart = now;
      // Same cache and request path as visible cards; no independent full timeline store.
      const request = refreshTaskExecution(agent, session.id, true, true).catch(() => {});
      inFlight = request;
      void request.finally(() => {
        if (inFlight === request) inFlight = undefined;
      });
      return request;
    }
  }
}
