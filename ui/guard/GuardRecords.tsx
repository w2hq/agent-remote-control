import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import {
  ArrowLeft,
  ArrowUpRight,
  ChevronRight,
  ShieldAlert,
  ShieldCheck,
  RefreshCw,
  History,
  Clock3,
  ShieldQuestion,
} from 'lucide-react';
import { api } from '../api';
import { getActiveLocale, t } from '../i18n';
import { Button, Icon, IconButton, Panel, SingleChoice } from '../components/ui';
import { usePrivacy } from '../state/privacy';
import { panelBack, selectAgentPanel } from '../state/overviewPanels';
import { layers } from '../state/layers';
import {
  selectedIncident,
  guardRecords,
  refreshRecords,
  openIncident,
  statusOf,
  needsAction,
  matchesGroup,
  type GuardGroup,
  type GuardEvent,
  type Entry,
} from './events';
import { msg, short, date, verdict, brief, accountAction, held, timelineText, signal, match } from './brief';
import './records.css';

function Outcome({ event: e }: { event: GuardEvent }) {
  const state = statusOf(e);
  const action = needsAction(e);
  const tone = action ? 'alert' : ['retried', 'recovered', 'released'].includes(state) ? 'safe' : 'quiet';
  return (
    <span className="guard-outcome" data-tone={tone}>
      <Icon size={14} icon={action ? ShieldAlert : tone === 'safe' ? ShieldCheck : e.closed ? History : Clock3} />
      {msg(state)}
    </span>
  );
}
function TaskNames({ event: e }: { event: GuardEvent }) {
  const hidden = usePrivacy();
  return <strong>{hidden || !e.sessions[0]?.title ? msg('inbox') : e.sessions[0].title}</strong>;
}
function Summary({ event: e, account }: { event: GuardEvent; account: string }) {
  const hidden = usePrivacy();
  const summary = e.journal.find((j) => j.event === 'briefing')?.data[getActiveLocale()];
  const action = accountAction(e);
  const fingerprint = [...e.journal].reverse().find((j) => match(j.data));
  return (
    <>
      <div className="guard-line">
        <Outcome event={e} />
        <time>{date(e.opened)}</time>
      </div>
      <div className="guard-heading">
        <TaskNames event={e} />
      </div>
      <div className="guard-meta">
        {[
          account,
          short(e.id),
          e.probe === 'historical' ? msg('historical') + ' · ' + verdict(e.verdict) : verdict(e.verdict),
          msg('taskCount', { count: e.sessions.length }),
        ].join('  ·  ')}
      </div>
      <p>{!hidden && typeof summary === 'string' ? summary : brief(e)}</p>
      <div className="guard-tags">
        {action && <span>{action}</span>}
        {held(e) && <span>{msg('held')}</span>}
        {fingerprint && (
          <span>
            {msg('fingerprint')} {match(fingerprint.data)}
          </span>
        )}
      </div>
    </>
  );
}
function Answer({ event: e, field }: { event: GuardEvent; field: 'review' | 'handoff' }) {
  const [value, setValue] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const hidden = usePrivacy();
  if (e[field] !== 'completed' || hidden) return null;
  async function toggle() {
    if (expanded || value) {
      setExpanded(!expanded);
      return;
    }
    setBusy(true);
    setError(false);
    try {
      const reply = await api<{ answer?: string; state: string }>('guard/answer', 'POST', {
        id: e.id,
        field,
      });
      if (!reply.answer) throw Error();
      setValue(reply.answer);
      setExpanded(true);
    } catch {
      setError(true);
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="guard-answer">
      <Button busy={busy} onClick={() => void toggle()} aria-expanded={expanded}>
        {expanded ? msg('hide') + ' · ' + msg(field) : msg('answer', { field: msg(field) })}
      </Button>
      {error && <p role="alert">{msg('noReply')}</p>}
      {expanded && <div className="guard-answer-body">{value}</div>}
    </div>
  );
}
function Evidence({ event: e }: { event: GuardEvent }) {
  const checks = e.journal.filter((j) => ['L0', 'L1', 'L2', 'L2-rescore', 'L3'].includes(j.event));
  return (
    <details className="guard-evidence">
      <summary>{msg('evidence')}</summary>
      {checks.length === 0 && <p>{msg('noEvidence')}</p>}
      {checks.map((j, i) => {
        const d = j.data,
          limits = d.thresholds as { luna_min?: number; astra_max?: number } | undefined;
        const fields: [string, unknown][] = [
          ['response.created · top_p', d.created],
          ['model', d.mismatch],
          ['text · top_p', (d.probes as { text?: { created?: number } })?.text?.created],
          ['audio · top_p', (d.probes as { audio?: { created?: number } })?.audio?.created],
          ['response.completed · top_p', d.completed],
          [msg('prelude'), Array.isArray(d.prelude) ? d.prelude.join(' → ') : null],
          [msg('sampling'), signal(d.top_p_status)],
          [msg('audio'), signal(d.audio_status)],
          [msg('fingerprint'), match(d)],
          [msg('expected'), typeof d.expected_group_pct === 'number' ? d.expected_group_pct + '%' : null],
          [msg('samples'), d.valid],
          [msg('detector'), d.detector],
          [msg('rule'), d.threshold_version || d.rule],
          [
            msg('threshold'),
            typeof limits?.luna_min === 'number' && typeof limits.astra_max === 'number'
              ? 'Luna ≥ ' + limits.luna_min * 100 + '% · Astra ≤ ' + limits.astra_max * 100 + '%'
              : null,
          ],
          [msg('result'), d.decision],
          [msg('reason'), Array.isArray(d.reasons) ? d.reasons.join(' · ') : d.reason],
        ];
        return (
          <div className="guard-check" key={i}>
            <b>{j.event === 'L2-rescore' ? 'L2 · ' + msg('rescore') : j.event}</b>
            <dl>
              {fields
                .filter(([, v]) => typeof v === 'number' || (typeof v === 'string' && v))
                .map(([k, v]) => (
                  <div key={k}>
                    <dt>{k}</dt>
                    <dd>{String(v)}</dd>
                  </div>
                ))}
            </dl>
          </div>
        );
      })}
      {checks.some((j) => match(j.data)) && <p>{msg('note')}</p>}
    </details>
  );
}
function Timeline({ entries }: { entries: Entry[] }) {
  let priorHold = false;
  const rows = entries.flatMap((j) => {
    if (j.event === 'arc' && j.data.held) {
      if (priorHold) return [];
      priorHold = true;
    }
    const label = timelineText(j);
    return label ? [{ at: j.at, label }] : [];
  });
  return (
    <section>
      <h3>{msg('timeline')}</h3>
      {rows.length ? (
        <ol className="guard-track">
          {rows.map(({ at, label }, i) => (
            <li key={i}>
              <time title={date(at)}>{date(at, date(at, 'day') === date(rows[0].at, 'day') ? 'time' : 'full')}</time>
              <span>{label}</span>
            </li>
          ))}
        </ol>
      ) : (
        <p>{msg('noTimeline')}</p>
      )}
    </section>
  );
}
function Detail({ event: e, account, onClose }: { event: GuardEvent; account: string; onClose: () => void }) {
  const hidden = usePrivacy();
  const historical = e.journal.find((j) => j.event === 'historical')?.data;
  const previous = e.prior || Number(historical?.previousSample);
  const first = Number(historical?.firstKnownAlert) || e.opened;
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    ref.current?.closest('.dialog-body')?.scrollTo(0, 0);
  }, [e.id]);
  function showTask(session: GuardEvent['sessions'][number]) {
    layers.switchPanel(() => {
      onClose();
      panelBack.set({ label: msg('details'), open: () => openIncident(e.id) });
      selectAgentPanel({
        type: 'task',
        agent: 'codex',
        session: {
          id: session.thread || session.id,
          source: 'codex-thread',
          phase: 'idle',
          phaseSince: null,
          timeline: true,
          title: session.title,
          headline: session.title || 'Codex',
          orderAt: e.opened,
          conversation: true,
        },
      });
    });
  }
  return (
    <div ref={ref} className="guard-detail">
      <section className="guard-brief">
        <Summary event={e} account={account} />
        {hidden && e.sessions.length > 0 && <p className="guard-muted">{msg('privacy')}</p>}
        <Answer event={e} field="review" />
        <Answer event={e} field="handoff" />
      </section>
      <section>
        <h3>{msg('tasks')}</h3>
        <div className="guard-times">
          {!!previous && (
            <span>
              {msg('prior')} {date(previous)}
            </span>
          )}
          <span>
            {msg('first')} {date(first)}
          </span>
        </div>
        {!e.sessions.length && <p>{msg('noTasks')}</p>}
        {e.sessions.map((session, i) => (
          <div key={session.id} className="guard-task">
            <div>
              <b>{!hidden && session.title ? session.title : msg('task', { index: i + 1 })}</b>
              <div className="guard-meta">
                {session.kind === 'collab_spawn'
                  ? msg('child')
                  : session.kind === 'compact'
                    ? msg('compact')
                    : session.kind === 'main'
                      ? msg('original')
                      : ''}
                {!hidden && <span> {session.id}</span>}
              </div>
              {!!session.tools?.length && (
                <div className="guard-meta">
                  {msg('tools')} · {session.tools.join(' · ')}
                </div>
              )}
            </div>
            <Button variant="ghost" onClick={() => showTask(session)}>
              {msg('openTask')}
              <Icon icon={ArrowUpRight} size={14} />
            </Button>
          </div>
        ))}
      </section>
      <Timeline entries={e.journal} />
      <Evidence event={e} />
    </div>
  );
}
const allFilters = { account: '', date: '', result: '', status: '' };
type Filters = typeof allFilters;
function Filter({
  name,
  filters,
  options,
  onChange,
}: {
  name: keyof Filters;
  filters: Filters;
  options: [string, string][];
  onChange: (v: string) => void;
}) {
  return (
    <SingleChoice
      label={msg(name)}
      dropdown
      compact
      value={filters[name] || 'all'}
      onChange={(v) => onChange(v === 'all' ? '' : v)}
      options={[
        { value: 'all', label: msg('any' + name[0].toUpperCase() + name.slice(1)) },
        ...options.map(([value, label]) => ({ value, label })),
      ]}
    />
  );
}
function selected(g: GuardGroup, id: string) {
  return g.related.find((r) => r.id === id) ?? g;
}
export default function GuardRecords({
  expanded,
  onToggleWidth,
  onClose,
}: {
  expanded: boolean;
  onToggleWidth: () => void;
  onClose: () => void;
}) {
  const state = guardRecords.use(),
    id = selectedIncident.use(),
    hidden = usePrivacy();
  const [filters, setFilters] = useState<Filters>(allFilters);
  const [busy, setBusy] = useState(false);
  const group = state.groups.find((g) => id && matchesGroup(g, id));
  const event = group && id ? selected(group, id) : undefined;
  const accounts = [...new Set(state.groups.map((e) => e.account))].sort();
  const accountName = (e: GuardEvent) =>
    !e.account
      ? msg('unknown')
      : hidden
        ? msg('accountAlias', { index: accounts.indexOf(e.account) + 1 })
        : e.label || short(e.account);
  const shown = state.groups.filter(
    (g) =>
      (!filters.account || g.account === filters.account) &&
      (!filters.date || date(g.opened, 'day') === filters.date) &&
      (!filters.result || filters.result === g.verdict) &&
      (!filters.status || filters.status === statusOf(g)),
  );
  const unique = (fn: (g: GuardGroup) => string) => [...new Set(state.groups.map(fn))];
  const focus = useRef<string | undefined>(undefined);
  const targets = useRef(new Map<string, HTMLButtonElement>());
  useLayoutEffect(() => {
    if (!id && focus.current) {
      const button = targets.current.get(focus.current);
      button?.focus({ preventScroll: true });
      button?.scrollIntoView({ block: 'nearest' });
      focus.current = undefined;
    }
  }, [id]);
  const back = () => {
    selectedIncident.set(group && event !== group ? group.id : undefined);
  };
  useEffect(() => {
    void refreshRecords();
    const timer = setInterval(() => {
      if (!document.hidden) void refreshRecords();
    }, 6000);
    return () => clearInterval(timer);
  }, []);
  return (
    <Panel
      role="region"
      title={msg('title')}
      expanded={expanded}
      onToggleWidth={onToggleWidth}
      onClose={onClose}
      viewKey={id ?? 'guard-list'}
      returnFocus={'[data-page="records"]'}
      leading={id ? <IconButton icon={ArrowLeft} label={t('back')} onClick={back} /> : undefined}
      onEscapeKeyDown={(ev) => {
        if (id) {
          ev.preventDefault();
          back();
        }
      }}
      actions={
        <IconButton
          icon={RefreshCw}
          label={msg('refresh')}
          busy={busy}
          onClick={async () => {
            setBusy(true);
            await refreshRecords();
            setBusy(false);
          }}
        />
      }
    >
      <div className="guard-records">
        {state.failed && <p role="alert">{msg('failed')}</p>}
        {state.available && !state.online && <p role="status">{msg('offline')}</p>}
        {!state.loaded ? (
          <p role="status">{msg('loading')}</p>
        ) : id ? (
          event && group ? (
            <>
              <Detail key={event.id} event={event} account={accountName(event)} onClose={onClose} />
              {group.related.length > 0 && (
                <section>
                  <h3>{msg('related')}</h3>
                  {(event === group ? group.related : [group]).map((r) => (
                    <button className="guard-linked" key={r.id} onClick={() => selectedIncident.set(r.id)}>
                      <span>
                        {short(r.id)} · {date(r.opened)}
                        <br />
                        {r.corrected ? msg('corrected') : msg(statusOf(r))}
                      </span>
                      <Icon icon={ChevronRight} size={14} />
                    </button>
                  ))}
                </section>
              )}
            </>
          ) : (
            <p role="alert">{msg('missing')}</p>
          )
        ) : (
          <>
            <div className="guard-line">
              <h2>{msg('total', { count: state.groups.length })}</h2>
              {state.online && (
                <span className="guard-online">
                  <Icon icon={ShieldCheck} size={14} />
                  {msg('online')}
                </span>
              )}
            </div>
            {state.groups.length > 0 && (
              <div className="guard-filters">
                <Filter
                  name="account"
                  filters={{
                    ...filters,
                    account: filters.account ? String(accounts.indexOf(filters.account) + 1) : '',
                  }}
                  options={accounts.map((a, i) => [
                    String(i + 1),
                    accountName(state.groups.find((g) => g.account === a)!),
                  ])}
                  onChange={(v) => setFilters({ ...filters, account: v ? accounts[Number(v) - 1] : '' })}
                />
                <Filter
                  name="date"
                  filters={filters}
                  options={unique((e) => date(e.opened, 'day')).map((d) => [d, d])}
                  onChange={(date) => setFilters({ ...filters, date })}
                />
                <Filter
                  name="result"
                  filters={filters}
                  options={unique((e) => e.verdict).map((v) => [v, verdict(v)])}
                  onChange={(result) => setFilters({ ...filters, result })}
                />
                <Filter
                  name="status"
                  filters={filters}
                  options={unique(statusOf).map((s) => [s, msg(s)])}
                  onChange={(status) => setFilters({ ...filters, status })}
                />
              </div>
            )}
            {shown.length === 0 && (
              <div className="guard-empty">
                <Icon icon={ShieldQuestion} size={28} />
                <p>{msg(state.groups.length ? 'none' : 'empty')}</p>
              </div>
            )}
            {Object.values(filters).some(Boolean) && (
              <Button variant="ghost" onClick={() => setFilters(allFilters)}>
                {msg('reset')}
              </Button>
            )}
            <div className="guard-list">
              {shown.map((g) => (
                <button
                  type="button"
                  key={g.id}
                  ref={(node) => {
                    if (node) targets.current.set(g.id, node);
                    else targets.current.delete(g.id);
                  }}
                  className="guard-item"
                  onClick={() => {
                    focus.current = g.id;
                    selectedIncident.set(g.id);
                  }}
                >
                  <span className="guard-content">
                    <Summary event={g} account={accountName(g)} />
                    {g.related.length > 0 && (
                      <span className="guard-meta">
                        {msg('related')} · {g.related.length}
                      </span>
                    )}
                  </span>
                  <Icon icon={ChevronRight} size={16} />
                </button>
              ))}
            </div>
          </>
        )}
      </div>
    </Panel>
  );
}
