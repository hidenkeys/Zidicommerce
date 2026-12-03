import test from 'node:test';
import assert from 'node:assert/strict';
import React from 'react';
import ts from 'typescript';
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
const nativeRequire = createRequire(import.meta.url);
const compiled = ts.transpileModule(readFileSync(new URL('../src/components/GoogleSignIn.tsx', import.meta.url), 'utf8'), { compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX, target: ts.ScriptTarget.ES2022 } }).outputText;
const flush = () => new Promise(resolve => setImmediate(resolve));
function harness({ enabled = true, response, failure, scriptFailure = false } = {}) {
  const state = [], deps = [], effects = []; let cursor = 0, initialize, providerCalls = 0;
  const rendered = [], posts = [], tokens = [], navigation = [];
  const element = { replaceChildren() {}, getBoundingClientRect: () => ({ width: 320 }) };
  const hooks = { ...React,
    useRef(initial) { const i = cursor++; return state[i] ??= { current: initial === null ? element : initial }; },
    useState(initial) { const i = cursor++; if (!(i in state)) state[i] = initial; return [state[i], value => { state[i] = value; }]; },
    useEffect(effect, values) { const i = cursor++; if (!deps[i] || values.some((v, j) => v !== deps[i][j])) { deps[i] = values; effects.push(effect); } },
  };
  const id = { initialize(options) { initialize = options; }, renderButton(_, options) { rendered.push(options); } };
  const win = { google: scriptFailure ? undefined : { accounts: { id } } };
  const doc = { documentElement: { dataset: { theme: 'dark' } }, querySelector: () => null,
    createElement() { const listeners = {}; return { addEventListener(name, fn) { listeners[name] = fn; }, listeners }; },
    head: { appendChild(script) { queueMicrotask(() => script.listeners.error()); } },
  };
  const navigate = (...args) => navigation.push(args);
  const exports = {};
  const observer = class { observe() {} disconnect() {} };
  new Function('require', 'exports', 'window', 'document', 'MutationObserver', 'ResizeObserver', compiled)(name => {
    if (name === 'react') return hooks;
    if (name === 'react-router-dom') return { useNavigate: () => navigate };
    if (name === '../api/client') return {
      apiGet: async () => { providerCalls++; return { data: { google: { enabled, client_id: 'client' } } }; },
      apiPost: async (...args) => { posts.push(args); if (failure) throw new Error(failure); return { data: response }; },
      setStoredToken: token => tokens.push(token),
    };
    if (name === '../lib/theme' || name.endsWith('.css')) return {};
    return nativeRequire(name);
  }, exports, win, doc, observer, observer);
  return {
    render(mode = 'login') { cursor = 0; const tree = exports.GoogleSignIn({ mode, nextPath: '/orders?open=1' }); for (const effect of effects.splice(0)) effect(); return tree; },
    callback() { initialize.callback({ credential: 'id-token' }); },
    get providerCalls() { return providerCalls; }, rendered, posts, tokens, navigation,
  };
}
test('disabled and failed Google providers remain hidden', async () => {
  for (const options of [{ enabled: false }, { scriptFailure: true }]) {
    const h = harness(options); assert.equal(h.render(), null); await flush(); assert.equal(h.render(), null);
    assert.equal(h.providerCalls, 1); assert.equal(h.rendered.length, 0);
  }
});
test('Google login stores the token and preserves the requested destination', async () => {
  const h = harness({ response: { access_token: 'session-token', created: false, user: { organization_id: 'org' } } });
  h.render(); await flush(); h.render();
  assert.deepEqual(h.rendered[0], { theme: 'filled_black', text: 'signin_with', size: 'large', width: 320 });
  h.callback(); h.callback(); await flush();
  assert.deepEqual(h.posts, [['/auth/google', { credential: 'id-token' }]]);
  assert.deepEqual(h.tokens, ['session-token']);
  assert.deepEqual(h.navigation, [['/orders?open=1', { replace: true }]]);
  h.render(); assert.equal(h.providerCalls, 1);
});
test('Google registration and users without a workspace go to setup', async () => {
  for (const [created, org] of [[true, 'org'], [false, null], [false, '00000000-0000-0000-0000-000000000000']]) {
    const h = harness({ response: { access_token: 'token', created, user: { organization_id: org } } });
    h.render('register'); await flush(); h.render('register'); h.callback(); await flush();
    assert.equal(h.rendered[0].text, 'continue_with');
    assert.deepEqual(h.navigation, [['/setup', { replace: true }]]);
  }
});
test('Google errors are inline and do not save a token or navigate', async () => {
  const h = harness({ failure: 'User account is not active' });
  h.render(); await flush(); h.render(); h.callback(); await flush();
  const tree = h.render();
  const alert = tree.props.children.find(child => child?.props?.role === 'alert');
  assert.equal(alert.props.children, 'User account is not active');
  assert.deepEqual(h.tokens, []); assert.deepEqual(h.navigation, []);
});
