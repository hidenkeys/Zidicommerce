import test from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { readFileSync } from 'node:fs';
import { readTheme, persistTheme, resolveTheme, applyTheme } from '../src/lib/theme.ts';
const storage = () => { const map = new Map(); return { getItem: k => map.get(k) ?? null, setItem: (k,v) => map.set(k,v) }; };
function root() { return { classList: { toggle(name, on) { this[name] = on; } }, dataset: {}, style: {} }; }
test('theme defaults to System, persists per user and remembers last used preference', () => {
  const s = storage(); assert.equal(readTheme(s, 'one'), 'system');
  persistTheme(s, 'one', 'dark'); assert.equal(readTheme(s, 'one'), 'dark');
  assert.equal(readTheme(s, 'two'), 'system'); assert.equal(readTheme(s), 'dark');
  persistTheme(s, 'one', 'system'); assert.equal(readTheme(s), 'system');
  s.setItem('zidi-theme:one', 'invalid'); assert.equal(readTheme(s, 'one'), 'system');
  const denied = { getItem() { throw Error(); }, setItem() { throw Error(); } };
  assert.equal(readTheme(denied, 'one'), 'system'); assert.doesNotThrow(() => persistTheme(denied, 'one', 'dark'));
});
test('System resolves live OS values; explicit preferences win', () => {
  assert.equal(resolveTheme('system', true), 'dark'); assert.equal(resolveTheme('system', false), 'light');
  assert.equal(resolveTheme('light', true), 'light'); assert.equal(resolveTheme('dark', false), 'dark');
});
test('theme updates html class, data-theme and native color scheme in both directions', () => {
  const r = root(); applyTheme(r, 'dark'); assert.equal(r.classList.dark, true); assert.equal(r.dataset.theme, 'dark'); assert.equal(r.style.colorScheme, 'dark');
  applyTheme(r, 'light'); assert.equal(r.classList.dark, false); assert.equal(r.dataset.theme, 'light'); assert.equal(r.style.colorScheme, 'light');
});
test('prepaint script matches resolver including blocked storage and invalid preferences', () => {
  const html = readFileSync(new URL('../index.html', import.meta.url), 'utf8');
  const code = html.match(/<script>([\s\S]*?)<\/script>/)[1];
  for (const pref of ['system', 'light', 'dark', 'invalid', null]) for (const dark of [false,true]) {
    const r = root(); vm.runInNewContext(code, { localStorage: {getItem: () => pref}, matchMedia: () => ({matches:dark, addEventListener() {}}), document: {documentElement:r} });
    assert.equal(r.dataset.theme, resolveTheme(pref === 'light' || pref === 'dark' ? pref : 'system',dark));
  }
  const r = root(); vm.runInNewContext(code, { localStorage: {getItem() {throw Error();}}, matchMedia: () => ({matches:true, addEventListener() {}}), document: {documentElement:r} }); assert.equal(r.dataset.theme,'dark');
});

test('prepaint System updates live even on signed-out screens and explicit choice suppresses it', () => {
  const code = readFileSync(new URL('../index.html', import.meta.url), 'utf8').match(/<script>([\s\S]*?)<\/script>/)[1];
  for (const preference of ['system', 'light', 'dark']) {
    const r = root(); let change;
    vm.runInNewContext(code, { localStorage: {getItem: () => preference}, matchMedia: () => ({matches:false, addEventListener: (event, callback) => { change = callback; }}), document: {documentElement:r} });
    change({matches:true}); assert.equal(r.dataset.theme, preference === 'light' ? 'light' : 'dark');
    change({matches:false}); assert.equal(r.dataset.theme, preference === 'dark' ? 'dark' : 'light');
  }
});
