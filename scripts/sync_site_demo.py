#!/usr/bin/env python3
"""Keep the static demo in site/index.html equal to site/assets/demo-data.js.

The page shows the `frontend` profile without JavaScript: the shelf, the terminal
and the settings file. Those are hand-placed HTML, so this script rewrites them
from the captured data (--write) or fails when they differ (--check, default).
scripts/regen-site-demo.sh runs it in both modes. Standard library only.
"""

import argparse
import html
import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
STATIC = "frontend"  # the profile the page shows before any script runs


def load_data(js):
    return json.loads(js[js.index("{", js.index("window.CCSHELF_DEMO")) : js.rindex("}") + 1])


def esc(text):
    return html.escape(text, quote=False)


def replace_one(page, pattern, repl, what):
    """Replace the text between group 1 and group 2 of pattern, which must match once."""
    found = list(re.finditer(pattern, page, re.S))
    if len(found) != 1:
        raise ValueError("index.html: want exactly one %s, found %d" % (what, len(found)))
    m = found[0]
    return page[: m.end(1)] + repl + page[m.start(2) :]


def plural(n, one, many):
    return "%d %s" % (n, one if n == 1 else many)


def items_of(page, list_id):
    m = re.search(r'<ul class="items" id="%s">(.*?)</ul>' % list_id, page, re.S)
    if not m:
        raise ValueError("index.html: no list #%s" % list_id)
    return re.findall(r'data-id="([^"]+)"', m.group(1))


def set_item(page, item, state, tag):
    pat = r'(<li class="item )is-[a-z]+(" data-id="%s">)' % re.escape(item)
    page = replace_one(page, pat, state, "shelf item " + item)
    pat = r'(data-id="%s">(?:(?!</li>).)*?<span class="tag">)[^<]*(</span>)' % re.escape(item)
    return replace_one(page, pat, tag, "tag of " + item)


def render(page, data):
    """Return page with the static demo rewritten from data. It mirrors assets/site.js."""
    profiles = data["profiles"]
    d = profiles[STATIC]
    plugins = items_of(page, "plugin-items")
    servers = items_of(page, "mcp-items")
    for name, p in profiles.items():
        missing = [i for i in p["settings"].get("enabledPlugins", {}) if i.split("@")[0] not in plugins]
        missing += [s for s in p["mcpServers"] if s not in servers]
        if missing:
            raise ValueError("index.html: the shelf lacks %s, which profile %s names" % (", ".join(missing), name))
    picker = re.findall(r'name="profile" value="([^"]+)"', page)
    if sorted(picker) != sorted(profiles):
        raise ValueError("index.html: the picker offers %s, the data has %s" % (picker, sorted(profiles)))

    enabled = d["settings"].get("enabledPlugins", {})
    on = masked = protected = 0
    for item in plugins:
        state = enabled.get(item + "@acme")
        if state is True:
            page, on = set_item(page, item, "is-on", "on"), on + 1
        elif state is False:
            page, masked = set_item(page, item, "is-off", "masked"), masked + 1
        else:  # left out of enabledPlugins: protected
            page, protected = set_item(page, item, "is-protected", "always on"), protected + 1
    for item in servers:
        if item == "connectors":
            off = d["settings"].get("disableClaudeAiConnectors")
            page = set_item(page, item, "is-off" if off else "is-on", "hidden" if off else "on")
        elif item in d["mcpServers"]:
            page = set_item(page, item, "is-on", "on")
        else:
            page = set_item(page, item, "is-off", "not named")

    summary = "%s: %s on, %s kept on, %d masked. %s." % (
        STATIC,
        plural(on, "plugin", "plugins"),
        plural(protected, "protected plugin", "protected plugins"),
        masked,
        plural(len(d["mcpServers"]), "MCP server", "MCP servers"),
    )
    m = re.search(r"settings-([0-9a-f]{8})", d["command"])
    for pattern, text, what in (
        (r'(id="demo-summary"[^>]*>)[^<]*(</p>)', summary, "#demo-summary"),
        (r'(id="term-source">)[^<]*(</span>)', "profile: " + d["source"], "#term-source"),
        (r'(<span id="typed">)[^<]*(</span>)', "ccshelf dry-run " + STATIC, "#typed"),
        (r'(id="term-warn">)[^<]*(</pre>)', "\n".join(d["warnings"]), "#term-warn"),
        (r'(id="term-line">)[^<]*(</pre>)', d["command"], "#term-line"),
        (r'(id="term-file">)[^<]*(</span>)', "settings-%s\u2026json" % m.group(1) if m else "settings file", "#term-file"),
        (r'(<pre[^>]*id="term-json"[^>]*>).*?(</pre>)', json.dumps(d["settings"], indent=2, ensure_ascii=False), "#term-json"),
        (r'(<span id="cap-commit">)[^<]*(</span>)', data["captured"]["commit"], "#cap-commit"),
    ):
        page = replace_one(page, pattern, esc(text), what)
    return page


def main(argv):
    ap = argparse.ArgumentParser(description=__doc__.split("\n", 1)[0])
    ap.add_argument("--data", default=str(ROOT / "site" / "assets" / "demo-data.js"))
    ap.add_argument("--page", default=str(ROOT / "site" / "index.html"))
    mode = ap.add_mutually_exclusive_group()
    mode.add_argument("--write", action="store_true")
    mode.add_argument("--check", action="store_true")
    args = ap.parse_args(argv)
    page_path = Path(args.page)
    page = page_path.read_bytes().decode("utf-8")
    try:
        want = render(page, load_data(Path(args.data).read_bytes().decode("utf-8")))
    except ValueError as err:
        print("sync-site-demo: %s" % err, file=sys.stderr)
        return 1
    if args.write:
        page_path.write_bytes(want.encode("utf-8"))
    elif want != page:
        print("sync-site-demo: the static demo in site/index.html is stale: run `just site-demo`", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
