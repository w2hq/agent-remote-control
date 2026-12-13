import { useCallback, useEffect, useRef, useState, type RefObject } from 'react';
import { readTaskTimeline, resetTimelineReads, timelineGeneration } from './timelineRead';
import { taskCardActivity } from './taskProjection';
import type { AgentTimeline } from '../types';
import { createStore } from './store';
import { trackedActivity, rememberActivityRead, restoreActivityReads } from './activityBubbles';
import { agentPanel } from './overviewPanels';
import { taskState } from './taskProjection';
import { executionSnapshot, executionStatus, terminalState, type TaskExecution } from './taskExecutionModel';

import { turnPreviewKey, updateTurnPreviews, type TurnPreviewCache } from './turnPreview';

export const turnPreviews = createStore<TurnPreviewCache>({});
export function taskTurnPreview(agent: string, id: string, turn: string) {
  return turnPreviews.get()[turnPreviewKey(agent, id, turn)]?.rows;
}

const key = (agent: string, id: string) => JSON.stringify([agent, id]);
export const taskExecutions = createStore<Record<string, TaskExecution>>({});
const reads = new Map<string, Promise<void>>();
const lastRead = new Map<string, number>();
let generation = 0;
export function resetTaskExecutions() {
  generation++;
  taskExecutions.set({});
  turnPreviews.set({});
  lastRead.clear();
  reads.clear();
  reconciliationQueue.clear();
  reconciliationAttempts.clear();
  previewQueue.length = 0;
  previewBurst = 0;
  resetTimelineReads();
}
export function taskExecution(agent: string, id: string) {
  return taskExecutions.get()[key(agent, id)];
}

export function taskCachedText(agent: string, id: string, turn: string) {
  const execution = taskExecution(agent, id);
  const rows =
    taskTurnPreview(agent, id, turn) ??
    taskCardActivity(execution?.entries.filter((entry) => entry.turnId === turn) ?? []).snapshot;
  return rows
    .filter((row) => row.role === 'agent' && row.text.trim())
    .slice(-2)
    .map((row) => ({ id: row.id, text: row.text.length > 4096 ? row.text.slice(0, 4095) + '…' : row.text }));
}
export function acceptTaskExecution(agent: string, id: string, timeline: AgentTimeline, requestedTurn?: string) {
  turnPreviews.set((old) => updateTurnPreviews(old, agent, id, timeline, requestedTurn));
  const execution = executionSnapshot(timeline);
  if (JSON.stringify(taskExecution(agent, id)) !== JSON.stringify(execution))
    taskExecutions.set((old) => ({ ...old, [key(agent, id)]: execution }));
  trackedActivity.set((old) => {
    let changed = false;
    const sessions = (old[agent] ?? []).map((session) => {
      if (session.id !== id || session.observed !== false) return session;
      const status = executionStatus(execution, session.turnId);
      if (!terminalState(taskState(status, false))) return session;
      const nativeEnd = Date.parse(execution.turnTimings?.[session.turnId ?? execution.turnId ?? '']?.endedAt ?? '');
      const selected = agentPanel.get();
      const readAt =
        session.readAt ?? (selected?.agent === agent && selected.session?.id === id ? Date.now() : undefined);
      const endedAt = Number.isFinite(nativeEnd) ? nativeEnd : (session.endedAt ?? Date.now());
      if (session.status === status && session.endedAt === endedAt && session.readAt === readAt) return session;
      changed = true;
      const next = { ...session, status, endedAt, ...(readAt === undefined ? {} : { readAt }) };
      if (readAt !== undefined) rememberActivityRead(agent, next, readAt);
      return next;
    });
    const selected = agentPanel.get();
    return changed
      ? {
          ...old,
          [agent]: restoreActivityReads(
            agent,
            sessions,
            Date.now(),
            selected?.agent === agent ? selected.session?.id : undefined,
          ),
        }
      : old;
  });
}
export function refreshTaskExecution(
  agent: string,
  id: string,
  recent = false,
  force = false,
  requestedTurn?: string,
): Promise<void> {
  const identity = key(agent, id),
    pending = reads.get(identity);
  if (pending) {
    const started = generation;
    return requestedTurn
      ? pending.then(() =>
          started !== generation ||
          taskExecution(agent, id)?.turnId === requestedTurn ||
          taskTurnPreview(agent, id, requestedTurn) !== undefined
            ? undefined
            : refreshTaskExecution(agent, id, false, true, requestedTurn),
        )
      : pending;
  }
  if (
    !force &&
    !requestedTurn &&
    taskExecution(agent, id) &&
    performance.now() - (lastRead.get(identity) ?? -Infinity) < 10000
  )
    return Promise.resolve();
  lastRead.set(identity, performance.now());
  const started = generation;
  const read = readTaskTimeline({ agent, id, conversation: true, recent })
    .then((timeline) => {
      if (started !== generation) return;
      if (requestedTurn && timeline.preview) throw new Error('Incomplete turn preview');
      acceptTaskExecution(agent, id, timeline, requestedTurn);
    })
    .finally(() => {
      if (reads.get(identity) === read) reads.delete(identity);
    });
  reads.set(identity, read);
  return read;
}
const MAX_PREVIEW_CONCURRENCY = 4;
const PREVIEW_BACKOFF = [400, 1200];
const previewQueue: (() => Promise<void>)[] = [];
let activePreviews = 0;
const MAX_RECONCILIATIONS = 2;
const MAX_PREVIEW_BURST = 3;
let previewBurst = 0;
const MAX_RECONCILIATION_QUEUE = 64;
const RECONCILIATION_INTERVAL = 10000;
const reconciliationQueue = new Map<string, { agent: string; id: string; needs: Map<string, () => boolean> }>();
const reconciliationAttempts = new Map<string, number>();
const activeReconciliations = new Set<string>();

// Why: source rows and activity events reconcile the same sessions; visible previews
// get the shared slots first, and queued reconciliation rechecks current demand.
export function scheduleTaskReconciliation(agent: string, id: string, origin: string, needed: () => boolean) {
  if (document.hidden || !needed()) return;
  const identity = key(agent, id);
  const queued = reconciliationQueue.get(identity);
  if (queued) {
    queued.needs.set(origin, needed);
    return;
  }
  if (
    activeReconciliations.has(identity) ||
    reads.has(identity) ||
    performance.now() - (reconciliationAttempts.get(identity) ?? -Infinity) < RECONCILIATION_INTERVAL ||
    reconciliationQueue.size >= MAX_RECONCILIATION_QUEUE
  )
    return;
  reconciliationQueue.set(identity, { agent, id, needs: new Map([[origin, needed]]) });
  drainPreviewQueue();
}

function drainPreviewQueue() {
  while (activePreviews < MAX_PREVIEW_CONCURRENCY) {
    const reconcile = activeReconciliations.size < MAX_RECONCILIATIONS && reconciliationQueue.size > 0;
    let read = reconcile && previewBurst >= MAX_PREVIEW_BURST ? undefined : previewQueue.shift();
    if (read) previewBurst = Math.min(previewBurst + 1, MAX_PREVIEW_BURST);
    if (!read && reconcile) {
      const next = reconciliationQueue.entries().next().value;
      if (!next) return;
      const [identity, job] = next;
      reconciliationQueue.delete(identity);
      if (document.hidden || reads.has(identity) || ![...job.needs.values()].some((needed) => needed())) continue;
      reconciliationAttempts.delete(identity);
      reconciliationAttempts.set(identity, performance.now());
      if (reconciliationAttempts.size > 256) reconciliationAttempts.delete(reconciliationAttempts.keys().next().value!);
      activeReconciliations.add(identity);
      previewBurst = 0;
      read = () =>
        refreshTaskExecution(job.agent, job.id)
          .catch(() => {})
          .finally(() => {
            activeReconciliations.delete(identity);
          });
    }
    if (!read) return;
    activePreviews++;
    void read().finally(() => {
      activePreviews--;
      drainPreviewQueue();
    });
  }
}

export function isTransientPreviewError(error: unknown): boolean {
  const code = typeof error === 'object' && error !== null && 'code' in error ? error.code : undefined;
  const message = typeof error === 'object' && error !== null && 'message' in error ? error.message : error;
  const text = [code, message].filter((part) => typeof part === 'string').join(' ');
  const namedError = text.match(/\b[A-Z]+(?:_[A-Z]+)+\b/)?.[0];
  if (namedError)
    return /^(DESKTOP_BUSY|FRONT_DOOR_BUSY|FRONT_DOOR_UNAVAILABLE|FRONT_DOOR_CORE_LOST|CORE_UNAVAILABLE)$/.test(
      namedError,
    );
  return /\b(Cannot connect to local Core|Core is not ready|core shutting down|Failed to fetch|Load failed|timeout)\b/i.test(
    text,
  );
}

export function useTaskPreview(
  agent: string,
  id: string,
  enabled: boolean,
  card: RefObject<HTMLElement | null>,
  settled: boolean,
  turn?: string | null,
  scoped = false,
) {
  const sourceGeneration = timelineGeneration.use();
  const [failed, setFailed] = useState(false);
  const retryRead = useRef<() => void>(undefined);
  const retry = useCallback(() => retryRead.current?.(), []);
  useEffect(() => {
    setFailed(false);
    if (!enabled || !card.current) return;
    let visible = false,
      stopped = false,
      loaded = false,
      blocked = false,
      pending = false;
    let attempt = 0,
      retries = 0;
    let backoff: ReturnType<typeof setTimeout> | undefined;
    let cached = taskExecution(agent, id);
    const unsubscribe = taskExecutions.subscribe(() => {
      const execution = taskExecution(agent, id);
      if (execution && execution !== cached) {
        blocked = false;
        if (backoff !== undefined) {
          clearTimeout(backoff);
          backoff = undefined;
          retries = 0;
        }
        setFailed(false);
      }
      cached = execution;
    });
    const canRead = () =>
      !stopped &&
      visible &&
      !document.hidden &&
      !blocked &&
      !(
        settled &&
        (scoped && turn
          ? taskTurnPreview(agent, id, turn) !== undefined
          : loaded || cached?.entries.some((entry) => !turn || entry.turnId === turn))
      );
    const schedule = (manual = false) => {
      if (!manual && (pending || backoff !== undefined || !canRead())) return;
      pending = true;
      const current = attempt,
        started = generation;
      const read = async () => {
        if (current !== attempt || stopped) return;
        try {
          if (started !== generation || (!manual && !canRead())) return;
          const olderTurn = !!turn && !!cached?.turnId && turn !== cached.turnId;
          await refreshTaskExecution(
            agent,
            id,
            scoped ? false : manual || !olderTurn,
            manual || (settled && !!cached),
            scoped && turn ? turn : undefined,
          );
          if (current === attempt && !stopped && started === generation) {
            loaded = true;
            retries = 0;
            setFailed(false);
          }
        } catch (error) {
          if (current !== attempt || stopped || started !== generation) return;
          const delay = PREVIEW_BACKOFF[retries];
          if (delay !== undefined && isTransientPreviewError(error)) {
            retries++;
            backoff = setTimeout(() => {
              backoff = undefined;
              schedule();
            }, delay);
          } else {
            blocked = true;
            setFailed(true);
          }
        } finally {
          if (current === attempt) pending = false;
        }
      };
      if (manual) void read();
      else {
        previewQueue.push(read);
        drainPreviewQueue();
      }
    };
    retryRead.current = () => {
      attempt++;
      clearTimeout(backoff);
      backoff = undefined;
      blocked = false;
      loaded = false;
      retries = 0;
      setFailed(false);
      schedule(true);
    };
    const read = () => schedule();
    let previousTurnRows = scoped && turn ? taskTurnPreview(agent, id, turn) : undefined;
    const unsubscribeTurn = turnPreviews.subscribe(() => {
      if (!scoped || !turn) return;
      const next = taskTurnPreview(agent, id, turn);
      const evicted = previousTurnRows !== undefined && next === undefined;
      previousTurnRows = next;
      if (evicted) read();
    });
    const observer =
      typeof IntersectionObserver === 'function'
        ? new IntersectionObserver(([entry]) => {
            visible = entry.isIntersecting;
            read();
          })
        : undefined;
    observer?.observe(card.current);
    document.addEventListener('visibilitychange', read);
    const timer = settled ? undefined : setInterval(read, 10000);
    return () => {
      stopped = true;
      retryRead.current = undefined;
      unsubscribe();
      unsubscribeTurn();
      observer?.disconnect();
      clearTimeout(backoff);
      clearInterval(timer);
      document.removeEventListener('visibilitychange', read);
    };
  }, [agent, id, enabled, card, settled, turn, scoped, sourceGeneration]);
  return { failed, retry };
}
