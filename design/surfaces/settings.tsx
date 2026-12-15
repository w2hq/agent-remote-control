import { Frame, type FrameProps } from "adg";
import { aboutLinks } from "../fixtures/updates";
import { Agents, AgentDetail } from "../modules/agent-settings";
import { Display } from "../modules/display-settings";
import { Experimental } from "../modules/experimental";
import { GeneralSettings } from "../modules/general-settings";

const frames: (FrameProps & { view: typeof GeneralSettings })[] = [
  {
    name: "about",
    title: "通用设置",
    entry: "settings",
    links: { ...aboutLinks, "[aria-label=Expand]": "surfaces/layers#workspace-cap" },
    fixture: "settings-about-light",
    capture: { selector: ".layer-panel", viewport: "1280x800" },
    note: "The body scrolls at the viewport cap while the header remains fixed.",
    view: GeneralSettings,
  },
  {
    name: "agents",
    title: "Agent 管理",
    links: {
      '[aria-label="Subscription quotas"]': "surfaces/quota-overview#overview",
      '[aria-label="Agent settings"]': "#display",
      "[aria-label=Codex]": "#agent-detail",
      '[aria-label="Claude Code"]': "surfaces/agent-platform#accounts",
      "[aria-label=Antigravity]": "surfaces/agent-panel#antigravity-desktop",
    },
    fixture: "agent-settings-dispatch-defaults",
    capture: {
      selector: ".layer-panel",
      viewport: "1280x800",
      clicks: ["Manage Agents"],
    },
    view: Agents,
  },
  {
    name: "agent-detail",
    title: "Codex 配置",
    links: { '[aria-label="Model and effort"]': "modules/model-configuration#menu" },
    fixture: "agent-settings-dispatch-defaults",
    capture: {
      selector: ".layer-dialog:has(.agent-summary)",
      viewport: "1280x800",
      clicks: ["Manage Agents", "Codex"],
    },
    view: AgentDetail,
  },
  {
    name: "display",
    title: "额度显示设置",
    fixture: "agent-settings-display-light",
    capture: {
      selector: ".layer-dialog:has(.display-settings)",
      viewport: "1280x1080",
      clicks: ["Manage Agents", "Agent settings"],
    },
    note: "The body scrolls at the viewport cap while the header remains fixed.",
    view: Display,
  },
  {
    name: "experimental",
    title: "实验性功能",
    entry: "settings",
    links: {
      "[aria-label=Back]": "back",
      '[aria-label="Device link"]': "modules/experimental#device-experiment-on",
      '[aria-label="MCP hub"]': "surfaces/mcp-hub#ready",
      '[aria-label="Relay hosting"]': "surfaces/layers#hosting-home",
    },
    fixture: "experimental-settings",
    capture: { selector: ".layer-panel", viewport: "1280x800" },
    view: Experimental,
  },
];
export default () =>
  frames.map(({ view: View, ...frame }) => {
    const workspace = ["about", "agents", "experimental"].includes(frame.name);
    return <Frame {...frame} width={workspace ? 992 : 592}>
      <View {...(workspace ? { workspace: true } : {})} />
    </Frame>;
  });
