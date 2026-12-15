export type OnboardingStep = {
  name: string;
  fixture: string;
  frameTitle: string;
  subjects?: string;
  links?: Record<string, string>;
  title?: string;
  labels?: string[];
  active?: number;
  subtitle?: string;
  done?: boolean;
  back?: string;
  previous?: string;
  next?: string;
  action?: string;
  busy?: boolean;
  body: string;
  locale?: "en" | "zh-CN";
};

export const maskedAddress = "teatnsestonon.ssthssr.oshranr";
export const methods = [
  {
    value: "relay",
    label: "创建我的中继",
    description: "推荐 · 部署到你的 Cloudflare 免费账号",
  },
  { value: "join", label: "粘贴中继链接", description: "粘贴中继邀请链接" },
  {
    value: "own",
    label: "使用自有地址",
    description: "已有域名、隧道或反向代理",
  },
];
const sourceLabels = ["平台 · Claude", "连接 · My relay", "配置", "批准"];
const connectionLabels = ["方式 · 创建我的中继", "配置", "就绪"];
const chooseMethod = {
  "[role=radio]:has(+input[value=join])": "surfaces/setup#stacked-join",
  "[role=radio]:has(+input[value=own])": "surfaces/setup#stacked-own",
};

export const onboardingFrames: OnboardingStep[] = [
  {
    name: "connection-antigravity-revoked",
    frameTitle: "Antigravity 授权已撤销",
    fixture: "p3-connection-antigravity-revoked@light",
    title: "Add connection",
    labels: ["Method · Antigravity", "Configure", "Ready"],
    active: 1,
    back: "Back",
    action: "Continue",
    body: "antigravity-revoked",
    locale: "en",
  },
  {
    name: "welcome",
    frameTitle: "欢迎使用 ARC",
    links: {
      ".grid > button:first-child": "#stacked-local",
      ".grid > button:last-child": "#source-product",
      "footer button": "#stacked-join",
    },
    fixture: "p3-welcome@light",
    body: "welcome",
  },
  {
    name: "source-product",
    frameTitle: "选择控制源",
    subjects: "OnboardingSteps OnboardingFooter",
    links: {
      "[role=radio][aria-label=Claude]": "#source-connection",
      "[role=radio][aria-label=ChatGPT]": "#stacked-secure",
      '[role=radio][aria-label="Claude Code"]:not([aria-disabled=true])': "#source-local",
    },
    fixture: "p3-source-fixed@light",
    title: "添加控制源",
    subtitle: "经由 My relay",
    labels: ["平台", "连接", "配置", "批准"],
    active: 0,
    action: "继续",
    body: "products",
  },
  {
    name: "source-connection",
    frameTitle: "选择连接",
    previous: "source-product",
    next: "source-address",
    links: {
      ".add-connection": "surfaces/layers#nested-dialog",
    },
    fixture: "p3-source-connection@light",
    title: "添加 Claude",
    labels: ["平台 · Claude", "连接", "配置", "批准"],
    active: 1,
    back: "返回",
    action: "继续",
    body: "connection",
  },
  {
    name: "source-empty",
    frameTitle: "暂无可用连接",
    subjects: "OnboardingFooter",
    previous: "source-product",
    links: Object.fromEntries(methods.map(({ value }) => [`.setup-method-${value}`, `#stacked-${value}`])),
    fixture: "p3-source-empty@light",
    title: "添加 Claude",
    labels: ["平台 · Claude", "连接", "配置", "批准"],
    active: 1,
    back: "返回",
    body: "empty",
  },
  {
    name: "source-local",
    frameTitle: "本地配置",
    subjects: "OnboardingSteps OnboardingFooter",
    fixture: "p3-source-local@light",
    title: "添加 Claude Code",
    labels: ["平台 · Claude Code", "连接 · Claude Code", "配置", "批准"],
    active: 2,
    back: "返回",
    action: "正在等待连接…",
    busy: true,
    body: "source-local",
  },
  {
    name: "source-address",
    frameTitle: "复制连接地址",
    subjects: "OnboardingSteps OnboardingFooter",
    previous: "source-connection",
    links: {
      "[data-slot=dialog-body] button[data-slot=button]": "#source-approval",
    },
    fixture: "p3-source-address@light",
    title: "添加 Claude",
    labels: sourceLabels,
    active: 2,
    back: "返回",
    action: "等待 Claude 发起连接",
    busy: true,
    body: "address",
  },
  {
    name: "source-approval",
    frameTitle: "批准连接",
    previous: "source-address",
    next: "source-success",
    fixture: "p3-source-approval@light",
    title: "添加 Claude",
    labels: sourceLabels,
    active: 3,
    back: "拒绝",
    action: "允许连接",
    body: "approval",
  },
  {
    name: "source-success",
    frameTitle: "控制源已连接",
    subjects: "OnboardingSteps OnboardingFooter",
    next: "source-product",
    fixture: "p3-source-success@light",
    title: "添加 Claude",
    labels: sourceLabels,
    active: 3,
    done: true,
    action: "再添加一个",
    body: "success",
  },
  {
    name: "method",
    frameTitle: "添加连接",
    next: "relay-login",
    links: {
      ...chooseMethod,
      '[role=radio]:has(+input[value="Claude Code"])': "#stacked-local",
      '[role=radio]:has(+input[value="OpenAI Secure Tunnel"])': "#stacked-secure",
      "[role=radio]:has(+input[value=Antigravity])": "#connection-antigravity-revoked",
    },
    fixture: "p3-connection-method@light",
    labels: ["方式", "配置", "就绪"],
    active: 0,
    action: "登录 Cloudflare 并部署",
    body: "method",
  },
  {
    name: "stacked-method",
    frameTitle: "新建连接 · 方式",
    next: "stacked-relay",
    links: chooseMethod,
    fixture: "p3-stacked-method@light",
    labels: ["方式", "配置", "就绪"],
    active: 0,
    action: "登录 Cloudflare 并部署",
    body: "method",
  },
  {
    name: "stacked-relay",
    frameTitle: "新建连接 · 部署中继",
    fixture: "p3-stacked-relay@light",
    labels: connectionLabels,
    active: 1,
    back: "取消",
    action: "进行中",
    busy: true,
    body: "relay",
  },
  {
    name: "stacked-local",
    frameTitle: "新建连接 · 本地",
    next: "source-local",
    fixture: "p3-stacked-local@light",
    labels: ["方式 · Claude Code", "配置", "就绪"],
    active: 1,
    back: "返回",
    action: "继续",
    body: "local",
  },
  {
    name: "stacked-join",
    frameTitle: "新建连接 · 加入中继",
    subjects: "OnboardingSteps",
    fixture: "p3-stacked-join@light",
    labels: ["方式 · 粘贴中继链接", "配置", "就绪"],
    active: 1,
    back: "返回",
    action: "继续",
    body: "join",
  },
  {
    name: "stacked-own",
    frameTitle: "新建连接 · 自有地址",
    fixture: "p3-stacked-own@light",
    labels: ["方式 · 使用自有地址", "配置", "就绪"],
    active: 1,
    back: "返回",
    action: "保存并启动",
    body: "own",
  },
  {
    name: "stacked-secure",
    frameTitle: "新建连接 · 安全隧道",
    subjects: "OnboardingSteps",
    fixture: "p3-stacked-secure@light",
    labels: ["方式 · OpenAI Secure Tunnel", "配置", "就绪"],
    active: 1,
    back: "返回",
    action: "保存并启动",
    body: "secure",
  },
  {
    name: "stacked-ready",
    frameTitle: "新建连接 · 就绪",
    subjects: "OnboardingSteps",
    next: "source-address",
    fixture: "p3-stacked-ready@light",
    labels: connectionLabels,
    active: 2,
    done: true,
    action: "用这个连接继续",
    body: "ready",
  },
  {
    name: "ready",
    frameTitle: "连接已添加",
    subjects: "OnboardingFooter",
    next: "source-product",
    fixture: "p3-connection-ready-light",
    labels: connectionLabels,
    active: 2,
    done: true,
    action: "为它添加控制源",
    body: "ready",
  },
  {
    name: "relay-login",
    frameTitle: "登录 Cloudflare",
    subjects: "OnboardingFooter",
    fixture: "p3-connection-login-dark",
    labels: connectionLabels,
    active: 1,
    back: "取消",
    action: "进行中",
    busy: true,
    body: "login",
  },
];

export const onboardingCopy = {
  "title": "添加连接",
  "close": "关闭",
  "continue": "继续",
  "returnPrefix": "完成后回到「添加 ",
  "returnSuffix": "」并自动选中",
  "secureProduct": "ChatGPT",
  "sourceProduct": "Claude"
};
