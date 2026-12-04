#!/usr/bin/env python3
"""Build the MAPLE Badger website: the hand-written pages in app/site/ and the docs in docs/public/.

The documents are converted to plain HTML. Python standard library only.

    python3 app/site/tools/build.py [--out _site] [--site-url https://kinncj.github.io/maple-badger/]
                                    [--simulator DIR | --no-simulator] [--docs DIR] [--site-src DIR]

Only docs/public/ is published: the internal documents (architecture, protocol, hooks, ADRs) are
never converted, because a page is published when someone writes it into docs/public/.

What it does:

  1. Copies app/site/ to the output directory (anything under a directory or file whose name starts
     with "_", and the tools/ folder, are left out). The brand logo and, when app/site/ has none, the
     favicon come from the companion's setup page.
  2. Converts docs/public/**/*.md (and LICENSE, when there is one) to HTML under <out>/docs/
     (docs/public/index.md becomes docs/index.html), with GitHub-style heading anchors.
  3. Puts the live demo together: the badge app as try/app/__init__.py, and the badge simulator
     (fetched and checked by app/site/tools/simulator.py) under try/simulator/.
  4. Fills each page's Content-Security-Policy, and checks every internal link and anchor in the
     output; exits non-zero if any is broken.
  5. Writes sitemap.xml, robots.txt and .nojekyll.

Screenshots for the documents are the files in app/site/img/docs/, placed with a <figure> block (an
<img> with width and height, and a <figcaption>); see DOC_IMAGES_DIR. SVG diagrams there are checked
too: no scripts, event handlers, embedded or external content, and a <title>; see check_svg.

Everything the documents contain is escaped. Raw HTML is reduced to a short allow-list
of tags and attributes, and nothing is loaded from another origin.
"""
import argparse
import base64
import hashlib
import html
import json
import os
import posixpath
import re
import shutil
import subprocess
import sys
from html.parser import HTMLParser
from urllib.parse import unquote

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "..", ".."))
DEFAULT_SITE_URL = "https://kinncj.github.io/maple-badger/"
REPO_URL = "https://github.com/kinncj/maple-badger"
SITE_SRC = os.path.join(ROOT, "app", "site")
SIMULATOR_TOOL = os.path.join(ROOT, "app", "site", "tools", "simulator.py")
BADGE_APP = os.path.join(ROOT, "app", "badge", "companion", "__init__.py")
# The brand: the setup page's logo and mark. A logo.svg (or favicon.svg) in app/site/ wins.
BRAND_LOGO = os.path.join(ROOT, "app", "companion", "ui", "static", "logo.svg")
BRAND_MARK = os.path.join(ROOT, "app", "companion", "ui", "static", "mark.svg")


def _hash(path):
    """A short hash of a shared file (a stylesheet, a script), added to its link so a browser that
    cached an older copy fetches the new one."""
    try:
        with open(path, "rb") as fh:
            return hashlib.sha256(fh.read()).hexdigest()[:8]
    except OSError:
        return "0"


ASSET_REF = re.compile(r'\b(src|href)="([^":?#]+\.(?:js|css))"')


def version_assets(path, out_dir):
    """Add a hash to every local script and stylesheet a hand-written page loads (src="landing.js",
    href="docs/docs.css"), as the generated pages do. A reference that already has a query is left alone."""
    with open(path, encoding="utf-8") as fh:
        text = fh.read()

    def ref(m):
        target = os.path.normpath(os.path.join(os.path.dirname(path), unquote(m.group(2))))
        if not target.startswith(out_dir) or not os.path.isfile(target):
            return m.group(0)  # the link checker reports it
        return '%s="%s?v=%s"' % (m.group(1), m.group(2), _hash(target))
    new = ASSET_REF.sub(ref, text)
    if new != text:
        with open(path, "w", encoding="utf-8") as fh:
            fh.write(new)


# Top-level documents that are published besides docs/public/: source path -> output path
# under docs/. Only the licence, and only when the repository has one.
TOP_DOCS = {"LICENSE": "license.html"}
# Both are relative to ROOT and set from the arguments in main().
PUBLIC_DIR = "docs/public"
# Screenshots for the public documents live in app/site/img/docs/ (published as img/docs/). A page refers to
# the light one ("x-light.webp", as ../../app/site/img/docs/x-light.webp) inside a <figure>, with its width and
# height; when an "x-dark.webp" sibling exists, both are emitted and the stylesheet shows the one that matches
# the page's colour theme. Filled in by main(); a local image that is not there is a build error.
DOC_IMAGES_DIR = "app/site/img/docs"
IMAGES = {}

# ---------------------------------------------------------------------------- slugs

def slug(heading):
    """GitHub's heading anchor. Kept identical to docs/check-docs.py."""
    h = re.sub(r"!\[[^\]]*\]\([^)]*\)", "", heading)
    h = re.sub(r"\[([^\]]*)\]\([^)]*\)", r"\1", h)
    h = re.sub(r"<[^>]+>", "", h)
    h = h.replace("`", "").replace("*", "")
    h = h.strip().lower()
    h = re.sub(r"[^\w\- ]", "", h)
    return h.replace(" ", "-")


# ---------------------------------------------------------------------------- links

class Site:
    """Knows which source file becomes which page, and resolves links between them."""

    def __init__(self):
        self.pages = {}      # repo path -> output path relative to the site root
        self.extra = {}      # hand-written pages: link targets only, never rendered
        self.ids = {}        # output path -> set of element ids
        self.hrefs = []      # (output path, href) to verify at the end
        self.unlinked = set()
        self.image_problems = []

    def add_page(self, src, out):
        self.pages[src] = out

    def rel(self, from_out, to_out):
        return os.path.relpath(to_out, os.path.dirname(from_out) or ".").replace(os.sep, "/")

    def resolve(self, url, src, cur_out):
        """Return (href, external) for a link in document src, or (None, False) if the
        target is not published."""
        url = url.strip()
        if re.match(r"^(https?://|mailto:)", url, re.I):
            return url, True
        if re.match(r"^[a-z][a-z0-9+.-]*:", url, re.I):
            return None, False  # javascript:, data:, file: ...
        path, _, frag = url.partition("#")
        frag = unquote(frag)
        if not path:
            return ("#" + frag if frag else "#"), False
        target = os.path.normpath(os.path.join(os.path.dirname(src), unquote(path))).replace(os.sep, "/")
        if os.path.isdir(os.path.join(ROOT, target)):
            for cand in (target + "/README.md",):
                if cand in self.pages:
                    target = cand
                    break
        if target in self.pages or target in self.extra:
            href = self.rel(cur_out, self.pages.get(target) or self.extra[target])
            if frag:
                href += "#" + frag
            self.hrefs.append((cur_out, href))
            return href, False
        self.unlinked.add((src, url))
        return None, False

    def image(self, url, src, cur_out):
        if re.match(r"^[a-z][a-z0-9+.-]*:", url.strip(), re.I) or url.strip().startswith("//"):
            return None
        target = os.path.normpath(os.path.join(os.path.dirname(src), unquote(url.strip()))).replace(os.sep, "/")
        out = IMAGES.get(target)
        if not out:
            self.image_problems.append("%s: an image the site does not publish (only %s/ is): %s" % (src, DOC_IMAGES_DIR, url))
            return None
        return self.rel(cur_out, out)

    def image_tags(self, attrs, src, cur_out):
        """The <img> tag(s) for a raw-HTML image: width and height are required and must match the file,
        and an "-light" image with a "-dark" sibling becomes a pair the stylesheet switches by theme."""
        url = (attrs.get("src") or "").strip()
        rel = self.image(url, src, cur_out)
        if rel is None:
            return None
        target = os.path.normpath(os.path.join(os.path.dirname(src), unquote(url))).replace(os.sep, "/")
        alt = html.escape(attrs.get("alt") or "")
        if not alt:
            self.image_problems.append("%s: an image without alt text: %s" % (src, url))
        w, h = attrs.get("width") or "", attrs.get("height") or ""
        size = image_size(os.path.join(ROOT, target))
        if not (w.isdigit() and h.isdigit()):
            self.image_problems.append("%s: an image needs width and height (the file is %s): %s" % (src, size, url))
        elif size and size != (int(w), int(h)):
            self.image_problems.append("%s: width/height %sx%s do not match the file (%dx%d): %s" % (src, w, h, size[0], size[1], url))
        base, ext = os.path.splitext(target)
        phone = " phone" if "-phone-" in os.path.basename(target) else ""
        dims = ' width="%s" height="%s"' % (w, h) if w.isdigit() and h.isdigit() else ""
        dark = base[:-len("-light")] + "-dark" + ext if base.endswith("-light") else None
        tag = '<img class="shot%s%s" src="%s" alt="%s"%s loading="lazy" decoding="async">'
        if dark and dark in IMAGES:
            if image_size(os.path.join(ROOT, dark)) != size:
                self.image_problems.append("%s: the light and dark images differ in size: %s" % (src, url))
            return (tag % (" shot-light", phone, html.escape(rel), alt, dims) +
                    tag % (" shot-dark", phone, html.escape(self.rel(cur_out, IMAGES[dark])), alt, dims))
        return tag % ("", phone, html.escape(rel), alt, dims)


SVG_ROOT = re.compile(r"<svg\b[^>]*>", re.S)


def image_size(path):
    """(width, height) of a PNG, WebP or SVG file, or None."""
    try:
        with open(path, "rb") as fh:
            b = fh.read(64)
    except OSError:
        return None
    if path.endswith(".svg"):
        try:
            with open(path, encoding="utf-8") as fh:
                return image_size_text(fh.read(4096))
        except (OSError, UnicodeDecodeError):
            return None
    if b[:8] == b"\x89PNG\r\n\x1a\n":
        return int.from_bytes(b[16:20], "big"), int.from_bytes(b[20:24], "big")
    if b[:4] == b"RIFF" and b[8:12] == b"WEBP":
        kind = b[12:16]
        if kind == b"VP8X":
            return 1 + int.from_bytes(b[24:27], "little"), 1 + int.from_bytes(b[27:30], "little")
        if kind == b"VP8 ":
            return int.from_bytes(b[26:28], "little") & 0x3FFF, int.from_bytes(b[28:30], "little") & 0x3FFF
        if kind == b"VP8L":
            v = int.from_bytes(b[21:25], "little")
            return (v & 0x3FFF) + 1, ((v >> 14) & 0x3FFF) + 1
    return None


# Things a published diagram may not contain. An <img> never runs an SVG's scripts, but the file is also
# reachable by its own URL, where it would; and a diagram has no business loading anything.
SVG_FORBIDDEN = [
    (re.compile(r"<script\b", re.I), "a script"),
    (re.compile(r"<foreignObject\b", re.I), "embedded HTML (foreignObject)"),
    (re.compile(r"\son[a-z]+\s*=", re.I), "an event handler"),
    (re.compile(r"<(image|use|iframe|embed|object)\b", re.I), "an embedded or referenced resource"),
    (re.compile(r"(?:xlink:)?href\s*=", re.I), "a link"),
    (re.compile(r"url\(\s*['\"]?(?!#)", re.I), "an outside url()"),
    (re.compile(r"@import", re.I), "a stylesheet import"),
    (re.compile(r"<!ENTITY|<!DOCTYPE", re.I), "a DTD or entity"),
]


def check_svg(text, rel):
    """Problems with one published SVG diagram: it must be a plain static picture (no scripts, handlers,
    links or loaded content) with a <title> for assistive technology."""
    problems = []
    for rx, what in SVG_FORBIDDEN:
        m = rx.search(text)
        if m:
            line = text.count("\n", 0, m.start()) + 1
            problems.append("%s:%d: a published diagram may not contain %s: %r" % (rel, line, what, m.group(0)[:40]))
    if not re.search(r"<svg\b[^>]*>\s*<title>[^<]+</title>", text):
        problems.append("%s: a published diagram needs a <title> right after <svg>" % rel)
    if image_size_text(text) is None:
        problems.append("%s: a published diagram needs width and height in pixels on <svg>" % rel)
    return problems


def image_size_text(text):
    """(width, height) from an SVG's root element, in whole pixels, or None."""
    m = SVG_ROOT.search(text)
    if not m:
        return None
    w = re.search(r'\swidth="(\d+)"', m.group(0))
    h = re.search(r'\sheight="(\d+)"', m.group(0))
    return (int(w.group(1)), int(h.group(1))) if w and h else None


def scan_svgs(out_dir):
    """Every SVG published under img/docs/ (the documentation's diagrams), checked with check_svg."""
    problems = []
    d = os.path.join(out_dir, "img", "docs")
    if not os.path.isdir(d):
        return problems
    for f in sorted(os.listdir(d)):
        if f.endswith(".svg"):
            with open(os.path.join(d, f), encoding="utf-8") as fh:
                problems += check_svg(fh.read(), "img/docs/" + f)
    return problems


# ---------------------------------------------------------------------------- inline

INLINE_TAGS = {"kbd", "b", "i", "em", "strong", "sub", "sup", "code"}


class Ctx:
    def __init__(self, site, src, out):
        self.site, self.src, self.out = site, src, out


def inline(text, ctx):
    """Render inline Markdown to HTML."""
    stash = []

    def keep(s):
        stash.append(s)
        return "\x00%d\x00" % (len(stash) - 1)

    # Code spans first, so nothing inside one is touched.
    def code(m):
        body = m.group(2)
        if len(body) > 1 and body.startswith(" ") and body.endswith(" ") and body.strip():
            body = body[1:-1]
        return keep("<code>" + html.escape(body, quote=False) + "</code>")

    text = re.sub(r"(`+)(?!`)(.+?)(?<!`)\1(?!`)", code, text, flags=re.S)
    # Autolinks <https://...>
    def auto(m):
        u = m.group(1)
        return keep('<a href="%s" rel="noopener">%s</a>' % (html.escape(u, quote=True), html.escape(u, quote=False)))
    text = re.sub(r"<(https?://[^\s<>]+)>", auto, text)
    # Allowed inline tags.
    def tag(m):
        return keep("<%s%s>" % ("/" if m.group(1) else "", m.group(2).lower()))
    text = re.sub(r"<(/?)(%s)>" % "|".join(INLINE_TAGS), tag, text, flags=re.I)
    text = re.sub(r"<br\s*/?>", lambda m: keep("<br>"), text, flags=re.I)
    text = re.sub(r"<!--.*?-->", "", text, flags=re.S)

    text = html.escape(text, quote=False)

    # Images.
    def img(m):
        alt, url = m.group(1), m.group(2)
        # A picture needs its width and height (no layout shift) and a theme pair: only the <figure> form has them.
        ctx.site.image_problems.append("%s: write an image as <figure><img src alt width height>...</figure>, "
                                       "not Markdown: %s" % (ctx.src, html.unescape(url)))
        return keep(html.escape(html.unescape(alt), quote=False)) if alt else ""
    text = re.sub(r"!\[([^\]]*)\]\(([^)\s]+)(?:\s+&quot;[^)]*?&quot;)?\)", img, text)

    # Links (text may itself hold stashed code spans).
    def link(m):
        label, url = m.group(1), html.unescape(m.group(2))
        href, external = ctx.site.resolve(url, ctx.src, ctx.out)
        inner = inline_rest(label)
        if href is None:
            return keep("<span class=\"nolink\" title=\"not published on this site\">%s</span>" % inner)
        extra = ' rel="noopener noreferrer"' if external else ""
        return keep('<a href="%s"%s>%s</a>' % (html.escape(href, quote=True), extra, inner))
    text = re.sub(r"\[((?:[^\[\]]|\[[^\]]*\])+)\]\(([^)\s]+)(?:\s+&quot;[^)]*?&quot;)?\)", link, text)

    text = inline_rest(text)
    return restore_stash(text, stash)


def restore_stash(text, stash):
    """Put the stashed pieces back, and the pieces inside them: a link's label is stashed with the code
    spans it holds still stashed ([`model_fallbacks`](...)). Each piece holds only earlier ones, so this ends."""
    def piece(m):
        return restore_stash(stash[int(m.group(1))], stash)
    return re.sub(r"\x00(\d+)\x00", piece, text) if "\x00" in text else text


def inline_rest(text):
    """Emphasis, strikethrough and hard breaks on already-escaped text."""
    text = re.sub(r"\*\*(?=\S)(.+?)(?<=\S)\*\*", r"<strong>\1</strong>", text, flags=re.S)
    text = re.sub(r"(?<![\w*])__(?=\S)(.+?)(?<=\S)__(?![\w*])", r"<strong>\1</strong>", text, flags=re.S)
    text = re.sub(r"(?<![\w*])\*(?=[^\s*])(.+?)(?<=[^\s*])\*(?![\w*])", r"<em>\1</em>", text, flags=re.S)
    text = re.sub(r"(?<![\w_])_(?=[^\s_])(.+?)(?<=[^\s_])_(?![\w_])", r"<em>\1</em>", text, flags=re.S)
    text = re.sub(r"~~(?=\S)(.+?)(?<=\S)~~", r"<del>\1</del>", text, flags=re.S)
    text = re.sub(r"(?: {2,}|\\)\n", "<br>\n", text)
    return text


# ---------------------------------------------------------------------------- raw HTML

ALLOWED = {"p", "div", "b", "i", "em", "strong", "sub", "sup", "br", "a", "img", "code", "kbd",
           "h1", "h2", "h3", "h4", "details", "summary", "table", "thead", "tbody", "tr", "th", "td", "span",
           "figure", "figcaption"}
VOID = {"br", "img"}


class Sanitizer(HTMLParser):
    def __init__(self, ctx):
        super().__init__(convert_charrefs=True)
        self.ctx, self.out, self.stack = ctx, [], []

    def handle_starttag(self, tag, attrs):
        if tag not in ALLOWED:
            return
        a = dict(attrs)
        out = ""
        if tag == "a":
            href, external = self.ctx.site.resolve(a.get("href") or "", self.ctx.src, self.ctx.out)
            if href is None:
                return
            out = ' href="%s"' % html.escape(href) + (' rel="noopener noreferrer"' if external else "")
        elif tag == "img":
            tags = self.ctx.site.image_tags(a, self.ctx.src, self.ctx.out)
            self.out.append(tags if tags is not None else html.escape(a.get("alt") or ""))
            return
        if a.get("align") in ("center", "right", "left"):
            out += ' class="align-%s"' % a["align"]
        self.out.append("<%s%s>" % (tag, out))
        if tag not in VOID:
            self.stack.append(tag)

    def handle_endtag(self, tag):
        if tag in ALLOWED and tag not in VOID and tag in self.stack:
            while self.stack:
                t = self.stack.pop()
                self.out.append("</%s>" % t)
                if t == tag:
                    break

    def handle_data(self, data):
        self.out.append(html.escape(data, quote=False))

    def close(self):
        super().close()
        while self.stack:
            self.out.append("</%s>" % self.stack.pop())


def sanitize_html(text, ctx):
    text = re.sub(r"<!--.*?-->", "", text, flags=re.S)
    s = Sanitizer(ctx)
    s.feed(text)
    s.close()
    return "".join(s.out)


# ---------------------------------------------------------------------------- blocks

HTML_BLOCK = re.compile(r"^\s*<(p|div|h[1-6]|details|table|center|picture|figure)(\s|>|/)", re.I)
FENCE = re.compile(r"^(\s*)(`{3,}|~{3,})\s*([\w+#.-]*)[^\n]*$")
HEADING = re.compile(r"^ {0,3}(#{1,6})[ \t]+(.+?)[ \t#]*$")
HR = re.compile(r"^ {0,3}([-*_])(?:[ \t]*\1){2,}[ \t]*$")
LIST_ITEM = re.compile(r"^(\s*)([-*+]|\d{1,9}[.)])(\s+)(.*)$")
TABLE_SEP = re.compile(r"^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$")


def split_cells(line):
    line = line.strip()
    if line.startswith("|"):
        line = line[1:]
    if line.endswith("|") and not line.endswith("\\|"):
        line = line[:-1]
    cells, cur, i = [], "", 0
    while i < len(line):
        if line[i] == "\\" and i + 1 < len(line) and line[i + 1] == "|":
            cur += "|"
            i += 2
            continue
        if line[i] == "`":  # a pipe inside a code span does not split a cell
            j = line.find("`", i + 1)
            if j != -1:
                # As in GitHub's tables, "\|" is a pipe inside code too: it is how a code span
                # in a table has to be written, and the backslash is not part of the code.
                cur += line[i:j + 1].replace("\\|", "|")
                i = j + 1
                continue
        if line[i] == "|":
            cells.append(cur.strip())
            cur = ""
        else:
            cur += line[i]
        i += 1
    cells.append(cur.strip())
    return cells


REF_HEADS = {"key", "command", "setting", "card", "header", "flag", "column"}


def breakable_names(cell_html):
    """Inside the code spans of a reference table's first cell, allow line breaks only after ".", "_",
    "]" and "|" (and at spaces): each piece between those points is kept whole, so
    `server.context_trim` can become "server." / "context_" / "trim" but never "conte" / "xt_tr" /
    "im", and `graph stats|nodes|wipe` breaks between its choices."""
    def code(m):
        text = m.group(1)
        if len(text) <= 14:
            return m.group(0)
        pieces = re.split(r"(?<=[._\]|])|(?= )|(?<= )", text)
        # A piece with a hyphen in it (maple-proxy) is kept whole too.
        return "<code>%s</code>" % "<wbr>".join('<span class="nw">%s</span>' % p if "-" in p else p for p in pieces if p)
    return re.sub(r"<code>(.*?)</code>", code, cell_html, flags=re.S)


# ---------------------------------------------------------------------------- code blocks

# A code block gets a label for its language, and a light colouring done here at build time (no script, no
# library): comments, strings, keys, flags, keywords. Every piece is escaped.
LANG_LABELS = {"sh": "Shell", "bash": "Shell", "shell": "Shell", "zsh": "Shell", "console": "Terminal",
               "powershell": "PowerShell", "ps1": "PowerShell", "yaml": "YAML", "yml": "YAML", "json": "JSON",
               "jsonc": "JSON", "sql": "SQL", "toml": "TOML", "ini": "INI", "python": "Python", "py": "Python",
               "go": "Go", "js": "JavaScript", "javascript": "JavaScript", "ts": "TypeScript", "csv": "CSV",
               "markdown": "Markdown", "md": "Markdown", "gherkin": "Gherkin", "http": "HTTP", "diff": "Diff",
               "dockerfile": "Dockerfile", "hcl": "HCL", "text": "", "txt": "", "": ""}

_STR = r"""'[^'\n]*'|"(?:[^"\\\n]|\\.)*\""""
_SQL_KW = ("select|from|where|group|by|order|limit|as|join|left|right|inner|outer|on|and|or|not|in|is|null|"
           "count|sum|avg|min|max|distinct|having|union|all|case|when|then|else|end|with|desc|asc|create|"
           "table|view|insert|into|values|update|set|delete|attach|install|load|copy|to|format|over|partition|"
           "coalesce|cast|date_trunc|between|like|true|false|read_json_auto|read_parquet|read_csv_auto|filter|round")
HL_RULES = {
    "sh": [("c", r"(?:^|(?<=\s))#.*$"), ("s", _STR), ("v", r"\$\{?[A-Za-z_][A-Za-z0-9_]*\}?"),
           ("p", r"^\$ (?=\S)"), ("k", r"(?:^|(?<=\|\s)|(?<=&&\s)|(?<=;\s))(?:sudo\s+)?[A-Za-z][\w.-]*(?=\s|$)"),
           ("f", r"(?<=\s)--?[A-Za-z][\w-]*")],
    "powershell": [("c", r"(?:^|(?<=\s))#.*$"), ("s", _STR), ("v", r"\$[A-Za-z_][\w:]*"),
                   ("k", r"^[A-Za-z][\w-]*(?=\s|$)"), ("f", r"(?<=\s)-[A-Za-z][\w-]*")],
    "yaml": [("c", r"(?:^|(?<=\s))#.*$"), ("k", r"^\s*(?:-\s+)?[\w.\-/\"']+:(?=\s|$)"), ("s", _STR),
             ("n", r"(?<![\w.-])(?:true|false|on|off|null|yes|no|-?\d+(?:\.\d+)?)(?![\w.-])")],
    "json": [("k", r'"(?:[^"\\\n]|\\.)*"(?=\s*:)'), ("s", r'"(?:[^"\\\n]|\\.)*"'),
             ("n", r"(?<![\w.])(?:true|false|null|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)(?![\w.])")],
    "sql": [("c", r"--.*$"), ("s", r"'[^'\n]*'"), ("k", r"(?i:\b(?:%s)\b)" % _SQL_KW), ("n", r"\b\d+(?:\.\d+)?\b")],
    "toml": [("c", r"(?:^|(?<=\s))[#;].*$"), ("h", r"^\s*\[[^\]\n]+\]"), ("k", r"^\s*[\w.\-\"]+(?=\s*=)"),
             ("s", _STR), ("n", r"(?<![\w.-])(?:true|false|-?\d+(?:\.\d+)?)(?![\w.-])")],
    "python": [("c", r"#.*$"), ("s", _STR),
               ("k", r"\b(?:def|class|return|import|from|as|if|elif|else|for|in|while|with|try|except|None|True|False|and|or|not|print)\b")],
    "gherkin": [("c", r"^\s*#.*$"), ("k", r"^\s*(?:Feature|Scenario|Scenario Outline|Background|Examples|Given|When|Then|And|But)\b:?"),
                ("s", r'"[^"\n]*"')],
}
for _a, _b in (("bash", "sh"), ("shell", "sh"), ("zsh", "sh"), ("console", "sh"), ("ps1", "powershell"),
               ("yml", "yaml"), ("jsonc", "json"), ("ini", "toml"), ("py", "python")):
    HL_RULES[_a] = HL_RULES[_b]
_HL_RX = {lang: re.compile("|".join("(?P<%s%d>%s)" % (cls, i, rx) for i, (cls, rx) in enumerate(rules)), re.M)
          for lang, rules in HL_RULES.items()}


def highlight(code, lang):
    """The HTML of a code block's text, coloured for its language (escaped as plain text otherwise)."""
    rx = _HL_RX.get(lang.lower())
    if not rx:
        return html.escape(code, quote=False)
    out, pos = [], 0
    for m in rx.finditer(code):
        if m.start() == m.end():
            continue
        cls = re.sub(r"\d+$", "", m.lastgroup)
        out.append(html.escape(code[pos:m.start()], quote=False))
        out.append('<span class="t-%s">%s</span>' % (cls, html.escape(m.group(0), quote=False)))
        pos = m.end()
    out.append(html.escape(code[pos:], quote=False))
    return "".join(out)


def code_block(body, lang):
    """A fenced block: a frame with the language's label (the copy button is added by site.js)."""
    lang = (lang or "").lower()
    label = LANG_LABELS.get(lang, lang.upper() if len(lang) <= 4 else lang.capitalize())
    cls = ' class="language-%s"' % html.escape(lang) if lang else ""
    head = '<span class="lang">%s</span>' % html.escape(label) if label else ""
    return '<div class="codeblock">%s<pre><code%s>%s</code></pre></div>' % (head, cls, highlight(body, lang))


# Callouts, written as GitHub writes them (so the page reads the same on GitHub):
#     > [!NOTE]            also TIP, IMPORTANT, WARNING, CAUTION; a title may follow: > [!TIP] Faster
#     > The text.
CALLOUT = re.compile(r"^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\][ \t]*(.*)$", re.I)
CALLOUT_TITLES = {"note": "Note", "tip": "Tip", "important": "Important", "warning": "Warning", "caution": "Caution"}
CALLOUT_ICONS = {
    "note": '<circle cx="12" cy="12" r="9"/><path d="M12 11v6M12 7.5v.01"/>',
    "tip": '<path d="M9 18h6M10 21h4M12 3a6 6 0 0 0-3.5 10.9c.6.5 1 1.2 1 2.1h5c0-.9.4-1.6 1-2.1A6 6 0 0 0 12 3z"/>',
    "important": '<path d="M4 4h16v12H8l-4 4z"/><path d="M12 7v4M12 13.5v.01"/>',
    "warning": '<path d="M12 3l10 18H2z"/><path d="M12 10v4M12 17.5v.01"/>',
    "caution": '<path d="M8 3h8l5 5v8l-5 5H8l-5-5V8z"/><path d="M12 8v5M12 16.5v.01"/>',
}

# Sections with these H2s are set apart as panels: "In plain words" (the short version for everyone) and the
# technical part (for those who want the detail).
PANEL_HEADS = {"in-plain-words": ("plain", "The short version"),
               "technical-details": ("tech", "For the curious"), "technical-notes": ("tech", "For the curious"),
               "the-technical-view": ("tech", "For the curious")}


def panels(body):
    """Wrap each top-level H2 section named in PANEL_HEADS in a <section class="panel ...">."""
    parts = re.split(r'(?=<h2 id=")', body)
    out = []
    for part in parts:
        m = re.match(r'<h2 id="([^"]+)"', part)
        kind = PANEL_HEADS.get(re.sub(r"-\d+$", "", m.group(1))) if m else None
        if kind:
            out.append('<section class="panel panel-%s" aria-labelledby="%s"><p class="panel-tag" aria-hidden="true">%s</p>\n%s</section>\n'
                       % (kind[0], m.group(1), kind[1], part.rstrip("\n")))
        else:
            out.append(part)
    return "".join(out)


class Doc:
    def __init__(self, site, src, out):
        self.ctx = Ctx(site, src, out)
        self.seen = {}
        self.ids = set()
        self.title = ""
        self.first_para = ""
        self.headings = []   # (level, id, inline HTML without links), for "On this page" and search
        self.marker = None   # a <!-- cards --> or <!-- steps --> comment waiting for the list under it

    def heading_id(self, text):
        s = slug(text)
        n = self.seen.get(s, 0)
        self.seen[s] = n + 1
        hid = s if n == 0 else "%s-%d" % (s, n)
        self.ids.add(hid)
        return hid

    def render(self, text):
        return panels(self.blocks(text.replace("\r\n", "\n").replace("\t", "    ").split("\n"), top=True))

    def blocks(self, lines, top=False):
        out, i, n = [], 0, len(lines)
        while i < n:
            line = lines[i]
            if not line.strip():
                i += 1
                continue
            m = FENCE.match(line)
            if m:
                indent, fence, lang = len(m.group(1)), m.group(2), m.group(3)
                body, i = [], i + 1
                close = re.compile(r"^\s*%s{%d,}\s*$" % (re.escape(fence[0]), len(fence)))
                while i < n and not close.match(lines[i]):
                    body.append(lines[i][indent:] if lines[i][:indent].strip() == "" else lines[i])
                    i += 1
                i += 1
                if lang == "mermaid":
                    sys.exit("%s: a mermaid diagram in a public document; the public site has no diagrams" % self.ctx.src)
                out.append(code_block("\n".join(body), lang))
                continue
            if line.lstrip().startswith("<!--"):
                mk = re.match(r"^\s*<!--\s*(cards|steps)\s*-->\s*$", line)
                while i < n and "-->" not in lines[i]:
                    i += 1
                i += 1
                if mk:
                    self.marker = mk.group(1)
                continue
            marker, self.marker = self.marker, None
            m = HEADING.match(line)
            if m:
                level, txt = len(m.group(1)), m.group(2)
                hid = self.heading_id(txt)
                if top and level == 1 and not self.title:
                    self.title = re.sub(r"<[^>]+>|[`*]", "", txt)
                rendered = inline(txt, self.ctx)
                if top:
                    self.headings.append((level, hid, re.sub(r"</?a\b[^>]*>", "", rendered)))
                out.append('<h%d id="%s">%s <a class="anchor" href="#%s" aria-label="Link to this heading">#</a></h%d>'
                           % (level, hid, rendered, hid, level))
                i += 1
                continue
            if HR.match(line):
                out.append("<hr>")
                i += 1
                continue
            if HTML_BLOCK.match(line):
                buf = []
                while i < n and lines[i].strip():
                    buf.append(lines[i])
                    i += 1
                raw = "\n".join(buf)
                if top and not self.title:
                    m1 = re.search(r"<h1[^>]*>(.*?)</h1>", raw, re.S | re.I)
                    if m1:
                        self.title = re.sub(r"<[^>]+>", "", m1.group(1)).strip()
                for h1 in re.finditer(r"<h1[^>]*>(.*?)</h1>", raw, re.S | re.I):
                    self.heading_id(re.sub(r"<[^>]+>", "", h1.group(1)))
                out.append(sanitize_html(raw, self.ctx))
                continue
            if "|" in line and i + 1 < n and TABLE_SEP.match(lines[i + 1]) and "-" in lines[i + 1]:
                head = split_cells(line)
                aligns = []
                for c in split_cells(lines[i + 1]):
                    c = c.strip()
                    aligns.append("center" if c.startswith(":") and c.endswith(":") else
                                  "right" if c.endswith(":") else "left" if c.startswith(":") else "")
                i += 2
                rows = []
                while i < n and lines[i].strip() and "|" in lines[i]:
                    rows.append(split_cells(lines[i]))
                    i += 1

                # A reference table (its first column names a key, a command, a header...) gets names that
                # break only after "." "_" or "]", and on a phone each row becomes a card whose fields are
                # labelled from the header (data-label).
                ref = re.sub(r"[`*]", "", head[0]).strip().lower() in REF_HEADS
                labels = [html.escape(re.sub(r"<[^>]+>|[`*]", "", h).strip(), quote=True) for h in head]

                def cell(tag, txt, k):
                    style = ' style="text-align:%s"' % aligns[k] if k < len(aligns) and aligns[k] else ""
                    body = inline(txt, self.ctx)
                    if ref and tag == "td":
                        if k == 0:
                            body = breakable_names(body)
                        elif labels[k]:
                            style += ' data-label="%s"' % labels[k]
                    return "<%s%s>%s</%s>" % (tag, style, body, tag)
                t = ['<div class="tablewrap"><table%s><thead><tr>' % (' class="ref"' if ref else "")]
                t += [cell("th", c, k) for k, c in enumerate(head)]
                t.append("</tr></thead><tbody>")
                for r in rows:
                    t.append("<tr>" + "".join(cell("td", r[k] if k < len(r) else "", k) for k in range(len(head))) + "</tr>")
                t.append("</tbody></table></div>")
                out.append("".join(t))
                continue
            if re.match(r"^ {0,3}>", line):
                buf = []
                while i < n and re.match(r"^ {0,3}>", lines[i]):
                    buf.append(re.sub(r"^ {0,3}> ?", "", lines[i]))
                    i += 1
                c = CALLOUT.match(buf[0].strip()) if buf else None
                if c:
                    kind = c.group(1).lower()
                    title = inline(c.group(2), self.ctx) if c.group(2).strip() else CALLOUT_TITLES[kind]
                    icon = ('<svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true" focusable="false" fill="none" '
                            'stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">%s</svg>' % CALLOUT_ICONS[kind])
                    out.append('<div class="callout c-%s" role="note"><p class="callout-t">%s<span>%s</span></p>%s</div>'
                               % (kind, icon, title, self.blocks(buf[1:])))
                else:
                    out.append("<blockquote>%s</blockquote>" % self.blocks(buf))
                continue
            m = LIST_ITEM.match(line)
            if m and not HR.match(line):
                html_list, i = self.list_block(lines, i)
                if marker == "cards" and html_list.startswith("<ul>"):
                    html_list = '<ul class="cards-grid">' + html_list[4:]
                    # "[Title](page.md): what it is" reads well in Markdown; on a card the title is its own line.
                    html_list = re.sub(r"(<li>(?:<strong>)?<a [^>]*>.*?</a>(?:</strong>)?)\s*[:\u2014\u2013-]\s*", r"\1 ", html_list)
                elif marker == "steps" and html_list.startswith("<ol"):
                    html_list = '<ol class="steps"' + html_list[3:]
                out.append(html_list)
                continue
            # Paragraph.
            buf = [line.strip()]
            i += 1
            while i < n and lines[i].strip():
                nxt = lines[i]
                if (FENCE.match(nxt) or HEADING.match(nxt) or HR.match(nxt) or re.match(r"^ {0,3}>", nxt)
                        or HTML_BLOCK.match(nxt) or (LIST_ITEM.match(nxt) and not nxt.startswith("    "))
                        or ("|" in nxt and i + 1 < n and TABLE_SEP.match(lines[i + 1]) and "-" in lines[i + 1])):
                    break
                buf.append(nxt.strip())
                i += 1
            para = "\n".join(buf)
            if not self.first_para and top:
                self.first_para = re.sub(r"\s+", " ", re.sub(r"<[^>]+>|[`*_\[\]]", "", re.sub(r"\]\([^)]*\)", "", para))).strip()
            out.append("<p>%s</p>" % inline(para, self.ctx))
        return "\n".join(out)

    def list_block(self, lines, i):
        n = len(lines)
        first = LIST_ITEM.match(lines[i])
        base = len(first.group(1))
        ordered = first.group(2)[0].isdigit()
        start = int(re.match(r"\d+", first.group(2)).group(0)) if ordered else 1
        items, tight = [], True
        while i < n:
            m = LIST_ITEM.match(lines[i])
            if not m or len(m.group(1)) != base or (m.group(2)[0].isdigit()) != ordered or HR.match(lines[i]):
                break
            content_indent = base + len(m.group(2)) + len(m.group(3))
            body = [m.group(4)]
            i += 1
            blank = False
            while i < n:
                ln = lines[i]
                if not ln.strip():
                    blank = True
                    body.append("")
                    i += 1
                    continue
                ind = len(ln) - len(ln.lstrip())
                if ind >= content_indent:
                    body.append(ln[content_indent:])
                    blank = False
                    i += 1
                elif not blank and ind > base and not LIST_ITEM.match(ln):
                    body.append(ln.strip())  # a lazy continuation line
                    i += 1
                else:
                    break
            while body and not body[-1].strip():
                body.pop()
                blank = True
            items.append(body)
            # A blank line before the next sibling makes the list loose.
            nxt = LIST_ITEM.match(lines[i]) if i < n else None
            if blank and nxt and len(nxt.group(1)) == base and nxt.group(2)[0].isdigit() == ordered:
                tight = False
        tag = "ol" if ordered else "ul"
        attr = ' start="%d"' % start if ordered and start != 1 else ""
        parts = ["<%s%s>" % (tag, attr)]
        for body in items:
            inner = self.blocks(body)
            if tight:
                # A tight item is its first paragraph without the <p> wrapper.
                inner = re.sub(r"^<p>(.*?)</p>", r"\1", inner, count=1, flags=re.S)
            task = re.match(r"^\[([ xX])\]\s+", body[0])
            li = "<li>"
            if task:
                inner = inner.replace("[%s] " % task.group(1), "", 1)
                li = '<li class="task"><input type="checkbox" disabled%s> ' % (" checked" if task.group(1) != " " else "")
            parts.append(li + inner + "</li>")
        parts.append("</%s>" % tag)
        return "".join(parts), i


# ---------------------------------------------------------------------------- pages

# The colour theme: the visitor's stored choice ("light" or "dark"), else the system's. A page that follows the
# system is marked data-theme-auto, and site.js follows a change of the system setting while it is open. Shared
# with the landing page's inline script, which must stay the same.
THEME_PREPAINT = ("var t;try{t=localStorage.getItem('maple-theme')}catch(e){}"
                  "if(t!=='light'&&t!=='dark'){t=window.matchMedia&&matchMedia('(prefers-color-scheme: dark)').matches?'dark':'light';"
                  "r.setAttribute('data-theme-auto','')}r.setAttribute('data-theme',t);")

# The one inline script on every page: it sets the colour theme before the first paint, so a dark page
# does not flash light. Everything else is in docs/site.js. The Content-Security-Policy allows this
# script by its hash (computed at build time), and no other inline script.
PREPAINT = ("(function(){var r=document.documentElement;r.classList.add('js');"
            + THEME_PREPAINT + "%s})();")

# The release notice: a slim bar under the header that names the newest published release and links to its
# notes. The version comes from the git tags (see release_version). A visitor who dismisses it stores that
# version; the inline script then hides the bar before the first paint (no layout shift), and a newer version
# shows again. The landing page's own inline script carries the same snippet.
RELEASE_KEY = "maple-release-dismissed"
RELEASE_PREPAINT = ("try{var v=r.getAttribute('data-release');if(v&&localStorage.getItem('%s')===v)"
                    "r.classList.add('rel-off')}catch(e){}" % RELEASE_KEY)
PREPAINT = PREPAINT % RELEASE_PREPAINT
RELEASE_ENV = "MAPLE_BADGER_SITE_RELEASE"
# A release tag: vYYYY.MM.DD (this project's) or vX.Y.Z. Leading zeros are allowed, for the dates.
RELEASE_TAG = re.compile(r"^v?(\d+)\.(\d+)\.(\d+)$")
RELEASE_NOTES = REPO_URL + "/releases/tag/v%s"
RELEASE_ATTRS_MARKER = "@RELEASE_ATTRS@"
RELEASE_BAR_MARKER = "<!--@RELEASE_BAR@-->"
CLOSE_ICON = ('<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false"><path d="M6 6l12 12M18 6L6 18" '
              'stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>')
RELEASE_BAR = ('<div class="relbar" role="region" aria-label="New release"><p>MAPLE Badger {v} released! '
               '<a href="{url}" rel="noopener">What\'s new<span class="sr"> in {v}</span></a></p>'
               '<button type="button" class="relx" id="relx" aria-label="Dismiss the {v} release notice" '
               'title="Dismiss">{icon}</button></div>\n')


def newest_stable(tags):
    """The newest release among tag names, compared as numbers (v2026.12.04 is newer than v2026.9.30, and
    2.10.0 than 2.9.0), written as the tag writes it without its "v". Pre-releases (v2.2.0-rc1) and anything
    that is not vA.B.C are ignored. None when there is none."""
    best = None
    for t in tags:
        t = t.strip()
        m = RELEASE_TAG.match(t)
        if m and t.startswith("v"):
            key = tuple(int(x) for x in m.groups())
            if best is None or key > best[0]:
                best = (key, t[1:])
    return best[1] if best else None


def git_tags(repo):
    """The v* tags in the checkout, or None when git cannot tell (no git, not a repository)."""
    try:
        r = subprocess.run(["git", "-C", repo, "tag", "--list", "v*"], capture_output=True, text=True, timeout=30)
    except (OSError, subprocess.SubprocessError):
        return None
    return r.stdout.split() if r.returncode == 0 else None


def release_version(explicit=None, env=None, repo=ROOT):
    """The release the site announces, and a note saying where it came from. An explicit version (the
    --release-version argument, else the MAPLE_BADGER_SITE_RELEASE variable) wins; "none" turns the notice
    off. Otherwise it is the newest vYYYY.MM.DD or vX.Y.Z tag in the checkout. With no tag (a shallow
    checkout, or no git at all) there is no notice rather than a wrong one. Raises ValueError for a bad
    explicit value."""
    env = os.environ if env is None else env
    for value, where in ((explicit, "--release-version"), (env.get(RELEASE_ENV), RELEASE_ENV)):
        if value is None or not value.strip():
            continue
        value = value.strip()
        if value.lower() == "none":
            return None, "no release notice (%s=none)" % where
        if not RELEASE_TAG.match(value):
            raise ValueError("%s must be a version like 2026.12.04 or v2026.12.04, or none; got %r" % (where, value))
        return value.lstrip("v"), "release notice for %s (from %s)" % (value.lstrip("v"), where)
    tags = git_tags(repo)
    v = newest_stable(tags or [])
    if v:
        return v, "release notice for %s (the newest release tag)" % v
    return None, "no release notice: no vYYYY.MM.DD or vX.Y.Z tag found (pass --release-version to set one)"


def release_attrs(version):
    return ' data-release="%s"' % version if version else ""


def release_bar(version):
    if not version:
        return ""
    return RELEASE_BAR.format(v=version, url=html.escape(RELEASE_NOTES % version, quote=True), icon=CLOSE_ICON)


def fill_release(path, version):
    """Put the release notice into a hand-written page that has the markers (the landing page)."""
    with open(path, encoding="utf-8") as fh:
        text = fh.read()
    new = text.replace(RELEASE_ATTRS_MARKER, release_attrs(version)).replace(RELEASE_BAR_MARKER + "\n", release_bar(version))
    new = new.replace(RELEASE_BAR_MARKER, release_bar(version))
    if new != text:
        with open(path, "w", encoding="utf-8") as fh:
            fh.write(new)


# The Content-Security-Policy every page carries, filled in for its "@CSP@" marker by apply_csp with the hashes
# of the page's own inline scripts. The live demo (try/) runs the badge simulator: MicroPython compiled to
# WebAssembly, in a module Web Worker that fetches its files; its pages get CSP_TRY, which allows compiling
# WebAssembly and same-origin workers and fetches, and nothing else that CSP_BASE does not.
CSP_MARKER = "@CSP@"
CSP_BASE = ("default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'%s; "
            "object-src 'none'; base-uri 'none'; form-action 'none'")
CSP_TRY = ("default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; "
           "script-src 'self' 'wasm-unsafe-eval'%s; worker-src 'self'; connect-src 'self'; "
           "object-src 'none'; base-uri 'none'; form-action 'none'")
TRY_DIR = "try/"


def csp_for(rel):
    """The policy template for an output page (its path relative to the site root)."""
    return CSP_TRY if rel.startswith(TRY_DIR) else CSP_BASE


THEME_ICON = ('<svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true" focusable="false" fill="none" stroke="currentColor" '
              'stroke-width="2" stroke-linecap="round"><g class="i-sun"><circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4'
              'M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/></g><path class="i-moon" d="M20 14.5A8 8 0 0 1 9.5 4 8 8 0 1 0 20 14.5z"/>'
              '<g class="i-auto"><circle cx="12" cy="12" r="8.5"/><path d="M12 3.5a8.5 8.5 0 0 0 0 17z" fill="currentColor"/></g></svg>')
MENU_ICON = ('<svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true" focusable="false"><path d="M3 6h18M3 12h18M3 18h18" '
             'stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>')

SEARCH_ICON = ('<svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true" focusable="false" fill="none" stroke="currentColor" '
               'stroke-width="2" stroke-linecap="round"><circle cx="11" cy="11" r="7"/><path d="M20 20l-4-4"/></svg>')

# The top bar: the menu button (phones), the logo, a link to the docs home, the search button (it opens the search
# dialog; Ctrl+K, Cmd+K and / do too) and the theme switch. The sections live in the sidebar, not here.
TOP = """<div class="progress" aria-hidden="true"></div>
<header class="top">
<button type="button" class="icon menu-btn" id="menu" aria-controls="side" aria-expanded="false" aria-label="Documentation menu">{menu_icon}</button>
<a class="brand" href="{root}index.html"><img src="{root}img/logo.svg" alt="MAPLE Badger home" width="118" height="30"></a>
<a class="top-docs" href="{root}docs/index.html">Docs</a>
<button type="button" class="find" id="find" data-docs="{root}docs/" aria-haspopup="dialog" aria-keyshortcuts="Control+K Meta+K /">{search_icon}<span class="find-l">Search the docs</span><kbd class="find-k" aria-hidden="true">Ctrl K</kbd></button>
<button type="button" class="icon theme" id="theme" aria-label="Colour theme" title="Colour theme">{theme_icon}</button>
</header>"""

# The footer's licence link, present only when the repository has a LICENSE (see TOP_DOCS).
LICENCE_LINK = '<a href="{root}docs/license.html">Licence</a> · '

PAGE = """<!doctype html>
<html lang="en"{release_attrs}>
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="@CSP@">
<title>{title} · MAPLE Badger docs</title>
<meta name="description" content="{desc}">
{head_extra}<meta name="theme-color" content="#E4572E">
<link rel="icon" href="{root}favicon.svg" type="image/svg+xml">
<link rel="stylesheet" href="{root}docs/docs.css?v={css_version}">
<script>{prepaint}</script>
</head>
<body>
<a class="skip" href="#main">Skip to content</a>
{top}
{relbar}<div class="scrim" id="scrim"></div>
<div class="layout{layout_class}">
{side}
<main id="main" class="doc" tabindex="-1">
{crumbs}<article>
{body}
</article>
{pn}<footer class="foot"><p class="links">MAPLE Badger documentation · Copyright © 2026 Kinn Coelho Juliao ·
{licence}<a href="{root}index.html">Home</a> · <a href="{repo}" rel="noopener">GitHub</a> · <a href="{repo}/releases" rel="noopener">Releases</a></p>
<p class="sig">Made with <span role="img" aria-label="love">❤️</span> by Kinn Coelho Juliao in Ottawa, eh — fuelled by double-doubles, bud. <span role="img" aria-label="maple leaf">🍁</span></p></footer>
</main>
{toc_rail}</div>
<div class="toast" id="toast" role="status" aria-live="polite"></div>
<script src="{root}docs/site.js?v={js_version}" defer></script>
</body>
</html>
"""

# Retired pages: old output path -> "new path#anchor". Each gets a small page that sends the reader on, so
# a bookmark keeps working. The target and its anchor are link-checked.
REDIRECTS = {}

REDIRECT_PAGE = """<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="@CSP@">
<title>{title} · MAPLE Badger docs</title>
<meta name="robots" content="noindex">
<link rel="canonical" href="@SITE_URL@{target_path}">
<meta http-equiv="refresh" content="0; url={href}">
<script>{script}</script>
</head>
<body>
<p>This page has moved to <a href="{href}">{title}</a>.</p>
</body>
</html>
"""


# ---------------------------------------------------------------------------- navigation

class Nav:
    """docs/public/_nav.json: the sections, their groups and their pages, in reading order. Every
    published page appears exactly once; a page's label is its H1, so the sidebar, the breadcrumb and
    the page never disagree. Entries are {"file": "x.md"} (or "LICENSE"), optionally with "children",
    or {"url": "x.md#anchor" | "https://...", "label": "..."} for an anchor or an outside link. The docs
    home is index.md, else the first page. LICENSE is optional: listed while the repository has none, it
    is left out; published but not listed, it is reached from the footer only."""

    def __init__(self, data, pages, nav_file):
        self.sections = data.get("sections") or []
        self.pages = pages                      # src -> out
        self.order = []                         # srcs in reading order
        self.where = {}                         # src -> (section, group label or None)
        self.problems = []
        for sec in self.sections:
            if not sec.get("label") or not isinstance(sec.get("groups"), list):
                self.problems.append("nav: every section needs a label and groups")
                continue
            if sec.get("icon") and sec["icon"] not in SECTION_ICONS:
                self.problems.append("nav: section %s has icon %r; use one of %s" % (
                    sec["label"], sec["icon"], ", ".join(sorted(SECTION_ICONS))))
            for grp in sec["groups"]:
                for item in self._walk(grp.get("items") or []):
                    if "file" in item:
                        src = self._src(item["file"])
                        if src not in pages:
                            if src not in TOP_DOCS:
                                self.problems.append("nav: %s names %s, which is not a published page" % (sec["label"], item["file"]))
                        elif src in self.where:
                            self.problems.append("nav: %s is listed twice" % item["file"])
                        else:
                            self.where[src] = (sec, grp.get("label"))
                            self.order.append(src)
                        if "label" in item:
                            self.problems.append("nav: %s has a label; a page's label is its H1" % item["file"])
                    elif not (item.get("url") and item.get("label")):
                        self.problems.append("nav: an entry in %s needs a file, or a url and a label" % sec["label"])
        for src in sorted(pages):
            if src not in self.where and src not in TOP_DOCS:
                self.problems.append("nav: %s is published but not in %s" % (src, nav_file))

    @staticmethod
    def _walk(items):
        for it in items:
            yield it
            yield from Nav._walk(it.get("children") or [])

    def home(self):
        idx = self._src("index.md")
        return idx if idx in self.where else (self.order or [None])[0]

    @staticmethod
    def _src(name):
        return name if name in TOP_DOCS else PUBLIC_DIR + "/" + name

    def first(self, sec):
        """The first page of a section, or None."""
        for grp in sec["groups"]:
            for it in self._walk(grp.get("items") or []):
                if "file" in it and self._src(it["file"]) in self.pages:
                    return self._src(it["file"])
        return None


# Section icons for the sidebar and the section cards: 24x24 outline paths, drawn with currentColor. A section in
# _nav.json names one ("icon"); an unknown name is a build error, and a section without one gets "page".
SECTION_ICONS = {
    "start": '<path d="M5 21V4M5 4h11l-2.5 4L16 12H5"/>',
    "terminal": '<rect x="3" y="4" width="18" height="16" rx="2.5"/><path d="M7 9.5l3 2.5-3 2.5M12.5 15H17"/>',
    "agents": '<rect x="4.5" y="8" width="15" height="11" rx="3"/><path d="M12 4.5V8M9.5 12.5v1.5M14.5 12.5v1.5M2 13.5h2.5M19.5 13.5H22"/>',
    "proxy": '<rect x="3" y="4" width="18" height="6.5" rx="2"/><rect x="3" y="13.5" width="18" height="6.5" rx="2"/><path d="M7 7.25h.01M7 16.75h.01M11 7.25h6M11 16.75h6"/>',
    "plug": '<path d="M9 3v5M15 3v5M6.5 8h11v3.5a5.5 5.5 0 0 1-11 0zM12 17v4"/>',
    "phone": '<rect x="7" y="2.5" width="10" height="19" rx="2.5"/><path d="M11 18h2"/>',
    "chart": '<path d="M3 20.5h18M6 17v-5M10.5 17V7M15 17v-7.5M19.5 17V4.5"/>',
    "data": '<ellipse cx="12" cy="5.5" rx="7.5" ry="2.75"/><path d="M4.5 5.5v13c0 1.5 3.4 2.75 7.5 2.75s7.5-1.25 7.5-2.75v-13M4.5 12c0 1.5 3.4 2.75 7.5 2.75s7.5-1.25 7.5-2.75"/>',
    "teams": '<circle cx="9" cy="8" r="3.25"/><path d="M3 20a6 6 0 0 1 12 0M15.5 4.9a3.25 3.25 0 0 1 0 6.2M17.5 14.3A6 6 0 0 1 21 20"/>',
    "deploy": '<path d="M21 7.5l-9-4.75L3 7.5l9 4.75zM3 7.5v9l9 4.75 9-4.75v-9M12 12.25v9"/>',
    "book": '<path d="M5 4.5A1.5 1.5 0 0 1 6.5 3H19v15H6.5A1.5 1.5 0 0 0 5 19.5zM5 19.5A1.5 1.5 0 0 0 6.5 21H19M9 7h6"/>',
    "help": '<circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="3.75"/><path d="M5.6 5.6l3.75 3.75M14.65 14.65l3.75 3.75M18.4 5.6l-3.75 3.75M9.35 14.65L5.6 18.4"/>',
    "page": '<path d="M6.5 3h7.5l4.5 4.5V21h-12zM14 3v4.5h4.5"/>',
}


def icon_svg(name, size=18):
    return ('<svg class="si" viewBox="0 0 24 24" width="%d" height="%d" aria-hidden="true" focusable="false" fill="none" '
            'stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">%s</svg>'
            % (size, size, SECTION_ICONS.get(name) or SECTION_ICONS["page"]))


def section_pages(nav, sec):
    """The published pages of a section, in reading order."""
    out = []
    for grp in sec["groups"]:
        for it in Nav._walk(grp.get("items") or []):
            if "file" in it and nav._src(it["file"]) in nav.pages:
                out.append(nav._src(it["file"]))
    return out


def build_nav_html(nav, site, titles, cur_src, root):
    """(sidebar, breadcrumb, previous/next) for one page. cur_src is None on the 404 page. The sidebar holds
    one folding group per section, with the current page marked and its section open."""
    def href(src):
        return root + (site.pages.get(src) or site.extra[src])

    cur_sec, cur_grp = nav.where.get(cur_src, (None, None))

    def item_html(it):
        if "file" in it:
            src = nav._src(it["file"])
            if src not in site.pages:
                return ""  # already reported by Nav
            cur = ' aria-current="page"' if src == cur_src else ""
            a = '<a href="%s"%s>%s</a>' % (href(src), cur, titles[src])
        else:
            url = it["url"]
            if re.match(r"^https?://", url):
                a = '<a href="%s" rel="noopener">%s <span aria-hidden="true">↗</span></a>' % (html.escape(url), html.escape(it["label"]))
            else:
                path, _, frag = url.partition("#")
                src = posixpath.normpath(nav._src(path))
                if src not in site.pages and src not in site.extra:
                    nav.problems.append("nav: %s links to %s, which is not a published page" % (it["label"], url))
                    return ""
                a = '<a href="%s%s">%s</a>' % (href(src), "#" + frag if frag else "", html.escape(it["label"]))
        kids = "".join(item_html(k) for k in it.get("children") or [])
        return "<li>%s%s</li>" % (a, "<ul>%s</ul>" % kids if kids else "")

    secs = [sec for sec in nav.sections if nav.first(sec)]
    side = []
    for sec in secs:
        parts = []
        for grp in sec["groups"]:
            lis = "".join(item_html(it) for it in grp.get("items") or [])
            if not lis:
                continue
            if grp.get("label"):
                parts.append('<li class="grp"><span>%s</span><ul>%s</ul></li>' % (html.escape(grp["label"]), lis))
            else:
                parts.append(lis)
        is_open = sec is cur_sec or (cur_src is None and sec is secs[0])
        side.append('<details class="sec" data-sec="%s"%s><summary%s>%s<span class="sec-l">%s</span>'
                    '<span class="sec-n" aria-hidden="true">%d</span></summary><ul>%s</ul></details>' % (
                        html.escape(sec.get("id") or ""), " open" if is_open else "",
                        ' class="cur"' if sec is cur_sec else "", icon_svg(sec.get("icon")), html.escape(sec["label"]),
                        len(section_pages(nav, sec)), "".join(parts)))

    order = nav.order
    home = nav.home()
    crumbs = ""
    if cur_src and home:
        c = ['<li><a href="%s">Docs</a></li>' % href(home)]
        if cur_src != home:
            if cur_sec is not None:
                c.append('<li><a href="%s">%s</a></li>' % (href(nav.first(cur_sec)), html.escape(cur_sec["label"])))
            if cur_grp:
                c.append("<li>%s</li>" % html.escape(cur_grp))
            c.append('<li aria-current="page">%s</li>' % titles[cur_src])
        crumbs = '<ol>%s</ol>' % "".join(c)

    pn = ""
    if cur_src in order:
        i = order.index(cur_src)

        def where(src):
            # Name the section when the link leaves this one, so the reader knows they are moving on.
            sec = nav.where.get(src, (None, None))[0]
            return (" · " + html.escape(sec["label"])) if sec is not None and sec is not cur_sec else ""
        links = []
        if i > 0:
            p = order[i - 1]
            links.append('<a class="prev" href="%s" rel="prev"><small>Previous%s</small>%s</a>' % (href(p), where(p), titles[p]))
        else:
            links.append("<span></span>")
        if i + 1 < len(order):
            n = order[i + 1]
            links.append('<a class="next" href="%s" rel="next"><small>Next%s</small>%s</a>' % (href(n), where(n), titles[n]))
        pn = "".join(links)
    return ('<nav class="side" id="side" aria-label="Documentation">%s</nav>' % "".join(side),
            '<nav class="crumbs" aria-label="Breadcrumb">%s</nav>\n' % crumbs if crumbs else "",
            '<nav class="pn" aria-label="Previous and next pages">%s</nav>\n' % pn if pn else "")


def section_cards(nav, site, titles, root, cur_src=None):
    """The docs home's map: one card per section (its icon, label, one-line blurb, page count and first
    pages), so a first-time reader sees the whole site at once. Built from _nav.json, never page text."""
    cards = []
    for sec in nav.sections:
        pages = [p for p in section_pages(nav, sec) if p != cur_src]
        if not pages:
            continue
        first = root + site.pages[pages[0]]
        shown = pages[:3]
        more = len(pages) - len(shown)
        links = "".join('<li><a href="%s">%s</a></li>' % (root + site.pages[p], titles[p]) for p in shown)
        if more > 0:
            links += '<li class="more"><span>and %d more</span></li>' % more
        cards.append('<li class="seccard" data-sec="%s"><a class="seccard-h" href="%s">%s<span>%s</span></a>%s<ul>%s</ul></li>' % (
            html.escape(sec.get("id") or ""), first, icon_svg(sec.get("icon"), 22), html.escape(sec["label"]),
            '<p>%s</p>' % html.escape(sec["blurb"]) if sec.get("blurb") else "", links))
    return ('<nav class="secmap" aria-label="Browse the documentation by section"><div class="secmap-top">'
            '<p class="secmap-h">Browse by section</p><button type="button" class="find find-hero" data-find>%s'
            '<span class="find-l">Search the docs</span><kbd class="find-k" aria-hidden="true">Ctrl K</kbd></button></div>'
            '<ul class="secmap-grid">%s</ul></nav>\n' % (SEARCH_ICON, "".join(cards)))


def add_section_map(body, cards):
    """Put the section map on a docs home: right after the "In plain words" panel, else before the first H2,
    else at the end."""
    m = re.search(r'<section class="panel panel-plain".*?</section>\n?', body, re.S)
    if m:
        return body[:m.end()] + cards + body[m.end():]
    i = body.find("<h2 ")
    return body[:i] + cards + body[i:] if i >= 0 else body + cards


def toc_html(headings, reference):
    """The "On this page" list: H2s, and H3s under them on guides. None when there is too little to list."""
    rows = [(lvl, hid, txt) for lvl, hid, txt in headings if lvl == 2 or (lvl == 3 and not reference)]
    if sum(1 for r in rows if r[0] == 2) < 2:
        return "", ""
    out, open_sub = [], False
    for lvl, hid, txt in rows:
        if lvl == 2:
            if open_sub:
                out.append("</ol></li>")
                open_sub = False
            elif out:
                out.append("</li>")
            out.append('<li><a href="#%s">%s</a>' % (hid, txt))
        else:
            if not out:
                continue
            if not open_sub:
                out.append("<ol>")
                open_sub = True
            out.append('<li><a href="#%s">%s</a></li>' % (hid, txt))
    out.append("</ol></li>" if open_sub else "</li>")
    lst = "".join(out)
    inline_toc = '<details class="toc-inline"><summary>On this page</summary><ol>%s</ol></details>\n' % lst
    rail = ('<aside class="toc" aria-label="On this page"><p class="toc-h">On this page</p><ol>%s</ol>'
            '<a class="totop" href="#main">Back to the top <span aria-hidden="true">↑</span></a></aside>\n' % lst)
    return inline_toc, rail


def page_header(body, section, group, licence=False):
    """The eyebrow above a page's H1 (its section and group, and an estimated reading time) and the lead
    class on the paragraph right under it."""
    words = len(plain(re.sub(r"<pre\b.*?</pre>", " ", body, flags=re.S)).split())
    minutes = max(1, int(round(words / 220.0)))
    bits = [html.escape(b) for b in (section, group) if b]
    eyebrow = '<p class="eyebrow">%s%s</p>\n' % (
        "".join('<span class="eb">%s</span>' % b for b in bits),
        "" if licence else '<span class="rt" title="Estimated at about 220 words a minute">%d min read</span>' % minutes)
    if "<h1" not in body:
        return body
    body = re.sub(r"<h1\b", lambda m: eyebrow + "<h1", body, count=1)
    return re.sub(r"(</h1>\n)<p>", r'\1<p class="lede">', body, count=1)


def plain(fragment):
    """Text of an HTML fragment, with code spans kept in backticks as the Markdown wrote them."""
    fragment = re.sub(r"<wbr>|</?span[^>]*>", "", fragment)
    fragment = re.sub(r"<code[^>]*>(.*?)</code>", r"`\1`", fragment, flags=re.S)
    return re.sub(r"\s+", " ", html.unescape(re.sub(r"<[^>]+>", " ", fragment))).strip()


def search_entries(title, out, body, section=None):
    """One entry per section of a page (the text before the first H2, then each H2 and H3), for the
    offline search box. Built from the published HTML, so it can only hold what the pages publish. Each
    entry: p the page's title, h the heading, u the address, x the first words of the section's text and,
    when the page is in the nav, s its section (for the "Section › Page" line under a result). Code blocks,
    table headers and the panels' tags are left out of the text: they make poor snippets."""
    name = os.path.basename(out)
    entries, head, hid = [], title, ""
    body = re.sub(r'<a class="anchor"[^>]*>#</a>', "", body)
    body = re.sub(r"<pre\b.*?</pre>", " ", body, flags=re.S)
    body = re.sub(r"<thead>.*?</thead>", " ", body, flags=re.S)
    body = re.sub(r"</td>\s*</tr>\s*<tr>", "; ", body)
    body = re.sub(r"</td>\s*<td[^>]*>", " · ", body)
    body = re.sub(r'<p class="panel-tag"[^>]*>.*?</p>', " ", body, flags=re.S)
    for part in re.split(r'(<h[123] id="[^"]+">.*?</h[123]>)', body, flags=re.S):
        m = re.match(r'<h([123]) id="([^"]+)">(.*?)</h\1>', part, re.S)
        if m:
            if m.group(1) == "1":
                head, hid = title, ""
            else:
                head, hid = plain(m.group(3)), m.group(2)
            continue
        text = re.sub(r"·(?:\s*·)+", "·", plain(part)).strip(" ·;")
        if text or hid:
            e = {"p": title, "h": head, "u": name + ("#" + hid if hid else ""), "x": text[:320]}
            if section:
                e["s"] = section
            entries.append(e)
    return entries


def apply_csp(path, rel):
    """Fill the page's Content-Security-Policy with the hashes of its own inline scripts (the policy for the
    page's place, see csp_for). A page without the policy is a build error, so a new page cannot quietly go
    without one."""
    with open(path, encoding="utf-8") as fh:
        text = fh.read()
    if CSP_MARKER not in text:
        return "%s has no Content-Security-Policy (a <meta http-equiv=\"Content-Security-Policy\" content=\"%s\">)" % (rel, CSP_MARKER)
    hashes = []
    for m in re.finditer(r"<script>(.*?)</script>", text, flags=re.S):
        digest = hashlib.sha256(m.group(1).encode("utf-8")).digest()
        hashes.append(" 'sha256-%s'" % base64.b64encode(digest).decode("ascii"))
    if re.search(r"\son[a-z]+=\"", re.sub(r"<script\b.*?</script>", "", text, flags=re.S)):
        return "%s has an inline event handler, which the Content-Security-Policy blocks" % rel
    with open(path, "w", encoding="utf-8") as fh:
        fh.write(text.replace(CSP_MARKER, csp_for(rel) % "".join(sorted(set(hashes)))))
    return None


# ---------------------------------------------------------------------------- files

def collect_docs():
    pages = {}
    for src, out in TOP_DOCS.items():
        if os.path.exists(os.path.join(ROOT, src)):
            pages[src] = "docs/" + out
    base = os.path.join(ROOT, PUBLIC_DIR)
    if not os.path.isdir(base):
        sys.exit("%s is missing" % PUBLIC_DIR)
    for d, _, fs in os.walk(base):
        for f in fs:
            if f.endswith(".md"):
                p = os.path.relpath(os.path.join(d, f), ROOT).replace(os.sep, "/")
                rel = p[len(PUBLIC_DIR) + 1:-3]
                if os.path.basename(rel) == "index":
                    rel = os.path.join(os.path.dirname(rel), "index")
                pages[p] = "docs/" + rel + ".html"
    return pages


def copy_site(src, out_dir):
    """Copy the hand-written site, leaving out source files (a leading "_") and the build tools."""
    if not os.path.isdir(src):
        sys.exit("%s is missing" % src)
    for d, dirs, files in os.walk(src):
        rel = os.path.relpath(d, src)
        dirs[:] = [x for x in dirs if not x.startswith("_") and not (rel == "." and x == "tools")]
        os.makedirs(os.path.join(out_dir, rel), exist_ok=True)
        for f in files:
            if f.startswith("_"):
                continue
            shutil.copy2(os.path.join(d, f), os.path.join(out_dir, rel, f))


def copy_brand(out_dir):
    """The logo for the docs top bar, and the favicon, from the setup page's when app/site/ has none."""
    for dest, src in (("img/logo.svg", BRAND_LOGO), ("favicon.svg", BRAND_MARK)):
        path = os.path.join(out_dir, dest)
        if not os.path.exists(path) and os.path.exists(src):
            os.makedirs(os.path.dirname(path), exist_ok=True)
            shutil.copy2(src, path)


def fetch_simulator():
    """The badge simulator's directory, fetched (or found in the cache) and checked by simulator.py, which
    prints it as its last line."""
    r = subprocess.run([sys.executable, "-I", SIMULATOR_TOOL, "fetch"], capture_output=True, text=True)
    if r.returncode != 0:
        sys.exit("simulator fetch failed:\n%s%s" % (r.stdout, r.stderr))
    lines = r.stdout.strip().splitlines()
    if not lines or not os.path.isdir(lines[-1].strip()):
        sys.exit("simulator fetch printed no directory: %r" % r.stdout)
    return lines[-1].strip()


def build_try(out_dir, simulator):
    """The live demo's runtime: the badge app at try/app/__init__.py, and the simulator under try/simulator/
    (unless simulator is None). The page itself and its scripts come with app/site/try/."""
    app_dir = os.path.join(out_dir, "try", "app")
    os.makedirs(app_dir, exist_ok=True)
    shutil.copy2(BADGE_APP, os.path.join(app_dir, "__init__.py"))
    if simulator is None:
        return
    if not os.path.isfile(os.path.join(simulator, "micropython.worker.js")):
        sys.exit("%s does not look like the badge simulator (no micropython.worker.js)" % simulator)
    shutil.copytree(simulator, os.path.join(out_dir, "try", "simulator"), dirs_exist_ok=True)


def substitute(path, site_url):
    if not path.endswith((".html", ".txt", ".xml", ".webmanifest")):
        return
    with open(path, encoding="utf-8") as fh:
        text = fh.read()
    new = text.replace("@SITE_URL@", site_url).replace("@BASE@", "/" + site_url.split("//", 1)[-1].partition("/")[2])
    if new != text:
        with open(path, "w", encoding="utf-8") as fh:
            fh.write(new)


# ---------------------------------------------------------------------------- main

def main():
    global PUBLIC_DIR, DOC_IMAGES_DIR
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--out", default=os.path.join(ROOT, "_site"))
    ap.add_argument("--site-url", default=DEFAULT_SITE_URL)
    ap.add_argument("--docs", default=os.path.join(ROOT, PUBLIC_DIR),
                    help="the public Markdown documents and their _nav.json (default docs/public)")
    ap.add_argument("--site-src", default=SITE_SRC, help="the hand-written site (default app/site)")
    sim = ap.add_mutually_exclusive_group()
    sim.add_argument("--simulator", metavar="DIR", help="an already-fetched badge simulator, instead of fetching it")
    sim.add_argument("--no-simulator", action="store_true", help="leave the badge simulator out of the live demo")
    ap.add_argument("--release-version", default=None,
                    help="the release the site announces (2026.12.04, or none); default: $%s, else the newest "
                         "vYYYY.MM.DD or vX.Y.Z git tag" % RELEASE_ENV)
    args = ap.parse_args()
    try:
        release, note = release_version(args.release_version)
    except ValueError as e:
        sys.exit(str(e))
    print(note)
    out_dir = os.path.abspath(args.out)
    site_url = args.site_url if args.site_url.endswith("/") else args.site_url + "/"
    site_src = os.path.abspath(args.site_src)
    PUBLIC_DIR = os.path.relpath(os.path.abspath(args.docs), ROOT).replace(os.sep, "/")
    DOC_IMAGES_DIR = os.path.relpath(os.path.join(site_src, "img", "docs"), ROOT).replace(os.sep, "/")
    nav_file = os.path.join(ROOT, PUBLIC_DIR, "_nav.json")
    if out_dir == site_src or site_src.startswith(out_dir + os.sep):
        sys.exit("--out must not hold the site's sources")

    if args.no_simulator:
        simulator = None
    elif args.simulator:
        simulator = os.path.abspath(args.simulator)
    else:
        simulator = fetch_simulator()

    if os.path.isdir(out_dir):
        shutil.rmtree(out_dir)
    copy_site(site_src, out_dir)
    copy_brand(out_dir)
    build_try(out_dir, simulator)
    if os.path.exists(os.path.join(out_dir, "index.html")):
        fill_release(os.path.join(out_dir, "index.html"), release)

    site = Site()
    img_dir = os.path.join(ROOT, DOC_IMAGES_DIR)
    if os.path.isdir(img_dir):
        # Top level and one folder down (devices/: the device-frame pictures).
        for f in sorted(os.listdir(img_dir)):
            if f.startswith("_"):
                continue
            if os.path.isfile(os.path.join(img_dir, f)):
                IMAGES[DOC_IMAGES_DIR + "/" + f] = "img/docs/" + f
            elif os.path.isdir(os.path.join(img_dir, f)):
                for g in sorted(os.listdir(os.path.join(img_dir, f))):
                    if not g.startswith("_") and os.path.isfile(os.path.join(img_dir, f, g)):
                        IMAGES[DOC_IMAGES_DIR + "/" + f + "/" + g] = "img/docs/" + f + "/" + g
    for src, out in collect_docs().items():
        site.add_page(src, out)
    # Hand-written pages (the landing page, try/) can be linked from the docs by their repo path,
    # e.g. ../../app/site/try/index.html.
    for d, dirs, files in os.walk(site_src):
        dirs[:] = [x for x in dirs if x not in ("tools", "img") and not x.startswith("_")]
        for f in files:
            if f.endswith(".html"):
                full = os.path.join(d, f)
                site.extra[os.path.relpath(full, ROOT).replace(os.sep, "/")] = \
                    os.path.relpath(full, site_src).replace(os.sep, "/")
    for old in REDIRECTS:
        if old in site.pages.values():
            sys.exit("%s is both a page and a redirect; remove one" % old)
    # The landing page and its friends are pages too, for link checking.
    for extra in ("index.html", "404.html"):
        if os.path.exists(os.path.join(out_dir, extra)):
            site.ids.setdefault(extra, set())

    # Render every page first: the sidebar and the previous/next links need every page's title.
    rendered = {}
    for src, out in sorted(site.pages.items()):
        with open(os.path.join(ROOT, src), encoding="utf-8") as fh:
            text = fh.read()
        doc = Doc(site, src, out)
        if src == "LICENSE":
            doc.title = "Licence"
            body = "<h1 id=\"licence\">Licence</h1>\n<pre class=\"plain\">%s</pre>" % html.escape(text, quote=False)
            doc.ids.add("licence")
        else:
            body = doc.render(text)
        site.ids[out] = doc.ids
        rendered[src] = (doc, body)
    titles = {src: html.escape(d.title or os.path.basename(src)) for src, (d, _) in rendered.items()}

    try:
        with open(nav_file, encoding="utf-8") as fh:
            nav = Nav(json.load(fh), site.pages, os.path.relpath(nav_file, ROOT))
    except (OSError, ValueError) as e:
        sys.exit("%s: %s" % (nav_file, e))

    licence = LICENCE_LINK if "LICENSE" in site.pages else ""
    css_version = _hash(os.path.join(site_src, "docs", "docs.css"))
    js_version = _hash(os.path.join(site_src, "docs", "site.js"))
    search = []
    ref_section = {"reference"}
    # In reading order, so the search index lists pages as the sidebar does (ties in the ranking keep it).
    reading = {s_: i for i, s_ in enumerate(nav.order)}
    for src, out in sorted(site.pages.items(), key=lambda kv: (reading.get(kv[0], len(reading)), kv[0])):
        doc, body = rendered[src]
        root = "../" * out.count("/")
        sec = nav.where.get(src, (None, None))[0] or {}
        reference = sec.get("id") in ref_section
        side, crumbs, pn = build_nav_html(nav, site, titles, src, root)
        toc_inline, toc_rail = toc_html(doc.headings, reference)
        layout_class = (" wide" if reference else "") + ("" if toc_rail else " notoc")
        # The page header: where the page sits (section, group) and an estimated reading time above the
        # title, and the paragraph right under the title set as the lead.
        page_body = page_header(body, sec.get("label"), nav.where.get(src, (None, None))[1], src == "LICENSE")
        # The docs home carries the map of the sections.
        if nav.home() == src:
            page_body = add_section_map(page_body, section_cards(nav, site, titles, root, src))
        # The folded "On this page" (narrow screens) goes right under the page title.
        if toc_inline:
            page_body = (re.sub(r"</h1>", lambda m: "</h1>\n" + toc_inline, page_body, count=1)
                         if "</h1>" in page_body else toc_inline + page_body)
        desc = (doc.first_para or "MAPLE Badger documentation")[:200]
        page = PAGE.format(title=titles[src], desc=html.escape(desc, quote=True), root=root, css_version=css_version,
                           js_version=js_version, prepaint=PREPAINT, head_extra="", repo=REPO_URL,
                           licence=licence.format(root=root),
                           top=TOP.format(root=root, menu_icon=MENU_ICON, theme_icon=THEME_ICON, search_icon=SEARCH_ICON),
                           side=side, crumbs=crumbs, toc_rail=toc_rail, layout_class=layout_class,
                           body=page_body, pn=pn, release_attrs=release_attrs(release), relbar=release_bar(release))
        dest = os.path.join(out_dir, out)
        os.makedirs(os.path.dirname(dest), exist_ok=True)
        with open(dest, "w", encoding="utf-8") as fh:
            fh.write(page)
        if src != "LICENSE":
            entries = search_entries(html.unescape(titles[src]), out, body, sec.get("label"))
        else:
            entries = [{"p": "Licence", "h": "Licence", "u": "license.html", "x": plain(body)[:320], "s": sec.get("label") or "Help"}]
        search += entries

    # The offline search index: a script, not a fetch, so the search also works from file://.
    os.makedirs(os.path.join(out_dir, "docs"), exist_ok=True)
    with open(os.path.join(out_dir, "docs", "search-index.js"), "w", encoding="utf-8") as fh:
        fh.write("window.MAPLE_SEARCH=" + json.dumps(search, ensure_ascii=False, separators=(",", ":")) + ";\n")

    # Retired pages send the reader on, keeping any #anchor they were opened with.
    for old, target in REDIRECTS.items():
        tpath, _, frag = target.partition("#")
        tsrc = next((s_ for s_, o in site.pages.items() if o == tpath), None)
        href = site.rel(old, tpath) + ("#" + frag if frag else "")
        # With an anchor of its own the target is fixed; without one, the reader's #anchor is carried over.
        script = ("location.replace(%s)" % json.dumps(href) if frag else
                  "location.replace(%s+location.hash)" % json.dumps(href))
        os.makedirs(os.path.dirname(os.path.join(out_dir, old)), exist_ok=True)
        with open(os.path.join(out_dir, old), "w", encoding="utf-8") as fh:
            fh.write(REDIRECT_PAGE.format(title=titles.get(tsrc, "MAPLE Badger docs"), href=html.escape(href, quote=True),
                                          target_path=tpath, script=script))

    # The 404 page is served for any missing path, so its links are absolute (@BASE@).
    side, _, _ = build_nav_html(nav, site, titles, None, "@BASE@")
    body404 = ('<h1 id="not-found">That page is not here</h1>\n<p class="lede">It may have moved, or the link may be old. '
               'Search the documentation, or start from one of its sections. Sorry about that, eh.</p>\n%s'
               '<p><a href="@BASE@index.html">MAPLE Badger home</a></p>') % section_cards(nav, site, titles, "@BASE@")
    page404 = PAGE.format(title="Page not found", desc="Page not found", root="@BASE@", css_version=css_version, js_version=js_version,
                          prepaint=PREPAINT, head_extra='<meta name="robots" content="noindex">\n', repo=REPO_URL,
                          licence=licence.format(root="@BASE@"),
                          top=TOP.format(root="@BASE@", menu_icon=MENU_ICON, theme_icon=THEME_ICON, search_icon=SEARCH_ICON),
                          side=side, crumbs="", toc_rail="", layout_class=" notoc", body=body404, pn="",
                          release_attrs=release_attrs(release), relbar=release_bar(release))
    with open(os.path.join(out_dir, "404.html"), "w", encoding="utf-8") as fh:
        fh.write(page404)

    # Element ids of the hand-written pages, for anchors into them.
    for extra in ("index.html", "404.html"):
        p = os.path.join(out_dir, extra)
        if os.path.exists(p):
            with open(p, encoding="utf-8") as fh:
                site.ids[extra] = set(re.findall(r'\bid="([^"]+)"', fh.read()))

    generated = set(site.pages.values()) | set(REDIRECTS) | {"404.html"}
    for d, _, fs in os.walk(out_dir):
        for f in fs:
            path = os.path.join(d, f)
            substitute(path, site_url)
            rel = os.path.relpath(path, out_dir).replace(os.sep, "/")
            if f.endswith(".html") and rel not in generated:
                version_assets(path, out_dir)

    base = "/" + site_url.split("//", 1)[-1].partition("/")[2]
    problems = sorted(set(nav.problems)) + sorted(set(site.image_problems))
    if not os.path.exists(os.path.join(out_dir, "index.html")):
        problems.append("index.html (the landing page) is missing from %s" % site_src)
    # Without the simulator, the demo page's references into it are expected to be missing.
    problems += check_links(out_dir, site, base, skip=("try/simulator/",) if simulator is None else ())
    for d, _, fs in os.walk(out_dir):
        for f in fs:
            if f.endswith(".html"):
                rel = os.path.relpath(os.path.join(d, f), out_dir).replace(os.sep, "/")
                if rel.startswith("try/simulator/"):
                    continue  # the third-party runtime, published as fetched
                bad = apply_csp(os.path.join(d, f), rel)
                if bad:
                    problems.append(bad)
                with open(os.path.join(d, f), encoding="utf-8") as fh:
                    if "@RELEASE_" in fh.read():
                        problems.append("%s has an unfilled release-notice marker" % rel)

    # sitemap, robots, nojekyll
    urls = sorted(["index.html"] + [o for o in site.pages.values()]
                  + (["try/index.html"] if os.path.exists(os.path.join(out_dir, "try", "index.html")) else []))
    with open(os.path.join(out_dir, "sitemap.xml"), "w", encoding="utf-8") as fh:
        fh.write('<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n')
        for u in urls:
            loc = site_url if u == "index.html" else site_url + u
            fh.write("  <url><loc>%s</loc></url>\n" % html.escape(loc))
        fh.write("</urlset>\n")
    with open(os.path.join(out_dir, "robots.txt"), "w", encoding="utf-8") as fh:
        fh.write("User-agent: *\nAllow: /\n\nSitemap: %ssitemap.xml\n" % site_url)
    open(os.path.join(out_dir, ".nojekyll"), "w").close()

    print("built %d documentation pages, %d redirect(s) and a search index of %d entries into %s" % (
        len(site.pages), len(REDIRECTS), len(search), out_dir))
    if simulator is None:
        print("note: built without the badge simulator (--no-simulator): try/ is there, but its live demo will not run")
    else:
        print("live demo: badge simulator from %s" % simulator)
    # A public document may only link to what is published: a link to an internal document
    # or the source tree is a mistake to fix, never something to hide.
    for src, url in sorted(site.unlinked):
        problems.append("%s: links to something the site does not publish: %s" % (src, url))
    problems += scan_placeholders(out_dir)
    problems += scan_svgs(out_dir)
    if problems:
        print("\n%d problem(s) that stop the build:" % len(problems))
        for p in problems:
            print("  " + p)
        sys.exit(1)
    print("all internal links and anchors resolve")


def scan_placeholders(out_dir):
    """No published text file may hold a NUL: inline() marks the pieces it sets aside with NULs, so one in
    the output is a piece never put back (a link's code span showed as a bare number)."""
    problems = []
    for d, _, fs in os.walk(out_dir):
        for f in fs:
            path = os.path.join(d, f)
            try:
                with open(path, encoding="utf-8") as fh:
                    text = fh.read()
            except UnicodeDecodeError:
                continue  # images and other binaries
            if "\x00" in text:
                rel = os.path.relpath(path, out_dir).replace(os.sep, "/")
                line = text.count("\n", 0, text.index("\x00")) + 1
                problems.append("%s:%d: a NUL placeholder was left in the page (inline Markdown not put back)" % (rel, line))
    return problems


def check_links(out_dir, site, base="/", skip=()):
    """Every internal href/src in the output must exist, and so must its #anchor. A missing target under
    one of the skip prefixes (relative to the site root) is not reported."""
    problems, id_cache = [], {}
    for d, _, fs in os.walk(out_dir):
        for f in fs:
            if not f.endswith(".html"):
                continue
            path = os.path.join(d, f)
            rel = os.path.relpath(path, out_dir).replace(os.sep, "/")
            with open(path, encoding="utf-8") as fh:
                text = fh.read()
            text = re.sub(r"<script\b.*?</script>", "", text, flags=re.S)
            for m in re.finditer(r'\b(?:href|src)="([^"]*)"', text):
                url = html.unescape(m.group(1))
                if not url or re.match(r"^([a-z][a-z0-9+.-]*:|//)", url, re.I):
                    continue
                if url.startswith("/"):  # site-absolute (the 404 page): relative to the site's base path
                    if not url.startswith(base):
                        problems.append("%s: absolute link outside the site base %s: %s" % (rel, base, url))
                        continue
                    path_part, _, frag = url[len(base):].partition("#")
                    path_part = path_part.partition("?")[0]  # a version query on a stylesheet is not part of the file name
                    dest = os.path.normpath(os.path.join(out_dir, path_part or "index.html"))
                else:
                    path_part, _, frag = url.partition("#")
                    path_part = path_part.partition("?")[0]
                    dest = os.path.normpath(os.path.join(os.path.dirname(path), unquote(path_part))) if path_part else path
                if os.path.isdir(dest):
                    dest = os.path.join(dest, "index.html")
                if not os.path.exists(dest):
                    if os.path.relpath(dest, out_dir).replace(os.sep, "/").startswith(skip):
                        continue
                    problems.append("%s: missing target %s" % (rel, url))
                    continue
                if frag and dest.endswith(".html"):
                    ids = id_cache.get(dest)
                    if ids is None:
                        with open(dest, encoding="utf-8") as fh:
                            ids = id_cache[dest] = set(re.findall(r'\bid="([^"]+)"', fh.read()))
                    if unquote(frag) not in ids and frag != "top":
                        problems.append("%s: missing anchor %s" % (rel, url))
    return problems


if __name__ == "__main__":
    main()
