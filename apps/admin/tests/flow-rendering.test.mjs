import test from 'node:test';
import assert from 'node:assert/strict';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { StaticRouter } from 'react-router-dom';
import ts from 'typescript';
import { readFileSync, existsSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { createRequire } from 'node:module';
import { runInThisContext } from 'node:vm';
import { fileURLToPath } from 'node:url';
const require = createRequire(import.meta.url), cache = new Map();
// Load actual TSX components in Node, omitting only CSS imports.
function component(filename) {
  if (cache.has(filename)) return cache.get(filename);
  const exports = {}; cache.set(filename, exports);
  const { outputText } = ts.transpileModule(readFileSync(filename, 'utf8'), { compilerOptions: {module:ts.ModuleKind.CommonJS,jsx:ts.JsxEmit.ReactJSX,target:ts.ScriptTarget.ES2022} });
  runInThisContext('(function(require,exports){' + outputText + '\n})', {filename})(specifier => {
    if (specifier.endsWith('.css')) return {};
    if (!specifier.startsWith('.')) return require(specifier);
    const path = resolve(dirname(filename), specifier);
    const source = [path, path + '.tsx', path + '.ts'].find(existsSync);
    assert.ok(source, `Missing component ${specifier}`);
    return component(source);
  }, exports);
  return exports;
}
const root = fileURLToPath(new URL('../src/components/flow-studio/', import.meta.url));
const { JourneyPreview } = component(resolve(root, 'JourneyPreview.tsx'));
const { ModeEditor } = component(resolve(root, 'ModeEditor.tsx'));
const step = {key:'question',kind:'question',title:'Your request',text:'What do you need?',help:'Choose a service',required:true,locked:false,answer_type:'text',source:'',options:[],next:'handoff',failure:'handoff'};
const draft = {name:'Service desk',mode:'guided_questions',purpose:'Help customers',start:'question',steps:[step,{...step,key:'handoff',kind:'handoff',title:'Human support',text:'A colleague will help.'}]};
const noop = () => {};
const props = {draft,previewMode:'chat',scenario:'normal',lines:[],busy:false,dirty:false,answer:'',error:'',onPreviewMode:noop,onScenario:noop,onAnswer:noop,onStart:noop,onSend:noop,canControlledTest:false,onControlledTest:noop};
test('starting simulation renders returned runtime messages as shared WhatsApp bubbles', () => {
  const preview = {session_id:'preview',current_step:'question',turn:'one',flow_screen:'',cart:[],result:{status:'active',messages:[{type:'buttons',text:'Which service?',options:[{id:'help',label:'Get help'}]}]}};
  const html = renderToStaticMarkup(createElement(JourneyPreview,{...props,preview,lines:preview.result.messages.map(message => ({from:'bot',message}))}));
  assert.match(html,/wa-bubble/); assert.match(html,/Which service\?/); assert.match(html,/Get help/);
  assert.doesNotMatch(html,/>Start preview</); assert.match(html,/Happy path/);
  assert.doesNotMatch(html,/>Flow<\/button>/);
  const flow = renderToStaticMarkup(createElement(JourneyPreview,{...props,draft:{...draft,mode:'whatsapp_flow'}}));
  assert.match(flow,/>Flow<\/button>/);
});
test('AI editor names API limitations and retains knowledge and handoff access', () => {
  const html = renderToStaticMarkup(createElement(StaticRouter,{location:"/journeys"},createElement(ModeEditor,{draft:{...draft,mode:'ai'},editable:true,onChange:noop,onSelectStep:noop,selected:'question',advanced:null,inspector:null})));
  assert.match(html,/Persona, instructions and editable AI guardrails are not available/);
  assert.match(html,/href="\/knowledge"/); assert.match(html,/A colleague will help\./);
});
test('Flow screens exclude unsupported entry menus and retain supported input fields', () => {
  const html = renderToStaticMarkup(createElement(StaticRouter,{location:"/journeys"},createElement(ModeEditor,{draft:{...draft,mode:'whatsapp_flow',steps:[{...step,key:'entry',kind:'entry_menu',title:'Unsupported menu'},step]},editable:true,onChange:noop,onSelectStep:noop,selected:'question',advanced:null,inspector:null})));
  assert.match(html,/Screen title/); assert.match(html,/Input component/); assert.match(html,/Date picker/);
  assert.doesNotMatch(html,/Unsupported menu/);
});

const { WhatsAppFlowSheet } = component(resolve(root, '../whatsapp/WhatsAppFlowSheet.tsx'));
const flowScreen = (id, children) => ({ id, title: id === 'FINISH' ? 'Complete' : 'Request', data: { has_error: { type: 'boolean', __example__: false } }, layout: { children: [{ type: 'Form', name: 'form', children }] } });
const flowQuestion = flowScreen('QUESTION', [
  { type: 'TextSubheading', text: 'Choose your item' },
  { type: 'TextBody', text: '${data.prompt}', markdown: true },
  { type: 'TextBody', text: '${data.error}', visible: '${data.has_error}', 'font-weight': 'bold' },
  { type: 'TextCaption', text: 'Choose one available item' },
  { type: 'RadioButtonsGroup', name: 'answer', label: 'Item', required: true, 'data-source': '${data.options}' },
  { type: 'Footer', label: 'Next', 'left-caption': 'Your cart', 'right-caption': '${data.total}', 'on-click-action': { name: 'data_exchange' } },
]);
const renderFlow = (screen, screenData = {}) => renderToStaticMarkup(createElement(WhatsAppFlowSheet, { compilation: { screens: [screen] }, screenId: screen.id, screenData, busy: false, submit: noop }));
test('Flow preview renders hierarchy, safe markdown, real option descriptions and footer captions', () => {
  const html = renderFlow(flowQuestion, { prompt: '**Available** _today_ ~~old~~ <script>unsafe</script>', has_error: false, error: 'Hidden error', options: [{ id: 'sku-1', title: 'Cotton shirt', description: 'NGN 12,000 · In stock' }], total: 'NGN 12,000' });
  assert.match(html, /<h3>Choose your item<\/h3>/);
  assert.match(html, /<strong>Available<\/strong>/);
  assert.match(html, /<em>today<\/em>/);
  assert.match(html, /<s>old<\/s>/);
  assert.match(html, /&lt;script&gt;unsafe&lt;\/script&gt;/);
  assert.doesNotMatch(html, /Hidden error|role="alert"/);
  assert.match(html, /wa-flow-caption/);
  assert.match(html, /wa-flow-option-copy/);
  assert.match(html, /NGN 12,000 · In stock/);
  assert.match(html, /wa-flow-footer-captions/);
  assert.match(html, />Next<\/button>/);
  assert.match(html, /preview only/);
});
test('Flow preview shows boolean-bound validation errors and hides false components', () => {
  const html = renderFlow(flowQuestion, { prompt: 'Choose again', has_error: true, error: 'Select an available item', options: [] });
  assert.match(html, /font-weight:700[^>]*role="alert">Select an available item/);
  const hidden = renderFlow(flowScreen('QUESTION', [{ type: 'TextBody', text: 'Never shown', visible: false }, { type: 'TextBody', text: 'Always shown' }]));
  assert.doesNotMatch(hidden, /Never shown/);
  assert.match(hidden, /Always shown/);
});
test('Flow preview renders terminal confirmation and complete Done action', () => {
  const html = renderFlow(flowScreen('FINISH', [{ type: 'TextHeading', text: 'Request received' }, { type: 'TextBody', text: '${data.prompt}' }, { type: 'TextCaption', text: "We'll message you in this chat" }, { type: 'Footer', label: 'Done', 'on-click-action': { name: 'complete', payload: {} } }]), { prompt: 'Order SYNTHETIC-42 received' });
  assert.match(html, /<h2>Request received<\/h2>/);
  assert.match(html, /Order SYNTHETIC-42 received/);
  assert.match(html, /We&#x27;ll message you in this chat/);
  assert.match(html, />Done<\/button>/);
});
test('Flow preview renders dropdown descriptions, date picker and text input', () => {
  const html = renderFlow(flowScreen('QUESTION', [{ type: 'Dropdown', name: 'answer', label: 'Product', required: true, 'data-source': [{ id: 'sku-2', title: 'Linen shirt', description: 'In stock' }] }, { type: 'DatePicker', name: 'date', label: 'Delivery date' }, { type: 'TextInput', name: 'email', label: 'Email', 'input-type': 'email' }, { type: 'Footer', label: 'Submit' }]));
  assert.match(html, /<select name="answer" required=""/);
  assert.match(html, /Linen shirt — In stock/);
  assert.match(html, /type="date"/);
  assert.match(html, /type="email"/);
});

test('Flow preview supports basic markdown lists and safe links with combined emphasis', () => {
  const html = renderFlow(flowScreen('QUESTION', [{ type: 'TextBody', markdown: true, text: '***Important***\n- First\n- Second\n1. Third\n2. Fourth\n[Help](https://example.test/help)\n[Unsafe](javascript:alert)' }]));
  assert.match(html, /<strong><em>Important<\/em><\/strong>/);
  assert.match(html, /<ul><li>First<\/li><li>Second<\/li><\/ul>/);
  assert.match(html, /<ol start="1"><li>Third<\/li><li>Fourth<\/li><\/ol>/);
  assert.match(html, /href="https:\/\/example.test\/help" target="_blank" rel="noopener noreferrer">Help<\/a>/);
  assert.doesNotMatch(html, /href="javascript:/);
});
test('standalone compiled preview resolves screen examples without runtime overrides', () => {
  const screen = flowScreen('QUESTION', [{ type: 'TextBody', text: '${data.prompt}' }, { type: 'RadioButtonsGroup', label: 'Item', name: 'answer', 'data-source': '${data.options}' }]);
  screen.data.prompt = { type: 'string', __example__: 'Example question' };
  screen.data.options = { type: 'array', __example__: [{ id: 'one', title: 'Example option' }] };
  const html = renderFlow(screen);
  assert.match(html, /Example question/);
  assert.match(html, /Example option/);
});
