import { platformChoices } from "../fixtures/choices";
import { frames } from "../fixtures/connectors";
import { ConnectorContent } from "../modules/connectors";
import { Frame } from "adg";
import { Panel } from "../components/panel";

import { IconButton } from "../components/icon-button";

const [connected, empty] = frames;

export default () => (
  <Frame
    name={connected.name}
    title={connected.frameTitle}
    links={{
      "header button[data-slot=button]": "surfaces/setup#source-product",
      ...Object.fromEntries(
        frames.map((frame) => [
          `[role=tab]:nth-child(${platformChoices.findIndex(([id]) => id === frame.platform) + 1})`,
          `#${frame.name}`,
        ]),
      ),
    }}
    fixture="accounts"
    capture={{ selector: ".layer-panel", viewport: "1280x800" }}
    samples={[
      {
        name: empty.name,
        title: empty.frameTitle,
        state: "platform=" + empty.platform,
        fixture: "accounts",
        capture: { selector: ".layer-panel", viewport: "1280x800", clicks: ["Google"] },
      },
    ]}
    width={992}
  >
    <Panel viewportHeight={800} title="Platforms" actions={<IconButton icon="maximize-2" label="Expand" />}>
      {frames.map((frame) => (
        <div
          key={frame.name}
          className="contents"
          data-adg-state={"platform=" + frame.platform}
          hidden={frame !== connected}
        >
          <ConnectorContent frame={frame} />
        </div>
      ))}
    </Panel>
  </Frame>
);
