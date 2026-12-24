// Test harness for templates/app.js: a tiny fake DOM, no dependencies.
// Usage: node harness.js <app.js> < input.json > output.json
// Input: {catalog: {...}, hash: "tag=x", click: ["Overlaps"]}
'use strict';
const fs = require('fs');
const vm = require('vm');

class El {
  constructor(tag) {
    this.tagName = String(tag).toUpperCase();
    this.children = [];
    this.attrs = {};
    this.listeners = {};
    this.className = '';
    this._text = '';
    this._value = '';
  }
  get firstChild() { return this.children[0] || null; }
  appendChild(n) { this.children.push(n); return n; }
  removeChild(n) { this.children = this.children.filter((c) => c !== n); return n; }
  contains(n) { return n === this || this.children.some((c) => c.contains(n)); }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  addEventListener(ev, fn) { (this.listeners[ev] = this.listeners[ev] || []).push(fn); }
  focus() { active = this; }
  get textContent() { return this._text + this.children.map((c) => c.textContent).join(''); }
  set textContent(v) { this.children = []; this._text = String(v); }
  get value() { return this._value; }
  set value(v) {
    if (this.tagName === 'SELECT' && v !== '' && !this.children.some((o) => o._value === v)) { this._value = ''; return; }
    this._value = String(v);
  }
}

const ids = {};
const body = new El('body');
let active = body;
const winListeners = {};
function byId(id) {
  if (!ids[id]) {
    ids[id] = new El(id.startsWith('f-') ? 'select' : 'div');
    // The template ships these hidden.
    ids[id].hidden = id === 'controls' || id === 'hint';
  }
  return ids[id];
}

function walk(node, fn) { fn(node); node.children.forEach((c) => walk(c, fn)); }

const input = JSON.parse(fs.readFileSync(0, 'utf8'));
byId('catalog-data')._text = JSON.stringify(input.catalog);
const document = {
  title: 'x',
  getElementById: byId,
  createElement: (t) => new El(t),
  createRange: () => ({ selectNodeContents(n) { this.node = n; } }),
  createTextNode: (t) => { const e = new El('#text'); e._text = String(t); return e; },
  addEventListener() {},
  get activeElement() {
    // A removed element loses the focus, as in a browser.
    const attached = active === body || Object.values(ids).some((n) => n.contains(active));
    return attached ? active : body;
  },
};
const window = {
  location: { hash: input.hash ? '#' + input.hash : '', pathname: '/', search: '' },
  history: { replaceState(_s, _t, url) { window.location.hash = url.startsWith('#') ? url : ''; } },
  addEventListener(ev, fn) { (winListeners[ev] = winListeners[ev] || []).push(fn); },
  setTimeout(fn, ms) { if (ms < 1000) { fn(); } },
  navigator: input.noClipboard ? {} : { clipboard: { writeText(t) { out.clipboard.push(t); return { then(ok) { ok(); } }; } } },
  getSelection: () => ({ removeAllRanges() {}, addRange(r) { out.selected.push(r.node.textContent); } }),
};
const out = { selects: {}, count: '', meta: '', anchors: [], headings: [], clusters: [], cards: [], clipboard: [], selected: [], pressed: [] };
const sandbox = { document, window, URL, URLSearchParams, console };
vm.runInNewContext(fs.readFileSync(process.argv[2], 'utf8'), sandbox, { timeout: 10000 });

function collect() {
  out.count = byId('count').textContent;
  out.anchors = []; out.headings = []; out.clusters = []; out.cards = []; out.pressed = [];
  walk(byId('results'), (n) => {
    if (n.attrs['aria-pressed']) { out.pressed.push(n.textContent + ' ' + n.attrs['aria-pressed']); }
    if (n.tagName === 'A') { out.anchors.push(n.attrs.href); }
    if (n.tagName === 'H2') { out.headings.push(n.textContent); }
    if (n.className === 'cluster') { out.clusters.push(n.children[0].textContent); }
    if (/^card/.test(n.className)) {
      const card = { title: n.children[0].textContent, text: n.textContent, commands: [], links: [] };
      walk(n, (c) => {
        if (c.tagName === 'CODE') { card.commands.push(c.textContent); }
        if (c.tagName === 'A') { card.links.push(c.textContent + ' ' + c.attrs.href); }
      });
      out.cards.push(card);
    }
  });
}
for (const k of ['category', 'tag', 'status', 'owner']) {
  out.selects[k] = byId('f-' + k).children.map((o) => o._value);
}
out.meta = byId('meta').textContent;
collect();
out.plugins = { headings: out.headings.slice(), anchors: out.anchors.slice(), count: out.count };

// A step is "Tab label", "chip:<text>" (a button in the results), "hash:<hash>"
// (the user edits the address) or "set:<select id>=<value>".
for (const step of input.click || []) {
  const [kind, arg] = step.includes(':') ? [step.slice(0, step.indexOf(':')), step.slice(step.indexOf(':') + 1)] : ['tab', step];
  if (kind === 'hash') {
    window.location.hash = arg ? '#' + arg : '';
    (winListeners.hashchange || []).forEach((fn) => fn());
    continue;
  }
  if (kind === 'set') {
    const [id, value] = arg.split('=');
    byId(id).value = value;
    byId(id).listeners.change[0]();
    continue;
  }
  let target;
  if (kind === 'tab') {
    target = byId('tabs').children.find((b) => b.textContent === arg);
  } else {
    walk(byId('results'), (n) => { if (!target && n.tagName === 'BUTTON' && (n.textContent === arg || n.attrs['aria-label'] === arg)) { target = n; } });
  }
  target.focus();
  target.listeners.click[0]();
}
collect();
const focused = document.activeElement;
out.focus = focused === body ? 'body' : focused === byId('results') ? 'results' : focused.tagName + ' ' + focused.textContent;
out.empty = [];
walk(byId('results'), (n) => { if (n.className === 'empty') { out.empty.push(n.textContent); } });
out.disabled = ['category', 'tag', 'status', 'owner'].filter((k) => byId('f-' + k).disabled);
out.shown = ['controls', 'hint'].filter((k) => !byId(k).hidden);
out.q = byId('q').value;
out.status = byId('copied').textContent;
process.stdout.write(JSON.stringify(out));
