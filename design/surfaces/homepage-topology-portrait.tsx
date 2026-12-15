import { Frame } from 'adg';
import { HomepageScene } from '../modules/homepage-scene';
import { topologyScenes } from '../fixtures/topology';
const forms = [
  ['portrait', '竖屏拓扑', 'portrait-topology-0'],
  ['sources-folded', '收起控制源', 'portrait-topology-sources-folded'],
  ['agents-folded', '收起 Agent', 'portrait-topology-agents-folded'],
] as const;
const foldedFrames = () => forms.map(([name, title, fixture]) => <Frame name={name} stateOf={name === 'portrait' ? undefined : 'portrait'}
  title={title} subjects={name === 'portrait' ? 'TopologyScene HomepageBar' : 'TopologyScene'} width={640} height={800} fixture={fixture}
  capture={{ page: true, origin: '0 0', viewport: '640x800' }}><HomepageScene scene={topologyScenes[name]} /></Frame>);

export default () => [...foldedFrames(),
  <Frame name="device-branch" title="竖屏设备分支" subjects="TopologyScene" width={800} height={1250} fixture="homepage-modes-portrait-device"
    capture={{page:true,origin:'0 0',viewport:'800x1250'}}><HomepageScene scene={topologyScenes['device-portrait']}/></Frame>,
];
