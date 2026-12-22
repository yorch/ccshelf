// Behaviour tests for site/assets/docs-search.js and site.js with a tiny fake DOM.
// No dependencies. Run: node scripts/test_site_js.js
'use strict';
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const site = path.join(__dirname, '..', 'site');
const read = (f) => fs.readFileSync(path.join(site, f), 'utf8');

class El {
  constructor(tag) {
    this.tagName = String(tag).toUpperCase();
    this.children = [];
    this.attrs = {};
    this.listeners = {};
    this.value = '';
    this.hidden = false;
    this.textContent = '';
    this.classList = { add() {}, remove() {}, toggle() {} };
  }
  get firstChild() { return this.children[0] || null; }
  appendChild(n) { this.children.push(n); return n; }
  removeChild(n) { this.children = this.children.filter((c) => c !== n); return n; }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  addEventListener(ev, fn) { (this.listeners[ev] = this.listeners[ev] || []).push(fn); }
  dispatch(type, props) {
    const ev = Object.assign({ type, target: this, button: 0, preventDefault() {} }, props);
    (this.listeners[type] || []).forEach((fn) => fn(ev));
  }
  contains(n) { return n === this || this.children.some((c) => c.contains && c.contains(n)); }
  closest(sel) { return this.tagName === sel.toUpperCase() ? this : null; }
  querySelector() { return null; }
  querySelectorAll(sel) {
    const out = [];
    const walk = (n) => n.children.forEach((c) => { if (c.tagName === sel.toUpperCase()) out.push(c); walk(c); });
    walk(this);
    return out;
  }
  focus() {}
  blur() { this.blurred = true; }
}

function run(file, window, hidden) {
  const ids = {};
  const byId = (id) => {
    if (!ids[id]) { ids[id] = new El('div'); ids[id].hidden = hidden.includes(id); }
    return ids[id];
  };
  const head = new El('head');
  head.appendChild = (s) => {
    window.CCSHELF_DOCS_INDEX = { pages: [{ u: 'design/security.html', t: 'Security', g: '', s: [['reqs', 'Security requirements', 'text']] }] };
    s.onload();
  };
  const document = {
    readyState: 'complete', head, body: new El('body'), documentElement: new El('html'),
    getElementById: byId,
    createElement: (t) => new El(t),
    createTextNode: () => new El('#text'),
    querySelectorAll: () => [],
    addEventListener() {},
  };
  window.document = document;
  vm.runInNewContext(read(file), { window, document, navigator: {} }, { timeout: 10000 });
  return byId;
}

function search() {
  const window = { location: { href: '', hash: '' } };
  const byId = run('assets/docs-search.js', window, ['dsearch', 'docs-results']);
  const input = byId('docs-q');
  input.value = 'security';
  input.dispatch('input');
  assert.strictEqual(byId('docs-results').hidden, false, 'results open');
  return { window, byId, input };
}

// Enter opens the first result and takes the list off the page.
let s = search();
s.input.dispatch('keydown', { key: 'Enter' });
assert.ok(s.window.location.href !== '', 'Enter follows the first result');
assert.strictEqual(s.byId('docs-results').hidden, true, 'Enter closes the results');
assert.ok(s.input.blurred, 'Enter leaves the search box');

// So does a click on a result; a click that opens a new tab does not.
s = search();
const link = s.byId('docs-list').querySelectorAll('a')[0];
s.byId('docs-list').dispatch('click', { target: link, ctrlKey: true });
assert.strictEqual(s.byId('docs-results').hidden, false, 'a modified click keeps the results');
s.byId('docs-list').dispatch('click', { target: link });
assert.strictEqual(s.byId('docs-results').hidden, true, 'a click closes the results');

// The profile picker is useless without the script, so only the script shows it.
assert.ok(/<fieldset class="picker" id="picker" hidden>/.test(read('index.html')), 'the picker ships hidden');
assert.ok(read('assets/site.css').includes('.picker[hidden] { display: none; }'), 'CSS keeps the picker hidden');
const window = { location: { hash: '' }, matchMedia: () => ({ matches: true }), localStorage: { getItem: () => null } };
vm.runInNewContext(read('assets/demo-data.js'), { window });
const byId = run('assets/site.js', window, ['picker']);
assert.strictEqual(byId('picker').hidden, false, 'the script shows the picker');

console.log('site script tests passed');
