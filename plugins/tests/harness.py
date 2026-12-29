"""Starts a plugin the way Mission Control does and talks to it over stdio."""
from __future__ import annotations

import base64
import http.server
import json
import os
import re
import select
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import unittest
import urllib.parse
from pathlib import Path

PLUGINS = Path(__file__).resolve().parent.parent
FAKES = PLUGINS / "tests" / "fakes"
NAMES = ["amazonmq-reader", "hello", "iris-reader", "jira-reader", "kafka-reader", "mq-reader", "oracle-reader", "tafj-logs"]


def manifest(name: str) -> dict:
    return json.loads((PLUGINS / name / ".claude-plugin" / "plugin.json").read_text(encoding="utf-8"))


def mcp_server(name: str) -> dict:
    servers = json.loads((PLUGINS / name / ".mcp.json").read_text(encoding="utf-8"))["mcpServers"]
    assert len(servers) == 1
    return next(iter(servers.values()))


class Plugin:
    """A running plugin. All it ever wrote is kept, so that a test can look for a secret in it."""

    def __init__(self, name: str, config: dict | None = None, env: dict | None = None):
        self.name, self.config = name, config or {}
        self.data = Path(tempfile.mkdtemp(prefix="amc-plugin-test-"))
        root = PLUGINS / name

        def fill(text: str) -> str:
            text = text.replace("${CLAUDE_PLUGIN_ROOT}", str(root))
            return re.sub(r"\$\{user_config\.(\w+)\}", lambda m: str(self.config.get(m.group(1), "")), text)
        server = mcp_server(name)
        self.process = subprocess.Popen(
            [sys.executable, str(FAKES / "run_mapped.py"), *map(fill, server["args"])],
            stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, cwd=self.data,
            env={"PATH": os.environ["PATH"], "HOME": str(self.data), "LANG": "en_US.UTF-8", "no_proxy": "*",
                 "CLAUDE_PLUGIN_ROOT": str(root), "CLAUDE_PLUGIN_DATA": str(self.data / "data"),
                 **{k: fill(v) for k, v in server["env"].items()}, **(env or {})})
        self.out, self.err, self.ident = b"", b"", 0
        self._reader = threading.Thread(target=self._read_errors, daemon=True)
        self._reader.start()

    def _read_errors(self):
        for line in self.process.stderr:
            self.err += line

    def send(self, raw: bytes) -> None:
        self.process.stdin.write(raw)
        self.process.stdin.flush()

    def receive(self, timeout: float = 20) -> dict:
        ready, _, _ = select.select([self.process.stdout], [], [], timeout)
        if not ready:
            raise AssertionError(f"no answer from {self.name}; stderr: {self.err!r}")
        line = self.process.stdout.readline()
        self.out += line
        if not line:
            raise AssertionError(f"{self.name} stopped; stderr: {self.err!r}")
        return json.loads(line)

    def ask(self, method: str, params: dict | None = None) -> dict:
        self.ident += 1
        self.send(json.dumps({"jsonrpc": "2.0", "id": self.ident, "method": method, "params": params or {}}).encode() + b"\n")
        answer = self.receive()
        assert answer["id"] == self.ident, answer
        return answer

    def start(self) -> dict:
        answer = self.ask("initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "t", "version": "0"}})
        self.send(b'{"jsonrpc":"2.0","method":"notifications/initialized"}\n')
        return answer["result"]

    def call(self, tool: str, **args) -> tuple[str, bool]:
        result = self.ask("tools/call", {"name": tool, "arguments": args})["result"]
        return result["content"][0]["text"], result["isError"]

    def stop(self) -> None:
        self.process.stdin.close()
        try:
            self.out += self.process.stdout.read()
            self.process.wait(10)
        finally:
            self.process.kill()
            self.process.wait()
            self._reader.join(5)
            self.process.stdout.close()
            self.process.stderr.close()
            shutil.rmtree(self.data, ignore_errors=True)


class PluginTest(unittest.TestCase):
    """Starts plugins, and at the end looks for the given secrets in everything they wrote."""

    def launch(self, name: str, config: dict | None = None, env: dict | None = None, secrets: tuple = ()) -> Plugin:
        plugin = Plugin(name, config, env)

        def finish():
            plugin.stop()
            for secret in secrets:
                self.assert_hidden(plugin, secret)
        self.addCleanup(finish)
        self.assertEqual(plugin.start()["serverInfo"]["name"], name)
        return plugin

    def assert_hidden(self, plugin: Plugin, secret: str) -> None:
        raw = secret.encode()
        for form in {raw, base64.b64encode(raw).rstrip(b"="), urllib.parse.quote(secret, safe="").encode(),
                     json.dumps(secret)[1:-1].encode()}:
            self.assertNotIn(form, plugin.out)
            self.assertNotIn(form, plugin.err)

    def refused(self, plugin: Plugin, tool: str, words: str, **args) -> str:
        text, failed = plugin.call(tool, **args)
        self.assertTrue(failed, text)
        self.assertIn(words, text)
        return text

    def accepted(self, plugin: Plugin, tool: str, **args) -> str:
        text, failed = plugin.call(tool, **args)
        self.assertFalse(failed, text)
        return text


class Fake:
    """A fake service. answer(request) returns (code, headers, body); every request is kept in .seen."""

    def __init__(self, test: unittest.TestCase, answer, context=None):
        seen = self.seen = []

        class Handler(http.server.BaseHTTPRequestHandler):
            def handle_any(self):
                at = urllib.parse.urlsplit(self.path)
                body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
                request = {"method": self.command, "host": self.headers.get("Host"), "path": at.path, "headers": self.headers,
                           "query": dict(urllib.parse.parse_qsl(at.query)), "body": body}
                seen.append(request)
                code, headers, data = answer(request)
                data = data if isinstance(data, bytes) else json.dumps(data).encode()
                self.send_response(code)
                for k, v in {"Content-Length": str(len(data)), **headers}.items():
                    self.send_header(k, v)
                self.end_headers()
                try:
                    self.wfile.write(data)
                except OSError:
                    pass
            do_GET = do_POST = do_PUT = do_DELETE = handle_any

            def log_message(self, *_args):
                pass

        for port in range(17400, 17500):
            try:
                self.server = http.server.ThreadingHTTPServer(("127.0.0.1", port), Handler)
                break
            except OSError:
                continue
        else:
            raise AssertionError("no free port in 17400-17499")
        self.server.handle_error = lambda *_args: None
        self.port = port
        if context:
            self.server.socket = context.wrap_socket(self.server.socket, server_side=True)
        thread = threading.Thread(target=self.server.serve_forever, args=(0.05,), daemon=True)
        thread.start()
        test.addCleanup(self.server.server_close)
        test.addCleanup(self.server.shutdown)


def certificate(folder: Path, hosts: list[str]) -> tuple[Path, Path]:
    """Makes a throw-away authority and a certificate for the hosts. Returns (authority, certificate with key)."""
    def openssl(*args):
        subprocess.run(["openssl", *args], check=True, capture_output=True, cwd=folder)
    (folder / "ca.cnf").write_text("[req]\ndistinguished_name=dn\nx509_extensions=v3\nprompt=no\n[dn]\nCN=Test CA\n[v3]\n"
                                   "basicConstraints=critical,CA:TRUE\nkeyUsage=critical,keyCertSign\nsubjectKeyIdentifier=hash\n")
    names = ",".join(("IP:" if re.fullmatch(r"[\d.]+", h) else "DNS:") + h for h in hosts)
    (folder / "leaf.cnf").write_text(f"subjectAltName={names}\nbasicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature\n"
                                     "extendedKeyUsage=serverAuth\nauthorityKeyIdentifier=keyid\nsubjectKeyIdentifier=hash\n")
    curve = ("-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes")
    openssl("req", "-x509", *curve, "-keyout", "ca.key", "-out", "ca.pem", "-days", "2", "-config", "ca.cnf")
    openssl("req", *curve, "-keyout", "leaf.key", "-out", "leaf.csr", "-subj", "/CN=test", "-config", "ca.cnf")
    openssl("x509", "-req", "-in", "leaf.csr", "-CA", "ca.pem", "-CAkey", "ca.key", "-CAcreateserial", "-days", "2",
            "-extfile", "leaf.cnf", "-out", "leaf.pem")
    both = folder / "both.pem"
    both.write_text((folder / "leaf.pem").read_text() + (folder / "leaf.key").read_text())
    return folder / "ca.pem", both


def wait_for(condition, seconds: float = 5) -> bool:
    until = time.monotonic() + seconds
    while time.monotonic() < until:
        if condition():
            return True
        time.sleep(0.02)
    return False
