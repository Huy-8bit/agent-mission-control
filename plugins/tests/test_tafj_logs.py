"""tafj-logs against a fake TAFJEE console on this machine."""
import base64
import html
import re
import subprocess
import sys
import unittest
import urllib.parse

from harness import PLUGINS, Fake, PluginTest

USER, PASSWORD = "viewer", "canary/pass+word=99"
LOGIN = "Basic " + base64.b64encode(f"{USER}:{PASSWORD}".encode()).decode()
STATE = "state:42&secret-of-the-page"

RUNTIME = """[INFO] 2026-12-28 10:00:00,001 [main] started
[ERROR] 2026-12-28 10:01:00,001 [tSA_1] COMO-NAME=tSA_1_20261228_1 failed for 1234567
java.lang.NullPointerException: record 1234567
  at com.temenos.t24.INNER_cl.run
  at com.temenos.t24.OUTER_cl.run
[ERROR] 2026-12-28 10:02:30,001 [tSA_2] COMO-NAME=tSA_2_20261228_1 failed
java.lang.NullPointerException: record 7654321
[ERROR] 2026-12-28 11:00:00,001 [tSA_2] no cause
"""


def como_page(count=2):
    rows = "".join(f'<tr><td role="gridcell">tSA_{i}_2026122{i % 9}_1</td><td role="gridcell">10:0{i % 9}</td><td role="gridcell">{i} KB</td>'
                   f'<td><button id="comoForm:list:{i}:viewComo"/><button id="comoForm:list:{i}:deleteComo"/></td></tr>' for i in range(1, count + 1))
    return f'<form id="comoForm"><input name="jakarta.faces.ViewState" value="{html.escape(STATE)}"/>{rows}</form>'


LOGGER_PAGE = (f'<form id="loggerForm"><input name="jakarta.faces.ViewState" value="{html.escape(STATE)}"/>'
               + "".join(f'<tr><td>{n}</td>\n<td><div id="loggerForm:j_idt12:{i}:level"></div><button id="loggerForm:j_idt12:{i}:setDebug"/></td></tr>'
                         for i, n in enumerate(("RUNTIME", "TAFJ.DB"))) + "</form>")


class Tafj(PluginTest):
    def begin(self, view="line one\nline two", pages=None, post=None, **config):
        """view: the text of every log. pages: other answers to a GET. post: another answer to a POST."""
        def answer(request):
            if request["headers"].get("Authorization") != LOGIN:
                return 401, {}, f"no {request['headers'].get('Authorization')}".encode()
            page = request["path"].split("/")[-2]
            if request["method"] == "GET":
                found = (pages or {}).get(page, {"como": como_page(), "logger": LOGGER_PAGE}[page])
                return found if isinstance(found, tuple) else (200, {"Set-Cookie": "JSESSIONID=1; Path=/"}, found.encode())
            if post:
                return post
            return 200, {}, (f'<partial-response><![CDATA[<pre>{html.escape(view)}</pre><button id="{page}Form:closeButton"/>'
                             f'<button id="{page}Form:clearLog"/>]]></partial-response>').encode()
        self.fake = fake = Fake(self, answer)
        self.addCleanup(lambda: self.only_reads(fake))
        return self.launch("tafj-logs", {"console_url": f"http://127.0.0.1:{fake.port}/TAFJEE", "username": USER, "password": PASSWORD,
                                         "timeout_seconds": 30, **config}, secrets=(PASSWORD, f"{USER}:{PASSWORD}"))

    def pressed(self, fake=None):
        return [dict(urllib.parse.parse_qsl(r["body"].decode()))["jakarta.faces.source"] for r in (fake or self.fake).seen if r["method"] == "POST"]

    def only_reads(self, fake):
        for r in fake.seen:
            self.assertIn(r["method"], ("GET", "POST"))
            self.assertRegex(r["path"], r"^/TAFJEE/xhtml/(como|logger)/dashboard\.xhtml$")
        for button in self.pressed(fake):
            self.assertRegex(button, r"^(comoForm:list:\d+:viewComo|loggerForm:j_idt12:\d+:viewLog|(como|logger)Form:closeButton)$")

    def test_como(self):
        p = self.begin()
        self.assertEqual(self.accepted(p, "list_como"), "tSA_1_20261221_1 | 10:01 | 1 KB\ntSA_2_20261222_1 | 10:02 | 2 KB")
        self.assertNotIn("tSA_2", self.accepted(p, "list_como", agent="1"))
        self.assertEqual(self.accepted(p, "list_como", date="20250101"), "No file matches.")
        self.assertEqual(self.accepted(p, "view_como", name="tSA_2_20261222_1"), "line one\nline two")
        self.assertEqual(self.pressed(), ["comoForm:list:2:viewComo", "comoForm:closeButton"])
        body = dict(urllib.parse.parse_qsl(self.fake.seen[-1]["body"].decode()))
        self.assertEqual(body["jakarta.faces.ViewState"], STATE)
        self.refused(p, "view_como", "no COMO file", name="tSA_9")
        self.refused(p, "view_como", "no COMO file", name="../../etc/passwd")
        self.assertEqual(len(self.pressed()), 2)

    def test_logger(self):
        p = self.begin(view="\n".join(f"row {i}" for i in range(500)))
        self.assertEqual(self.accepted(p, "list_loggers"), "RUNTIME\nTAFJ.DB")
        text = self.accepted(p, "view_logger", name="tafj.db")
        self.assertIn("[TRUNCATED: the last 200 of 500 lines]", text)
        self.assertEqual(self.pressed(), ["loggerForm:j_idt12:1:viewLog", "loggerForm:closeButton"])
        self.assertEqual(self.accepted(p, "view_logger", name="RUNTIME", contains="ROW 77", context=1), "row 76\nrow 77\nrow 78")
        self.assertEqual(self.accepted(p, "view_logger", name="RUNTIME", contains="nothing"), "No line matches.")
        self.refused(p, "view_logger", "no log", name="OTHER")

    def test_a_page_cannot_choose_another_button(self):
        evil = como_page().replace("comoForm:list:1:viewComo", "comoForm:list:1:deleteComo:x;viewComo")
        p = self.begin(pages={"como": evil})
        for name in ("tSA_1_20261221_1", "tSA_2_20261222_1"):
            p.call("view_como", name=name)
        self.assertNotIn("delete", " ".join(self.pressed()))

    def test_press_refuses_every_other_button(self):
        code = ("import sys; sys.path.insert(0, sys.argv[1]); import server\n"
                "c = object.__new__(server.Console); c._send = lambda *a: sys.exit('sent')\n"
                "for c.kind, button in (('logger', 'loggerForm:j_idt12:0:setDebug'), ('logger', 'comoForm:list:1:viewComo'), ('como', 'comoForm:clearLog'),\n"
                "                       ('como', 'comoForm:list:1:viewComo&x'), ('como', 'xcomoForm:close')):\n"
                "    try: c.press(button)\n"
                "    except server.ToolError: continue\n"
                "    sys.exit(button)\n")
        done = subprocess.run([sys.executable, "-B", "-c", code, str(PLUGINS / "tafj-logs")], capture_output=True, text=True, timeout=60)
        self.assertEqual((done.returncode, done.stderr), (0, ""))

    def test_runtime_errors(self):
        p = self.begin(view=RUNTIME)
        text = self.accepted(p, "runtime_errors")
        for part in ("2 x java.lang.NullPointerException: record N", "from 2026-12-28 10:01:00 to 2026-12-28 10:02:30", "OUTER > INNER"):
            self.assertIn(part, text)
        self.assertIn("1 x", self.accepted(p, "runtime_errors", como="tSA_1_20261228_1"))
        self.assertIn("1 x", self.accepted(p, "runtime_errors", until="2026-12-28 10:01"))
        self.assertEqual(self.accepted(p, "runtime_errors", since="2026-12-28 10:59"), "No error with an exception matches.")
        self.refused(p, "runtime_errors", "right form", since="yesterday")

    def test_secrets_do_not_come_back(self):
        p = self.begin(view=f"login {PASSWORD}\nAuthorization: {LOGIN}\nstate {STATE}\npassword=hunter22\nACCT,/I/PROCESS,USER01/secretpw/BNK")
        text = self.accepted(p, "view_logger", name="RUNTIME")
        for secret in (PASSWORD, LOGIN[6:], STATE, "hunter22", "secretpw"):
            self.assertNotIn(secret, text)
        self.assertEqual(len(text.splitlines()), 5, text)
        p = self.begin(password="another-word")
        self.assertNotIn("another-word", self.refused(p, "list_como", "refused the user or the password"))
        # The error output says that closing failed, and nothing of what the console said.
        calls = []

        def close_fails(request):
            if request["method"] == "GET":
                return 200, {}, como_page().encode()
            calls.append(1)
            return (200, {}, b'text<button id="comoForm:closeButton"/>') if len(calls) == 1 else (500, {}, PASSWORD.encode())
        fake = Fake(self, close_fails)
        p = self.launch("tafj-logs", {"console_url": f"http://127.0.0.1:{fake.port}/TAFJEE", "username": USER, "password": PASSWORD,
                                      "timeout_seconds": 30}, secrets=(PASSWORD,))
        self.assertIn("text", self.accepted(p, "view_como", name="tSA_1_20261221_1"))
        self.assertEqual(len(calls), 2)

    def test_answers_are_bounded(self):
        p = self.begin(view="\n".join(f"{i:07d} text" for i in range(30_000)), pages={"como": como_page(600)})
        text = self.accepted(p, "view_logger", name="RUNTIME", tail=0)
        self.assertLess(len(text), 41_000)
        self.assertIn("offset=40000", text)
        self.assertNotEqual(text, self.accepted(p, "view_logger", name="RUNTIME", tail=0, offset=40_000))
        self.assertEqual(len(self.accepted(p, "list_como").splitlines()), 51)

    def test_redirects(self):
        other = Fake(self, lambda _r: (200, {}, b""))
        for target in (f"http://127.0.0.1:{other.port}/TAFJEE/xhtml/como/dashboard.xhtml", f"http://localhost:{other.port}/x",
                       "https://evil.example/x", "/TAFJEE/xhtml/admin/dashboard.xhtml", "/other"):
            with self.subTest(target):
                p = self.begin(pages={"como": (302, {"Location": target}, b"")})
                self.refused(p, "list_como", "Refused")
                self.assertEqual(len(self.fake.seen), 1)
                p = self.begin(post=(302, {"Location": target}, b""))
                self.refused(p, "view_como", "redirect", name="tSA_1_20261221_1")
                self.assertEqual(len(self.fake.seen), 2)
        self.assertEqual(other.seen, [])

    def test_settings(self):
        for config, words in (({"console_url": "http://t24.example/TAFJEE"}, "https://"), ({"console_url": "https://u:p@t24.example"}, "must not hold"),
                              ({"username": "a:b"}, "colon"), ({"username": ""}, "not set"), ({"password": ""}, "not set"),
                              ({"password": "abc"}, "shorter than 4"), ({"ca_file": __file__}, "cannot be read as PEM"), ({"timeout_seconds": 4}, "between")):
            with self.subTest(config):
                self.refused(self.begin(**config), "list_como", words)
                self.assertEqual(self.fake.seen, [])

    def test_another_page(self):
        text = self.refused(self.begin(pages={"como": "<html>welcome</html>"}), "list_como", "not the expected TAFJEE page")
        self.assertFalse(re.search("welcome", text))


if __name__ == "__main__":
    unittest.main()
