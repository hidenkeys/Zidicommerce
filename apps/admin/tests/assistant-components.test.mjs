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
function driver(name) {
  const state = []; let cursor = 0;
  const cache = new Map();
  const hooks = { ...React, useState(initial) { const index = cursor++; if (!(index in state)) state[index] = typeof initial === 'function' ? initial() : initial; return [state[index], value => { state[index] = typeof value === 'function' ? value(state[index]) : value; }]; }, useEffect() {}, useRef(value) { return { current: value }; } };
  function load(path) {
    if (cache.has(path)) return cache.get(path);
    let source = readFileSync(path, 'utf8').replaceAll('import.meta.env', '({})');
    const output = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX, target: ts.ScriptTarget.ES2022 } }).outputText;
    const exports = {}; cache.set(path, exports);
    const require = spec => {
      if (spec === 'react') return path.startsWith(root) ? hooks : React;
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
  return { module, render(component, props) { cursor = 0; return component(props); } };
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
