// Behaviour tests for site/assets/docs-search.js and site.js with a tiny fake DOM.
// No dependencies, except python3 for the documentation index. Run: node scripts/test_site_js.js
'use strict';
const assert = require('assert');
const fs = require('fs');
const os = require('os');
const path = require('path');
const { execFileSync } = require('child_process');
const vm = require('vm');

const site = path.join(__dirname, '..', 'site');
const read = (f) => fs.readFileSync(path.join(site, f), 'utf8');

let focused = null;
class El {
  constructor(tag) {
    this.tagName = String(tag).toUpperCase();
    this.children = [];
    this.attrs = {};
    this.listeners = {};
    this.value = '';
    this.hidden = false;
    this.textContent = '';
    this.classes = new Set();
    this.classList = {
      add: (c) => this.classes.add(c),
      remove: (...cs) => cs.forEach((c) => this.classes.delete(c)),
      toggle: (c, on) => (on ? this.classes.add(c) : this.classes.delete(c)),
    };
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
  focus() { focused = this; }
  blur() { this.blurred = true; }
}

function run(file, window, hidden, index) {
  const ids = {};
  const byId = (id) => {
    if (!ids[id]) { ids[id] = new El('div'); ids[id].hidden = hidden.includes(id); }
    return ids[id];
  };
  const head = new El('head');
  head.appendChild = (s) => {
    window.CCSHELF_DOCS_INDEX = index || { pages: [{ u: 'design/security.html', t: 'Security', g: '', s: [['reqs', 'Security requirements', 'text']] }] };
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

// ---- What the search finds. Kinds: 0 guide, 1 reference, 2 design note, 3 record.
const filler = Array.from({ length: 30 }, (_, i) => ['f' + i, 'Filler ' + i, 'zebra']);
const INDEX = { pages: [
  { u: 'design/security.html', t: 'Security and policy', k: 2, d: 'Rules.', s: [
    ['', '', 'Uninstall notes for designers.'], ['bundles', 'Setting things', 'A claude plugin in the settings file.']] },
  { u: 'decisions.html', t: 'Decision log', k: 3, d: '', s: [
    ['d-1', 'D-1: uninstall, join an organization, safe settings change', 'record'], ['d-2', 'D-2: words', 'A skill can uninstall a thing.']] },
  { u: 'guides/a.html', t: 'Take it off your machine', k: 0, d: '', s: [['un', 'Uninstall', 'Delete the files.'], ['config', 'What changes', 'It leaves your settings alone.']] },
  { u: 'guides/b.html', t: 'Is this secure?', k: 0, d: 'For reviewers.', s: [] },
  { u: 'guides/c.html', t: 'Compare with the claude plugin command', k: 0, d: '', s: [] },
  { u: 'guides/d.html', t: 'Join an organization', k: 0, d: '', s: [['policies', 'Policies', 'constructor']] },
  { u: 'filler.html', t: 'Animals', k: 2, d: '', s: filler },
] };
function find(q, index) {
  const win = { location: { href: '', hash: '' } };
  const id = run('assets/docs-search.js', win, ['dsearch', 'docs-results', 'docs-note', 'docs-more'], index || INDEX);
  id('docs-q').value = q;
  id('docs-q').dispatch('input');
  const urls = () => id('docs-list').querySelectorAll('a').map((a) => a.href);
  return { id, urls, status: id('docs-status').textContent };
}
for (const [q, url] of [
  ['does it change my settings', 'guides/a.html#config'],
  ['How is it different from claude plugin?', 'guides/c.html'],
  ['is it safe', 'guides/b.html'],
  ['remove', 'guides/a.html#un'],
  ['uninstall', 'guides/a.html#un'],
  ['join my org', 'guides/d.html'],
  ['joining organizations', 'guides/d.html'],
  ['policy', 'guides/d.html#policies'],
  ["why can't I uninstall", 'guides/a.html#un'],
  ['why doesn\u2019t it join', 'guides/d.html'],
]) {
  assert.strictEqual(find(q).urls()[0], url, 'first result for "' + q + '"');
}
assert.strictEqual(find("it doesn't uninstall").id('docs-note').hidden, true, 'a negation is not a missing word');
// A word inside another word is not a match for a short query word.
assert.ok(!find('un').urls().includes('design/security.html#bundles'));
// Only small words: they are searched for as they are. Names of object members are plain words.
assert.ok(find('is').urls().length > 0, 'a query of small words is not empty');
assert.deepStrictEqual(find('constructor').urls(), ['guides/d.html#policies']);
assert.strictEqual(find('__proto__ xyzzy').status, 'No results.');

// When nothing has every word, the closest results come first and the list says so.
let f = find('zebra uninstall machine');
assert.strictEqual(f.urls()[0], 'guides/a.html#un', 'most matched words first');
assert.strictEqual(f.id('docs-note').hidden, false);
assert.ok(/No section has all of these words/.test(f.id('docs-note').textContent) && /partial results/.test(f.status), f.status);
assert.strictEqual(find('uninstall').id('docs-note').hidden, true);

// A chance match in a record does not hide the guide, and stays in the list. It does hide lesser partial matches.
f = find('uninstall skill');
assert.strictEqual(f.urls()[0], 'guides/a.html#un', f.urls().join());
assert.ok(f.urls().includes('decisions.html#d-2') && !f.urls().includes('decisions.html#d-1'), f.urls().join());
assert.strictEqual(f.id('docs-note').hidden, true, 'one section has both words');

// Every result can be reached, 12 at a time, and the focus moves to the first new one.
f = find('zebra');
assert.strictEqual(f.urls().length, 12);
assert.strictEqual(f.id('docs-more').hidden, false);
f.id('docs-more').dispatch('click');
assert.strictEqual(f.urls().length, 24);
assert.strictEqual(focused, f.id('docs-list').querySelectorAll('a')[12], 'focus on the first new result');
f.id('docs-more').dispatch('click');
assert.strictEqual(new Set(f.urls()).size, 30);
assert.strictEqual(f.id('docs-more').hidden, true);

// ---- Questions of readers against the index of the real documentation.
{
  const out = fs.mkdtempSync(path.join(os.tmpdir(), 'ccshelf-docs-'));
  let index;
  try {
    const args = ['-I', path.join(__dirname, 'build_docs.py'), '--out', out];
    // Windows has "python", and there "python3" can be a stub that does nothing.
    execFileSync(process.platform === 'win32' ? 'python' : 'python3', args, { stdio: ['ignore', 'ignore', 'inherit'] });
    const win = {};
    vm.runInNewContext(fs.readFileSync(path.join(out, 'docs', 'search-index.js'), 'utf8'), { window: win });
    index = win.CCSHELF_DOCS_INDEX;
  } finally {
    fs.rmSync(out, { recursive: true, force: true });
  }
  const plugin = 'guides/ccshelf-and-plugin.html', safe = 'guides/security-review.html', start = 'getting-started.html';
  const accounts = start + '#8-more-than-one-claude-account', skill = start + '#turn-a-skill-off-in-one-profile';
  for (const [q, url] of [
    ["what does it do that /plugin doesn't", plugin],
    ['difference from /plugin', plugin],
    ['turn a skill off', skill],
    ['disable a skill', skill],
    ['--skill-off', skill],
    ['use two claude accounts', accounts],
    ['multiple accounts', accounts],
    ['go back to my original login', accounts],
    ['does it change my settings.json', safe + '#does-ccshelf-change-settings-json'],
    ['is this safe to install at work', safe],
    ['is it safe', safe],
    ['what data does it send telemetry', safe + '#which-hosts-ccshelf-contacts-and-when'],
    ['how do I remove it completely', 'guides/uninstall.html'],
    ['uninstall', 'guides/uninstall.html'],
    ['keep my own MCP server', start + '#7-use-your-own-mcp-servers-in-a-personal-profile'],
    ['tab completion bash', 'reference/cli.html#ccshelf-completion'],
    ['run in CI without prompts', 'guides/scripting.html'],
    ['exit code trust required', 'guides/scripting.html#exit-codes'],
    ['strictKnownMarketplaces', safe + '#what-your-organization-controls'],
    // Exact terms still find the design notes and records.
    ['SR2', 'decisions.html#s-08'],
    ['D-39', 'design/release.html#end-user-installers-d-39'],
    ['shell-init', 'reference/cli.html#ccshelf-shell-init'],
    ['routing eval', 'research/routing-eval-protocol.html'],
  ]) {
    assert.strictEqual(find(q, index).urls()[0], url, 'first result for "' + q + '"');
  }
}

// ---- The header menu.
{
  const win = { location: { hash: '' }, matchMedia: () => ({ matches: true }), localStorage: { getItem: () => null } };
  const id = run('assets/site.js', win, ['menu-toggle']);
  const btn = id('menu-toggle');
  const open = () => btn.getAttribute('aria-expanded') === 'true' && id('site-nav').classes.has('is-open');
  assert.ok(!btn.hidden && !open(), 'the script shows the button, closed');
  btn.dispatch('click');
  assert.ok(open(), 'a press opens it');
  id('site-nav').dispatch('keydown', { key: 'Escape' });
  assert.ok(!open() && focused === btn, 'Escape closes it and returns the focus');
  btn.dispatch('click');
  id('site-nav').dispatch('click', { target: new El('a') });
  assert.ok(!open(), 'following a link closes it');
  assert.strictEqual(id('theme-toggle').textContent, 'Use light theme', 'the theme button says what it does');
}

// The profile picker is useless without the script, so only the script shows it.
assert.ok(/<fieldset class="picker" id="picker" hidden>/.test(read('index.html')), 'the picker ships hidden');
assert.ok(read('assets/site.css').includes('.picker[hidden] { display: none; }'), 'CSS keeps the picker hidden');
const window = { location: { hash: '' }, matchMedia: () => ({ matches: true }), localStorage: { getItem: () => null } };
vm.runInNewContext(read('assets/demo-data.js'), { window });
const byId = run('assets/site.js', window, ['picker']);
assert.strictEqual(byId('picker').hidden, false, 'the script shows the picker');

console.log('site script tests passed');
