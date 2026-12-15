import { Frame } from "adg";
import { McpHub } from "../modules/mcp-service";

export default () =>
  [
    { name: "ready", title: "MCP 服务" },
    {
      name: "failed",
      title: "服务连接失败",
      links: { '[aria-label="刷新"], [aria-label="重新连接 docs"]': "#ready" },
    },
    { name: "empty", title: "导入服务" },
  ].map(({ name, title, links }) => (
    <Frame
      key={name}
      name={name}
      stateOf={name === "ready" ? undefined : "ready"}
      title={title}
      links={links}
      fixture={`mcp-hub-${name}-dark`}
      capture={{
        selector: ".layer-panel",
        viewport: "1280x1200",
        ...(name === "ready" ? { clicks: ["3 个工具"] } : {}),
      }}
      note="XL center slot with content-fit height, capped at the bottom margin; the header stays fixed and the body scrolls."
    >
      <McpHub form={name} workspace />
    </Frame>
  ));
