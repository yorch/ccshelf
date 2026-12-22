#!/usr/bin/env python3
"""Tests for sync_site_demo.py (standard library only)."""
import unittest
from pathlib import Path

from sync_site_demo import load_data, render

ROOT = Path(__file__).resolve().parent.parent
PAGE = (ROOT / "site" / "index.html").read_text(encoding="utf-8")


def data():
    return load_data((ROOT / "site" / "assets" / "demo-data.js").read_text(encoding="utf-8"))


class SyncTests(unittest.TestCase):
    def test_committed_page_matches_committed_data(self):
        self.assertEqual(render(PAGE, data()), PAGE, "run `just site-demo`")

    def test_every_static_block_follows_the_data(self):
        d = data()
        f = d["profiles"]["frontend"]
        f["command"] = "claude --mcp-config m --settings s/settings-0123456789.json"
        f["warnings"] = ["warn: <new>"]
        f["settings"] = {"enabledPlugins": {"design-kit@acme": False}, "outputStyle": "A&B"}
        f["mcpServers"] = []
        d["captured"]["commit"] = "abcdef0"
        page = render(PAGE, d)
        for want in (
            'id="term-line">claude --mcp-config m --settings s/settings-0123456789.json</pre>',
            'id="term-warn">warn: &lt;new&gt;</pre>',
            'id="term-file">settings-01234567\u2026json<',
            '"outputStyle": "A&amp;B"',
            '<span id="cap-commit">abcdef0</span>',
            '<li class="item is-off" data-id="design-kit">',
            '<li class="item is-off" data-id="figma">',
            "frontend: 0 plugins on, 6 protected plugins kept on, 1 masked. 0 MCP servers.",
        ):
            self.assertIn(want, page)
        self.assertEqual(render(page, d), page)

    def test_a_server_without_a_shelf_item_fails(self):
        d = data()
        d["profiles"]["sre"]["mcpServers"] = ["brand-new"]
        with self.assertRaisesRegex(ValueError, "brand-new"):
            render(PAGE, d)


if __name__ == "__main__":
    unittest.main()
