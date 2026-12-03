import test from 'node:test';
import assert from 'node:assert/strict';
import React from 'react';
import ts from 'typescript';
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
const nativeRequire = createRequire(import.meta.url);
function setup() {
  const state = []; let cursor = 0;
  const hooks = { ...React, useState(initial) { const i = cursor++; if (!(i in state)) state[i] = initial; return [state[i], value => { state[i] = value; }]; } };
  const Chat = () => null;
  const ui = Object.fromEntries(['Badge', 'Button', 'Field', 'Input', 'Select', 'Textarea'].map(name => [name, name]));
  const source = readFileSync(new URL('../src/components/flow-studio/DescribeExperience.tsx', import.meta.url), 'utf8');
  const output = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX } }).outputText;
  const exports = {};
  new Function('require', 'exports', output)(name => {
    if (name === 'react') return hooks;
    if (name === '../ui') return ui;
    if (name === '../assistant/ZidiChat') return { ZidiChat: Chat };
    if (name.includes('experience-modes')) return { experienceModeLabel: mode => mode === 'guided_questions' ? 'Guided Questions' : mode };
    return nativeRequire(name);
  }, exports);
  return { ...exports, Chat, render(props) { cursor = 0; return exports.DescribeExperience(props); } };
}
function nodes(tree, predicate) {
  if (!tree || typeof tree !== 'object') return [];
  if (Array.isArray(tree)) return tree.flatMap(child => nodes(child, predicate));
  return [...(predicate(tree) ? [tree] : []), ...nodes(tree.props?.children, predicate)];
}
test('describe flow composes selected mode, prompt, keyword and connection for flow studio chat', () => {
  const d = setup(); const props = { mode: 'guided_questions', connections: [{ id: 'active', display_name: 'Shop', status: 'active' }, { id: 'old', display_name: 'Old', status: 'archived' }] };
  let tree = d.render(props);
  nodes(tree, node => node.type === 'Textarea')[0].props.onChange({ target: { value: ' Ask cake size and pickup date ' } });
  nodes(tree, node => node.type === 'Input')[0].props.onChange({ target: { value: ' cake ' } });
  nodes(tree, node => node.type === 'Select')[0].props.onChange({ target: { value: 'active' } });
  tree = d.render(props);
  assert.equal(nodes(tree, node => node.type === 'option').length, 2);
  nodes(tree, node => node.type === 'form')[0].props.onSubmit({ preventDefault() {} });
  tree = d.render(props);
  const chat = nodes(tree, node => node.type === d.Chat)[0];
  assert.equal(chat.props.surface, 'flow_studio');
  assert.equal(chat.props.page, '/journeys/new');
  assert.match(chat.props.initialMessage, /Mode: guided_questions \(Guided Questions\)/);
  assert.match(chat.props.initialMessage, /Description: Ask cake size and pickup date\nEntry keyword: cake\nConnection ID: active/);
  chat.props.onBusyChange(true);
  tree = d.render(props);
  assert.equal(nodes(tree, node => node.props?.role === 'status')[0].props.children, 'Zidi is drafting your experience…');
});
test('mode examples cover all creation modes and omit unspecified optional fields', () => {
  const d = setup();
  assert.deepEqual(Object.keys(d.experiencePromptExamples), ['automated_commerce', 'guided_questions', 'whatsapp_flow', 'ai']);
  const message = d.composeExperienceMessage('ai', 'Answer questions', '', '');
  assert.doesNotMatch(message, /Entry keyword:|Connection ID:/);
  assert.match(message, /prepare an experience draft/);
});
test('library empty state offers the dedicated Zidi creation action', () => {
  const source = readFileSync(new URL('../src/components/flow-studio/ExperienceLibrary.tsx', import.meta.url), 'utf8');
  const output = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX } }).outputText;
  const exports = {};
  const ui = Object.fromEntries(['Badge', 'Button', 'EmptyState', 'LoadingState'].map(name => [name, name]));
  new Function('require', 'exports', output)(name => {
    if (name === 'react') return { ...React, useState: initial => [initial, () => {}], useEffect() {} };
    if (name === '../ui') return ui;
    if (name.endsWith('.css') || name.includes('api/client')) return {};
    if (name.includes('experience-modes')) return { experienceModes: {} };
    return nativeRequire(name);
  }, exports);
  let described = 0;
  const tree = exports.ExperienceLibrary({ rows: [], connections: [], onOpen() {}, onCreate() {}, onDescribe() { described++; } });
  const empty = nodes(tree, node => node.type === 'EmptyState')[0];
  const action = nodes(empty.props.action, node => node.props?.children === 'Describe an experience to Zidi')[0];
  assert.ok(action, 'dedicated description action is present');
  action.props.onClick();
  assert.equal(described, 1);
});
