import test from 'node:test';
import assert from 'node:assert/strict';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import ts from 'typescript';
import { readFileSync, existsSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, resolve } from 'node:path';
const nativeRequire = createRequire(import.meta.url);
const root = resolve(dirname(new URL(import.meta.url).pathname), '../src/components/assistant');
// Same transpile + server-render setup as studio-components, with a small hook
// driver to exercise stateful event handlers without adding DOM dependencies.
function driver(name, options = {}) {
  const state = []; let cursor = 0;
  const effects = []; const dependencies = [];
  const cache = new Map();
  const hooks = { ...React, useState(initial) { const index = cursor++; if (!(index in state)) state[index] = typeof initial === 'function' ? initial() : initial; return [state[index], value => { state[index] = typeof value === 'function' ? value(state[index]) : value; }]; }, useEffect(effect, deps) { const index = cursor++; if (options.effects && (!dependencies[index] || deps.some((value, i) => value !== dependencies[index][i]))) { dependencies[index] = deps; effects.push(effect); } }, useCallback(callback) { cursor++; return callback; }, useMemo(factory) { cursor++; return factory(); }, useRef(value) { const index = cursor++; if (!(index in state)) state[index] = { current: value }; return state[index]; } };
  function load(path) {
    if (cache.has(path)) return cache.get(path);
    let source = readFileSync(path, 'utf8').replaceAll('import.meta.env', '({})');
    const output = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX, target: ts.ScriptTarget.ES2022 } }).outputText;
    const exports = {}; cache.set(path, exports);
    const require = spec => {
      if (spec.endsWith('/auth')) return { hasOrganization: user => Boolean(user?.organization_id && user.organization_id !== '00000000-0000-0000-0000-000000000000'), useAuth: () => ({ user: options.user === null ? null : options.user ?? { id: 'user-1', organization_id: 'org-1', role: 'merchant_admin' } }) };
      if (spec === './ZidiProvider' && options.zidi) return { useZidi: () => options.zidi };
      if (spec === './api' && options.api) return { assistantApi: options.api };
      if (spec === 'react-router-dom') return { ...nativeRequire(spec), useLocation: () => ({ pathname: options.page ?? '/inventory' }), useNavigate: () => () => {}, Link: ({ to, children, ...props }) => React.createElement('a', { href: to, ...props }, children) };
      if (spec === 'react') return (path.startsWith(root) || path.includes('/components/onboarding/')) ? hooks : React;
      if (spec.endsWith('.css')) return {};
      if (!spec.startsWith('.')) return nativeRequire(spec);
      const base = resolve(dirname(path), spec);
      const target = [base, base + '.tsx', base + '.ts'].find(file => existsSync(file));
      const module = load(target);
      if (spec === '../ui') return { ...module, Modal: ({ open, footer }) => open ? React.createElement('div', null, footer) : null };
      return module;
    };
    new Function('require', 'exports', output)(require, exports);
    return exports;
  }
  const module = load([resolve(root, name + '.tsx'), resolve(root, name + '.ts')].find(existsSync));
  return { module, async flush() { for (const effect of effects.splice(0)) effect(); await new Promise(resolve => setImmediate(resolve)); }, render(component, props) { cursor = 0; const tree = component(props); return tree?.type?.name === "OrganizationZidiLauncher" ? tree.type(tree.props) : tree; } };
}
function nodes(tree, predicate) {
  if (!tree || typeof tree !== 'object') return [];
  if (Array.isArray(tree)) return tree.flatMap(child => nodes(child, predicate));
  return [...(predicate(tree) ? [tree] : []), ...nodes(tree.props?.children, predicate)];
}
const chatProps = { surface: 'app', page: '/inventory', intro: 'Hello', suggestedPrompts: [] };
const capabilities = { role: 'merchant_admin', tools: [{ name: 'inventory_adjust', mode: 'write' }, { name: 'inventory_query', mode: 'read' }] };
function fakeApi(overrides = {}) {
  return { capabilities: async () => capabilities, createSession: async () => ({ id: 'app-session' }), messages: async () => [], ...overrides };
}
async function withBrowser(run) {
  const saved = Object.fromEntries(['window', 'document', 'sessionStorage', 'localStorage'].map(key => [key, globalThis[key]]));
  const values = new Map(); const listeners = new Map();
  const storage = { getItem: key => values.get(key) ?? null, setItem: (key, value) => values.set(key, value), removeItem: key => values.delete(key) };
  globalThis.window = { matchMedia: query => ({ matches: query.includes('reduced-motion'), addEventListener() {}, removeEventListener() {} }), addEventListener: (name, fn) => listeners.set(name, fn), removeEventListener() {}, setTimeout: () => 0, clearTimeout() {}, setInterval, clearInterval, localStorage: storage };
  globalThis.document = { activeElement: null, querySelector: () => null };
  globalThis.sessionStorage = storage; globalThis.localStorage = storage;
  try { await run({ values, listeners }); } finally { Object.assign(globalThis, saved); }
}
test('app chat keeps one session across route changes and sends current page', async () => {
  await withBrowser(async ({ values }) => {
    const sent = []; let creates = 0;
    const api = fakeApi({ createSession: async () => { creates++; return { id: 'app-session' }; }, send: async (...args) => { sent.push(args); return { messages: [{ id: 'reply', role: 'assistant', content: 'Found it', attachments: [] }] }; } });
    const d = driver('ZidiChat', { effects: true, api });
    d.render(d.module.ZidiChat, chatProps); await d.flush();
    let tree = d.render(d.module.ZidiChat, { ...chatProps, page: '/orders' }); await d.flush();
    tree = d.render(d.module.ZidiChat, { ...chatProps, page: '/orders' });
    nodes(tree, node => node.props?.placeholder?.includes('Ask Zidi'))[0].props.onChange({ target: { value: 'Find my order' } });
    tree = d.render(d.module.ZidiChat, { ...chatProps, page: '/orders' });
    nodes(tree, node => node.type === 'form')[0].props.onSubmit({ preventDefault() {} });
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(creates, 1); assert.equal(values.size, 1); assert.equal(sent[0][0], 'app-session'); assert.equal(sent[0][3], '/orders');
  });
});
test('assistant text renders safe markdown and route actions as links', () => {
  const d = driver('ZidiChat');
  const html = renderToStaticMarkup(React.createElement(d.module.ChatMessage, { message: { id: 'reply', role: 'assistant', content: '**Stock** is ready.\n\n- Check `Lekki`\n- <script>alert(1)</script>', attachments: [], actions: [{ label: 'View inventory', href: '/inventory' }] } }));
  assert.match(html, /<strong>Stock<\/strong>/); assert.match(html, /<ul>/); assert.match(html, /<code>Lekki<\/code>/); assert.doesNotMatch(html, /<script>/); assert.match(html, /href="\/inventory"/); assert.match(html, /View inventory/);
});
test('assistant API includes route in wrapped message request', async () => {
  await withBrowser(async () => {
    const previousFetch = globalThis.fetch; let request;
    globalThis.fetch = async (url, options) => { request = { url, body: JSON.parse(options.body) }; return { ok: true, json: async () => ({ data: { messages: [] } }) }; };
    try {
      const d = driver('api');
      assert.deepEqual(await d.module.assistantApi.send('session/id', 'Hello', undefined, '/catalogue'), { messages: [] });
      assert.match(request.url, /sessions\/session%2Fid\/messages$/);
      assert.deepEqual(request.body, { text: 'Hello', page: '/catalogue' });
    } finally { globalThis.fetch = previousFetch; }
  });
});
test('route prompts require matching tool access and role', () => {
  const { module: { suggestedPromptsFor } } = driver('context');
  const caps = { role: 'merchant_admin', tools: [
    { name: 'inventory_read', mode: 'read' }, { name: 'inventory_adjust', mode: 'write' }, { name: 'orders_search', mode: 'read' },
    { name: 'catalogue_import', mode: 'write' }, { name: 'product_update', mode: 'write' }, { name: 'store_hours_update', mode: 'write' }, { name: 'sales_report', mode: 'read' },
  ] };
  assert.deepEqual(suggestedPromptsFor('/inventory', caps), ["What's running low?", 'Set Jollof Rice stock at Lekki to 40', 'How do I connect WhatsApp?']);
  assert.ok(suggestedPromptsFor('/orders/order-1', caps).includes('Show unpaid orders'));
  assert.ok(suggestedPromptsFor('/', caps).includes('How were sales this week?'));
  assert.ok(suggestedPromptsFor('/catalogue', caps).includes('Import my menu'));
  assert.ok(suggestedPromptsFor('/catalogue', caps).includes('Change the price of Chapman to ₦2,500'));
  assert.ok(suggestedPromptsFor('/stores', caps).includes('Open Lekki 8am–10pm on Saturdays'));
  const viewer = { ...caps, role: 'viewer', tools: caps.tools.filter(tool => tool.mode === 'read') };
  assert.deepEqual(suggestedPromptsFor('/inventory', viewer), ["What's running low?", 'How do I connect WhatsApp?']);
  assert.deepEqual(suggestedPromptsFor('/catalogue', viewer), ['How do I connect WhatsApp?']);
  assert.deepEqual(suggestedPromptsFor('/orders', { role: 'store_staff', tools: [] }), ['How do I connect WhatsApp?']);
  assert.deepEqual(suggestedPromptsFor('/catalogue', { ...caps, role: 'store_manager' }), ['Change the price of Chapman to ₦2,500', 'How do I connect WhatsApp?']);
});
test('role chips describe capability scope', () => {
  const { module: { roleChipText } } = driver('context');
  assert.equal(roleChipText({ role: 'merchant_admin', tools: [] }), 'Owner · full access');
  assert.equal(roleChipText({ role: 'store_manager', tools: [{ mode: 'write' }] }), 'Store manager · your stores');
  assert.equal(roleChipText({ role: 'viewer', tools: [{ mode: 'read' }] }), 'Viewer · read only');
});
const proposalBase = { id: 'draft-3', status: 'pending', summary: 'Please review these changes', permission: 'inventory.adjust', result: null, expires_at: '2099-01-01', created_at: '' };
const reviews = [
  { component: 'InventoryAdjustReview', proposal: { ...proposalBase, kind: 'inventory_adjust', payload: { adjustments: [{ store_id: 'store-1', store_name: 'Lekki', variant_id: 'variant-1', product_name: 'Jollof Rice', variant_name: 'Regular', current_on_hand: 10, new_on_hand: 40, reason: 'Stock count' }] } }, edit(tree) { nodes(tree, node => node.props?.['aria-label']?.startsWith('New stock'))[0].props.onChange({ target: { value: '45' } }); nodes(tree, node => node.props?.['aria-label']?.startsWith('Reason for'))[0].props.onChange({ target: { value: 'Recounted today' } }); }, check(payload) { assert.equal(payload.adjustments[0].new_on_hand, 45); assert.equal(payload.adjustments[0].reason, 'Recounted today'); } },
  { component: 'ProductUpdateReview', proposal: { ...proposalBase, kind: 'product_update', payload: { changes: [{ product_id: 'product-1', product_name: 'Chapman', field: 'price_minor', from: 200000, to: 250000 }] } }, edit(tree) { nodes(tree, node => node.props?.type === 'number')[0].props.onChange({ target: { value: '2800.50' } }); }, check(payload) { assert.equal(payload.changes[0].to, 280050); } },
  { component: 'StoreHoursReview', proposal: { ...proposalBase, kind: 'store_hours_update', payload: { store_id: 'store-1', store_name: 'Lekki', hours: [{ day_of_week: 6, opens_at: '08:00', closes_at: '22:00', closed: false }] } }, edit(tree) { nodes(tree, node => node.props?.type === 'checkbox')[0].props.onChange({ target: { checked: false } }); nodes(tree, node => node.props?.type === 'time')[0].props.onChange({ target: { value: '10:00' } }); }, check(payload) { assert.equal(payload.hours.length, 7); assert.equal(payload.hours[0].closed, false); assert.equal(payload.hours[0].opens_at, '10:00'); assert.equal(payload.hours[6].closes_at, '22:00'); } },
];
for (const review of reviews) {
  test(`${review.component} confirms and sends edited proposal payload`, async () => {
    let request; let applied = 0;
    const api = { applyProposal: async (id, payload) => { request = { id, payload }; return { proposal: { ...review.proposal, status: 'applied' }, result: { changed: true } }; } };
    const d = driver('ProposalReview', { api }); const component = d.module[review.component]; const props = { proposal: review.proposal, onApplied: () => applied++ };
    let tree = d.render(component, props); review.edit(tree);
    tree = d.render(component, props);
    assert.match(renderToStaticMarkup(tree), /Nothing changes until you confirm/);
    nodes(tree, node => node.props?.children === 'Apply changes')[0].props.onClick();
    assert.equal(request, undefined);
    tree = d.render(component, props);
    const modal = nodes(tree, node => node.props?.title?.startsWith('Apply '))[0];
    assert.equal(modal.props.open, true);
    nodes(modal.props.footer, node => node.props?.children === 'Confirm apply')[0].props.onClick();
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(request.id, 'draft-3'); review.check(request.payload); assert.equal(applied, 1);
    assert.match(renderToStaticMarkup(d.render(component, props)), /Changes applied/);
  });
  test(`${review.component} explains 409 conflict and prevents stale apply`, async () => {
    const d = driver('ProposalReview', { api: { applyProposal: async () => { throw Object.assign(new Error('Conflict'), { status: 409 }); } } });
    const component = d.module[review.component]; const props = { proposal: review.proposal };
    let tree = d.render(component, props);
    nodes(tree, node => node.props?.children === 'Apply changes')[0].props.onClick();
    tree = d.render(component, props);
    const modal = nodes(tree, node => node.props?.title?.startsWith('Apply '))[0];
    nodes(modal.props.footer, node => node.props?.children === 'Confirm apply')[0].props.onClick();
    await new Promise(resolve => setImmediate(resolve));
    tree = d.render(component, props);
    assert.match(renderToStaticMarkup(tree), /Values changed.*fresh draft/);
    assert.equal(nodes(tree, node => node.props?.children === 'Apply changes')[0].props.disabled, true);
  });
  test(`${review.component} respects read-only, rejected and expired states`, () => {
    const readonly = driver('ProposalReview'); const props = { proposal: review.proposal, canWrite: false, canApply: false };
    let tree = readonly.render(readonly.module[review.component], props);
    assert.equal(nodes(tree, node => node.props?.children === 'Apply changes')[0].props.disabled, true);
    assert.equal(nodes(tree, node => node.props?.children === 'Discard')[0].props.disabled, true);
    const rejected = driver('ProposalReview');
    assert.match(renderToStaticMarkup(rejected.render(rejected.module[review.component], { proposal: { ...review.proposal, status: 'rejected' } })), /Draft discarded/);
    const expired = driver('ProposalReview');
    assert.match(renderToStaticMarkup(expired.render(expired.module[review.component], { proposal: { ...review.proposal, expires_at: '2000-01-01' } })), /draft has expired/);
  });
}
test('inventory rows can be removed and empty drafts cannot apply', () => {
  const d = driver('ProposalReview'); const props = { proposal: reviews[0].proposal };
  let tree = d.render(d.module.InventoryAdjustReview, props);
  nodes(tree, node => node.props?.children === 'Remove row')[0].props.onClick();
  tree = d.render(d.module.InventoryAdjustReview, props);
  assert.equal(nodes(tree, node => node.props?.children === 'Apply changes')[0].props.disabled, true);
  assert.equal(nodes(tree, node => node.props?.['aria-label']?.startsWith('New stock')).length, 0);
});
test('message actions exclude external destinations and invoke navigation callback', () => {
  const d = driver('ZidiChat'); let navigated = 0;
  const tree = d.module.ChatMessage({ message: { id: '1', role: 'assistant', content: 'Open stock', attachments: [], actions: [{ label: 'Stock', href: '/inventory' }, { label: 'Unsafe', href: '//outside.example' }, { label: 'External', href: 'https://outside.example' }, { label: 'Script', href: 'javascript:alert(1)' }] }, onNavigate: () => navigated++ });
  const links = nodes(tree, node => typeof node.props?.to === 'string');
  assert.equal(links.length, 1); assert.equal(links[0].props.to, '/inventory');
  links[0].props.onClick(); assert.equal(navigated, 1);
});
test('signed-in shell mounts one global launcher and authentication routes stay outside it', () => {
  const shell = readFileSync(resolve(root, '../Shell.tsx'), 'utf8');
  const app = readFileSync(resolve(root, '../../App.tsx'), 'utf8');
  const auth = readFileSync(resolve(root, '../../auth.tsx'), 'utf8');
  assert.equal((shell.match(/<ZidiLauncher\b/g) ?? []).length, 1);
  assert.match(shell, /<ZidiProvider[\s>]/);
  assert.match(app, /<Route element=\{<RequireAuth\s*\/>\}>\s*<Route element=\{<Shell\s*\/>\}>/);
  assert.match(auth, /Navigate[^\n]*login/);
  assert.doesNotMatch(auth, /<ZidiLauncher/);
});
for (const modifier of ['ctrlKey', 'metaKey']) {
  test(`launcher ${modifier} shortcut toggles panel and respects Escape`, async () => {
    await withBrowser(async ({ listeners }) => {
      let opens = 0, closes = 0, prevented = 0;
      const zidi = { open: false, activated: false, openZidi() { opens++; zidi.open = true; }, closeZidi() { closes++; zidi.open = false; } };
      const d = driver('ZidiLauncher', { effects: true, zidi });
      let tree = d.render(d.module.ZidiLauncher); await d.flush();
      const orb = nodes(tree, node => node.props?.['aria-label'] === 'Ask Zidi')[0];
      assert.equal(orb.props['aria-expanded'], false); assert.equal(orb.props['aria-controls'], 'zidi-global-panel'); assert.match(orb.props.title, /Ctrl\/Cmd\+J/);
      listeners.get('keydown')({ key: 'j', [modifier]: true, preventDefault() { prevented++; } });
      assert.equal(opens, 1); tree = d.render(d.module.ZidiLauncher); await d.flush();
      assert.equal(nodes(tree, node => node.props?.['aria-label'] === 'Ask Zidi')[0].props['aria-expanded'], true);
      listeners.get('keydown')({ key: 'J', [modifier]: true, preventDefault() { prevented++; } });
      assert.equal(closes, 1); d.render(d.module.ZidiLauncher); await d.flush();
      zidi.open = true; d.render(d.module.ZidiLauncher); await d.flush();
      listeners.get('keydown')({ key: 'Escape', preventDefault() { prevented++; } });
      assert.equal(closes, 2); assert.equal(prevented, 3);
    });
  });
}
test('launcher exposes reduced motion state and remembers dismissible first greeting', async () => {
  await withBrowser(async ({ values }) => {
    const zidi = { open: false, activated: false, openZidi() {}, closeZidi() {} };
    const d = driver('ZidiLauncher', { effects: true, zidi });
    d.render(d.module.ZidiLauncher); await d.flush();
    let tree = d.render(d.module.ZidiLauncher);
    assert.equal(tree.props['data-reduced-motion'], 'true');
    assert.match(renderToStaticMarkup(tree), /Hi, I&#x27;m Zidi/);
    assert.ok([...values.keys()].some(key => key.startsWith('zidi-greeted:')));
    nodes(tree, node => node.props?.label === 'Dismiss greeting')[0].props.onClick();
    assert.doesNotMatch(renderToStaticMarkup(d.render(d.module.ZidiLauncher)), /Hi, I&#x27;m Zidi/);
    const returned = driver('ZidiLauncher', { effects: true, zidi });
    returned.render(returned.module.ZidiLauncher); await returned.flush();
    assert.doesNotMatch(renderToStaticMarkup(returned.render(returned.module.ZidiLauncher)), /Hi, I&#x27;m Zidi/);
    const css = readFileSync(resolve(root, 'launcher.css'), 'utf8');
    assert.match(css, /prefers-reduced-motion:\s*reduce/);
    assert.match(css, /animation:\s*none/);
  });
});

test('launcher stays hidden without an organization and appears after auth updates', () => {
  const user = { id: 'new-user', organization_id: '', role: 'merchant_admin' };
  const d = driver('ZidiLauncher', { user, zidi: { open: false, activated: false, openZidi() {}, closeZidi() {} } });
  assert.equal(d.render(d.module.ZidiLauncher), null);
  user.organization_id = '00000000-0000-0000-0000-000000000000';
  assert.equal(d.render(d.module.ZidiLauncher), null);
  user.organization_id = 'created-org';
  assert.ok(d.render(d.module.ZidiLauncher));
});
