# ccshelf website

A static site: `index.html`, `404.html`, `assets/`, plus a `/docs` section that is **generated** from the repository's Markdown at build time (`scripts/build_docs.py`, Python standard library only, no static-site generator). No framework, no external requests (a strict Content-Security-Policy `<meta>` allows only the site itself). It works from `file://` and from a project subpath such as `/ccshelf/`, because every URL is relative.

The committed `site/` is only the hand-written part. Its links to `docs/` resolve in the built output, so build before you preview or check.

## Build and preview

```sh
just site-build                                   # builds dist/site (gitignored) and validates it
python3 -m http.server 8000 --directory dist/site # then open http://localhost:8000/
```

Or open `dist/site/index.html` directly. `just docs-site` renders only the docs pages into `dist/site/docs` (no validation), for quick iteration on the Markdown or on `assets/docs.css`.

## The documentation section

`scripts/build_docs.py` renders `docs/README.md`, `DECISIONS.md`, `design/*.md`, `research/*.md` and the generated `reference/cli.md`: a grouped sidebar (a menu button on narrow screens), a per-page table of contents, heading anchors, previous and next links, copy buttons on code blocks, tables that scroll sideways, the confidence markers as labelled marks, and a search box that reads the generated `docs/search-index.js` (no network; it works from `file://`). The search ignores small words, knows a few synonyms (`SYNONYMS` in `docs-search.js`) and shows partial matches when no section has every word. It ranks a page by its group: guides first, then reference, design notes and records (`KINDS` in `build_docs.py`). Without JavaScript the sidebar and every link still work. Styles are in `assets/docs.css` (built on the tokens of `site.css`), behavior in `assets/docs.js` and `assets/docs-search.js`.

- **Links.** Links between notes become links between the generated pages. A link to another repository file or folder becomes `REPO_URL/blob/main/<path>` (`tree/` for a folder) and fails the build if the target is missing. External links are live only for the repository and `code.claude.com`; any other address in the research notes is shown as text.
- **Not rendered.** The three interactive widgets of `docs/report.html` need a script, which the CSP forbids; the page shows a note that points to the report in the repository. `report.html` itself is not copied.
- **New notes.** Add a new `docs/**/*.md` file to `PAGES` in `scripts/build_docs.py`, or the build fails.
- **The command reference** (`docs/reference/cli.md`) is generated from the real binary: `scripts/gen-cli-reference.sh --write` regenerates it and CI runs `--check`.

## Check

```sh
just site-check              # unit tests of the validator, docs builder, demo sync and page scripts (needs node), then build dist/site and validate it
bash scripts/check-site.sh   # build dist/site and validate it (no unit tests)
bash scripts/check-site.sh --built <dir>   # validate an existing directory
```

- **Search engines.** `scripts/build-site.sh` writes `sitemap.xml` (every page except `404.html`) and adds a `Sitemap:` line to `robots.txt`. The home page has a `SoftwareApplication` JSON-LD block. The FAQ has a matching `FAQPage` block and each docs page a `BreadcrumbList` block. These are the only inline `<script>` elements the checker allows, because the CSP does not run data blocks. The build also writes `llms.txt`, an index of the pages. The checker needs a unique title and meta description per page, with a description of at most 160 characters. `scripts/gen_icons.py` redraws `favicon.ico` and `apple-touch-icon.png` from the shapes of `favicon.svg`.

`scripts/check_site.py` fails on external URLs, broken links and fragments, missing alt text or image sizes, duplicate ids, a missing or weak CSP, inline handlers and more. For the generated docs pages it also checks a skip link, one `<h1>`, a navigation that lists every page, a search index that matches the pages, and orphan pages. CI runs it on every pull request, on the built output.

## The loadout demo is captured output

`assets/demo-data.js` holds the commands and settings files that the hero demo shows. They are printed by the real `ccshelf dry-run` against the fictional example org in `examples/org-data-repo`, with the repository's fake `claude` (never the real one), in a throwaway HOME. The static `frontend` example in `index.html` (shelf, terminal, settings file and commit label) shows the same data to visitors without JavaScript. The profile picker stays hidden without JavaScript, because only the script acts on it.

After a change to the generator, the dry-run output, the example profiles or the settings schema, run one command:

```sh
just site-demo         # rewrites assets/demo-data.js and the static example in index.html
just site-demo-check   # fails if either one is stale; CI runs it in the site job
```

`scripts/sync_site_demo.py` owns the static example: do not edit those elements by hand. It also fails when a profile names a plugin or MCP server that has no item on the shelf.

What the page says under the terminal is one line: real `ccshelf dry-run` output, the commit, the fictional `acme` org, the fake `claude`. The longer account lives here: cache paths in the captured output are shortened to `~/.cache/ccshelf/`, the profiles come from `examples/org-data-repo`, and nothing on the page runs `ccshelf`; the script only replays the captured data.

## Header, print and contrast themes

Below 1000px the header links fold behind a Menu button. Without JavaScript the links wrap and stay visible. The header does not stick on phones and on windows less than 500px high, which includes zoomed pages. `site.css` holds the print and forced-colors rules for the home page and the docs pages. `docs.css` adds only what the docs need.

The `FAQPage` data block must repeat the visible questions and answers. `check_site.py` compares them.

## Addresses

- **Repository link.** The href of `<a id="repo">` in `index.html` is `REPO_URL`; every other repository link starts with it (the validator enforces that). To publish for another repository, edit it in one find-and-replace in `index.html`, or pass `--repo-url` to `scripts/build-site.sh` at deploy time.
- **Site address.** `canonical`, `og:url` and the social image use the placeholder `__SITE_URL__`, and `404.html` has a `<!--SITE_BASE-->` marker. `scripts/build-site.sh <out> <site_url>` fills them in on a copy and validates the result (it also renders the docs pages into `<out>/docs` first; those are never committed).

## Publishing

The site is published automatically (decision D-45, which supersedes D-34). `.github/workflows/pages.yml` runs on every push to `main` that changes `site/`, `docs/`, the site build scripts or the workflow itself, and on `workflow_dispatch` (Actions tab > pages > Run workflow; pass `repo_url` only if `site/index.html` should link somewhere else). Pull requests never deploy; the `site` job in `ci.yml` builds and validates the site for them.

One-time setup: Settings > Pages > Source "GitHub Actions". The live site is https://yorch.github.io/ccshelf/. To stop automatic deploys, remove the `push` trigger from `pages.yml` and keep `workflow_dispatch`.
