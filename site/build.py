#!/usr/bin/env python3
"""Builds the GitHub Pages site into ./_site.

  pip install markdown
  python site/build.py

The landing page is site/index.html. Documentation pages are generated from
Markdown that already lives in the repository (docs/*.md and the root files),
so the docs on GitHub and on the website are always the same text.
"""
import html, re, shutil, sys
from datetime import date
from pathlib import Path

import markdown

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / "_site"
BASE = "https://mrmhthegreat.github.io/timetable-generator"
REPO = "https://github.com/mrmhthegreat/timetable-generator"

# (slug, source file, nav group)
PAGES = [
    ("index", "docs/index.md", "Start"),
    ("getting-started", "docs/getting-started.md", "Start"),
    ("concepts", "docs/concepts.md", "Start"),
    ("importing", "docs/importing.md", "Guides"),
    ("users-and-roles", "docs/users-and-roles.md", "Guides"),
    ("languages", "docs/languages.md", "Guides"),
    ("api", "docs/api.md", "Guides"),
    ("locking-down", "docs/locking-down.md", "Guides"),
    ("deployment", "DEPLOY.md", "Guides"),
    ("architecture", "ARCHITECTURE.md", "Project"),
    ("contributing", "CONTRIBUTING.md", "Project"),
    ("security", "SECURITY.md", "Project"),
    ("limitations", "docs/limitations.md", "Project"),
    ("code-of-conduct", "CODE_OF_CONDUCT.md", "Project"),
]
ROOT_LINKS = {  # links between root files become links between site pages
    "README.md": "index.html", "DEPLOY.md": "deployment.html", "ARCHITECTURE.md": "architecture.html",
    "CONTRIBUTING.md": "contributing.html", "SECURITY.md": "security.html",
    "CODE_OF_CONDUCT.md": "code-of-conduct.html",
}
SLUG_BY_SRC = {src: slug for slug, src, _ in PAGES}

def fix_links(body: str, src: str) -> str:
    def repl(m):
        href = m.group(1)
        if re.match(r"^(https?:|mailto:|#)", href):
            return m.group(0)
        path, _, frag = href.partition("#")
        name = Path(path).name
        if name in ROOT_LINKS:
            new = ROOT_LINKS[name]
        elif name.endswith(".md") and f"docs/{name}" in SLUG_BY_SRC:
            new = SLUG_BY_SRC[f"docs/{name}"] + ".html"
        elif path.endswith(".html") or not path:
            return m.group(0)
        else:  # anything else in the repo (LICENSE, examples/, .github/...) lives on GitHub
            new = f"{REPO}/blob/main/{Path(path).as_posix().lstrip('./')}"
        return f'href="{new}{"#" + frag if frag else ""}"'
    return re.sub(r'href="([^"]*)"', repl, body)

def nav(current: str) -> str:
    out, group = [], None
    for slug, _, g in PAGES:
        if g != group:
            out.append(f"<h2>{g}</h2>"); group = g
        title = TITLES[slug]
        cur = ' aria-current="page"' if slug == current else ""
        out.append(f'<a href="{slug}.html"{cur}>{html.escape(title)}</a>')
    return "\n".join(out)

TITLES, DESCS, BODIES = {}, {}, {}
md = markdown.Markdown(extensions=["tables", "fenced_code", "toc", "sane_lists"], extension_configs={"toc": {"permalink": False}})
for slug, src, _ in PAGES:
    text = (ROOT / src).read_text(encoding="utf-8")
    md.reset()
    body = md.convert(text)
    m = re.search(r"<h1[^>]*>(.*?)</h1>", body, re.S)
    TITLES[slug] = re.sub(r"<[^>]+>", "", m.group(1)) if m else slug.title()
    p = re.search(r"<p>(.*?)</p>", body, re.S)
    d = re.sub(r"\s+", " ", re.sub(r"<[^>]+>", "", p.group(1))).strip() if p else ""
    DESCS[slug] = (d[:157] + "...") if len(d) > 160 else d
    BODIES[slug] = fix_links(body, src)

ICON = '<svg viewBox="0 0 24 24" width="26" height="26" aria-hidden="true"><rect x="2.5" y="2.5" width="19" height="19" rx="4" fill="none" stroke="#fff" stroke-width="1.6"/><path d="M2.5 8.8h19M8.8 2.5v19" stroke="#fff" stroke-width="1.6"/><rect x="10.6" y="10.6" width="5.4" height="5.4" rx="1" fill="#e0a43a"/></svg>'

def page(slug: str) -> str:
    title = TITLES[slug]
    full = f"{title} | Timetable Generator docs" if slug != "index" else "Documentation | Timetable Generator"
    url = f"{BASE}/docs/{'' if slug == 'index' else slug + '.html'}"
    desc = html.escape(DESCS[slug] or "Documentation for Timetable Generator.", quote=True)
    src = dict((s, f) for s, f, _ in PAGES)[slug]
    order = [s for s, _, _ in PAGES]
    i = order.index(slug)
    prev = f'<a href="{order[i-1]}.html"><small>Previous</small>{html.escape(TITLES[order[i-1]])}</a>' if i > 0 else "<span></span>"
    nxt = f'<a class="next" href="{order[i+1]}.html"><small>Next</small>{html.escape(TITLES[order[i+1]])}</a>' if i < len(order) - 1 else "<span></span>"
    ld = ('{"@context":"https://schema.org","@type":"TechArticle","headline":%s,"url":"%s","inLanguage":"en",'
          '"author":{"@type":"Person","name":"mrmhthegreat"},"isPartOf":{"@type":"WebSite","name":"Timetable Generator","url":"%s/"}}'
          % (__import__("json").dumps(title), url, BASE))
    return f"""<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{html.escape(full)}</title><meta name="description" content="{desc}">
<link rel="canonical" href="{url}"><meta name="robots" content="index, follow"><meta name="theme-color" content="#101c2e">
<link rel="icon" href="../favicon.svg" type="image/svg+xml">
<meta property="og:type" content="article"><meta property="og:site_name" content="Timetable Generator">
<meta property="og:title" content="{html.escape(full, quote=True)}"><meta property="og:description" content="{desc}"><meta property="og:url" content="{url}">
<meta property="og:image" content="{BASE}/assets/og.png"><meta name="twitter:card" content="summary_large_image">
<link rel="stylesheet" href="../assets/style.css">
<script type="application/ld+json">{ld}</script></head><body>
<a class="skip" href="#main">Skip to content</a>
<header class="site-head"><div class="wrap"><a class="brand" href="../">{ICON}Timetable Generator</a>
<nav aria-label="Main"><a href="../#features" class="opt">Features</a><a href="./" aria-current="page">Docs</a><a href="../#download" class="opt">Download</a></nav>
<a class="gh" href="{REPO}">GitHub</a></div></header>
<div class="wrap docs"><nav class="docs-nav" aria-label="Documentation">{nav(slug)}</nav>
<main id="main"><article class="doc">
{BODIES[slug]}
<div class="pager">{prev}{nxt}</div>
<p class="edit"><a href="{REPO}/edit/main/{src}">Edit this page on GitHub</a></p>
</article></main></div>
<footer class="site-foot"><div class="wrap"><span>Timetable Generator. MIT licence.</span><span><a href="../">Home</a> &nbsp; <a href="{REPO}">GitHub</a> &nbsp; <a href="{REPO}/issues">Issues</a></span></div></footer>
</body></html>"""

def main():
    if OUT.exists():
        shutil.rmtree(OUT)
    (OUT / "docs").mkdir(parents=True)
    shutil.copytree(ROOT / "site" / "assets", OUT / "assets")
    for f in ("index.html", "favicon.svg"):
        shutil.copy(ROOT / "site" / f, OUT / f)
    for slug, _, _ in PAGES:
        (OUT / "docs" / f"{slug}.html").write_text(page(slug), encoding="utf-8")
    # search engines
    today = date.today().isoformat()
    urls = [f"{BASE}/"] + [f"{BASE}/docs/{'' if s == 'index' else s + '.html'}" for s, _, _ in PAGES]
    (OUT / "sitemap.xml").write_text(
        '<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n'
        + "".join(f"  <url><loc>{u}</loc><lastmod>{today}</lastmod></url>\n" for u in urls) + "</urlset>\n")
    (OUT / "robots.txt").write_text(f"User-agent: *\nAllow: /\n\nSitemap: {BASE}/sitemap.xml\n")
    (OUT / ".nojekyll").write_text("")
    (OUT / "404.html").write_text(f"""<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Page not found | Timetable Generator</title><meta name="robots" content="noindex"><link rel="icon" href="/timetable-generator/favicon.svg">
<link rel="stylesheet" href="/timetable-generator/assets/style.css"></head><body>
<header class="site-head"><div class="wrap"><a class="brand" href="/timetable-generator/">{ICON}Timetable Generator</a></div></header>
<main class="wrap" style="padding:96px 24px;max-width:640px"><h1>That page does not exist</h1>
<p style="color:var(--muted);margin:14px 0 26px">It may have moved. Start from the home page or the documentation.</p>
<a class="btn btn-primary" href="/timetable-generator/">Home</a> <a class="btn btn-ghost" href="/timetable-generator/docs/">Documentation</a></main></body></html>""")
    print(f"built {len(PAGES)} docs pages + landing into {OUT}")

if __name__ == "__main__":
    sys.exit(main())
