import { Frame, Icon } from "adg";
import { PanelLoading, PanelShell } from "../components/panel";
import { AgentIcon } from "../modules/homepage-scene";
import { IconButton } from "../components/icon-button";
import { QuotaCards } from "../components/quota";
import { TaskCard } from "../components/task-card";
import { origins } from "../fixtures/tasks";
import { Tile } from "../components/tile";
import { AgentTaskHistory, AgentSectionHeading } from "../modules/agent-activity";
import {
  active,
  agentHistory,
  agentHistoryLoading,
  agentTaskMeta,
  shortAgentHistory,
} from "../fixtures/agent-activity";
import { taskDispatch } from "../fixtures/task-presentation";
import { agentQuotas as quotas } from "../fixtures/quota";
const historyStates = [
  { name: "empty", title: "暂无任务" },
  { name: "short", title: "最近任务" },
  { name: "loading", title: "加载任务" },
] as const;

function AgentPanel({ portrait = false, desktop = false }: { portrait?: boolean; desktop?: boolean }) {
  const histories = desktop
    ? (["empty"] as const)
    : portrait
      ? (["short"] as const)
      : (["long", ...historyStates.map((item) => item.name)] as const);
  const local = histories.length > 1;
  const actions = desktop ? ["settings", "maximize-2"] : ["refresh-cw", "settings", "maximize-2"];
  return (
    <PanelShell
      viewportHeight={800}
      viewportWidth={portrait ? 640 : 1280}
      className="gap-[25px] overflow-hidden pt-[13px] px-6 pb-6"
    >
      <header className="flex shrink-0 items-center gap-3">
        <AgentIcon
          brand={desktop ? "antigravity" : "codex"}
          size={44}
          readings={(desktop ? [] : quotas).map((q, i) => ({
            id: String(i),
            label: q.label,
            value: q.value,
            color: `var(--${q.tone})`,
            elapsed: q.elapsed,
          }))}
        />
        <div className="flex flex-1 flex-col gap-1">
          <h2 className="text-title leading-6 font-[650] flex items-center gap-2">
            {desktop ? "Antigravity" : "Codex"}
            <Icon name="arrow-up-right" size={16} />
          </h2>
          <p className="text-meta leading-4 text-text-secondary">
            {desktop
              ? "Desktop · 0 tasks in progress"
              : histories.map((history) => (
                  <span
                    key={history}
                    data-adg-state={local ? "history=" + history : undefined}
                    hidden={local && history !== "long"}
                  >
                    {`fixture · ${history === "long" ? active.length : 0} 个任务进行中`}
                  </span>
                ))}
          </p>
        </div>
        <div className="flex items-center gap-1">
          {actions.map((icon) =>
            icon === "refresh-cw" && local ? (
              <span key={icon} className="contents">
                {histories.map((history) => (
                  <span
                    key={history}
                    className="contents"
                    data-adg-state={"history=" + history}
                    hidden={history !== "long"}
                  >
                    <IconButton icon={icon} label={icon} />
                  </span>
                ))}
              </span>
            ) : (
              <IconButton icon={icon} label={icon} />
            ),
          )}
        </div>
      </header>
      <div className="min-h-0 overflow-y-auto">
        {desktop ? (
          <p className="text-meta text-text-tertiary">No quota source is available for this Agent.</p>
        ) : (
          <div>
            <QuotaCards windows={quotas} />
          </div>
        )}
        {histories.map((history) => (
          <div
            key={history}
            className="contents"
            data-adg-state={local ? "history=" + history : undefined}
            hidden={local && history !== "long"}
          >
            {history === "empty" ? (
              <div className="mt-12 flex flex-col items-center gap-[10px] text-text-tertiary">
                <Tile icon="messages-square" tone="neutral" />
                <p className="text-small leading-4">
                  {desktop ? "No unarchived conversations." : "暂无未归档对话。"}
                </p>
              </div>
            ) : history === "loading" ? (
              <div className="mt-4">
                <PanelLoading label={agentHistoryLoading} />
              </div>
            ) : (
              <div className="mt-6 flex flex-col gap-7">
                {history === "long" &&
                  active.map(({ heading, ...task }) => (
                    <section className="flex flex-col gap-2">
                      <AgentSectionHeading label={heading} attention={task.tone === "warning"} />
                      <TaskCard
                        form="detail"
                        task={{
                          id: task.title,
                          node: "codex",
                          title: task.title,
                          group: task.tone === "warning" ? "needs-me" : "running",
                          state: task.phase,
                          detail: task.headline,
                          icon: task.icon,
                          origin: origins.local,
                          project: { name: agentTaskMeta.project },
                          dispatch: taskDispatch,
                          turns: 2,
                          elapsed: "duration" in task ? task.duration : undefined,
                          activity: task.tone === "warning" ? undefined : task.headline,
                        }}
                      />
                    </section>
                  ))}
                <AgentTaskHistory groups={history === "short" ? shortAgentHistory : agentHistory} />
              </div>
            )}
          </div>
        ))}
      </div>
    </PanelShell>
  );
}
const agentLinks = { "[aria-label=settings]": "surfaces/settings#agent-detail" };
const historyLinks = {
  ...agentLinks,
  '[aria-label^="Open task detail: Review"]': "surfaces/task-detail#relay-done",
};

export default () => [
  <Frame
    name="antigravity-desktop"
    title="Antigravity Desktop"
    subjects="AgentIcon"
    links={agentLinks}
    fixture="antigravity-platform"
    capture={{ region: "Antigravity", viewport: "1280x800" }}
  >
    <AgentPanel desktop />
  </Frame>,
  <Frame
    name="overview"
    title="Codex 概览"
    subjects="AgentIcon AgentTaskHistory"
    links={{
      ...historyLinks,
      '[aria-label^="Open task detail: Confirm"]': "surfaces/task-detail#relay-needs-you",
      '[aria-label^="Open task detail: Verify"]': "surfaces/task-detail#relay-running",
      '[data-adg-state="history=long"] [aria-label=refresh-cw]': "#loading",
      '[data-adg-state="history=loading"] [aria-label=refresh-cw]': "#overview",
    }}
    samples={historyStates.map((item) => ({
      ...item,
      state: "history=" + item.name,
      fixture: "agent-panel-" + item.name,
    }))}
    fixture="agent-panel"
    capture={{ region: "Codex", viewport: "1280x800" }}
    note="The header stays visible while the body scrolls within the 800px viewport."
  >
    <AgentPanel />
  </Frame>,
  <Frame
    name="centered-portrait"
    stateOf="overview"
    title="竖屏面板"
    links={historyLinks}
    fixture="agent-panel-short"
    capture={{ region: "Codex", viewport: "640x800" }}
  >
    <AgentPanel portrait />
  </Frame>,
];
