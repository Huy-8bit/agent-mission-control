"""Atlassian Document Format (Jira v3 fields, Confluence atlas_doc_format) to Markdown."""
from __future__ import annotations

import json
import re
from datetime import datetime, timezone

_INLINE = {"text", "hardBreak", "mention", "emoji", "inlineCard", "status", "date", "placeholder",
           "inlineExtension", "mediaInline"}
_MARKS = {"code": "`{}`", "strong": "**{}**", "em": "*{}*", "strike": "~~{}~~"}


def adf_to_md(node) -> str:
    if node is None:
        return ""
    if isinstance(node, str):
        return node
    return re.sub(r"\n{3,}", "\n\n", _block(node, 0).strip("\n"))


def _int(value, default: int, low: int, high: int) -> int:
    try:
        return max(low, min(high, int(value)))
    except (TypeError, ValueError, OverflowError):
        return default


def _inline(nodes) -> str:
    return "".join(_inl(n) for n in nodes or [])


def _inl(n) -> str:
    t, a = n.get("type"), n.get("attrs") or {}
    if t == "text":
        s, href = n.get("text", ""), None
        for m in n.get("marks") or []:
            if m.get("type") in _MARKS:
                s = _MARKS[m["type"]].format(s)
            elif m.get("type") == "link":
                href = (m.get("attrs") or {}).get("href")
        return f"[{s}]({href})" if href else s
    if t == "hardBreak":
        return "  \n"
    if t == "mention":
        return a.get("text") or "@" + str(a.get("id", ""))
    if t == "emoji":
        return a.get("text") or a.get("shortName", "")
    if t in ("inlineCard", "blockCard", "embedCard"):
        return a.get("url") or json.dumps(a.get("data", ""))[:200]
    if t == "status":
        return f"[{a.get('text', '')}]"
    if t == "date":
        try:
            return datetime.fromtimestamp(int(a["timestamp"]) / 1000, tz=timezone.utc).strftime("%Y-%m-%d")
        except (KeyError, TypeError, ValueError, OverflowError, OSError):
            return str(a.get("timestamp", ""))
    if t == "placeholder":
        return a.get("text", "")
    if t == "inlineExtension":
        return f"{{macro:{a.get('extensionKey', '')}}}"
    if t == "mediaInline":
        return f"[attachment {a.get('alt') or a.get('id', '')}]"
    return _inline(n.get("content"))


def _block(n, depth: int) -> str:
    t, a, c = n.get("type"), n.get("attrs") or {}, n.get("content") or []
    if t in ("doc", "layoutSection", "layoutColumn", "bodiedExtensionContent", "mediaSingle", "mediaGroup"):
        return "".join(_block(x, depth) for x in c)
    if t == "paragraph":
        return _inline(c) + "\n\n"
    if t == "heading":
        return "#" * _int(a.get("level"), 1, 1, 6) + " " + _inline(c) + "\n\n"
    if t in ("bulletList", "orderedList", "taskList", "decisionList"):
        return _list(t, c, _int(a.get("order"), 1, 0, 10**6), depth)
    if t in ("listItem", "taskItem", "decisionItem"):
        return _list_item(n)
    if t == "codeBlock":
        return f"```{a.get('language') or ''}\n{_inline(c)}\n```\n\n"
    if t in ("blockquote", "panel"):
        inner = "".join(_block(x, depth) for x in c).strip("\n")
        head = f"> **[{a.get('panelType', 'info')}]**\n" if t == "panel" else ""
        return head + "\n".join("> " + line for line in inner.split("\n")) + "\n\n"
    if t == "rule":
        return "---\n\n"
    if t in ("expand", "nestedExpand"):
        return f"**{a.get('title') or 'expand'}**\n\n" + "".join(_block(x, depth) for x in c)
    if t == "table":
        return _table(n) + "\n"
    if t == "media":
        return f"[attachment {a.get('alt') or a.get('__fileName') or a.get('id', '')}]\n\n"
    if t in ("extension", "bodiedExtension"):
        return f"{{macro:{a.get('extensionKey', '')}}}\n\n" + "".join(_block(x, depth) for x in c)
    if t in ("blockCard", "embedCard"):
        return _inl(n) + "\n\n"
    if c:  # an unknown container: keep its text
        return "".join(_inl(x) if x.get("type") in _INLINE else _block(x, depth) for x in c) + "\n"
    return _inl(n)


def _list(kind: str, items: list, start: int, depth: int) -> str:
    lines, pad = [], "  " * depth
    for i, item in enumerate(items, start):
        mark = "-"
        if kind == "orderedList":
            mark = f"{i}."
        elif item.get("type") == "taskItem":
            mark = "- [x]" if (item.get("attrs") or {}).get("state") == "DONE" else "- [ ]"
        elif item.get("type") == "decisionItem":
            mark = "- (decision)"
        first, *rest = _list_item(item).strip("\n").split("\n")
        lines.append(f"{pad}{mark} {first}")
        lines += [f"{pad}  {r}" if r.strip() else "" for r in rest]
    return "\n".join(lines) + "\n\n"


def _list_item(item) -> str:
    # Nested blocks are written at depth 0: the parent list indents every further line itself.
    parts, inline = [], ""
    for x in item.get("content") or []:
        if x.get("type") in _INLINE:
            inline += _inl(x)
        else:
            parts.append(_block(x, 0).strip("\n"))
    return "\n".join(([inline] if inline else []) + parts)


def _table(n) -> str:
    rows = []
    for r in n.get("content") or []:
        cells = []
        for cell in r.get("content") or []:
            text = "".join(_block(x, 0) for x in cell.get("content") or []).strip()
            cells.append(re.sub(r"\n+", "<br>", text).replace("|", "\\|"))
            cells += [""] * (_int((cell.get("attrs") or {}).get("colspan"), 1, 1, 50) - 1)
        rows.append(cells)
    if not rows:
        return ""
    width = max(len(r) for r in rows)
    rows = [r + [""] * (width - len(r)) for r in rows]
    out = ["| " + " | ".join(rows[0]) + " |", "|" + "---|" * width]
    return "\n".join(out + ["| " + " | ".join(r) + " |" for r in rows[1:]]) + "\n"
