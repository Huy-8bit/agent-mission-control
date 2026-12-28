"""A small MCP tool server over stdio, standard library only (Python 3.10 or newer).

This file is copied, unchanged, into every plugin that uses it, because a plugin must work alone.

What it does for the plugin:
  * speaks newline-delimited JSON-RPC 2.0: initialize, ping, tools/list, tools/call;
  * checks the arguments of a call against the input schema of the tool;
  * hides registered secrets in everything that leaves the process, on stdout and on stderr;
  * limits the size of an answer and says so when it cut something;
  * keeps stdout for the protocol: a stray print() of a library goes to stderr.
"""
from __future__ import annotations

import base64
import html
import json
import os
import queue
import re
import sys
import threading
import urllib.parse
from pathlib import Path

if sys.version_info < (3, 10):
    sys.stderr.write("This plugin needs Python 3.10 or newer; this is %s.\n" % sys.version.split()[0])
    sys.exit(1)

PROTOCOLS = ("2025-06-18", "2025-03-26", "2024-11-05")
MAX_LINE = 4 * 1024 * 1024
MAX_OUTPUT = 40_000
MAX_WAITING = 64
MIN_SECRET = 4
EXIT_WAIT = 5.0


class ToolError(Exception):
    """A failure whose text is meant for the agent. It is returned with isError."""


def setting(name: str, default: str = "") -> str:
    """A setting from the environment. A place holder nobody filled in counts as not set."""
    value = os.environ.get(name, "").strip()
    return default if not value or value.startswith("${") else value


def int_setting(name: str, default: int, low: int, high: int) -> int:
    raw = setting(name)
    if not raw:
        return default
    try:
        value = float(raw)
        if value != int(value):
            raise ValueError
    except (ValueError, OverflowError):
        raise ToolError(f"The plugin setting {name} must be a whole number.") from None
    if not low <= value <= high:
        raise ToolError(f"The plugin setting {name} must be between {low} and {high}.")
    return int(value)


class Server:
    def __init__(self, root: Path):
        manifest = json.loads((root / ".claude-plugin" / "plugin.json").read_text(encoding="utf-8"))
        self.name, self.version = manifest["name"], manifest["version"]
        self._tools: dict[str, tuple[dict, object]] = {}
        self._hidden: list[str] = []
        self._out = None
        self._write_lock = threading.Lock()
        self._waiting: queue.Queue = queue.Queue(MAX_WAITING)
        self._cancelled: set = set()

    # ------------------------------------------------------------------ for the plugin

    def tool(self, name: str, description: str, properties: dict | None = None, required: tuple = (),
             read_only: bool = True):
        """Registers a function as a tool. The function gets the checked arguments by name and returns text.

        A tool with an `offset` property is paged here: the function returns the whole text.
        """
        schema = {"type": "object", "properties": properties or {}, "required": list(required),
                  "additionalProperties": False}
        spec = {"name": name, "description": description, "inputSchema": schema,
                "annotations": {"readOnlyHint": read_only, "destructiveHint": False}}

        def register(fn):
            self._tools[name] = (spec, fn)
            return fn
        return register

    def secret(self, env_name: str, title: str, required: bool = True) -> str:
        """Reads a secret and hides it from now on."""
        value = setting(env_name)
        if not value:
            if required:
                raise ToolError(f"The secret '{title}' is not set. The user enters it in the plugin settings.")
            return ""
        if len(value) < MIN_SECRET:
            raise ToolError(f"The secret '{title}' is shorter than {MIN_SECRET} characters and could not be hidden in "
                            "answers, so it is not used.")
        self.hide(value)
        return value

    def hide(self, value: str) -> None:
        """Hides a value and the usual encodings of it."""
        raw = value.encode("utf-8", "surrogatepass")
        forms = {value, json.dumps(value)[1:-1], json.dumps(value, ensure_ascii=False)[1:-1], html.escape(value),
                 html.escape(value, quote=False), urllib.parse.quote(raw, safe=""), urllib.parse.quote(raw),
                 urllib.parse.quote_plus(raw), base64.b64encode(raw).decode(), base64.urlsafe_b64encode(raw).decode()}
        forms |= {f.rstrip("=") for f in forms}
        self._hidden = sorted({*self._hidden, *(f for f in forms if len(f) >= MIN_SECRET)}, key=len, reverse=True)

    def scrub(self, text: str) -> str:
        for value in self._hidden:
            text = text.replace(value, "[hidden]")
        return text

    def clip(self, text, limit: int) -> str:
        """Cuts a text and says so. Secrets are hidden first: half a secret would not be recognised."""
        text = self.scrub(str(text))
        return text if len(text) <= limit else f"{text[:limit]} [TRUNCATED: {len(text) - limit} more characters]"

    def log(self, message: str) -> None:
        sys.stderr.write(self.scrub(f"{self.name}: {message}").replace("\n", " ")[:2000] + "\n")
        sys.stderr.flush()

    # ------------------------------------------------------------------ protocol

    def run(self) -> None:
        # Libraries that print must not break the protocol: keep the real stdout, send fd 1 to stderr.
        self._out = os.fdopen(os.dup(1), "wb")
        os.dup2(2, 1)
        worker = threading.Thread(target=self._work, daemon=True)
        worker.start()
        source = sys.stdin.buffer
        while True:
            line = source.readline(MAX_LINE + 1)
            if not line:
                break
            if len(line) > MAX_LINE:
                while line and not line.endswith(b"\n"):
                    line = source.readline(MAX_LINE)
                self._fail(None, -32600, "The message is too long.")
                continue
            if line.strip():
                self._receive(line)
        # The client is gone. Give a running call a moment, then stop: nothing here needs a clean end.
        try:
            self._waiting.put(None, timeout=EXIT_WAIT)
        except queue.Full:
            pass
        worker.join(EXIT_WAIT)
        sys.stderr.flush()
        os._exit(0)

    def _receive(self, line: bytes) -> None:
        try:
            msg = json.loads(line)
        except (ValueError, RecursionError):
            self._fail(None, -32700, "This is not valid JSON.")
            return
        if not isinstance(msg, dict) or msg.get("jsonrpc") != "2.0":
            self._fail(None, -32600, "This is not a JSON-RPC 2.0 message.")
            return
        method, params = msg.get("method"), msg.get("params")
        if not isinstance(method, str):
            if "result" not in msg and "error" not in msg:
                self._fail(None, -32600, "The method is missing.")
            return
        params = {} if params is None else params
        if "id" not in msg:
            if method == "notifications/cancelled" and isinstance(params, dict):
                target = params.get("requestId")
                if isinstance(target, (str, int)):
                    self._cancelled.add(target)
            return
        ident = msg["id"]
        if isinstance(ident, bool) or not isinstance(ident, (str, int)):
            self._fail(None, -32600, "The id must be a string or a whole number.")
        elif not isinstance(params, dict):
            self._fail(ident, -32602, "params must be an object.")
        elif method == "initialize":
            wanted = params.get("protocolVersion")
            self._answer(ident, {"protocolVersion": wanted if wanted in PROTOCOLS else PROTOCOLS[0],
                                 "capabilities": {"tools": {"listChanged": False}},
                                 "serverInfo": {"name": self.name, "version": self.version}})
        elif method == "ping":
            self._answer(ident, {})
        elif method == "tools/list":
            self._answer(ident, {"tools": [spec for spec, _ in self._tools.values()]})
        elif method == "tools/call":
            if not isinstance(params.get("name"), str) or params["name"] not in self._tools:
                self._fail(ident, -32602, "There is no such tool.")
                return
            self._cancelled.discard(ident)
            try:
                self._waiting.put_nowait((ident, params["name"], params.get("arguments")))
            except queue.Full:
                self._result(ident, "Too many calls are waiting. Try again later.", True)
        else:
            self._fail(ident, -32601, "This method is not supported.")

    def _work(self) -> None:
        """One call at a time, so that a plugin does not have to be thread safe."""
        while True:
            job = self._waiting.get()
            if job is None:
                return
            ident, name, args = job
            if ident not in self._cancelled:
                text, failed = self._call(name, {} if args is None else args)
                if ident not in self._cancelled:
                    self._result(ident, text, failed)
            self._cancelled.discard(ident)

    def _call(self, name: str, args) -> tuple[str, bool]:
        spec, fn = self._tools[name]
        try:
            problem = check(args, spec["inputSchema"], "arguments")
            if problem:
                raise ToolError(problem)
            args = dict(args)
            paged = "offset" in spec["inputSchema"]["properties"]
            offset = args.pop("offset", 0)
            return self._window(str(fn(**args)), offset, paged), False
        except ToolError as exc:
            return self.clip(exc, 4000), True
        except Exception as exc:  # noqa: BLE001 - the text may hold anything, so only the kind is told
            self.log(f"{name} failed: {type(exc).__name__}")
            return f"The tool failed with an unexpected error ({type(exc).__name__}).", True

    def _window(self, text: str, offset: int, paged: bool) -> str:
        text = self.scrub(text)
        if offset and offset >= len(text):
            raise ToolError(f"offset is past the end: the text has {len(text)} characters.")
        part = text[offset:offset + MAX_OUTPUT]
        end = offset + len(part)
        if end < len(text):
            part += f"\n\n[TRUNCATED: characters {offset} to {end} of {len(text)} are shown."
            part += f" Call again with offset={end} for the next part.]" if paged else " Ask for less to see the rest.]"
        return part

    def _result(self, ident, text: str, failed: bool) -> None:
        self._answer(ident, {"content": [{"type": "text", "text": text}], "isError": failed})

    def _answer(self, ident, result: dict) -> None:
        self._send({"jsonrpc": "2.0", "id": ident, "result": result})

    def _fail(self, ident, code: int, message: str) -> None:
        self._send({"jsonrpc": "2.0", "id": ident, "error": {"code": code, "message": message}})

    def _send(self, message: dict) -> None:
        for key in ("result", "error"):
            if key in message:
                message[key] = self._scrub_all(message[key])
        data = json.dumps(message).encode("ascii") + b"\n"
        with self._write_lock:
            try:
                self._out.write(data)
                self._out.flush()
            except OSError:
                os._exit(0)

    def _scrub_all(self, value):
        if isinstance(value, str):
            return self.scrub(value)
        if isinstance(value, list):
            return [self._scrub_all(v) for v in value]
        if isinstance(value, dict):
            return {k: self._scrub_all(v) for k, v in value.items()}
        return value


# ---------------------------------------------------------------------- input schema

_TYPES = {
    "string": lambda v: isinstance(v, str),
    "integer": lambda v: isinstance(v, int) and not isinstance(v, bool),
    "number": lambda v: isinstance(v, (int, float)) and not isinstance(v, bool),
    "boolean": lambda v: isinstance(v, bool),
    "object": lambda v: isinstance(v, dict),
    "null": lambda v: v is None,
}


def check(value, schema: dict, where: str) -> str:
    """Checks the part of JSON Schema that the tools use. Returns the first problem, or an empty text."""
    kinds = schema.get("type")
    kinds = [kinds] if isinstance(kinds, str) else kinds
    if not any(_TYPES[k](value) for k in kinds):
        return f"{where} must be of type {' or '.join(kinds)}."
    if "enum" in schema and value not in schema["enum"]:
        return f"{where} must be one of: {', '.join(map(str, schema['enum']))}."
    if isinstance(value, str):
        if len(value) < schema.get("minLength", 0):
            return f"{where} is too short."
        if len(value) > schema.get("maxLength", MAX_LINE):
            return f"{where} is longer than {schema['maxLength']} characters."
        # \Z and not $: a pattern that ends in $ would accept a line break after the value.
        if "pattern" in schema and not re.search(schema["pattern"].removesuffix("$") + r"\Z", value):
            return f"{where} does not have the right form ({schema['pattern']})."
    elif isinstance(value, dict):
        known, extra = schema.get("properties", {}), schema.get("additionalProperties", False)
        for name in schema.get("required", ()):
            if name not in value:
                return f"{where}: '{name}' is required."
        if len(value) > schema.get("maxProperties", 100):
            return f"{where} has too many entries."
        for name, item in value.items():
            if name not in known and extra is False:
                return f"{where}: '{name[:60]}' is not known. Known: {', '.join(known) or 'nothing'}."
            problem = check(item, known.get(name, extra), f"{where}.{name[:60]}")
            if problem:
                return problem
    elif isinstance(value, (int, float)) and not isinstance(value, bool):
        if not schema.get("minimum", value) <= value <= schema.get("maximum", value):
            return f"{where} must be between {schema.get('minimum', '-')} and {schema.get('maximum', '-')}."
    return ""
