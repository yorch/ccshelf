/* ccshelf documentation search. Client side only: the index is the generated file
   docs/search-index.js (titles, headings and a short text per section), loaded as a script the first time
   the box is used. Nothing leaves the page. Without this script the search box stays hidden and the
   sidebar remains the way to navigate.

   Keyboard: "/" focuses the box; ArrowDown moves into the results and between them; ArrowUp on the first
   result returns to the box; Enter in the box opens the first result; Escape closes the list, and so does
   following a result. Results are plain links that take the real focus, so Tab works too, and the box is a
   search field, not a combobox. The result count is announced through a polite live region.

   Matching: small words are ignored, and a word matches its other forms and a few synonyms. A rare word
   counts for more than a common one, and a section counts for less when it misses a word. Guides rank above
   design notes and records: the build writes the kind of each page into the index (KINDS in
   scripts/build_docs.py). When sections have every word, only those are listed, with one exception: a guide
   that scores higher is listed too, so that a chance match in a record does not hide the answer. When no
   section has every word, the closest ones are listed and the list says so. */
(function () {
  'use strict';

  var STEP = 12;          /* results shown at first, and added by each press of "Show more" */
  var box, input, panel, list, status, note, more;
  var entries = null;     /* flattened index, built on first use */
  var loading = false;
  var waiting = [];
  var failed = false;
  var lastQuery = '';
  var hits = [];
  var marks = [];

  /* Words of a question that say nothing about its subject. "ccshelf" is on every page. */
  var STOP = words('a about am an and any are as at be been but by can could did do does for from get had has have how i if in into ' +
    'go is it its just like me my of on or our please should so than that the their them then there these they this those to ' +
    'turn us use was we were what when where which while who why will with work would you your ccshelf');

  /* Words that readers use for the same thing. A match through a synonym counts for less than the word itself. */
  var SYNONYMS = [
    ['remove', 'uninstall', 'delete'],
    ['safe', 'secure', 'security'],
    ['script', 'scripting', 'automation', 'automate', 'ci', 'json'],
    ['different', 'difference', 'differ', 'compare', 'comparison', 'versus', 'vs'],
    ['join', 'onboard', 'member'],
    ['org', 'organization', 'organisation', 'company', 'team'],
    ['change', 'modify', 'write'],
    ['settings', 'config', 'configuration'],
    ['update', 'upgrade'],
    ['off', 'disable', 'mask', 'hide'],
    ['original', 'back', 'default', 'previous'],
    ['login', 'account'],
    ['two', 'multiple', 'several', 'second']
  ];

  /* Weight of a match by the kind of page, from the index: guides, then reference, design notes, records. */
  var KIND = [2, 1.4, 1, 0.5];

  function words(s) {
    var set = Object.create(null), parts = s.split(' ');
    for (var i = 0; i < parts.length; i++) set[parts[i]] = true;
    return set;
  }

  function ready(fn) {
    if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', fn); else fn();
  }

  function entry(p, anchor, head, text) {
    return {
      url: p.u + (anchor ? '#' + anchor : ''), title: anchor ? 0 : 5, page: p.t, head: head, text: text, kind: KIND[p.k] || 1,
      headLower: head.toLowerCase(), pageLower: p.t.toLowerCase(), textLower: text.toLowerCase()
    };
  }

  function flatten(data) {
    var out = [];
    for (var i = 0; i < data.pages.length; i++) {
      var p = data.pages[i], first = out.length;
      out.push(entry(p, '', p.t, p.d || ''));
      for (var j = 0; j < p.s.length; j++) {
        var s = p.s[j];
        /* The text above the first heading belongs to the page itself. */
        if (s[0]) out.push(entry(p, s[0], s[1], s[2])); else out[first] = entry(p, '', p.t, ((p.d || '') + ' ' + s[2]).trim());
      }
    }
    return out;
  }

  function loadIndex(done) {
    if (entries) { done(); return; }
    if (failed) { done(); return; }
    waiting.push(done);
    if (loading) return;
    loading = true;
    var root = box.getAttribute('data-root') || '';
    var s = document.createElement('script');
    s.src = root + 'search-index.js';
    s.onload = function () {
      loading = false;
      var data = window.CCSHELF_DOCS_INDEX;
      if (data && data.pages) entries = flatten(data); else failed = true;
      var cbs = waiting; waiting = [];
      for (var i = 0; i < cbs.length; i++) cbs[i]();
    };
    s.onerror = function () {
      loading = false; failed = true;
      var cbs = waiting; waiting = [];
      for (var i = 0; i < cbs.length; i++) cbs[i]();
    };
    document.head.appendChild(s);
  }

  /* The start that the forms of a word share: settings and setting, removes and removing, policy and policies. */
  function stem(w) {
    var m;
    if (!/^[a-z]+$/.test(w)) return w;
    if ((m = /^(.{4,})(?:ies|y)$/.exec(w))) return m[1];
    if ((m = /^(.{3,})(?:ing|ed)$/.exec(w))) return m[1].replace(/([bdgmnpr])\1$/, '$1');
    if (/^.{3,}[^su]s$/.test(w)) w = w.slice(0, -1);
    return (m = /^(.{4,})e$/.exec(w)) ? m[1] : w;
  }

  /* A query becomes a list of terms. A term is the stem of a word, then the stems of its synonyms. */
  function terms(q) {
    var seen = Object.create(null), out = [], all = [], i;
    var parts = q.toLowerCase().replace(/[a-z]+n[\u2019']t(?![a-z])/g, ' ').replace(/[\u2018\u2019']s?(?=\s|$)/g, '').split(/[\s?!,;:"()]+/);
    for (i = 0; i < parts.length; i++) {
      var w = parts[i].replace(/^[^a-z0-9\u0080-\uffff]+|[^a-z0-9\u0080-\uffff]+$/g, '');
      if (w && !seen[w]) { seen[w] = true; all.push(w); }
    }
    var kept = all.filter(function (w) { return !STOP[w]; });
    if (!kept.length) kept = all; /* only small words: search for them as they are */
    for (i = 0; i < kept.length; i++) {
      var term = [stem(kept[i])];
      term.raw = kept[i];
      var file = /^([a-z]+)\.(?:json|toml|md)$/.exec(kept[i]); /* settings.json is also about settings */
      if (file) term.push(stem(file[1]));
      var word = term[term.length - 1];
      for (var g = 0; g < SYNONYMS.length; g++) {
        var group = SYNONYMS[g].map(stem);
        if (group.indexOf(word) === -1) continue;
        for (var k = 0; k < group.length; k++) if (term.indexOf(group[k]) === -1) term.push(group[k]);
      }
      if (!out.some(function (t) { return t.indexOf(term[0]) !== -1; })) out.push(term);
    }
    return out;
  }

  /* Where a stem starts a word of the text, or -1. Two letters or fewer must be the whole word. */
  function wordAt(text, w, from) {
    for (var at = text.indexOf(w, from); at !== -1; at = text.indexOf(w, at + 1)) {
      if (at > 0 && /[a-z0-9]/.test(text.charAt(at - 1))) continue;
      if (w.length < 3 && /[a-z0-9]/.test(text.charAt(at + w.length))) continue;
      return at;
    }
    return -1;
  }

  function scoreTerm(e, term) {
    var best = 0;
    for (var i = 0; i < term.length; i++) {
      var w = term[i], s = 0;
      if (wordAt(e.headLower, w, 0) !== -1) s = 9 + e.title;
      else if (wordAt(e.pageLower, w, 0) !== -1) s = 4;
      else if (wordAt(e.textLower, w, 0) !== -1) s = 2;
      else if (i === 0 && w.length > 3 && (e.headLower + ' ' + e.textLower).indexOf(w) !== -1) s = 1; /* inside a word */
      if (i > 0) s *= 0.7;
      else if (s > 1 && wordAt(e.headLower + ' ' + e.textLower, term.raw, 0) !== -1) s *= 1.2; /* the form that was typed */
      if (s > best) best = s;
    }
    return best;
  }

  /* The entries that match, best first. "partial" says that none has all the terms. */
  function search(list, q) {
    var ts = terms(q), found = [], df = ts.map(function () { return 0; }), all = 0, best = 0, i, t;
    for (i = 0; i < list.length; i++) {
      var each = [], n = 0;
      for (t = 0; t < ts.length; t++) {
        each.push(scoreTerm(list[i], ts[t]));
        if (each[t]) { n++; df[t]++; }
      }
      if (n) found.push({ e: list[i], n: n, each: each, score: 0, order: i });
    }
    var weight = df.map(function (d) { return Math.log(1 + list.length / (d || 1)); });
    var total = weight.reduce(function (a, b) { return a + b; }, 0);
    found.forEach(function (h) {
      var sum = 0, has = 0;
      for (t = 0; t < ts.length; t++) if (h.each[t]) { sum += weight[t] * h.each[t]; has += weight[t]; }
      h.score = sum * h.e.kind * Math.pow(has / total, 2);
      if (h.n === ts.length) { all++; best = Math.max(best, h.score); }
    });
    if (all) found = found.filter(function (h) { return h.n === ts.length || (h.e.kind === KIND[0] && h.score > best); });
    found.sort(function (a, b) { return b.score - a.score || a.order - b.order; });
    return { hits: found, partial: !all, marks: [].concat.apply([], ts) };
  }

  /* The next marked word of the text: from its start to its end. */
  function nextMark(lower, ws, pos) {
    var best = -1, len = 0;
    for (var i = 0; i < ws.length; i++) {
      var at = wordAt(lower, ws[i], pos);
      if (at !== -1 && (best === -1 || at < best)) { best = at; len = /^[a-z0-9]*/.exec(lower.slice(at + ws[i].length))[0].length + ws[i].length; }
    }
    return best === -1 ? null : { at: best, end: best + len };
  }

  function highlight(el, text, ws) {
    var lower = text.toLowerCase(), pos = 0, next;
    while ((next = nextMark(lower, ws, pos))) {
      if (next.at > pos) el.appendChild(document.createTextNode(text.slice(pos, next.at)));
      var m = document.createElement('mark');
      m.textContent = text.slice(next.at, next.end);
      el.appendChild(m);
      pos = next.end;
    }
    if (pos < text.length) el.appendChild(document.createTextNode(text.slice(pos)));
  }

  function snippet(text, ws) {
    if (!text) return '';
    var first = nextMark(text.toLowerCase(), ws, 0);
    var start = first && first.at > 60 ? text.lastIndexOf(' ', first.at - 40) + 1 : 0;
    var out = text.slice(start, start + 140);
    return (start > 0 ? '\u2026' : '') + out + (start + 140 < text.length ? '\u2026' : '');
  }

  function clear() {
    while (list.firstChild) list.removeChild(list.firstChild);
  }

  function setOpen(open) {
    panel.hidden = !open;
  }

  function close() {
    setOpen(false);
  }

  /* One line in place of the results. */
  function say(text, announced) {
    var li = document.createElement('li');
    li.className = 'r-none';
    li.textContent = text;
    list.appendChild(li);
    setOpen(true);
    status.textContent = announced;
  }

  function addResults() {
    var from = links().length;
    var shown = hits.slice(from, from + STEP);
    for (var i = 0; i < shown.length; i++) {
      var e = shown[i].e;
      var li = document.createElement('li');
      var a = document.createElement('a');
      a.href = (box.getAttribute('data-root') || '') + e.url;
      var pg = document.createElement('span');
      pg.className = 'r-page';
      pg.textContent = e.page;
      a.appendChild(pg);
      var hd = document.createElement('span');
      hd.className = 'r-head';
      highlight(hd, e.head, marks);
      a.appendChild(hd);
      var sn = snippet(e.text, marks);
      if (sn) {
        var sp = document.createElement('span');
        sp.className = 'r-snip';
        highlight(sp, sn, marks);
        a.appendChild(sp);
      }
      li.appendChild(a);
      list.appendChild(li);
    }
    var count = from + shown.length, left = hits.length - count;
    more.hidden = left < 1;
    more.textContent = 'Show ' + Math.min(left, STEP) + ' more of ' + hits.length + ' results';
    return count;
  }

  function render(q) {
    lastQuery = q;
    clear();
    hits = [];
    note.hidden = more.hidden = true;
    panel.scrollTop = 0;
    if (!q.trim()) { setOpen(false); status.textContent = ''; return; }
    if (failed) { say('Search is not available here. Use the menu to browse the pages.', 'Search is not available.'); return; }
    var found = search(entries, q);
    hits = found.hits;
    marks = found.marks;
    if (!hits.length) { say('No results for \u201c' + q.trim() + '\u201d.', 'No results.'); return; }
    note.textContent = found.partial ? 'No section has all of these words. These have some of them.' : '';
    note.hidden = !found.partial;
    var count = addResults();
    setOpen(true);
    status.textContent = (found.partial ? 'No section has all of these words. ' : '') + hits.length +
      (found.partial ? ' partial' : '') + (hits.length === 1 ? ' result' : ' results') +
      (hits.length > count ? ', showing the first ' + count : '') + '.';
  }

  function links() { return list.querySelectorAll('a'); }

  /* A result on the current page only moves to its anchor, so the panel would stay over the target. */
  function leave() {
    close();
    input.blur();
  }

  ready(function () {
    box = document.getElementById('dsearch');
    input = document.getElementById('docs-q');
    panel = document.getElementById('docs-results');
    list = document.getElementById('docs-list');
    status = document.getElementById('docs-status');
    note = document.getElementById('docs-note');
    more = document.getElementById('docs-more');
    if (!box || !input || !panel || !list || !status || !note || !more) return;
    box.hidden = false;

    var run = function () {
      var q = input.value;
      loadIndex(function () { if (input.value === q) render(q); });
    };
    input.addEventListener('focus', function () { loadIndex(function () {}); });
    input.addEventListener('input', run);
    input.addEventListener('keydown', function (ev) {
      if (ev.key === 'ArrowDown') {
        var ls = links();
        if (ls.length) { if (ls.length) { ev.preventDefault(); ls[0].focus(); } }
      } else if (ev.key === 'Enter') {
        var first = links()[0];
        if (first) { ev.preventDefault(); leave(); window.location.href = first.href; }
      } else if (ev.key === 'Escape') {
        if (!panel.hidden) { ev.preventDefault(); close(); } else if (input.value) { input.value = ''; render(''); }
      }
    });
    list.addEventListener('click', function (ev) {
      /* Enter on a focused link fires this too. A modified click opens elsewhere and keeps the list. */
      if (ev.button || ev.ctrlKey || ev.metaKey || ev.shiftKey || ev.altKey) return;
      if (ev.target.closest('a')) close();
    });
    more.addEventListener('click', function () {
      var from = links().length;
      var count = addResults();
      links()[from].focus();
      status.textContent = 'Showing ' + count + ' of ' + hits.length + ' results.';
    });
    panel.addEventListener('keydown', function (ev) {
      var ls = Array.prototype.slice.call(links());
      if (!more.hidden) ls.push(more);
      var at = ls.indexOf(document.activeElement);
      if (ev.key === 'ArrowDown') {
        ev.preventDefault();
        if (at < ls.length - 1) ls[at + 1].focus();
      } else if (ev.key === 'ArrowUp') {
        ev.preventDefault();
        if (at > 0) ls[at - 1].focus(); else input.focus();
      } else if (ev.key === 'Home') {
        if (ls.length) { ev.preventDefault(); ls[0].focus(); }
      } else if (ev.key === 'End') {
        if (ls.length) { ev.preventDefault(); ls[ls.length - 1].focus(); }
      } else if (ev.key === 'Escape') {
        ev.preventDefault(); close(); input.focus();
      }
    });
    box.addEventListener('focusout', function (ev) {
      var to = ev.relatedTarget;
      if (to && box.contains(to)) return;
      if (!to && document.activeElement === document.body) return; /* a click on a result is in flight */
      close();
    });
    document.addEventListener('click', function (ev) {
      if (!box.contains(ev.target)) close();
    });
    input.addEventListener('click', function () {
      if (input.value.trim() && lastQuery === input.value) setOpen(!!list.firstChild);
    });
    document.addEventListener('keydown', function (ev) {
      if (ev.key !== '/' || ev.ctrlKey || ev.metaKey || ev.altKey) return;
      var t = ev.target, tag = t && t.tagName ? t.tagName.toLowerCase() : '';
      if (tag === 'input' || tag === 'textarea' || tag === 'select' || (t && t.isContentEditable)) return;
      ev.preventDefault();
      input.focus();
      input.select();
    });
  });
})();
