(function () {
  'use strict';

  // The catalog data is embedded in a JSON script block, so this page also
  // works from file://. All text goes into the page with textContent; no
  // HTML string is ever parsed.
  var data;
  try {
    data = JSON.parse(document.getElementById('catalog-data').textContent);
  } catch (err) {
    data = null;
  }

  var results = document.getElementById('results');
  var countEl = document.getElementById('count');
  var metaEl = document.getElementById('meta');
  var tabsEl = document.getElementById('tabs');
  var qEl = document.getElementById('q');
  var selects = {
    category: document.getElementById('f-category'),
    tag: document.getElementById('f-tag'),
    status: document.getElementById('f-status'),
    owner: document.getElementById('f-owner')
  };

  // Only names that are safe to paste into a shell or into Claude Code go into
  // a command. The patterns are the ones in internal/names.
  var PLUGIN_ID = /^[A-Za-z0-9][A-Za-z0-9._-]*@[A-Za-z0-9][A-Za-z0-9._-]*$/;
  var PROFILE_NAME = /^[a-z0-9][a-z0-9-]{0,62}$/;
  var copiedEl = document.getElementById('copied');

  var ATTRS = /^(aria-[a-z]+|role|title|type|rel|href|target|scope|tabindex)$/;

  function el(tag, opts) {
    var node = document.createElement(tag);
    opts = opts || {};
    if (opts.cls) { node.className = opts.cls; }
    if (opts.text !== undefined && opts.text !== null) { node.textContent = String(opts.text); }
    if (opts.attrs) {
      Object.keys(opts.attrs).forEach(function (k) {
        if (ATTRS.test(k)) { node.setAttribute(k, String(opts.attrs[k])); }
      });
    }
    for (var i = 2; i < arguments.length; i++) {
      if (arguments[i]) { node.appendChild(arguments[i]); }
    }
    return node;
  }

  function clear(node) {
    while (node.firstChild) { node.removeChild(node.firstChild); }
  }

  function str(v) { return typeof v === 'string' ? v : ''; }
  function list(v) { return Array.isArray(v) ? v.filter(function (x) { return typeof x === 'string'; }) : []; }

  // Only absolute http and https links are ever made clickable.
  function safeHref(s) {
    if (typeof s !== 'string' || s.length === 0 || s.length > 2048) { return ''; }
    if (/[\u0000- \u007f]/.test(s)) { return ''; }
    var u;
    try { u = new URL(s); } catch (err) { return ''; }
    if (u.protocol !== 'http:' && u.protocol !== 'https:') { return ''; }
    if (!u.hostname || u.username || u.password) { return ''; }
    return u.href;
  }

  function link(label, href) {
    var safe = safeHref(href);
    if (!safe) { return null; }
    return el('a', { text: label, attrs: { href: safe, rel: 'noopener noreferrer', target: '_blank' } });
  }

  var state = { q: '', category: '', tag: '', status: '', owner: '', view: 'plugins' };
  var VIEWS = [
    { id: 'plugins', label: 'Plugins' },
    { id: 'overlaps', label: 'Overlaps' },
    { id: 'profiles', label: 'Profiles' }
  ];

  // The hash is the whole state, so a key that it does not name goes back to its
  // default. It returns false for an anchor such as "#results", which says
  // nothing about the state.
  function readHash() {
    var h = '';
    try { h = window.location.hash.replace(/^#/, ''); } catch (err) { h = ''; }
    if (h && h.indexOf('=') < 0) { return false; }
    var p;
    try { p = new URLSearchParams(h); } catch (err) { return false; }
    Object.keys(state).forEach(function (k) {
      var v = p.get(k);
      state[k] = v === null ? (k === 'view' ? 'plugins' : '') : v.slice(0, 200);
    });
    if (!VIEWS.some(function (v) { return v.id === state.view; })) { state.view = 'plugins'; }
    return true;
  }

  function writeHash() {
    var p = new URLSearchParams();
    Object.keys(state).forEach(function (k) {
      if (state[k] && !(k === 'view' && state[k] === 'plugins')) { p.set(k, state[k]); }
    });
    var s = p.toString();
    try { window.history.replaceState(null, '', s ? '#' + s : window.location.pathname + window.location.search); } catch (err) { /* not available */ }
  }

  // Names come from the catalog data, so they can be "constructor",
  // "__proto__" or "toString": keys are kept in Maps, never in plain objects.
  function uniqueSorted(values) {
    var seen = new Set();
    values.forEach(function (v) { if (v) { seen.add(v); } });
    return Array.from(seen).sort();
  }

  function fillSelect(select, values) {
    values.forEach(function (v) {
      var option = el('option', { text: v });
      option.value = v;
      select.appendChild(option);
    });
  }

  if (!data || !Array.isArray(data.plugins)) {
    clear(results);
    results.appendChild(el('p', { cls: 'empty', text: 'This page cannot read the catalog data.' }));
    return;
  }

  var plugins = data.plugins.map(function (p) {
    var e = {
      name: str(p.name), displayName: str(p.display_name), description: str(p.description), category: str(p.category),
      tags: list(p.tags), version: str(p.version), author: str(p.author), marketplace: str(p.marketplace),
      source: str(p.source), external: p.external === true, homepage: str(p.homepage), repository: str(p.repository),
      license: str(p.license), owner: str(p.owner), status: str(p.status), whenToUse: list(p.when_to_use),
      avoidWhen: list(p.avoid_when), overlapsWith: list(p.overlaps_with), supersededBy: str(p.superseded_by),
      reviewBy: str(p.review_by), support: str(p.support), docs: str(p.docs), hasHooks: p.has_hooks === true,
      hasMCP: p.has_mcp === true, needsReview: p.needs_platform_review === true, skills: p.skills | 0,
      agents: p.agents | 0, commands: p.commands | 0, changed: p.changed_since_tag === true,
      git: (p.git && typeof p.git === 'object') ? p.git : null
    };
    e.hay = [e.name, e.displayName, e.description, e.category, e.tags.join(' '), e.whenToUse.join(' '), e.owner].join('\n').toLowerCase();
    return e;
  });
  var byName = new Map();
  plugins.forEach(function (p) { byName.set(p.name, p); });
  var byId = new Map();
  plugins.forEach(function (p) {
    var id = p.name + '@' + p.marketplace;
    p.id = PLUGIN_ID.test(id) ? id : '';
    p.profiles = [];
    if (p.id) { byId.set(p.id, p); }
  });

  var profiles = (Array.isArray(data.profiles) ? data.profiles : []).map(function (p) {
    return {
      name: str(p.name), description: str(p.description), owner: str(p.owner), status: str(p.status), whenToUse: list(p.when_to_use),
      extends: list(p.extends), children: [],
      // null means that the catalog does not know the plugins.
      plugins: Array.isArray(p.plugins) ? list(p.plugins) : null,
      addsNothing: p.adds_nothing === true
    };
  });
  var profilesByName = new Map();
  profiles.forEach(function (p) { profilesByName.set(p.name, p); });
  profiles.forEach(function (p) {
    p.extends.forEach(function (n) { if (profilesByName.has(n)) { profilesByName.get(n).children.push(p.name); } });
    var hay = [p.name, p.description, p.owner, p.whenToUse.join(' ')];
    (p.plugins || []).forEach(function (id) {
      var found = byId.get(id);
      hay.push(id);
      if (found) { hay.push(found.displayName); found.profiles.push(p.name); }
    });
    p.hay = hay.join('\n').toLowerCase();
  });

  function plural(n, one, many) { return n + ' ' + (n === 1 ? one : many); }

  // The search and filters need this script, so the page ships them hidden.
  document.getElementById('controls').hidden = false;
  document.getElementById('hint').hidden = false;

  document.title = str(data.title) || document.title;
  var meta = plural(plugins.length, 'plugin', 'plugins');
  if (str(data.generated_at)) { meta += ', generated ' + str(data.generated_at); }
  if (str(data.latest_tag)) { meta += ', latest tag ' + str(data.latest_tag); }
  metaEl.textContent = meta;

  fillSelect(selects.category, uniqueSorted(plugins.map(function (p) { return p.category; })));
  fillSelect(selects.tag, uniqueSorted([].concat.apply([], plugins.map(function (p) { return p.tags; }))));
  fillSelect(selects.status, ['active', 'experimental', 'deprecated']);
  fillSelect(selects.owner, uniqueSorted(plugins.map(function (p) { return p.owner; })));

  function matches(p) {
    if (state.category && p.category !== state.category) { return false; }
    if (state.tag && p.tags.indexOf(state.tag) < 0) { return false; }
    if (state.status && p.status !== state.status) { return false; }
    if (state.owner && p.owner !== state.owner) { return false; }
    var words = state.q.toLowerCase().split(/\s+/).filter(Boolean);
    for (var i = 0; i < words.length; i++) {
      if (p.hay.indexOf(words[i]) < 0) { return false; }
    }
    return true;
  }

  function score(p) {
    var q = state.q.toLowerCase().trim();
    if (!q) { return 0; }
    var n = p.name.toLowerCase();
    if (n === q) { return 100; }
    if (n.indexOf(q) === 0) { return 60; }
    if (n.indexOf(q) >= 0) { return 40; }
    return 10;
  }

  function sorted(items) {
    return items.slice().sort(function (a, b) {
      // A link to a plugin searches its name, so the exact name comes first.
      var sa = score(a), sb = score(b);
      if ((sa === 100) !== (sb === 100)) { return sa === 100 ? -1 : 1; }
      var da = a.status === 'deprecated' ? 1 : 0;
      var db = b.status === 'deprecated' ? 1 : 0;
      if (da !== db) { return da - db; }
      if (sa !== sb) { return sb - sa; }
      return a.name < b.name ? -1 : (a.name > b.name ? 1 : 0);
    });
  }

  function badge(text, cls) {
    return el('li', { cls: 'badge ' + (cls || ''), text: text });
  }

  function setFilter(key, value) {
    state[key] = value;
    syncControls();
    render();
  }

  // Shows one plugin by name, with no filter that could hide it.
  function showPlugin(name) {
    state.q = name; state.status = ''; state.category = ''; state.tag = ''; state.owner = ''; state.view = 'plugins';
    syncControls();
    render();
  }

  function chipButton(label, onClick, title) {
    var b = el('button', { cls: 'chip', text: label, attrs: { type: 'button', title: title || '' } });
    b.addEventListener('click', onClick);
    return b;
  }

  function listOf(items) {
    var ul = el('ul');
    items.forEach(function (t) { ul.appendChild(el('li', { text: t })); });
    return ul;
  }

  function fact(dl, term, node) {
    if (!node) { return; }
    dl.appendChild(el('dt', { text: term }));
    dl.appendChild(el('dd', {}, node));
  }

  // The status is cleared first, so that a second copy is announced too.
  function announce(text) {
    copiedEl.textContent = '';
    window.setTimeout(function () { copiedEl.textContent = text; }, 50);
  }

  function copyText(text, code, button) {
    function done(label) {
      button.textContent = label;
      announce(label);
      window.setTimeout(function () { button.textContent = 'Copy'; }, 2000);
    }
    // Without clipboard access, select the text so that the keys can copy it.
    function select() {
      var range = document.createRange();
      range.selectNodeContents(code);
      var sel = window.getSelection();
      sel.removeAllRanges();
      sel.addRange(range);
      done('Selected. Copy the selected text.');
    }
    if (window.navigator && window.navigator.clipboard && window.navigator.clipboard.writeText) {
      window.navigator.clipboard.writeText(text).then(function () { done('Copied'); }, select);
    } else {
      select();
    }
  }

  function command(text) {
    var code = el('code', { text: text });
    var b = el('button', { cls: 'copy', text: 'Copy', attrs: { type: 'button', 'aria-label': 'Copy command: ' + text } });
    b.addEventListener('click', function () { copyText(text, code, b); });
    return el('div', { cls: 'cmd' }, code, b);
  }

  // A list of links inside the page. The hash is the whole state, so each link
  // clears the other filters.
  function refs(items) {
    var ul = el('ul', { cls: 'refs' });
    items.forEach(function (it) {
      var node;
      if (it.view) {
        var params = new URLSearchParams();
        if (it.view !== 'plugins') { params.set('view', it.view); }
        params.set('q', it.q);
        node = el('a', { cls: 'ref', text: it.text, attrs: { href: '#' + params.toString() } });
      } else {
        node = el('span', { cls: 'ref', text: it.text });
      }
      ul.appendChild(el('li', {}, node));
    });
    return ul;
  }

  function profileRefs(names) {
    return refs(names.map(function (n) { return { text: n, view: 'profiles', q: n }; }));
  }

  function renderCard(p) {
    var card = el('li', { cls: 'card' + (p.status === 'deprecated' ? ' deprecated' : '') });
    var title = el('h2', { text: p.displayName || p.name });
    card.appendChild(title);
    if (p.displayName && p.displayName !== p.name) { card.appendChild(el('p', { cls: 'sub', text: p.name })); }

    var badges = el('ul', { cls: 'badges', attrs: { 'aria-label': 'Labels' } });
    if (p.status) { badges.appendChild(badge(p.status, p.status)); }
    if (p.needsReview) { badges.appendChild(badge('needs platform review', 'review')); }
    if (p.external) { badges.appendChild(badge('external source', 'neutral')); }
    if (p.changed) { badges.appendChild(badge('new or changed', 'neutral')); }
    if (p.category) { badges.appendChild(badge(p.category, 'neutral')); }
    if (badges.firstChild) { card.appendChild(badges); }

    if (p.status === 'deprecated') {
      var call = el('p', { cls: 'callout' });
      if (p.supersededBy) {
        call.appendChild(document.createTextNode('Deprecated. Use '));
        var use = el('button', { cls: 'linkish', text: p.supersededBy, attrs: { type: 'button' } });
        use.addEventListener('click', function () { showPlugin(p.supersededBy); });
        call.appendChild(use);
        call.appendChild(document.createTextNode(' instead.'));
      } else {
        call.appendChild(document.createTextNode('Deprecated. The entry names no replacement.'));
      }
      card.appendChild(call);
    }

    if (p.description) { card.appendChild(el('p', { text: p.description })); }

    if (p.id) {
      card.appendChild(command('/plugin install ' + p.id));
      if (p.status === 'deprecated') {
        card.appendChild(el('p', { cls: 'note', text: 'Deprecated: install it only if you still need it.' }));
      }
      card.appendChild(el('p', { cls: 'note', text: 'Type it inside Claude Code, after you add the marketplace ' + p.marketplace + '.' }));
    }

    var dl = el('dl', { cls: 'facts' });
    fact(dl, 'Owner', p.owner ? el('span', { text: p.owner }) : null);
    if (p.profiles.length) { fact(dl, 'In profiles', profileRefs(p.profiles)); }
    if (p.whenToUse.length) { fact(dl, 'Use when', listOf(p.whenToUse)); }
    if (p.avoidWhen.length) { fact(dl, 'Avoid when', listOf(p.avoidWhen)); }
    if (p.overlapsWith.length) {
      var ol = el('ul', { cls: 'chips' });
      p.overlapsWith.forEach(function (n) {
        var li = el('li');
        li.appendChild(chipButton(n, function () { showPlugin(n); }, 'Search for ' + n));
        ol.appendChild(li);
      });
      fact(dl, 'Overlaps with', ol);
    }
    if (p.tags.length) {
      var tl = el('ul', { cls: 'chips' });
      p.tags.forEach(function (t) {
        var li = el('li');
        // The chip is a switch: it shows that its tag is the filter, and a second press clears it.
        var on = state.tag === t;
        var chip = chipButton(t, function () { setFilter('tag', on ? '' : t); }, (on ? 'Remove the filter by tag ' : 'Filter by tag ') + t);
        chip.setAttribute('aria-pressed', on ? 'true' : 'false');
        li.appendChild(chip);
        tl.appendChild(li);
      });
      fact(dl, 'Tags', tl);
    }
    if (p.version) { fact(dl, 'Version', el('span', { text: p.version })); }
    if (p.author) { fact(dl, 'Author', el('span', { text: p.author })); }
    var parts = [];
    if (p.skills) { parts.push(p.skills + ' skill' + (p.skills === 1 ? '' : 's')); }
    if (p.agents) { parts.push(p.agents + ' agent' + (p.agents === 1 ? '' : 's')); }
    if (p.commands) { parts.push(p.commands + ' command' + (p.commands === 1 ? '' : 's')); }
    if (p.hasHooks) { parts.push('hooks'); }
    if (p.hasMCP) { parts.push('MCP servers'); }
    if (parts.length) { fact(dl, 'Contains', el('span', { text: parts.join(', ') })); }
    if (p.support) { fact(dl, 'Support', el('span', { text: p.support })); }
    if (p.reviewBy) { fact(dl, 'Review by', el('span', { text: p.reviewBy })); }
    if (p.git && typeof p.git.last_commit === 'string' && p.git.last_commit) {
      var g = 'last change ' + p.git.last_commit;
      if (p.git.authors | 0) { g += ', ' + (p.git.authors | 0) + ' author' + ((p.git.authors | 0) === 1 ? '' : 's'); }
      fact(dl, 'History', el('span', { text: g }));
    }
    if (p.source) { fact(dl, 'Source', el('span', { text: p.source })); }
    var links = el('span');
    [['Docs', p.docs], ['Homepage', p.homepage], ['Repository', p.repository]].forEach(function (pair) {
      var a = link(pair[0], pair[1]);
      if (a) {
        if (links.firstChild) { links.appendChild(document.createTextNode(' · ')); }
        links.appendChild(a);
      }
    });
    if (links.firstChild) { fact(dl, 'Links', links); }
    if (dl.firstChild) { card.appendChild(dl); }
    return card;
  }

  function renderPlugins() {
    var shown = sorted(plugins.filter(matches));
    countEl.textContent = shown.length + ' of ' + plural(plugins.length, 'plugin', 'plugins');
    clear(results);
    if (!shown.length) {
      results.appendChild(el('p', { cls: 'empty', text: 'No plugin matches. Try fewer words or clear the filters.' }));
      return;
    }
    results.appendChild(el('p', { cls: 'install-help', text: 'To install a plugin, first add its marketplace once, with /plugin marketplace add inside Claude Code. This catalog does not record the marketplace address, so ask its maintainers.' }));
    var grid = el('ul', { cls: 'grid', attrs: { 'aria-label': 'Plugins' } });
    shown.forEach(function (p) { grid.appendChild(renderCard(p)); });
    results.appendChild(grid);
  }

  // Overlap clusters: plugins connected through overlaps_with, in both directions.
  function clusters() {
    var parent = new Map();
    function find(x) {
      while (parent.get(x) !== x) { parent.set(x, parent.get(parent.get(x))); x = parent.get(x); }
      return x;
    }
    function union(a, b) { var ra = find(a), rb = find(b); if (ra !== rb) { parent.set(ra, rb); } }
    plugins.forEach(function (p) { parent.set(p.name, p.name); });
    plugins.forEach(function (p) {
      p.overlapsWith.forEach(function (n) { if (byName.has(n)) { union(p.name, n); } });
    });
    var groups = new Map();
    plugins.forEach(function (p) {
      var r = find(p.name);
      if (!groups.has(r)) { groups.set(r, []); }
      groups.get(r).push(p);
    });
    return Array.from(groups.values())
      .filter(function (g) { return g.length > 1; })
      .map(function (g) { return g.sort(function (a, b) { return a.name < b.name ? -1 : 1; }); })
      .sort(function (a, b) { return a[0].name < b[0].name ? -1 : 1; });
  }

  function renderOverlaps() {
    var all = clusters();
    var groups = all.filter(function (g) { return g.some(matches); });
    countEl.textContent = plural(groups.length, 'group', 'groups') + ' of overlapping plugins';
    clear(results);
    if (!groups.length) {
      results.appendChild(el('p', { cls: 'empty', text: all.length ? 'No overlap group matches the search and filters. Clear the filters to see all groups.' : 'No plugin declares an overlap.' }));
      return;
    }
    groups.forEach(function (g) {
      var section = el('section', { cls: 'cluster' });
      section.appendChild(el('h2', { text: g.map(function (p) { return p.name; }).join(' / ') }));
      var table = el('table');
      var head = el('tr');
      head.appendChild(el('th', { text: 'Compare', attrs: { scope: 'col' } }));
      g.forEach(function (p) { head.appendChild(el('th', { text: p.name, attrs: { scope: 'col' } })); });
      table.appendChild(el('thead', {}, head));
      var body = el('tbody');
      [['Status', 'status'], ['Owner', 'owner'], ['Description', 'description'], ['Use when', 'whenToUse'], ['Avoid when', 'avoidWhen']].forEach(function (row) {
        var tr = el('tr');
        tr.appendChild(el('th', { text: row[0], attrs: { scope: 'row' } }));
        g.forEach(function (p) {
          var td = el('td');
          var v = p[row[1]];
          if (Array.isArray(v)) { if (v.length) { td.appendChild(listOf(v)); } } else { td.textContent = v; }
          tr.appendChild(td);
        });
        body.appendChild(tr);
      });
      table.appendChild(body);
      var scroll = el('div', { cls: 'scroll', attrs: { tabindex: '0', role: 'region', 'aria-label': 'Comparison of ' + g.map(function (p) { return p.name; }).join(', ') } }, table);
      section.appendChild(scroll);
      results.appendChild(section);
    });
  }

  function renderProfiles() {
    var words = state.q.toLowerCase().split(/\s+/).filter(Boolean);
    var shown = profiles.filter(function (p) {
      return words.every(function (w) { return p.hay.indexOf(w) >= 0; });
    });
    var exact = state.q.toLowerCase().trim();
    shown.sort(function (a, b) { return (b.name === exact ? 1 : 0) - (a.name === exact ? 1 : 0); });
    var filtered = Object.keys(selects).some(function (k) { return state[k] !== ''; });
    countEl.textContent = shown.length + ' of ' + plural(profiles.length, 'profile', 'profiles') +
      (filtered ? '. The category, tag, status and owner filters apply to plugins only.' : '');
    clear(results);
    if (!shown.length) {
      results.appendChild(el('p', { cls: 'empty', text: profiles.length ? 'No profile matches.' : 'This catalog lists no profiles.' }));
      return;
    }
    var grid = el('ul', { cls: 'grid', attrs: { 'aria-label': 'Profiles' } });
    shown.forEach(function (p) {
      var card = el('li', { cls: 'card' });
      card.appendChild(el('h2', { text: p.name }));
      var badges = el('ul', { cls: 'badges', attrs: { 'aria-label': 'Labels' } });
      if (p.status) { badges.appendChild(badge(p.status, p.status)); }
      if (badges.firstChild) { card.appendChild(badges); }
      if (p.description) { card.appendChild(el('p', { text: p.description })); }
      var dl = el('dl', { cls: 'facts' });
      fact(dl, 'Owner', p.owner ? el('span', { text: p.owner }) : null);
      if (p.whenToUse.length) { fact(dl, 'Use when', listOf(p.whenToUse)); }
      if (p.plugins && p.plugins.length) {
        fact(dl, 'Plugins', refs(p.plugins.map(function (id) {
          var found = byId.get(id);
          return found ? { text: id, view: 'plugins', q: found.name } : { text: id };
        })));
      }
      if (dl.firstChild) { card.appendChild(dl); }
      // A profile that only other profiles build on gets no run command.
      var base = p.addsNothing && p.children.length > 0;
      if (base) {
        card.appendChild(el('p', { cls: 'note', text: 'This profile adds no plugins, skills, MCP servers or prompts. It is a base for other profiles:' }));
        card.appendChild(profileRefs(p.children));
      } else if (p.plugins && !p.plugins.length) {
        card.appendChild(el('p', { cls: 'note', text: 'This profile selects no plugins.' }));
      }
      if (!base && PROFILE_NAME.test(p.name)) {
        card.appendChild(command('ccshelf run ' + p.name));
        card.appendChild(el('p', { cls: 'note', text: 'Before the first run, run ccshelf init and then ccshelf trust ' + p.name + '.' }));
      }
      grid.appendChild(card);
    });
    results.appendChild(grid);
  }

  // The tab buttons are built once: replacing a focused button moves the focus
  // to the top of the page.
  var tabs = VIEWS.map(function (v) {
    var b = el('button', { text: v.label, attrs: { type: 'button' } });
    b.addEventListener('click', function () { state.view = v.id; render(); });
    tabsEl.appendChild(b);
    return { id: v.id, button: b };
  });

  function render() {
    tabs.forEach(function (t) { t.button.setAttribute('aria-pressed', state.view === t.id ? 'true' : 'false'); });
    Object.keys(selects).forEach(function (k) { selects[k].disabled = state.view === 'profiles'; });
    // A chip or link inside the results is about to be replaced: keep the focus on the results.
    var focused = results.contains(document.activeElement);
    if (state.view === 'overlaps') { renderOverlaps(); }
    else if (state.view === 'profiles') { renderProfiles(); }
    else { renderPlugins(); }
    if (focused) { results.focus(); }
    writeHash();
  }

  function syncControls() {
    qEl.value = state.q;
    Object.keys(selects).forEach(function (k) {
      selects[k].value = state[k];
      if (selects[k].value !== state[k]) { state[k] = ''; selects[k].value = ''; }
    });
  }

  qEl.addEventListener('input', function () { state.q = qEl.value; render(); });
  Object.keys(selects).forEach(function (k) {
    selects[k].addEventListener('change', function () { state[k] = selects[k].value; render(); });
  });
  document.getElementById('reset').addEventListener('click', function () {
    state.q = ''; state.category = ''; state.tag = ''; state.status = ''; state.owner = '';
    syncControls();
    render();
    qEl.focus();
  });
  document.getElementById('controls').addEventListener('submit', function (ev) { ev.preventDefault(); });
  document.addEventListener('keydown', function (ev) {
    if (ev.key !== '/' || ev.ctrlKey || ev.metaKey || ev.altKey) { return; }
    var t = ev.target && ev.target.tagName;
    if (t === 'INPUT' || t === 'SELECT' || t === 'TEXTAREA') { return; }
    ev.preventDefault();
    qEl.focus();
  });
  window.addEventListener('hashchange', function () { if (readHash()) { syncControls(); render(); } });

  readHash();
  syncControls();
  render();
}());
