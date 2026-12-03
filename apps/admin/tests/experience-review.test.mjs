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
function driver(api) {
  const states = []; let cursor = 0; const cache = new Map(); const navigations = [];
  const hooks = { ...React, useEffect() {}, useState(initial) { const index = cursor++; if (!(index in states)) states[index] = typeof initial === 'function' ? initial() : initial; return [states[index], update => { states[index] = typeof update === 'function' ? update(states[index]) : update; }]; } };
  function load(path) {
    if (cache.has(path)) return cache.get(path);
    const source = readFileSync(path, 'utf8');
    const output = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX, target: ts.ScriptTarget.ES2022 } }).outputText;
    const exports = {}; cache.set(path, exports);
    const require = spec => {
      if (spec === 'react') return path.startsWith(root) ? hooks : React;
      if (spec === 'react-router-dom') return { useNavigate: () => href => navigations.push(href) };
      if (spec === './api') return { assistantApi: api };
      if (spec === '../ui') return { ...load(resolve(root, '../ui.tsx')), Modal: ({ open, footer }) => open ? React.createElement('div', null, footer) : null };
      if (spec.endsWith('.css')) return {};
      if (!spec.startsWith('.')) return nativeRequire(spec);
      const base = resolve(dirname(path), spec); return load([base, base + '.tsx', base + '.ts'].find(existsSync));
    };
    new Function('require', 'exports', output)(require, exports); return exports;
  }
  const module = load(resolve(root, 'ExperienceReview.tsx'));
  return { module, navigations, render(component, props) { cursor = 0; return component(props); } };
}
function nodes(tree, predicate) { if (!tree || typeof tree !== 'object') return []; if (Array.isArray(tree)) return tree.flatMap(child => nodes(child, predicate)); return [...(predicate(tree) ? [tree] : []), ...nodes(tree.props?.children, predicate)]; }
const steps = [{ key: 'hello', type: 'message', title: 'Welcome', summary: 'Say hello', required: true }, { key: 'ask', type: 'question', title: 'Cake size', summary: 'Ask for size' }];
const proposal = { id: 'p1', kind: 'experience_draft', status: 'pending', summary: 'Cake intake', expires_at: '2099-01-01', payload: { mode: 'guided_questions', name: 'Cakes', purpose: 'Order cakes', entry_keyword: 'cake', graph: { opaque: ['keep'] }, steps, validation: { valid: false, errors: [{ step_key: 'ask', message: 'Missing route' }], warnings: [] } } };
test('experience draft edits metadata, removes optional steps, and applies despite validation errors', async () => {
  let sent; const d = driver({ applyProposal: async (_id, payload) => { sent = payload; return { proposal: { ...proposal, status: 'applied' }, result: { editor_href: '/journeys/cakes' } }; } });
  const props = { proposal }; const render = () => d.render(d.module.ExperienceDraftReview, props);
  let tree = render(); let html = renderToStaticMarkup(tree);
  assert.match(html, /Missing route/); assert.match(html, /Fix validation errors in the editor/); assert.match(html, /Outline preview/);
  assert.equal(nodes(tree, node => node.props?.['aria-label'] === 'Remove Welcome').length, 0);
  nodes(tree, node => node.props?.value === 'Cakes')[0].props.onChange({ target: { value: 'Birthday cakes' } });
  tree = render(); nodes(tree, node => node.props?.['aria-label'] === 'Remove Cake size')[0].props.onClick();
  tree = render(); const apply = nodes(tree, node => node.props?.children === 'Create draft in Flow Studio')[0]; assert.equal(apply.props.disabled, false); apply.props.onClick();
  tree = render(); const modal = nodes(tree, node => node.props?.title === 'Create this draft in Flow Studio?')[0]; nodes(modal.props.footer, node => node.props?.children === 'Confirm apply')[0].props.onClick();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(sent.name, 'Birthday cakes'); assert.deepEqual(sent.steps.map(step => step.key), ['hello']); assert.deepEqual(sent.graph, proposal.payload.graph); assert.deepEqual(d.navigations, ['/journeys/cakes']);
});
test('experience edit compares before/after and offers a fresh edit after 409', async () => {
  let refined; const d = driver({ applyProposal: async () => { throw Object.assign(new Error('Stale'), { status: 409 }); } });
  const edit = { ...proposal, kind: 'experience_edit', payload: { journey_id: 'cakes', version_id: 'v1', base_updated_at: 'now', graph: {}, steps: [{ ...steps[0], title: 'Friendly welcome' }, { key: 'end', type: 'end', title: 'Done', summary: 'Finish' }], changes: ['Friendlier greeting'], validation: { valid: true, errors: [], warnings: [] } } };
  const props = { proposal: edit, beforeSteps: steps, onRefine: prompt => { refined = prompt; } }; const render = () => d.render(d.module.ExperienceEditReview, props);
  let tree = render(); const html = renderToStaticMarkup(tree); for (const label of ['Added', 'Removed', 'Changed', 'Friendly welcome', 'Cake size']) assert.match(html, new RegExp(label));
  nodes(tree, node => node.props?.children === 'Apply to draft')[0].props.onClick(); tree = render(); const modal = nodes(tree, node => node.props?.title === 'Apply these changes to the draft?')[0]; nodes(modal.props.footer, node => node.props?.children === 'Confirm apply')[0].props.onClick(); await new Promise(resolve => setImmediate(resolve));
  tree = render(); assert.match(renderToStaticMarkup(tree), /draft changed/); assert.equal(nodes(tree, node => node.props?.children === 'Apply to draft')[0].props.disabled, true); nodes(tree, node => node.props?.children === 'Ask for a fresh edit')[0].props.onClick(); assert.match(refined, /latest draft/);
});
test('editor Ask Zidi follows bot.manage draft capability and explains disabled state', () => {
  const studio = readFileSync(resolve(root, '../flow-studio/FlowStudio.tsx'), 'utf8');
  const lifecycle = readFileSync(resolve(root, '../flow-studio/lifecycle.ts'), 'utf8');
  assert.match(studio, /canEdit = hasPermission\(user.role, "bot.manage"\)/);
  assert.match(studio, /journeyCapabilities\(detail, canEdit, canPublish\)/);
  assert.match(studio, /disabled=\{!editable \|\| busy \|\| dirty\}.*aria-describedby="studio-zidi-note".*>Ask Zidi/);
  assert.match(studio, /Ask Zidi requires bot.manage permission/);
  assert.match(studio, /Create a New draft before asking Zidi/);
  const output = ts.transpileModule(lifecycle, { compilerOptions: { module: ts.ModuleKind.CommonJS } }).outputText;
  const exports = {}; new Function('exports', output)(exports);
  const draft = { journey: { status: 'draft' }, version: { status: 'draft' } };
  assert.equal(exports.journeyCapabilities(draft, false, false).edit, false);
  assert.equal(exports.journeyCapabilities(draft, true, false).edit, true);
  assert.equal(exports.journeyCapabilities({ ...draft, version: { status: 'published' } }, true, false).edit, false);
});
