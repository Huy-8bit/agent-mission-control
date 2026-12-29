"""amazonmq-reader against a fake T24 MQ UI on this machine."""
import shutil
import ssl
import tempfile
import unittest
import urllib.parse
from pathlib import Path

from fakes.amazonmq_ui import HEADS, LOGIN_FORM, PASSWORD, USER, MqUiFake, cookie, grid, link, message, page
from harness import Fake, PluginTest, certificate, manifest

PAGES = {"/queues": set(), "/queue": {"name", "tab", "q"}, "/message": {"queue", "id"}}
TOOLS = (("browse_queue", {}), ("read_message", {"id": "ID:1"}), ("search_messages", {"text": "a"}))


def queues():
    return {"demo.orders": {"numbers": ["3", "1", "", "1,200", "5", "2", "0"],
                            "messages": [message(f"ID:{i}", f"Event{i}", f"<a><id>{i}</id></a>", kind="demo") for i in range(1, 4)]},
            "demo.empty": {"numbers": [""] * 7, "messages": []},
            "other.queue": {"numbers": ["1"] * 7, "messages": [message("ID:9")]}}


class AmazonMq(PluginTest):
    def begin(self, context=None, host="127.0.0.1", **config):
        self.ui = MqUiFake(queues())
        self.fake = fake = Fake(self, self.ui, context)
        self.addCleanup(lambda: self.only_reads(fake))
        scheme = "https" if context else "http"
        return self.launch("amazonmq-reader",
                           {"ui_url": f"{scheme}://{host}:{fake.port}", "username": USER, "password": PASSWORD,
                            "timeout_seconds": 30, **config}, secrets=(PASSWORD, cookie(1), cookie(2), cookie(3)))

    def only_reads(self, fake):
        for r in fake.seen:
            if r["method"] == "GET":
                self.assertEqual(r["body"], b"")
                self.assertIn(r["path"], PAGES)
                self.assertLessEqual(set(r["query"]), PAGES[r["path"]])
                self.assertEqual(r["query"].get("tab", "messages"), "messages")
            else:
                self.assertEqual((r["method"], r["path"], r["query"]), ("POST", "/login", {}))

    def paths(self):
        return [r["path"] for r in self.fake.seen]

    def opened(self):
        return [r for r in self.fake.seen if r["path"] in ("/queue", "/message")]

    def test_list(self):
        p = self.begin()
        text = self.accepted(p, "list_queues")
        self.assertIn("Broker: demo-broker | statistics updated: 2026-12-28T10:00:00Z", text)
        self.assertIn("- demo.orders | depth=3 | consumers=2 | producers=0 | enqueued_1m=1 | dequeued_1m=unknown | "
                      "enqueued_60m=1200 | dequeued_60m=5", text)
        self.assertIn("- demo.empty | depth=unknown | consumers=unknown | producers=unknown", text)
        self.assertNotIn("other.queue", self.accepted(p, "list_queues", name_contains="DEMO."))
        self.assertIn("No queue matches.", self.accepted(p, "list_queues", name_contains="nothing"))
        self.assertEqual(self.paths()[:3], ["/queues", "/login", "/queues"])
        self.assertEqual(self.paths().count("/login"), 1)

    def test_browse_read_and_search(self):
        p = self.begin()
        text = self.accepted(p, "browse_queue", queue="demo.orders", limit=2)
        for part in ("Queue demo.orders, oldest first, times in UTC.", "1. id=ID:1 | sent=2026-12-28 10:00:00 | type=Text | size=1024 | Event1",
                     "2. id=ID:2", "[TRUNCATED: 2 of the 3 messages"):
            self.assertIn(part, text)
        self.assertNotIn("CAPPED", text)
        self.assertNotIn("ID:3", text)
        text = self.accepted(p, "read_message", queue="demo.orders", id="ID:2")
        for part in ("Message id: ID:2", "Destination: demo.orders", "kind: demo", "Body:\n<a><id>2</id></a>"):
            self.assertIn(part, text)
        self.assertEqual(self.refused(p, "read_message", "no such message", queue="demo.orders", id="ID:404"),
                         "The page shows no such message.")
        text = self.accepted(p, "search_messages", queue="demo.orders", text="Event3")
        self.assertIn("1. id=ID:3", text)
        self.assertNotIn("ID:1", text)
        self.assertEqual(self.opened()[-1]["query"], {"name": "demo.orders", "tab": "messages", "q": "Event3"})
        self.assertIn("No message matches.", self.accepted(p, "search_messages", queue="demo.orders", text="zzz"))
        self.assertIn("The page lists no message.", self.accepted(p, "browse_queue", queue="demo.empty"))
        # Every page of a queue came right after a fresh list.
        for at, path in enumerate(self.paths()):
            if path in ("/queue", "/message"):
                self.assertEqual(self.paths()[at - 1], "/queues")
        self.assertEqual(len(self.ui.queues["demo.orders"]["messages"]), 3)

    def test_capped_browse_is_said(self):
        p = self.begin()
        self.ui.capped = True
        self.assertIn("[CAPPED:", self.accepted(p, "browse_queue", queue="demo.orders"))
        self.assertIn("were not searched", self.accepted(p, "search_messages", queue="demo.orders", text="zzz"))
        # The words inside a message do not count.
        self.ui.capped = False
        self.ui.queues["demo.orders"]["messages"] = [message("ID:1", "job stopped at step 2")]
        self.assertNotIn("CAPPED", self.accepted(p, "browse_queue", queue="demo.orders"))

    def test_unknown_queue_is_never_opened(self):
        p = self.begin(queue_pattern="demo.*")
        for tool, args in TOOLS:
            for name in ("demo.order", "Demo.orders", "DEMO.ORDERS", "demo.orders ", " demo.orders", "demo.orders\n", "demo.*",
                         "demo.>", "demo.orders&tab=x", "other.queue", "nothing"):
                with self.subTest(tool=tool, name=name):
                    self.refused(p, tool, "nothing was opened", queue=name, **args)
        self.assertEqual(self.opened(), [])
        self.assertEqual(self.ui.created, [])
        text = self.accepted(p, "list_queues")
        self.assertNotIn("other.queue", text)
        self.assertIn("1 queues outside", text)

    def test_names_with_special_characters_are_sent_exactly(self):
        p = self.begin()
        name = "demo.a+b &c=d  e%20"
        self.ui.queues[name] = {"numbers": [""] * 7, "messages": []}
        self.assertIn(f"- {name} |", self.accepted(p, "list_queues"))
        self.accepted(p, "browse_queue", queue=name)
        self.assertEqual(self.opened()[0]["query"]["name"], name)
        self.assertEqual(self.ui.created, [])

    def test_a_name_without_an_exact_link_is_not_opened(self):
        p = self.begin()
        rows = [["demo.plain", *[""] * 7], [link("queue", "demo.shown", name="demo.linked"), *[""] * 7]]
        self.ui.answers["/queues"] = (200, {}, page(grid(HEADS, rows)))
        self.assertIn("demo.plain | depth=unknown", self.accepted(p, "list_queues"))
        for name in ("demo.plain", "demo.shown", "demo.linked"):
            self.refused(p, "browse_queue", "nothing was opened", queue=name)
        self.assertEqual(self.opened(), [])

    def test_a_queue_that_vanished_is_not_opened(self):
        p = self.begin()
        self.accepted(p, "browse_queue", queue="demo.orders")
        del self.ui.queues["demo.orders"]
        for tool, args in TOOLS:
            self.refused(p, tool, "nothing was opened", queue="demo.orders", **args)
        self.assertEqual(len(self.opened()), 1)
        self.assertEqual(self.ui.created, [])

    def test_a_list_that_cannot_be_read_opens_nothing(self):
        p = self.begin()
        for answer, words in (((500, {}, b"down"), "HTTP 500"), ((200, {}, page("<p>broker is down</p>")), "no queue table"),
                              ((200, {}, b""), "no queue table"), ((200, {"Content-Length": "999"}, b"<table"), "ended too early"),
                              ((302, {"Location": "/elsewhere"}, b""), "redirect"), ((200, {}, LOGIN_FORM.encode()), "sign in again")):
            with self.subTest(words):
                self.ui.answers["/queues"] = answer
                for tool, args in TOOLS:
                    self.refused(p, tool, words, queue="demo.orders", **args)
        self.assertEqual(self.opened(), [])

    def test_session_that_ended_is_renewed_once(self):
        p = self.begin()
        self.accepted(p, "list_queues")
        self.ui.sessions += 1
        self.accepted(p, "list_queues")
        self.assertEqual(self.paths()[3:], ["/queues", "/login", "/queues"])
        # It ends between the list and the page: the list is read again before the queue is opened.
        start = len(self.paths())
        self.ui.expire_after = "/queues"
        self.accepted(p, "browse_queue", queue="demo.orders")
        self.assertEqual(self.paths()[start:], ["/queues", "/queue", "/login", "/queues", "/queue"])
        # A queue that vanished while signing in again is not opened.
        self.ui.on_sign_in = lambda: self.ui.queues.pop("demo.empty", None)
        self.ui.expire_after = "/queues"
        start = len(self.paths())
        self.refused(p, "browse_queue", "nothing was opened", queue="demo.empty")
        self.assertEqual(self.paths()[start:], ["/queues", "/queue", "/login", "/queues"])
        self.assertEqual(self.ui.created, [])
        # A UI that never accepts the session is not asked for ever.
        self.ui.answers["/queue"] = (302, {"Location": "/login"}, b"")
        self.refused(p, "browse_queue", "keeps asking", queue="demo.orders")
        self.assertEqual(self.ui.created, [])

    def test_wrong_password(self):
        p = self.begin(password="another-word")
        self.assertNotIn("another-word", self.refused(p, "list_queues", "refused the user or the password"))
        self.assertEqual(self.paths(), ["/queues", "/login"])
        for answer in ((302, {"Location": "/login?failed=1"}, b""), (401, {}, b"no"), (403, {}, b"no")):
            with self.subTest(answer[0]):
                self.ui.answers["/login"] = answer
                self.refused(p, "browse_queue", "refused the user or the password", queue="demo.orders")
        self.assertEqual(self.opened(), [])

    def test_redirect_to_another_host_is_refused(self):
        p = self.begin()
        other = Fake(self, lambda _r: (200, {}, {}))
        for target in (f"http://localhost:{other.port}/login", f"http://localhost:{self.fake.port}/queues",
                       "https://evil.example/login", "//evil.example/queues"):
            with self.subTest(target):
                self.ui.answers = {"/login": (307, {"Location": target}, b"")}
                self.refused(p, "list_queues", "another host")
                self.ui.answers = {"/queues": (302, {"Location": target}, b"")}
                self.refused(p, "list_queues", "another host")
        self.assertEqual(other.seen, [])
        self.assertEqual({r["host"] for r in self.fake.seen}, {f"127.0.0.1:{self.fake.port}"})

    def test_a_redirect_to_the_same_host_is_not_followed_but_understood(self):
        """A proxy that ends TLS makes the UI redirect to http://same-host."""
        p = self.begin()
        self.ui.sign_in_headers = {"Location": "http://127.0.0.1/queues"}
        self.assertIn("demo.orders", self.accepted(p, "list_queues"))
        self.assertEqual(self.paths(), ["/queues", "/login", "/queues"])
        # An ended session redirects the same way.
        self.ui.answers["/queues"] = (302, {"Location": "http://127.0.0.1/login"}, b"")
        self.refused(p, "list_queues", "sign in again")
        self.ui.answers = {}
        self.ui.sign_in_headers = {"Location": "http://127.0.0.1/login"}
        self.ui.sessions += 1
        self.refused(p, "list_queues", "refused the user or the password")
        self.ui.answers["/queues"] = (302, {"Location": "http://127.0.0.1/elsewhere"}, b"")
        self.refused(p, "list_queues", "is a redirect.")

    def test_a_name_that_is_not_exact_text_is_never_opened(self):
        p = self.begin()
        cases = (  # the name in the link, the text of the link, the name that an agent might send
            (b"demo.%FF", b"demo.\xff", "demo.\ufffd"), (b"demo.\xff", b"demo.\xff", "demo.\ufffd"),
            (b"demo.%EF%BF%BD", b"demo.&#xFFFD;", "demo.\ufffd"), (b"demo.%01", b"demo.&#1;", "demo.\x01"),
            (b"demo.&#x1;x", b"demo.&#x1;x", "demo.x"), (b"demo.&#x85;", b"demo.&#x85;", "demo.\u2026"),
            (b"demo.\nx", b"demo.x", "demo.x"), (b"demo.%E2%80%8B", "demo.\u200b".encode(), "demo.\u200b"),
            (b"demo.%C2%A0x", b"demo.&nbsp;x", "demo.\xa0x"), (b"demo.%E3%85%A4", "demo.\u3164".encode(), "demo.\u3164"),
            (b"demo.a&amp;name=demo.b", b"demo.a", "demo.a"))
        for target, shown, asked in cases:
            with self.subTest(target):
                row = [f'<a href="/queue?name=TARGET">SHOWN</a>', *[""] * 7]
                data = page(grid(HEADS, [row])).replace(b"TARGET", target).replace(b"SHOWN", shown)
                self.ui.answers["/queues"] = (200, {}, data)
                self.assertIn("cannot be opened", self.accepted(p, "list_queues"))
                for tool, args in TOOLS:
                    self.refused(p, tool, "nothing was opened", queue=asked, **args)
        self.assertEqual(self.opened(), [])
        self.assertEqual(self.ui.created, [])

    def test_a_name_beyond_ascii_is_sent_byte_for_byte(self):
        p = self.begin()
        name = "demo.đơn+hàng 100%"
        self.ui.queues[name] = {"numbers": [""] * 7, "messages": []}
        self.accepted(p, "browse_queue", queue=name)
        self.assertEqual(self.opened()[0]["query"]["name"].encode(), name.encode())
        self.assertEqual(self.ui.created, [])

    def test_a_badge_beside_the_link_does_not_block_the_queue(self):
        p = self.begin()
        cell = link("queue", "demo.orders", name="demo.orders") + ' <span class="badge">new</span>'
        differs = link("queue", "demo.other", name="demo.empty") + " demo.empty"
        self.ui.answers["/queues"] = (200, {}, page(grid(HEADS, [[cell, *[""] * 7], [differs, *[""] * 7]])))
        self.assertIn("- demo.orders |", self.accepted(p, "list_queues"))
        self.accepted(p, "browse_queue", queue="demo.orders")
        for name in ("demo.empty", "demo.other"):
            self.refused(p, "browse_queue", "nothing was opened", queue=name)
        self.assertEqual({r["query"]["name"] for r in self.opened()}, {"demo.orders"})

    def test_a_second_link_to_the_same_queue_does_not_rename_it(self):
        p = self.begin()
        name = link("queue", "demo.orders", name="demo.orders")
        browse = link("queue", "Browse", name="demo.orders", tab="messages")
        for cell in (f"{name} {browse}", f"{browse} {name}"):
            with self.subTest(cell):
                self.ui.answers["/queues"] = (200, {}, page(grid(HEADS, [[cell, *[""] * 7]])))
                text = self.accepted(p, "list_queues")
                self.assertIn("- demo.orders |", text)
                self.assertNotIn("Browse", text)
                self.assertNotIn("cannot be opened", text)
                self.accepted(p, "browse_queue", queue="demo.orders")
                self.refused(p, "browse_queue", "nothing was opened", queue="Browse")
        # No text says the name, or the links name two queues: nothing is opened.
        start = len(self.opened())
        for cell in (f"{browse} {browse}", f"{name} {link('queue', 'demo.empty', name='demo.empty')}"):
            with self.subTest(cell):
                self.ui.answers["/queues"] = (200, {}, page(grid(HEADS, [[cell, *[""] * 7]])))
                self.assertIn("cannot be opened", self.accepted(p, "list_queues"))
                for asked in ("demo.orders", "demo.empty", "Browse"):
                    self.refused(p, "browse_queue", "nothing was opened", queue=asked)
        self.assertEqual(len(self.opened()), start)
        self.assertEqual(self.ui.created, [])

    def test_the_banner_is_shown_by_every_tool(self):
        p = self.begin()
        self.ui.banner = "Broker not reachable, the list may be incomplete"
        note = f"Note on the page: {self.ui.banner}"
        self.assertIn(note, self.accepted(p, "list_queues"))
        self.assertIn(note, self.accepted(p, "list_queues", name_contains="nothing"))
        self.assertIn(note, self.accepted(p, "browse_queue", queue="demo.orders"))
        self.assertIn(note, self.accepted(p, "search_messages", queue="demo.orders", text="zzz"))
        self.assertIn(note, self.accepted(p, "read_message", queue="demo.orders", id="ID:1"))
        self.assertIn(note, self.refused(p, "read_message", "no such message", queue="demo.orders", id="ID:404"))
        self.assertIn(note, self.refused(p, "browse_queue", "nothing was opened", queue="demo.missing"))
        self.ui.answers["/queues"] = (200, {}, page("", self.ui.banner))
        self.assertIn(note, self.refused(p, "browse_queue", "no queue table", queue="demo.orders"))
        self.assertIn(note, self.refused(p, "list_queues", "no queue table"))

    def test_short_cookie_values_are_not_hidden(self):
        p = self.begin()
        self.ui.sign_in_headers = {"set-cookie": "env=demo; Path=/"}
        self.assertIn("- demo.orders |", self.accepted(p, "list_queues"))
        self.ui.queues["demo.orders"]["messages"] = [message("ID:1", cookie(1))]
        self.assertNotIn(cookie(1), self.accepted(p, "browse_queue", queue="demo.orders"))

    def test_secrets_do_not_come_back(self):
        p = self.begin()
        self.accepted(p, "list_queues")
        echo = f"{PASSWORD} {cookie(1)} {urllib.parse.quote(PASSWORD, safe='')}"
        self.ui.banner = echo
        self.ui.queues["demo.orders"]["messages"] = [
            message("ID:1", echo, f"echo {echo}", note=echo, password="hunter22"),
            message("ID:2", "E", "<m><password>hunter23</password></m>")]
        for text in (self.accepted(p, "browse_queue", queue="demo.orders"), self.accepted(p, "read_message", queue="demo.orders", id="ID:1"),
                     self.accepted(p, "read_message", queue="demo.orders", id="ID:2")):
            for secret in (PASSWORD, cookie(1), "hunter22", "hunter23"):
                self.assertNotIn(secret, text)
        self.assertIn("credentials in this message are hidden",
                      self.accepted(p, "read_message", queue="demo.orders", id="ID:2"))
        # The agent says the secret as a name, and the server answers an error with it.
        self.refused(p, "browse_queue", "nothing was opened", queue=PASSWORD)
        self.ui.answers["/queue"] = (500, {}, echo.encode())
        self.refused(p, "browse_queue", "HTTP 500 on GET /queue.", queue="demo.orders")
        self.ui.answers["/queue"] = (302, {"Location": f"https://{cookie(1)}.example/"}, b"")
        self.refused(p, "browse_queue", "another host", queue="demo.orders")

    def test_answers_are_bounded(self):
        p = self.begin(max_page_mb=1)
        body = "".join(f"{i:07d} " for i in range(20_000))
        self.ui.queues["demo.orders"]["messages"] = [message("ID:1", "s" * 1000, body)]
        first = self.accepted(p, "read_message", queue="demo.orders", id="ID:1")
        self.assertLess(len(first), 41_000)
        self.assertIn("offset=40000", first)
        self.assertIn("0019999", self.accepted(p, "read_message", queue="demo.orders", id="ID:1", offset=160_000))
        self.assertIn("more characters]", self.accepted(p, "browse_queue", queue="demo.orders"))
        self.refused(p, "browse_queue", "between", queue="demo.orders", limit=401)
        self.ui.queues["demo.orders"]["messages"] = [message("ID:1", "E", "x" * (2 * 1024 * 1024))]
        self.refused(p, "read_message", "larger than the limit", queue="demo.orders", id="ID:1")

    def test_certificates(self):
        folder = Path(tempfile.mkdtemp(prefix="amc-plugin-test-"))
        self.addCleanup(shutil.rmtree, folder, True)
        authority, both = certificate(folder, ["127.0.0.1"])
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(both)
        p = self.begin(context)
        self.refused(p, "list_queues", "Network error")
        self.assertEqual(self.fake.seen, [])
        self.assertIn("demo.orders", self.accepted(self.begin(context, ca_file=str(authority)), "list_queues"))

    def test_settings(self):
        for config, words in (({"ui_url": "http://mq.example"}, "https://"), ({"ui_url": "https://u:p@mq.example"}, "must not hold"),
                              ({"ui_url": ""}, "not set"), ({"username": ""}, "not set"), ({"password": ""}, "not set"),
                              ({"password": "abc"}, "shorter than 4"), ({"timeout_seconds": 1}, "between"),
                              ({"max_page_mb": 100}, "between")):
            with self.subTest(config):
                self.refused(self.begin(**config), "list_queues", words)
                self.assertEqual(self.fake.seen, [])

    def test_names_fit_and_nothing_hangs_on_the_plugin_name(self):
        for tool in manifest("amazonmq-reader")["metadata"]["missionControl"]["tools"]:
            self.assertLessEqual(len(tool["name"] + "amazonmq-reader"), 46)


if __name__ == "__main__":
    unittest.main()
