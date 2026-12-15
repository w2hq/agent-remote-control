import { Frame } from 'adg';
import { HomepageScene } from '../modules/homepage-scene';
import { topologyScenes } from '../fixtures/topology';

export default () => [
  <Frame name="idle" stateOf="working" title="空闲拓扑" subjects="TopologyScene HomepageBar HomepageModeSwitch NavCapsule" width={1280} height={800} fixture="portrait-topology-0"
    capture={{ page: true, origin: '0 0', viewport: '1280x800' }}><HomepageScene scene={topologyScenes.idle} /></Frame>,
  <Frame name="working" title="任务运行中" subjects="TopologyScene" width={1280} height={800} fixture="topology-accounts"
    capture={{ page: true, origin: '0 0', viewport: '1280x800' }}><HomepageScene scene={topologyScenes.working} /></Frame>,
  <Frame name="device-branch" title="设备分支" subjects="TopologyScene" width={1280} height={800} fixture="homepage-modes-portrait-device"
    capture={{page:true,origin:'0 0',viewport:'1280x800'}}><HomepageScene scene={topologyScenes['device-landscape']}/></Frame>,
];
