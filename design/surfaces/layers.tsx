import { Frame } from 'adg';
import { HomepageScene, NodePanelHeading } from '../modules/homepage-scene';
import { WorkspaceContent, NodePanelContent } from '../modules/layer-content';
import { GeneralSettingsContent } from '../modules/general-settings';
import { Button } from '../components/button';
import { Dialog, Panel } from '../components/panel';
import { IconButton } from '../components/icon-button';
import { topologyScenes } from '../fixtures/topology';
import { SetupFlow } from '../components/setup-flow';
import { ConnectionOnboarding } from '../modules/connection-onboarding';
import { SourceOnboarding } from '../modules/source-onboarding';
import { onboardingFrames } from '../fixtures/onboarding';
import { aboutLinks } from '../fixtures/updates';

const parentStep = onboardingFrames.find(step => step.name === 'source-connection')!;
const nestedStep = onboardingFrames.find(step => step.name === 'stacked-method')!;
const capture = { page: true as const, origin: '0 0', viewport: '1280x800' };

const deployRelay = { '[data-adg-id="deploy-relay"]': '#deploy-dialog' };
const closeWorkspace = { '[data-adg-id="center-close"]': '#hosting-home' };

function workspaceFrame(name: string, fixture: string, title: string, links?: Record<string, string>) {
  const settings = name === 'workspace-cap';
  const home = name === 'hosting-home';
  const deploy = name === 'deploy-dialog';
  const scene = topologyScenes[settings ? 'workspace-cap' : 'workspace-fit'];
  return <Frame name={name} title={title} entry={home ? 'home' : settings ? undefined : 'connections'}
    subjects={deploy ? undefined : 'NavCapsule'} links={links} width={1280} height={800} fixture={fixture} capture={capture}>
    <div data-adg-id="workspace-stage" className="relative w-[1280px] h-[800px]">
      <div inert={deploy || undefined} aria-hidden={deploy ? 'true' : undefined}>
        <HomepageScene key="homepage" scene={scene} chrome={home} hosting active={home || deploy ? '' : settings ? 'settings' : 'relay-hosting'} />
        {!home && <div className="pointer-events-none absolute inset-0 flex items-center justify-center py-[76px]">
          <Panel key="center" motionId="center" closeLabel="Back to home" size="xl" retainedHeight={settings ? 648 : 200}
            headerHeight={settings ? 50 : undefined} title={settings ? 'Settings' : 'Relay hosting'}
            actions={<IconButton key="expand" icon="maximize-2" label="Expand panel width"/>}>
            {settings ? <GeneralSettingsContent /> : <WorkspaceContent />}
          </Panel>
        </div>}
      </div>
      {deploy && <div className="absolute inset-0 flex items-center justify-center py-5">
        <div data-adg-id="deployment-scrim" className="absolute inset-0 bg-layer-scrim" />
        <div className="relative flex w-full justify-center">
          <Dialog key="deploy" motionId="deployment" title="Deploy new relay"
            footer={<div className="flex justify-end"><Button variant="primary">Deploy new relay</Button></div>}>
            <p className="text-body text-text-secondary">No account? Sign up for free on the login page.</p>
          </Dialog>
        </div>
      </div>}
    </div>
  </Frame>;
}

const slots = [
  {
    name: 'node-panel', title: '节点面板', entry: 'home', fixture: 'agent-panel-short', height: 474,
    subjects: 'HomepageBar HomepageModeSwitch',
    links: {
      'button[aria-label="Settings"]:not([data-adg-id])': 'surfaces/settings#agent-detail',
      '[aria-label="Open Agent"], [aria-label="Expand"]': 'surfaces/agent-panel#overview',
      'button[aria-label^="Open task detail:"]': 'surfaces/task-detail#relay-done',
    },
  },
  {
    name: 'portrait-workspace', title: '竖屏托管面板', entry: 'connections',
    fixture: 'relay-hosting-light', height: 200, links: deployRelay,
  },
] as const;
export default () => [
  workspaceFrame('hosting-home', 'hosting-home', '启用中继托管'),
  workspaceFrame('workspace-fit', 'relay-hosting-light', '中继托管', { ...closeWorkspace, ...deployRelay }),
  workspaceFrame('deploy-dialog', 'hosting-deploy', '部署新中继', {
    '[data-slot=dialog-footer] button': 'surfaces/setup#relay-login',
  }),
  workspaceFrame('workspace-cap', 'settings-about-light', '设置工作区', { ...closeWorkspace, ...aboutLinks }),
  ...slots.map(({ height, ...frame }) => {
    const scene = topologyScenes[frame.name], node = frame.name === 'node-panel';
    return <Frame {...frame} stateOf={node ? undefined : 'workspace-fit'} width={scene.width} height={scene.height}
      capture={{page:true,origin:'0 0',viewport:`${scene.width}x${scene.height}`}}>
      <div className="relative" style={{width:scene.width,height:scene.height}}>
        <HomepageScene scene={scene} chrome={node}/>
        <div data-free className="absolute inset-0 flex items-center justify-center py-[76px]">
          <Panel size={node?'m':'xl'} viewportWidth={scene.width} retainedHeight={height} height={node ? height : undefined} headerHeight={node?46:undefined}
            title={node?<NodePanelHeading/>:'Relay hosting'}
            headerless={node} actions={node?undefined:<IconButton icon="maximize-2" label="Expand"/>}>
            {node?<><NodePanelHeading/><div className="min-h-0 overflow-y-auto"><NodePanelContent/></div></>:<WorkspaceContent/>}
          </Panel>
        </div>
      </div>
    </Frame>;
  }),
  <Frame name="nested-dialog" title="添加控制源时新建连接" entry="setup" links={nestedStep.links}
    width={1280} height={800} fixture="p3-stacked-method"
    capture={{page:true,origin:'0 0',viewport:'1280x800'}}>
    <div className="relative w-[1280px] h-[800px] bg-canvas">
      <div aria-hidden="true"><HomepageScene scene={topologyScenes['nested-dialog']} chrome={false} /></div>
      <div aria-hidden="true" inert className="absolute top-[192px] left-[360px] w-[560px] h-[420px]">
        <SetupFlow step={parentStep}><SourceOnboarding step={parentStep}/></SetupFlow>
      </div>
      <div className="absolute inset-0 bg-layer-scrim flex items-center justify-center py-5">
        <SetupFlow step={nestedStep}>
          <ConnectionOnboarding step={nestedStep}/>
        </SetupFlow>
      </div>
    </div>
  </Frame>,
];
