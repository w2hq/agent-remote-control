import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync, statSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('../', import.meta.url));
const failures = [];

function trackedFiles(subpath = '') {
  const args = ['-C', root, 'ls-files', '-z', '--cached', '--others', '--exclude-standard'];
  if (subpath) args.push('--', subpath);
  return [...new Set(execFileSync('git', args, { encoding: 'utf8' }).split('\0').filter(Boolean))];
}

function stripFences(markdown: string) {
  return markdown.replace(/^```[\s\S]*?^```[ \t]*$/gm, '');
}

function headingSlugs(markdown: string) {
  const slugs = new Set();
  const counts = new Map();
  for (const line of stripFences(markdown).split(/\r?\n/)) {
    const match = /^#{1,6}\s+(.+?)\s*#*$/.exec(line);
    if (!match) continue;
    const base = match[1]
      .replace(/`([^`]+)`/g, '$1')
      .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
      .trim()
      .toLowerCase()
      .replace(/[^\p{L}\p{N}\s-]/gu, '')
      .replace(/\s+/g, '-');
    const seen = counts.get(base) ?? 0;
    counts.set(base, seen + 1);
    slugs.add(seen === 0 ? base : `${base}-${seen}`);
  }
  return slugs;
}

const slugCache = new Map();
function getSlugs(absPath: string) {
  let cached = slugCache.get(absPath);
  if (!cached) {
    cached = headingSlugs(readFileSync(absPath, 'utf8'));
    slugCache.set(absPath, cached);
  }
  return cached;
}

const deps = execFileSync('go', ['list', '-deps', './cmd/arc'], {
  cwd: root,
  env: { ...process.env, CGO_ENABLED: '0' },
  encoding: 'utf8',
}).split(/\r?\n/);
for (const dep of deps) {
  if (dep.includes('github.com/egoist/mygo')) {
    failures.push(`cmd/arc must not import MyGo (${dep}).`);
  }
}

const allFiles = trackedFiles().filter((rel) => existsSync(path.join(root, rel)));
const testFilePattern = /(?:_test\.go$|(?:^|\/)(?:tests|__tests__)\/|\.(?:test|spec)\.[cm]?[jt]sx?$)/;
for (const file of allFiles) {
  if (testFilePattern.test(file)) {
    failures.push(`${file}: persistent test files are forbidden without explicit user authorization.`);
  }
}

const englishOnlyPattern =
  /^(?:AGENTS\.md|skills\/.*\.md|docs\/reference\/.*\.md|design\/.*\.md|plugins\/antigravity\/.*\.md)$/;
for (const file of allFiles) {
  if (!englishOnlyPattern.test(file)) continue;
  const text = readFileSync(path.join(root, file), 'utf8');
  if (/[\u3040-\u30ff\u3400-\u4dbf\u4e00-\u9fff\uac00-\ud7af]/.test(text)) {
    failures.push(`${file}: English-only file must not contain CJK characters.`);
  }
}

const pluginManifest = 'plugins/antigravity/agent-remote-control/plugin.json';
const pluginPath = path.join(root, pluginManifest);
try {
  const plugin = JSON.parse(readFileSync(pluginPath, 'utf8'));
  const required = {
    name: 'agent-remote-control',
    displayName: 'Agent Remote Control',
    logo: 'assets/logo.svg',
    version: '0.0.0',
  };
  for (const [key, expected] of Object.entries(required)) {
    if (plugin[key] !== expected) failures.push(`${pluginManifest}: expected ${key} to be ${expected}.`);
  }
  if (typeof plugin.description !== 'string' || !plugin.description.trim()) {
    failures.push(`${pluginManifest}: description is required.`);
  }
  if (!statSync(path.join(path.dirname(pluginPath), required.logo), { throwIfNoEntry: false })?.isFile()) {
    failures.push(`${pluginManifest}: missing ${required.logo}.`);
  }
  const prompts = Array.isArray(plugin.suggestedPrompts) ? plugin.suggestedPrompts : [];
  if (
    prompts.length !== 3 ||
    new Set(prompts).size !== 3 ||
    prompts.slice(0, 2).some((prompt: string) => typeof prompt !== 'string' || !/^\/arc\s+\S/.test(prompt)) ||
    typeof prompts[2] !== 'string' ||
    !/^\/swarm-arc\s+\S/.test(prompts[2])
  ) {
    failures.push(`${pluginManifest}: suggestedPrompts must contain two /arc prompts and one /swarm-arc prompt.`);
  }
} catch (error) {
  failures.push(`${pluginManifest}: ${error instanceof Error ? error.message : String(error)}`);
}
for (const [name, limit] of [
  ['rules/AGENTS.md', 1500],
  ['skills/arc/SKILL.md', 3500],
  ['skills/swarm-arc/SKILL.md', 3500],
] as const) {
  const asset = path.join(path.dirname(pluginPath), name);
  const size = statSync(asset, { throwIfNoEntry: false })?.size;
  if (!size || size > limit) failures.push(`${asset}: expected 1 to ${limit} bytes.`);
}
const swarmSkill = path.join(path.dirname(pluginPath), 'skills/swarm-arc/SKILL.md');
if (existsSync(swarmSkill)) {
  const swarmFrontmatter = readFileSync(swarmSkill, 'utf8').match(/^---\r?\n([\s\S]*?)\r?\n---/)?.[1] ?? '';
  if (!/^name:\s*swarm-arc$/m.test(swarmFrontmatter) || !/^disable-model-invocation:\s*true$/m.test(swarmFrontmatter)) {
    failures.push(`${swarmSkill}: frontmatter must declare name: swarm-arc and disable-model-invocation: true.`);
  }
}
const hooksPath = path.join(path.dirname(pluginPath), 'hooks.json');
try {
  const hooks = JSON.parse(readFileSync(hooksPath, 'utf8'));
  const hasReceiptHook = hooks['arc-local-receipts']?.PreToolUse?.some(
    (entry: { hooks?: { type?: string; command?: string }[] }) =>
      entry.hooks?.some((hook) => hook.type === 'command' && hook.command === 'arc cli local-hook antigravity'),
  );
  const hasSwarmPreInvocation = hooks['swarm-arc-guard']?.PreInvocation?.some(
    (hook: { type?: string; command?: string }) =>
      hook.type === 'command' && hook.command === 'arc cli local-hook antigravity-swarm',
  );
  const hasSwarmPreToolUse = hooks['swarm-arc-guard']?.PreToolUse?.some(
    (entry: { matcher?: string; hooks?: { type?: string; command?: string }[] }) =>
      entry.matcher === '.*swarm.*' &&
      entry.hooks?.some((hook) => hook.type === 'command' && hook.command === 'arc cli local-hook antigravity-swarm'),
  );
  if (!hasReceiptHook || !hasSwarmPreInvocation || !hasSwarmPreToolUse) {
    failures.push(`${hooksPath}: must register arc-local-receipts and swarm-arc-guard hooks.`);
  }
} catch (error) {
  failures.push(`${hooksPath}: ${error instanceof Error ? error.message : String(error)}`);
}

const cliSource = readFileSync(path.join(root, 'internal/core/cli.go'), 'utf8');
const commandList = cliSource.match(/var cliCommands = \[\]string\{([\s\S]*?)^\}/m)?.[1] ?? '';
const commands = [...commandList.matchAll(/"([^"]+)"/g)].map(([, command]) => command.split(' '));
for (const file of allFiles.filter((file) => /^(?:skills|plugins\/antigravity)\/.*\.md$/.test(file))) {
  const content = readFileSync(path.join(root, file), 'utf8');
  for (const [, command, subcommand] of content.matchAll(/\barc cli ([a-z][a-z0-9-]*)(?: ([a-z][a-z0-9-]*))?/g)) {
    const matches = commands.filter((parts) => parts[0] === command);
    if (
      !matches.length ||
      (subcommand && !matches.some(([, slot]) => !slot || /^[<[-]/.test(slot) || slot === subcommand))
    ) {
      failures.push(`${file}: unknown ARC CLI command ${command}${subcommand ? ` ${subcommand}` : ''}.`);
    }
  }
}

const mdFiles = allFiles.filter((file) => file.endsWith('.md'));
const linkPattern = /(?<!!)\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)/g;
for (const rel of mdFiles) {
  const abs = path.join(root, rel);
  const clean = stripFences(readFileSync(abs, 'utf8'));
  for (const match of clean.matchAll(linkPattern)) {
    const target = match[1];
    if (/^(?:https?:|mailto:)/i.test(target)) continue;
    const [filePart, anchorPart] = target.split('#', 2);
    const resolved = filePart ? path.resolve(path.dirname(abs), filePart) : abs;
    if (!existsSync(resolved)) {
      failures.push(`${rel}: broken relative link -> ${target}`);
    } else if (anchorPart && resolved.endsWith('.md') && statSync(resolved).isFile()) {
      if (!getSlugs(resolved).has(decodeURIComponent(anchorPart).toLowerCase())) {
        failures.push(`${rel}: broken heading anchor #${anchorPart} in ${filePart || rel}`);
      }
    }
  }
}

const zhDocs = mdFiles
  .filter((file) => file.startsWith('docs/zh-CN/'))
  .map((file) => file.slice('docs/zh-CN/'.length))
  .sort();
if (zhDocs.length) {
  const enDocs = mdFiles
    .filter(
      (file) => file.startsWith('docs/') && !file.startsWith('docs/zh-CN/') && !file.startsWith('docs/reference/'),
    )
    .map((file) => file.slice('docs/'.length))
    .sort();
  const zhSet = new Set(zhDocs);
  const enSet = new Set(enDocs);
  for (const doc of enDocs) if (!zhSet.has(doc)) failures.push(`docs/${doc}: missing Chinese pair docs/zh-CN/${doc}`);
  for (const doc of zhDocs)
    if (!enSet.has(doc)) failures.push(`docs/zh-CN/${doc}: missing English primary docs/${doc}`);
}

const toolsRefPath = path.join(root, 'docs/reference/tools.md');
if (existsSync(toolsRefPath)) {
  const bytes = statSync(toolsRefPath).size;
  if (bytes > 12000) {
    failures.push(
      `docs/reference/tools.md exceeds its 12,000-byte index budget (${bytes} B); keep live schemas in shared/core/catalog.json and guide.`,
    );
  }
}

if (failures.length) {
  console.error(failures.join('\n'));
  process.exitCode = 1;
} else {
  console.log(
    `Repo docs & boundaries passed: ${mdFiles.length} markdown files, no MyGo in cmd/arc, English-only contracts, and zero test files.`,
  );
}
