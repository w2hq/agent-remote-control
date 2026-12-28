import { api } from '../api';
import { isDesktop } from '../platform';
import { scenarioName } from '../scenarioMode';
import { createStore } from '../state/store';
import { navigation } from '../state/navigation';
import { requestExternalNavigation } from '../state/externalNavigation';
import { t } from '../i18n';

export interface Entry {
  at: number;
  event: string;
  data: Record<string, unknown>;
}
export interface GuardEvent {
  id: string;
  opened: number;
  closed?: number;
  released?: number;
  account: string;
  label?: string;
  verdict: string;
  probe?: string;
  quarantine?: string;
  review?: string;
  reviewDecision?: string;
  handoff?: string;
  prior?: number;
  parent?: string;
  corrected?: boolean;
  sessions: { id: string; title?: string; thread?: string; tools?: string[]; kind?: string }[];
  alerts: {
    at: number;
    created?: number;
    completed?: number;
    blocked: boolean;
    phase: string;
    recovered?: string;
  }[];
  journal: Entry[];
}
export type GuardGroup = GuardEvent & { related: GuardEvent[] };
export type Snapshot = { available: boolean; online: boolean; events: GuardEvent[] };
type State = {
  available: boolean;
  online: boolean;
  groups: GuardGroup[];
  failed?: boolean;
  loaded?: boolean;
};
export const guardRecords = createStore<State>({ available: false, online: false, groups: [] });
export const selectedIncident = createStore<string | undefined>(undefined);

export function groupEvents(events: GuardEvent[]) {
  const rows = new Map(events.map((e) => [e.id, { ...e, related: [] as GuardEvent[] }]));
  const groups: GuardGroup[] = [];
  for (const event of rows.values()) {
    let root = event;
    const path = new Set<string>();
    while (root.parent && rows.has(root.parent) && !path.has(root.id)) {
      path.add(root.id);
      root = rows.get(root.parent)!;
    }
    if (root === event || path.has(root.id)) groups.push(event);
    else root.related.push(event);
  }
  return groups.sort((a, b) => Number(needsAction(b)) - Number(needsAction(a)) || b.opened - a.opened);
}
export function statusOf(e: GuardEvent) {
  if (e.verdict === 'observed') return 'observed';
  if (e.closed) return 'closed';
  if (e.handoff === 'completed') return 'recovered';
  if (e.released) return 'released';
  if (e.handoff) return waiting(e.handoff) ? 'repairing' : 'attention';
  if (e.review === 'completed')
    return e.reviewDecision === 'KEEP' ? 'keep' : e.reviewDecision === 'REPAIR' ? 'repair' : 'attention';
  if (e.review) return waiting(e.review) ? 'reviewing' : 'attention';
  if (e.verdict === 'pending') return 'checking';
  if (e.alerts.length && e.alerts.every((a) => a.blocked)) {
    if (e.verdict !== 'confirmed') return 'attention';
    return e.alerts.every((a) => a.recovered) ? 'retried' : 'blocked';
  }
  return 'attention';
}
const waiting = (state: string) =>
  ['running', 'reserved', 'submitted', 'queued', 'pending', 'in-progress', 'working'].includes(state);
export function disabled(e: GuardEvent) {
  return e.journal.some(
    (j) =>
      (j.event === 'account-disabled' && j.data.verified === true) ||
      (j.event === 'disposition' && j.data.quarantine === 'manually-disabled' && j.data.verified === true),
  );
}
export function disableFailed(e: GuardEvent) {
  return !disabled(e) && e.journal.some((j) => j.event === 'account-disable-failed');
}
export function needsAction(e: GuardEvent & { related?: GuardEvent[] }): boolean {
  return (
    (!e.closed &&
      (disableFailed(e) ||
        e.quarantine === 'failed' ||
        ['attention', 'repair', 'keep', 'blocked'].includes(statusOf(e)))) ||
    !!e.related?.some(needsAction)
  );
}
export function matchesGroup(g: GuardGroup, id: string) {
  return g.id === id || g.related.some((e) => e.id === id);
}
export function openIncident(id: string) {
  requestExternalNavigation(t('guard.title'), () => {
    selectedIncident.set(id);
    navigation.set((current) => ({ ...current, page: 'records' }));
    void refreshRecords();
  });
}
let pending: Promise<void> | undefined;
let lastSnapshot = '';
export function refreshRecords() {
  if (!pending)
    pending = api<Snapshot>('guard/events')
      .then((snapshot) => {
        const serialized = JSON.stringify(snapshot);
        if (!guardRecords.get().failed && serialized === lastSnapshot) return;
        lastSnapshot = serialized;
        guardRecords.set({
          available: snapshot.available,
          online: snapshot.online,
          groups: groupEvents(snapshot.events ?? []),
          loaded: true,
        });
      })
      .catch(() => guardRecords.set((old) => ({ ...old, failed: true, loaded: true })))
      .finally(() => {
        pending = undefined;
      });
  return pending;
}
export function observeRecords() {
  if (!isDesktop && !scenarioName) return;
  const refresh = () => {
    if (!document.hidden) void refreshRecords();
  };
  void refreshRecords();
  const timer = setInterval(() => {
    if (guardRecords.get().available) refresh();
  }, 30000);
  document.addEventListener('visibilitychange', refresh);
  window.addEventListener('focus', refresh);
  return () => {
    clearInterval(timer);
    document.removeEventListener('visibilitychange', refresh);
    window.removeEventListener('focus', refresh);
  };
}
