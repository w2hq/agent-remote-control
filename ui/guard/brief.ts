import { t, getActiveLocale } from '../i18n';
import { disabled, disableFailed, type Entry, type GuardEvent } from './events';

export const msg = (key: string, args?: Record<string, unknown>) => t('guard.' + key, args);
export const date = (at: number, mode: 'day' | 'time' | 'full' = 'full') =>
  new Intl.DateTimeFormat(getActiveLocale(), {
    ...(mode !== 'time' ? { year: 'numeric', month: '2-digit', day: '2-digit' } : {}),
    ...(mode !== 'day' ? { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false } : {}),
  }).format(at);
export const short = (id: string) => (id.startsWith('history-') ? id : id.slice(0, 8));
export const verdict = (value: string) =>
  msg(
    value === 'pending'
      ? 'verdictPending'
      : ['confirmed', 'clear', 'suspect', 'inconclusive', 'observed'].includes(value)
        ? value
        : 'unknown',
  );
export const held = (e: GuardEvent) =>
  !e.released && !e.closed && e.journal.some((j) => j.event === 'arc' && j.data.held === true);
export function accountAction(e: GuardEvent) {
  if (disabled(e)) return msg('off');
  if (disableFailed(e)) return msg('offFailed');
  if (e.quarantine === 'failed') return msg('noIsolation');
  return e.quarantine === 'configured' ? msg('isolation') : '';
}
export function brief(e: GuardEvent) {
  if (e.corrected) return msg('corrected');
  if (e.probe === 'historical') return msg('archive');
  if (e.verdict === 'observed') return msg('observedBrief');
  if (e.journal.some((j) => j.data.reason === 'permission-denied')) return msg('denied');
  if (e.handoff === 'completed') return msg('reviewed');
  if (e.reviewDecision === 'KEEP') return msg('retained');
  if (e.probe === 'linked') return msg('gap');
  if (e.alerts.length && e.alerts.every((a) => a.blocked))
    return msg(e.alerts.every((a) => a.recovered) ? 'safe' : 'stopped');
  return msg('late');
}
export function match(data: Entry['data']) {
  const first = Array.isArray(data.top) ? data.top[0] : undefined;
  if (Array.isArray(first) && typeof first[0] === 'string' && typeof first[1] === 'number')
    return first[0] + ' · ' + first[1] + '%';
  return '';
}
export function stateText(state: unknown) {
  const labels: Record<string, string> = {
    completed: 'completed',
    failed: 'error',
    'awaiting-approval': 'approval',
    rejected: 'denial',
    interrupted: 'error',
    cancelled: 'error',
    unconfirmed: 'unconfirmed',
    'operator-required': 'escalate',
    running: 'running',
    pending: 'running',
    submitted: 'running',
    queued: 'running',
  };
  return msg(labels[String(state)] ?? 'unknown');
}
export function timelineText(j: Entry) {
  const d = j.data;
  switch (j.event) {
    case 'L0':
      return msg(d.blocked ? 'intercept' : 'l0');
    case 'L1':
    case 'L2':
    case 'L3':
    case 'L2-rescore':
      return [j.event === 'L2-rescore' ? 'L2 · ' + msg('rescore') : j.event, match(d) || signal(d.top_p_status)]
        .filter(Boolean)
        .join(' · ');
    case 'account-disable-failed':
      return [msg('offFailed'), d.reason].filter(Boolean).join(' · ');
    case 'verdict':
      return msg('verdict') + ' · ' + verdict(String(d.verdict));
    case 'review-state':
    case 'handoff-state': {
      const decisions: Record<string, string> = {
        REPAIR: 'repair',
        KEEP: 'retained',
        ESCALATE: 'escalate',
      };
      return (
        msg(j.event === 'review-state' ? 'review' : 'handoff') +
        ' · ' +
        (d.reason === 'permission-denied'
          ? msg('denial')
          : decisions[String(d.decision)]
            ? msg(decisions[String(d.decision)])
            : stateText(d.state))
      );
    }
    case 'quarantine':
      return d.result === 'configured' ? msg('isolation') : msg('noIsolation');
    case 'disposition':
      return d.quarantine === 'manually-disabled' ? msg('off') : '';
    case 'account-disabled':
      return d.verified === true ? msg('off') : msg('unconfirmed');
    case 'arc':
      return d.held === true ? msg('heldAt') : '';
  }
  const labels: Record<string, string> = {
    historical: 'historical',
    'linked-finding': 'linked',
    'scope-correction': 'corrected',
    'probe-start': 'start',
    'healthy-route-observed': 'route',
    'evidence-read': 'readEvidence',
    'additional-risk': 'addedRisk',
    'writer-read-error': 'stopUnknown',
    'review-waiting-for-stop': 'reviewWait',
    'review-waiting-for-stop-timeout': 'reviewWaitTimeout',
    'handoff-waiting-for-stop': 'handoffWait',
    'handoff-waiting-for-stop-timeout': 'handoffWaitTimeout',
    'waiting-for-healthy-route': 'routeWait',
    'review-submitted': 'reviewStart',
    'handoff-submitted': 'handoffStart',
    'neon-review': 'reviewDone',
    'review-dispatch-error': 'failedDispatch',
    'handoff-dispatch-error': 'failedDispatch',
    'review-read-stalled': 'stalled',
    'handoff-read-stalled': 'stalled',
    'probe-error': 'missingProbe',
    'probe-interrupted': 'missingProbe',
    'session-released': 'resumed',
    closed: 'closed',
    'notification-failed': 'unsent',
    'notification-sent': 'sent',
    'unobserved-route': 'unobserved',
  };
  return labels[j.event] ? msg(labels[j.event]) : '';
}
export function signal(value: unknown) {
  return value === 'degraded'
    ? msg('abnormal')
    : value === 'expected' || value === 'normal'
      ? msg('normal')
      : typeof value === 'string'
        ? value
        : '';
}
