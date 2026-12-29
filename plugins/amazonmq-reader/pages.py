"""Reads the HTML pages of the MQ UI. Texts are returned as the page has them; the caller cleans them for an answer."""
from __future__ import annotations

import html
import re
import urllib.parse
from html.parser import HTMLParser

CHARREF = re.compile(r"&#([xX][0-9a-fA-F]+|[0-9]+);?")
# Characters that str.isprintable() accepts although they show nothing, and the mark of bytes that could not be decoded.
UNSEEN = re.compile("[\u034f\u115f\u1160\u17b4\u17b5\u180b-\u180f\u2800\u3164\ufe00-\ufe0f\uffa0\ufffd\U000e0100-\U000e01ef]")


def exact(text: str) -> bool:
    """Every character can be seen and is what the page holds: no control or invisible character, no undecoded byte."""
    return text.isprintable() and not UNSEEN.search(text)


def _keep_reference(m: re.Match) -> str:
    """The parser drops or swaps some character references (&#1; &#x85;), which would turn a name into another one.
    Those become U+FFFD."""
    digits = m.group(1)
    code = int(digits[1:], 16) if digits[0] in "xX" and len(digits) <= 9 else int(digits) if len(digits) <= 8 else -1
    if code in (9, 10, 13) or (code >= 32 and not 127 <= code < 160 and html.unescape(m.group(0))):
        return m.group(0)
    return "&#xfffd;"


class Page(HTMLParser):
    """The grid tables (text and links of each cell), the crumb (broker name), the banner, the text of <main>
    outside the cells, the body of a message (<pre> after <h3>Body</h3>) and whether there is a sign-in form."""

    def __init__(self, text: str):
        super().__init__(convert_charrefs=True)
        self.tables, self.crumb, self.banner, self.main, self.body = [], "", "", [], None
        self._link = None
        self.login = False
        self._table = self._row = self._cell = None
        self._grab = None  # "crumb" | "banner" | "h3" | "pre"
        self._buf, self._h3, self._in_main = [], "", False
        self.feed(CHARREF.sub(_keep_reference, text))
        self.close()

    def handle_starttag(self, tag, attrs):
        a = dict(attrs)
        classes = (a.get("class") or "").split()
        if tag == "form" and (a.get("action") or "").endswith("/login"):
            self.login = True
        elif tag == "main":
            self._in_main = True
        elif tag == "table" and "grid" in classes:
            self._table = []
            self.tables.append(self._table)
        elif tag == "tr" and self._table is not None:
            self._row = []
            self._table.append(self._row)
        elif tag in ("td", "th") and self._row is not None:
            self._cell = {"text": "", "links": [], "th": tag == "th"}
            self._link = None
            self._row.append(self._cell)
        elif tag == "a" and self._cell is not None:
            self._link = {"href": a.get("href") or "", "text": ""}
            self._cell["links"].append(self._link)
        elif tag == "div" and ("crumb" in classes or "banner" in classes):
            self._grab, self._buf = "crumb" if "crumb" in classes else "banner", []
        elif tag == "h3":
            self._grab, self._buf = "h3", []
        elif tag == "pre" and self._h3 == "Body" and self.body is None:
            self._grab, self._buf = "pre", []

    def handle_endtag(self, tag):
        if tag == "main":
            self._in_main = False
        elif tag == "a":
            self._link = None
        elif tag == "table":
            self._table = self._row = self._cell = self._link = None
        elif tag in ("td", "th"):
            self._cell = self._link = None
        elif self._grab and tag == {"crumb": "div", "banner": "div"}.get(self._grab, self._grab):
            text = "".join(self._buf)
            if self._grab == "crumb":
                self.crumb = text
            elif self._grab == "banner":
                self.banner += f"{text} "
            elif self._grab == "h3":
                self._h3 = text.strip()
            else:
                self.body = text
            self._grab = None

    def handle_data(self, data):
        if self._cell is not None:
            self._cell["text"] += data
            if self._link is not None:
                self._link["text"] += data
        elif self._in_main:
            self.main.append(data)
        if self._grab:
            self._buf.append(data)

    def text(self) -> str:
        return " ".join("".join(self.main).split())

    def grid(self, head: str):
        """The first grid whose header row names `head`: (column index by header text, data rows), else (None, [])."""
        for table in self.tables:
            for i, row in enumerate(table):
                names = [re.sub(r"^[▲▼⇵]\s*", "", " ".join(c["text"].split())) for c in row]
                if row and all(c["th"] for c in row) and head in names:
                    return {n: k for k, n in enumerate(names)}, [r for r in table[i + 1:] if not all(c["th"] for c in r)]
        return None, []


def link_value(cell: dict, page: str, key: str) -> tuple[str, str, str]:
    """(value, href, text) of the link of a cell to one page, such as the queue name in /queue?name=...
    Of several links with one value, the one whose text is that value, else the first. Empty when there is no such link,
    their values differ, or a value is not UTF-8 or is there twice."""
    found = {}
    for link in cell["links"]:
        try:
            at = urllib.parse.urlsplit(link["href"])
            if at.path.rsplit("/", 1)[-1] != page:
                continue
            values = urllib.parse.parse_qs(at.query, errors="strict").get(key, [])
        except ValueError:  # also UnicodeDecodeError
            values = []
        value = values[0] if len(values) == 1 else ""
        if value not in found or link["text"].split() == value.split():
            found[value] = (value, link["href"], link["text"])
    return next(iter(found.values())) if len(found) == 1 else ("", "", "")


def number(text: str) -> str | None:
    """A number as the page writes it, without thousands separators. None: the page has no value."""
    text = (text or "").replace(",", "").strip()
    return text if re.fullmatch(r"-?\d+(\.\d+)?", text) else None
