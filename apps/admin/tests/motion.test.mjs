import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { staggerDelay, countUpValue, formatCount } from '../src/lib/motion.ts';

test('stagger caps the first batch at eight steps and reduced motion is instant', () => {
  assert.deepEqual([0, 1, 7, 8, 9, 30].map(index => staggerDelay(index)), [0, 30, 210, 240, 240, 240]);
  assert.equal(staggerDelay(5, true), 0);
});
test('count-up finishes with the exact locale and currency formatted value', () => {
  assert.equal(countUpValue(12345, 1), 12345);
  assert.equal(formatCount(countUpValue(12345, 1)), new Intl.NumberFormat('en-NG', { maximumFractionDigits: 0 }).format(12345));
  assert.equal(formatCount(countUpValue(12345, 1), 'NGN'), new Intl.NumberFormat('en-NG', { style: 'currency', currency: 'NGN', maximumFractionDigits: 0 }).format(12345));
  assert.equal(countUpValue(12345, 0, true), 12345);
  assert.equal(countUpValue(-200, 1), -200);
});
// Run the real component effects with the same stateful hook driver used by
// assistant-components, plus a deterministic animation clock and DOM adapters.
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import ts from 'typescript';
import { createRequire } from 'node:module';
const nativeRequire = createRequire(import.meta.url);
function mountedDriver() {
  const state = [], dependencies = [], effects = [], cleanups = [];
  let cursor = 0;
  const hooks = { ...React,
    useState(initial) { const index = cursor++; if (!(index in state)) state[index] = initial; return [state[index], next => { state[index] = typeof next === 'function' ? next(state[index]) : next; }]; },
    useRef(value) { const index = cursor++; if (!(index in state)) state[index] = { current: value }; return state[index]; },
    useEffect(effect, deps) { const index = cursor++; if (!dependencies[index] || deps.some((value, i) => value !== dependencies[index][i])) { dependencies[index] = deps; effects.push(() => { cleanups[index]?.(); cleanups[index] = effect(); }); } },
  };
  const output = ts.transpileModule(readFileSync(new URL('../src/components/motion.tsx', import.meta.url), 'utf8'), { compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX, target: ts.ScriptTarget.ES2022 } }).outputText;
  const module = {};
  new Function('require', 'exports', output)(name => name === 'react' ? hooks : name === '../lib/motion' ? { countUpValue, staggerDelay } : nativeRequire(name), module);
  return { module, render(component, props) { cursor = 0; return component(props); }, flush() { for (const effect of effects.splice(0)) effect(); }, unmount() { for (const cleanup of cleanups) cleanup?.(); } };
}
function motionEnvironment(reduced, run) {
  const saved = Object.fromEntries(['window', 'document', 'requestAnimationFrame', 'cancelAnimationFrame', 'getComputedStyle', 'MutationObserver'].map(key => [key, globalThis[key]]));
  let nextFrame = 0, observer;
  const frames = new Map();
  globalThis.window = { matchMedia: () => ({ matches: reduced, addEventListener() {}, removeEventListener() {} }) };
  globalThis.document = { documentElement: {} };
  globalThis.getComputedStyle = () => ({ getPropertyValue: () => '320ms' });
  globalThis.requestAnimationFrame = callback => { frames.set(++nextFrame, callback); return nextFrame; };
  globalThis.cancelAnimationFrame = id => frames.delete(id);
  globalThis.MutationObserver = class { constructor(callback) { observer = callback; } observe() {} disconnect() {} };
  try { run({ frames, tick(time) { const batch = [...frames.values()]; frames.clear(); batch.forEach(callback => callback(time)); }, mutate() { observer?.(); } }); }
  finally { for (const [key, value] of Object.entries(saved)) if (value === undefined) delete globalThis[key]; else globalThis[key] = value; }
}
const html = tree => renderToStaticMarkup(tree);
test('mounted CountUp stays final and schedules no frames with reduced motion', () => {
  motionEnvironment(true, ({ frames }) => {
    const d = mountedDriver();
    const props = { value: 12345, format: value => formatCount(value, 'NGN') };
    d.render(d.module.CountUp, props); d.flush();
    assert.equal(frames.size, 0);
    assert.ok(html(d.render(d.module.CountUp, props)).includes(formatCount(12345, 'NGN')));
    d.unmount();
  });
});
test('mounted CountUp reaches formatted final value and never recounts unchanged or changed values', () => {
  motionEnvironment(false, ({ frames, tick }) => {
    const d = mountedDriver();
    const props = { value: 12345, format: value => formatCount(value, 'NGN') };
    d.render(d.module.CountUp, props); d.flush();
    assert.equal(frames.size, 1);
    assert.match(html(d.render(d.module.CountUp, props)), />₦0</);
    tick(performance.now() + 400);
    assert.equal(frames.size, 0);
    const final = html(d.render(d.module.CountUp, props));
    assert.ok(final.includes(`>${formatCount(12345, 'NGN')}<`));
    d.flush(); assert.equal(frames.size, 0);
    const changed = html(d.render(d.module.CountUp, { ...props, value: 99999 })); d.flush();
    assert.ok(changed.includes(`>${formatCount(99999, 'NGN')}<`));
    assert.equal(frames.size, 0);
    d.unmount();
  });
});
function staggerContainer(size) {
  return { children: Array.from({ length: size }, () => ({ delay: null, added: 0, style: { setProperty(name, value) { this.owner.delay = value; } }, classList: { add() { this.owner.added++; }, remove() {} }, addEventListener() {} })) };
}
function bindChildren(container) { container.children.forEach(child => { child.style.owner = child; child.classList.owner = child; }); return container; }
test('mounted useStagger disables all work for reduced motion', () => {
  motionEnvironment(true, () => {
    const d = mountedDriver(), container = bindChildren(staggerContainer(10));
    const root = { current: { querySelectorAll: () => [container] } };
    d.render(() => d.module.useStagger(root)); d.flush();
    assert.ok(container.children.every(child => child.delay === null && child.added === 0));
    d.unmount();
  });
});
test('mounted useStagger decorates first populated batch once and ignores filter mutations', () => {
  motionEnvironment(false, ({ mutate }) => {
    const d = mountedDriver(), container = bindChildren(staggerContainer(0));
    const root = { current: { querySelectorAll: () => [container] } };
    d.render(() => d.module.useStagger(root)); d.flush();
    container.children = bindChildren(staggerContainer(10)).children; mutate();
    assert.deepEqual(container.children.map(child => child.delay), ['0ms', '30ms', '60ms', '90ms', '120ms', '150ms', '180ms', '210ms', '240ms', '240ms']);
    mutate(); assert.ok(container.children.every(child => child.added === 1));
    container.children = bindChildren(staggerContainer(3)).children; mutate();
    assert.ok(container.children.every(child => child.added === 0));
    d.unmount();
  });
});
