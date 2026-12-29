"""A fake T24 MQ UI. Like the broker behind the real one, it CREATES a queue that somebody opens and that is not there."""
from __future__ import annotations

import html
import urllib.parse

USER, PASSWORD = "reader", "canary/pass+word=77"
HEADS = ["Queue Name", "Number of messages", "Enqueued 1m", "Dequeued 1m", "Enqueued 60m", "Dequeued 60m", "Consumers", "Producers"]
LOGIN_FORM = '<html><main><form method="post" action="/login"><input name="u"><input name="p" type="password"></form></main></html>'


def cookie(number: int) -> str:
    return f"canary-session-{number}-zzz"


def message(ident: str, summary: str = "Made", body: str = "<a>text</a>", **properties) -> dict:
    return {"id": ident, "summary": summary, "body": body, "properties": properties}


def grid(heads: list, rows: list) -> str:
    return ('<table class="grid"><tr>' + "".join(f"<th>▲ {h}</th>" for h in heads) + "</tr>"
            + "".join("<tr>" + "".join(f"<td>{c}</td>" for c in row) + "</tr>" for row in rows) + "</table>")


def link(page: str, text: str, **params) -> str:
    return f'<a href="/{page}?{html.escape(urllib.parse.urlencode(params))}">{html.escape(text)}</a>'


def page(content: str, banner: str = "") -> bytes:
    return (f'<html><div class="crumb">demo-broker</div><div class="banner">{html.escape(banner)}</div>'
            f"<main>{content}</main></html>").encode()


class MqUiFake:
    """queues: name -> {"numbers": the seven cells, "messages": [message]}. The tests change the attributes at will."""

    def __init__(self, queues: dict):
        self.queues = queues
        self.created: list[str] = []
        self.sessions = 0      # the number of the only session cookie that is good
        self.expire_after = None  # the path after which the session ends once
        self.capped = False
        self.banner = ""
        self.on_sign_in = lambda: None
        self.sign_in_headers: dict = {}
        self.answers: dict = {}  # path -> (code, headers, body) instead of the normal one

    def __call__(self, request: dict):
        path, query = request["path"], request["query"]
        if path in self.answers:
            return self.answers[path]
        if path == "/login":
            form = dict(urllib.parse.parse_qsl(request["body"].decode()))
            if request["method"] != "POST" or form != {"u": USER, "p": PASSWORD}:
                return 200, {}, LOGIN_FORM.encode()
            self.sessions += 1
            self.on_sign_in()
            return 302, {"Location": "/queues", "Set-Cookie": f"session={cookie(self.sessions)}; Path=/; HttpOnly",
                         **self.sign_in_headers}, b""
        if f"session={cookie(self.sessions)}" not in (request["headers"].get("Cookie") or "").split("; "):
            return 302, {"Location": "/login"}, b""
        if path == self.expire_after:
            self.expire_after = None
            self.sessions += 1
        if path == "/queues":
            rows = [[link("queue", name, name=name), *q["numbers"]] for name, q in self.queues.items()]
            return 200, {}, page("<p>Statistics updated 2026-12-28T10:00:00Z</p>" + grid(HEADS, rows), self.banner)
        name = query.get("name" if path == "/queue" else "queue", "")
        if path not in ("/queue", "/message"):
            return 404, {}, b"not here"
        if name not in self.queues:
            self.created.append(name)
            self.queues[name] = {"numbers": [""] * 7, "messages": []}
        messages = self.queues[name]["messages"]
        if path == "/queue":
            text = query.get("q", "")
            rows = [[link("message", m["id"], queue=name, id=m["id"]), "2026-12-28 10:00:00", "Text", "1,024",
                     html.escape(m["summary"])] for m in messages if text in m["summary"] + m["body"]]
            note = "<p>Browse stopped at 400 messages.</p>" if self.capped else ""
            return 200, {}, page(note + grid(["Message id", "Timestamp (UTC)", "Type", "Size", "Summary"], rows), self.banner)
        for m in messages:
            if m["id"] == query.get("id"):
                fields = {"Message id": m["id"], "Destination": name, **m["properties"]}
                table = "".join(f"<tr><th>{html.escape(k)}</th><td>{html.escape(v)}</td></tr>" for k, v in fields.items())
                return 200, {}, page(f'<table class="grid">{table}</table><h3>Body</h3><pre>{html.escape(m["body"])}</pre>')
        return 200, {}, page("<p>No such message.</p>")
