import { SourceConnectorSummary } from "../modules/connectors";
import { Frame } from "adg";
import { PanelLoading, PanelShell } from "../components/panel";
import { BrandMark } from "../components/brand-mark";
import { IconButton } from "../components/icon-button";

import { SourceTaskGroups } from "../modules/source-activity";
import { sourcePanelCopy } from "../fixtures/source-activity";

export function SourcePanelHeader({ title }: { title: string }) {
  return (
    <header className="flex h-9 shrink-0 items-center gap-4">
      <BrandMark brand="anthropic" size={36} />
      <h2 className="flex-1 text-title font-[650]">{title}</h2>
      <div className="flex gap-[6px]">
        <IconButton icon="maximize-2" label="Expand" />
        <IconButton icon="x" label="Close" />
      </div>
    </header>
  );
}

function SourcePanel({
  form,
}: {
  form: "dispatches" | "history" | "platform" | "loading";
}) {
  const platform = form === "platform";
  return (
    <PanelShell viewportHeight={800} className="gap-[25px] overflow-hidden pt-[13px] px-6 pb-6">
      <SourcePanelHeader title={platform || form === "loading" ? "Anthropic" : "Claude"} />
      <div className="min-h-0 overflow-y-auto">
        {platform ? (
          <SourceConnectorSummary className="" />
        ) : form === "loading" ? (
          <PanelLoading label={sourcePanelCopy.loading} />
        ) : (
          <div>
            <SourceTaskGroups history={form === "history"} />
          </div>
        )}
      </div>
    </PanelShell>
  );
}
export default () => [
  <Frame
    name="dispatches" title="控制源派发" subjects="SourcePanelHeader"
    links={{
      'button[aria-label^="Open task detail:"]': 'surfaces/task-detail#relay-running',
    }}
    fixture="source-panel"
    capture={{ region: "Claude", viewport: "1280x800" }}
  >
    <SourcePanel form="dispatches" />
  </Frame>,
  <Frame
    name="history" title="派发历史"
    links={{
      '[aria-label*="awaiting-approval"]': 'surfaces/task-detail#relay-needs-you',
      '[aria-label*="running dispatch"]': 'surfaces/task-detail#relay-running',
      '[aria-label*="completed dispatch" i]': 'surfaces/task-detail#relay-done',
      '[aria-label*="Failed execution"]': 'surfaces/task-detail#relay-failed',
    }}
    fixture="dispatch-states"
    capture={{ region: "Claude", viewport: "1280x800" }}
    note="The dispatch body scrolls within the 800px viewport."
  >
    <SourcePanel form="history" />
  </Frame>,
  <Frame
    name="platform" title="平台连接" subjects="SourcePanelHeader"
    fixture="source-panel"
    capture={{
      region: "Anthropic",
      viewport: "1280x800",
      clicks: ["Anthropic"],
    }}
  >
    <SourcePanel form="platform" />
  </Frame>,
  <Frame name="loading" title="加载控制源" fixture="source-panel-loading" capture={{ selector: ".layer-panel", viewport: "1280x800" }}>
    <SourcePanel form="loading" />
  </Frame>,
];
