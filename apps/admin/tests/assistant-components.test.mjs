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
  const hooks = { ...React, useState(initial) { const index = cursor++; if (!(index in state)) state[index] = typeof initial === 'function' ? initial() : initial; return [state[index], value => { state[index] = typeof value === 'function' ? value(state[index]) : value; }]; }, useEffect(effect, deps) { const index = cursor++; if (options.effects && (!dependencies[index] || deps.some((value, i) => value !== dependencies[index][i]))) { dependencies[index] = deps; effects.push(effect); } }, useRef(value) { const index = cursor++; if (!(index in state)) state[index] = { current: value }; return state[index]; } };
  function load(path) {
    if (cache.has(path)) return cache.get(path);
    let source = readFileSync(path, 'utf8').replaceAll('import.meta.env', '({})');
    const output = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX, target: ts.ScriptTarget.ES2022 } }).outputText;
    const exports = {}; cache.set(path, exports);
    const require = spec => {
      if (spec.endsWith('/auth')) return { useAuth: () => ({ user: { id: 'user-1', organization_id: 'org-1', role: 'merchant_admin' } }) };
      if (spec === './api' && options.api) return { assistantApi: options.api };
      if (spec === 'react-router-dom' && options.router) return { ...nativeRequire(spec), useNavigate: () => () => {} };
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
  const module = load(resolve(root, name + '.tsx'));
  return { module, async flush() { for (const effect of effects.splice(0)) effect(); await new Promise(resolve => setImmediate(resolve)); }, render(component, props) { cursor = 0; return component(props); } };
}
function nodes(tree, predicate) {
  if (!tree || typeof tree !== 'object') return [];
  if (Array.isArray(tree)) return tree.flatMap(child => nodes(child, predicate));
  return [...(predicate(tree) ? [tree] : []), ...nodes(tree.props?.children, predicate)];
}
const proposal = { id: 'draft-1', kind: 'catalogue_import', status: 'pending', summary: 'Two drinks', permission: 'catalogue.manage', result: null, expires_at: '2099-01-01', created_at: '', payload: { currency: 'NGN', categories: [{ key: 'drinks', name: 'Drinks' }], products: ['Tea', 'Coffee'].map((name, i) => ({ key: name, name, category_key: 'drinks', description: '', variants: [{ name: 'Regular', currency: 'NGN', price_minor: 1200 }], confidence: i ? 'low' : 'high', note: i ? 'Check the photo' : '' })) } };
test('renders assistant and user messages and a viewer read-only note', () => {
  const { module } = driver('ZidiChat');
  const message = { id: '1', role: 'assistant', content: 'Here is your draft', attachments: [{ name: 'menu.pdf' }] };
  assert.match(renderToStaticMarkup(React.createElement(module.ChatMessage, { message })), /Here is your draft|menu.pdf/);
  assert.match(renderToStaticMarkup(React.createElement(module.ChatMessage, { message: { ...message, role: 'user', content: 'Import my menu' } })), /Import my menu/);
  assert.match(renderToStaticMarkup(React.createElement(module.ReadOnlyNote, { capabilities: { role: 'viewer', tools: [{ mode: 'read' }] } })), /can’t change data/);
  assert.equal(renderToStaticMarkup(React.createElement(module.ReadOnlyNote, { capabilities: { role: 'admin', tools: [{ mode: 'write' }] } })), '');
});
test('file validation provides friendly count, size and format errors', () => {
  const { module } = driver('ZidiChat');
  assert.match(module.validateFiles(Array(6).fill({ name: 'a.pdf', size: 1 })), /up to 5/);
  assert.match(module.validateFiles([{ name: 'a.pdf', size: 10485761 }]), /10 MB/);
  assert.match(module.validateFiles([{ name: 'a.exe', size: 1 }]), /Choose a PDF/);
  assert.equal(module.validateFiles([{ name: 'MENU.PDF', size: 10 }]), '');
  const d = driver('ZidiChat');
  let tree = d.render(d.module.ZidiChat, { surface: 'app', intro: 'Hello', suggestedPrompts: [] });
  nodes(tree, node => node.type === 'form')[0].props.onDrop({ preventDefault() {}, dataTransfer: { files: [{ name: 'bad.exe', size: 1 }] } });
  tree = d.render(d.module.ZidiChat, { surface: 'app', intro: 'Hello', suggestedPrompts: [] });
  assert.match(renderToStaticMarkup(tree), /Check your attachments|Choose a PDF/);
});
test('low-confidence filter hides high-confidence products', () => {
  const d = driver('CatalogueDraftReview');
  let tree = d.render(d.module.CatalogueDraftReview, { proposal });
  assert.match(renderToStaticMarkup(tree), /value="Tea"/);
  nodes(tree, node => node.type === 'input' && node.props.type === 'checkbox')[0].props.onChange({ target: { checked: true } });
  tree = d.render(d.module.CatalogueDraftReview, { proposal });
  const html = renderToStaticMarkup(tree);
  assert.doesNotMatch(html, /value="Tea"/); assert.match(html, /value="Coffee"/); assert.match(html, /Needs checking/);
});
test('confirmation sends edited product and minor-unit price in apply payload', async () => {
  const d = driver('CatalogueDraftReview');
  let applied = 0;
  const props = { proposal, onApplied() { applied++; } };
  let tree = d.render(d.module.CatalogueDraftReview, props);
  nodes(tree, node => node.props?.value === 'Tea' && node.props.onChange)[0].props.onChange({ target: { value: 'Mint tea' } });
  tree = d.render(d.module.CatalogueDraftReview, props);
  nodes(tree, node => node.props?.type === 'number')[0].props.onChange({ target: { value: '25.50' } });
  tree = d.render(d.module.CatalogueDraftReview, props);
  nodes(tree, node => node.props?.children === 'Apply catalogue')[0].props.onClick();
  tree = d.render(d.module.CatalogueDraftReview, props);
  let request;
  const previousFetch = globalThis.fetch, previousStorage = globalThis.localStorage;
  globalThis.localStorage = { getItem() { return ''; } };
  globalThis.fetch = async (url, options) => { request = { url, ...options }; return { ok: true, json: async () => ({ data: { proposal: { ...proposal, status: 'applied' }, result: { products_created: 2 } } }) }; };
  try {
    const modal = nodes(tree, node => node.props?.title === 'Apply catalogue draft?')[0];
    const confirm = nodes(modal.props.footer, node => node.props?.children === 'Confirm apply')[0];
    await confirm.props.onClick();
    await new Promise(resolve => setImmediate(resolve));
    assert.match(request.url, /\/assistant\/proposals\/draft-1\/apply$/);
    const body = JSON.parse(request.body);
    assert.equal(body.payload.products[0].name, 'Mint tea');
    assert.equal(body.payload.products[0].variants[0].price_minor, 2550);
    assert.equal(applied, 1);
    tree = d.render(d.module.CatalogueDraftReview, props);
    assert.match(renderToStaticMarkup(tree), /Catalogue updated|products created: 2/);
  } finally { globalThis.fetch = previousFetch; globalThis.localStorage = previousStorage; }
});

const chatProps = { surface: 'onboarding', page: 'setup/catalogue', intro: 'Hello', suggestedPrompts: [] };
function fakeApi(overrides = {}) {
  return { capabilities: async () => ({ role: 'merchant_admin', tools: [{ mode: 'write' }] }), createSession: async () => ({ id: 'fresh' }), messages: async () => [], proposal: async () => proposal, ...overrides };
}
async function withStorage(run) {
  const previous = globalThis.sessionStorage;
  const previousWindow = globalThis.window;
  globalThis.window = { matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) };
  const values = new Map();
  globalThis.sessionStorage = { getItem: key => values.get(key) ?? null, setItem: (key, value) => values.set(key, value), removeItem: key => values.delete(key) };
  try { await run(values); } finally { globalThis.sessionStorage = previous; globalThis.window = previousWindow; }
}
test('session resumes stored history and starts fresh only when the saved session returns 404', async () => {
  await withStorage(async values => {
    const calls = []; let missing = false;
    const api = fakeApi({
      createSession: async () => { calls.push('create'); return { id: 'fresh' }; },
      messages: async id => { calls.push(id); if (missing && id === 'saved') throw Object.assign(new Error('Missing'), { status: 404 }); return [{ id: 'old', role: 'user', content: 'Previous menu', attachments: [] }]; },
    });
    // First initialization discovers the scoped storage key without coupling this test to its format.
    const first = driver('ZidiChat', { effects: true, api });
    first.render(first.module.ZidiChat, chatProps); await first.flush();
    const key = [...values.keys()][0]; assert.ok(key);
    values.set(key, 'saved'); calls.length = 0;
    const resumed = driver('ZidiChat', { effects: true, api });
    resumed.render(resumed.module.ZidiChat, chatProps); await resumed.flush();
    assert.deepEqual(calls, ['saved']);
    assert.match(renderToStaticMarkup(resumed.render(resumed.module.ZidiChat, chatProps)), /Previous menu/);
    missing = true; calls.length = 0;
    const recovered = driver('ZidiChat', { effects: true, api });
    recovered.render(recovered.module.ZidiChat, chatProps); await recovered.flush();
    assert.deepEqual(calls, ['saved', 'create', 'fresh']);
    assert.equal(values.get(key), 'fresh');
  });
});
test('user message appears while sending and is replaced by the server copy', async () => {
  await withStorage(async () => {
    let complete;
    const api = fakeApi({ send: () => new Promise(resolve => { complete = resolve; }) });
    const d = driver('ZidiChat', { effects: true, api });
    d.render(d.module.ZidiChat, chatProps); await d.flush();
    let tree = d.render(d.module.ZidiChat, chatProps);
    nodes(tree, node => node.props?.placeholder?.includes('Ask Zidi'))[0].props.onChange({ target: { value: 'Import my menu' } });
    tree = d.render(d.module.ZidiChat, chatProps);
    nodes(tree, node => node.type === 'form')[0].props.onSubmit({ preventDefault() {} });
    await new Promise(resolve => setImmediate(resolve));
    tree = d.render(d.module.ZidiChat, chatProps);
    let html = renderToStaticMarkup(tree);
    assert.match(html, /Import my menu/); assert.match(html, /pending|Sending/);
    complete({ messages: [{ id: 'server-user', role: 'user', content: 'Import my menu', attachments: [] }, { id: 'server-reply', role: 'assistant', content: 'Ready to review', attachments: [] }] });
    await new Promise(resolve => setImmediate(resolve));
    html = renderToStaticMarkup(d.render(d.module.ZidiChat, chatProps));
    assert.equal((html.match(/Import my menu/g) ?? []).length, 1);
    assert.match(html, /Ready to review/); assert.doesNotMatch(html, /is-pending|Sending…/);
  });
});
test('store manager draft disables Apply, explains organization permission, and allows Discard', async () => {
  await withStorage(async () => {
    const api = fakeApi({ capabilities: async () => ({ role: 'store_manager', tools: [{ mode: 'write' }] }), messages: async () => [{ id: 'reply', role: 'assistant', content: 'Draft', attachments: [], proposal_id: proposal.id }] });
    const d = driver('ZidiChat', { effects: true, api });
    d.render(d.module.ZidiChat, chatProps); await d.flush();
    const tree = d.render(d.module.ZidiChat, chatProps);
    const review = nodes(tree, node => node.props?.proposal?.id === proposal.id)[0];
    assert.ok(review);
    const html = renderToStaticMarkup(review);
    assert.match(html, /An organization administrator must apply catalogue changes\. Share this draft with them\./);
    assert.match(html, /<button[^>]*disabled=""[^>]*><span>Apply catalogue/);
    assert.match(html, /<button(?![^>]*disabled)[^>]*><span>Discard/);
  });
});

test('setup Zidi card appears only for incomplete catalogue and setup administrators', () => {
  const d = driver('../onboarding/ZidiOnboarding');
  // Call the card with our hook driver, then inspect its element tree without mounting chat.
  const incomplete = d.render(d.module.ZidiOnboarding, { catalogueComplete: false, canManageSetup: true });
  assert.ok(nodes(incomplete, node => node.props?.['data-tour-region'] === 'zidi-onboarding').length);
  assert.ok(nodes(incomplete, node => node.props?.children === 'Build your catalogue with Zidi').length);
  assert.equal(d.render(d.module.ZidiOnboarding, { catalogueComplete: true, canManageSetup: true }), null);
  assert.equal(d.render(d.module.ZidiOnboarding, { catalogueComplete: false, canManageSetup: false }), null);
});

test('failed optimistic message keeps attachment names and retries the same request', async () => {
  await withStorage(async () => {
    const previousReader = globalThis.FileReader;
    globalThis.FileReader = class { readAsDataURL() { this.result = 'data:application/pdf;base64,cGRm'; this.onload(); } };
    try {
      let sends = 0;
      const api = fakeApi({ send: async (_id, text, attachments) => {
        assert.equal(text, 'Read this menu'); assert.equal(attachments[0].name, 'menu.pdf');
        if (++sends === 1) throw new Error('Try again');
        return { messages: [{ id: 'sent', role: 'user', content: text, attachments: [{ name: 'menu.pdf' }] }] };
      } });
      const d = driver('ZidiChat', { effects: true, api });
      d.render(d.module.ZidiChat, chatProps); await d.flush();
      let tree = d.render(d.module.ZidiChat, chatProps);
      nodes(tree, node => node.props?.placeholder?.includes('Ask Zidi'))[0].props.onChange({ target: { value: 'Read this menu' } });
      nodes(tree, node => node.type === 'form')[0].props.onDrop({ preventDefault() {}, dataTransfer: { files: [{ name: 'menu.pdf', size: 3, type: 'application/pdf' }] } });
      tree = d.render(d.module.ZidiChat, chatProps);
      nodes(tree, node => node.type === 'form')[0].props.onSubmit({ preventDefault() {} });
      await new Promise(resolve => setImmediate(resolve));
      tree = d.render(d.module.ZidiChat, chatProps);
      const failed = nodes(tree, node => node.props?.message?.delivery === 'failed')[0];
      assert.ok(failed); assert.equal(failed.props.message.attachments[0].name, 'menu.pdf');
      failed.props.onRetry(); await new Promise(resolve => setImmediate(resolve));
      const html = renderToStaticMarkup(d.render(d.module.ZidiChat, chatProps));
      assert.equal(sends, 2); assert.doesNotMatch(html, /Message not sent/);
      assert.equal((html.match(/Read this menu/g) ?? []).length, 1);
    } finally { globalThis.FileReader = previousReader; }
  });
});
test('applying onboarding catalogue collapses chat into counts and inventory next step', () => {
  const d = driver('../onboarding/ZidiOnboarding'); let applied = 0;
  const props = { catalogueComplete: false, canManageSetup: true, hasActiveStore: true, onApplied() { applied++; } };
  let tree = d.render(d.module.ZidiOnboarding, props);
  const chat = nodes(tree, node => node.props?.surface === 'onboarding')[0];
  assert.equal(chat.props.page, 'setup/catalogue');
  chat.props.onApplied({ categories: { food: '1' }, products: { rice: '2', drink: '3' }, variants: { regular: '4', large: '5' } });
  tree = d.render(d.module.ZidiOnboarding, { ...props, catalogueComplete: true });
  assert.equal(applied, 1);
  assert.equal(nodes(tree, node => node.props?.surface === 'onboarding').length, 0);
  assert.ok(nodes(tree, node => node.props?.children === '1 category · 2 products · 2 variants').length);
  const next = nodes(tree, node => node.props?.children === 'Next: set inventory')[0];
  assert.equal(next.props.to, '/inventory');
});

test('tour keeps an off-page Zidi region step as a centred card', () => {
  const previousDocument = globalThis.document;
  globalThis.document = { activeElement: null, querySelector: () => null };
  try {
    const d = driver('../onboarding/ProductTour', { router: true });
    const tree = d.render(d.module.ProductTour, { steps: [
      { id: 'zidi-onboarding', region: 'zidi-onboarding', title: 'Import menu', body: 'Upload', path: '/setup' },
      { id: 'setup', title: 'Setup checklist', body: 'Finish setup', path: '/setup' },
    ], onClose() {} });
    const html = renderToStaticMarkup(tree);
    // Off-page region steps stay in the tour and render as a centred, unanchored card.
    assert.match(html, /Step 1 of 2/); assert.match(html, /Import menu/); assert.doesNotMatch(html, /tour-spotlight/);
  } finally { globalThis.document = previousDocument; }
});

test('flow studio sends the initial composed request once with its page and chosen mode', async () => {
  await withStorage(async () => {
    const requests = [];
    const api = fakeApi({ send: async (...args) => { requests.push(args); return { messages: [] }; } });
    const d = driver('ZidiChat', { effects: true, api });
    const props = { ...chatProps, surface: 'flow_studio', page: '/journeys/new', initialMessage: 'Mode: guided_questions. Ask for cake size.' };
    d.render(d.module.ZidiChat, props); await d.flush();
    d.render(d.module.ZidiChat, props); await d.flush();
    d.render(d.module.ZidiChat, props); await d.flush();
    assert.equal(requests.length, 1);
    assert.equal(requests[0][1], props.initialMessage);
    assert.equal(requests[0][3], '/journeys/new');
  });
});

for (const status of [400, 422, 500, undefined]) {
  test(`failed message status ${status} offers the appropriate recovery`, async () => {
    await withStorage(async () => {
      const d = driver('ZidiChat', { effects: true, api: fakeApi({ send: async () => { throw Object.assign(new Error('Check the product name'), { status }); } }) });
      d.render(d.module.ZidiChat, chatProps); await d.flush();
      let tree = d.render(d.module.ZidiChat, chatProps);
      nodes(tree, node => node.props?.placeholder?.includes('Ask Zidi'))[0].props.onChange({ target: { value: 'Change rice' } });
      tree = d.render(d.module.ZidiChat, chatProps);
      nodes(tree, node => node.type === 'form')[0].props.onSubmit({ preventDefault() {} });
      await new Promise(resolve => setImmediate(resolve));
      tree = d.render(d.module.ZidiChat, chatProps);
      const html = renderToStaticMarkup(tree);
      assert.match(html, /Message not sent: Check the product name/);
      if (status && status < 500) {
        assert.match(html, /Edit message/); assert.doesNotMatch(html, /Retry message/);
        nodes(tree, node => node.props?.message?.delivery === 'failed')[0].props.onEdit();
        tree = d.render(d.module.ZidiChat, chatProps);
        assert.equal(nodes(tree, node => node.props?.placeholder?.includes('Ask Zidi'))[0].props.value, 'Change rice');
      } else { assert.match(html, /Retry message/); assert.doesNotMatch(html, /Edit message/); }
    });
  });
}
test('catalogue import directs merchants without a store to add one', () => {
  const d = driver('../onboarding/ZidiOnboarding');
  const props = { catalogueComplete: false, canManageSetup: true, hasActiveStore: false, onApplied() {} };
  let tree = d.render(d.module.ZidiOnboarding, props);
  nodes(tree, node => node.props?.surface === 'onboarding')[0].props.onApplied({ products_created: 1 });
  tree = d.render(d.module.ZidiOnboarding, props);
  assert.equal(nodes(tree, node => node.props?.children === 'Next: add a store')[0].props.to, '/stores');
});
