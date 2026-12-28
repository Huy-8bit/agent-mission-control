"""mq-reader against a fake T24 OPS on this machine."""
import base64
import json
import re
import unittest

from harness import Fake, PluginTest

USER, PASSWORD = "reader", "canary/pass+word=88"
ROOT = "/dev/api/messaging"
QUEUES = {"mq": {"queues": [{"name": "ORDERS.IN", "depth": 3, "consumers": 1}]},
          "kafka": {"topics": [{"name": "events", "messages": 5, "partitions": 1, "lag": 0}]}}


class Mq(PluginTest):
    def begin(self, routes=None, login=None, **config):
        """routes: {path below ROOT: answer or function of the request}"""
        routes = {"": QUEUES, **(routes or {})}
        self.sessions = 0

        def answer(request):
            if request["path"] == "/api/auth/login":
                if login:
                    return login
                if json.loads(request["body"]) != {"username": USER, "password": PASSWORD}:
                    return 401, {}, {"detail": "wrong"}
                self.sessions += 1
                return 200, {"Set-Cookie": f"session=s{self.sessions}; Path=/"}, {}
            if request["headers"].get("Cookie") != f"session=s{self.sessions}":
                return 401, {}, {"detail": "sign in"}
            found = routes.get(request["path"].removeprefix(ROOT), (404, {}, {"detail": "not here"}))
            found = found(request) if callable(found) else found
            return found if isinstance(found, tuple) else (200, {}, found)
        self.fake = fake = Fake(self, answer)
        self.addCleanup(lambda: self.only_reads(fake))
        return self.launch("mq-reader", {"service_url": f"http://127.0.0.1:{fake.port}", "environment": "dev", "username": USER,
                                         "password": PASSWORD, "timeout_seconds": 30, **config}, secrets=(PASSWORD,))

    def only_reads(self, fake):
        for r in fake.seen:
            if r["method"] == "GET":
                self.assertEqual(r["body"], b"")
                self.assertRegex(r["path"], rf"^{ROOT}(/queue|/queue/message|/topic|/search|/saved|/saved/\d+)?$")
            else:
                self.assertEqual((r["method"], r["path"]), ("POST", "/api/auth/login"))

    def opened(self):
        return [r["path"] for r in self.fake.seen if "/queue" in r["path"] or "/topic" in r["path"]]

    def test_browse(self):
        rows = [{"id": str(i), "sent_at": f"10:0{i}", "summary": f"ns:Event{i}"} for i in range(3)]
        p = self.begin({"/queue": {"rows": rows}, "/queue/message": lambda r: {"body": f"<a><id>{r['query']['id']}</id></a>"},
                        "/topic": {"rows": [{"where": "0:1", "timestamp": "t", "event_type": "Made", "value": "text"}]}})
        self.assertIn("- ORDERS.IN | depth=3 | consumers=1", self.accepted(p, "list_sources"))
        text = self.accepted(p, "browse_queue", name="ORDERS.IN", limit=2, include_body=True)
        for part in ("1. ORDERS.IN | Event0 | 10:00 | id=0", "<id>1</id>", "[TRUNCATED: there are more than 2"):
            self.assertIn(part, text)
        self.assertNotIn("Event0", self.accepted(p, "browse_queue", name="ORDERS.IN", event_prefix="Event2"))
        self.assertIn("<id>2</id>", self.accepted(p, "get_queue_message", name="ORDERS.IN", id="2"))
        self.assertIn("text", self.accepted(p, "read_topic", name="events", include_body=True))

    def test_unknown_queue_is_never_opened(self):
        p = self.begin()
        for tool, args in (("browse_queue", {}), ("get_queue_message", {"id": "1"}), ("read_topic", {})):
            for name in ("ORDERS.IM", "orders.in", "ORDERS.IN ", "ORDERS.IN&name=X", "../saved"):
                with self.subTest(tool=tool, name=name):
                    self.refused(p, tool, "nothing was opened", name=name, **args)
        # A queue is no topic and the other way round.
        self.refused(p, "browse_queue", "nothing was opened", name="events")
        self.refused(p, "read_topic", "nothing was opened", name="ORDERS.IN")
        self.assertEqual(self.opened(), [])
        self.assertIn("true", [r["query"].get("fresh") for r in self.fake.seen])

    def test_a_list_that_fails_opens_nothing(self):
        for part in ({"error": "broker is down"}, {"error": "partly", "queues": [{"name": "ORDERS.IN"}]}, {}, None):
            with self.subTest(part):
                p = self.begin({"": {"mq": part}})
                self.refused(p, "browse_queue", "nothing was opened", name="ORDERS.IN")
                self.assertEqual(self.opened(), [])

    def test_search_checks_the_queue_before_it_opens_a_message(self):
        found = {"mq": {"searched": ["ORDERS.IN", "GONE"]}, "rows": [{"source": "mq", "name": "GONE", "id": "1", "event": "E", "value": None}]}
        p = self.begin({"/search": found, "/queue/message": {"body": "x"}})
        self.assertIn("GONE | E", self.accepted(p, "search_messages", text="x"))
        self.refused(p, "search_messages", "nothing was opened", text="x", include_body=True)
        self.assertEqual(self.opened(), [])

    def test_saved(self):
        p = self.begin({"/saved": lambda r: {"rows": [{"queue": "Q", "id": i, "root": "R"} for i in range(int(r["query"]["limit"]))]},
                        "/saved/7": {"body": "kept"}})
        self.assertIn("more than 5", self.accepted(p, "list_saved_messages", limit=5))
        self.assertEqual(self.accepted(p, "get_saved_message", id="7"), "kept")
        for bad in ("7/../8", "x", "-1", "7\n", ""):
            self.refused(p, "get_saved_message", "", id=bad)

    def test_session_that_ended_is_renewed_once(self):
        p = self.begin()
        self.accepted(p, "list_sources")
        self.sessions += 1  # the cookie of the plugin is old now
        self.accepted(p, "list_sources")
        self.assertEqual([r["method"] for r in self.fake.seen], ["POST", "GET", "GET", "POST", "GET"])
        p = self.begin({"": (401, {}, {"detail": f"no {PASSWORD}"})})
        self.refused(p, "list_sources", "HTTP 401")
        self.assertEqual(len([r for r in self.fake.seen if r["method"] == "POST"]), 2)

    def test_wrong_password(self):
        p = self.begin(password="another-word", login=(401, {}, {"detail": "another-word"}))
        self.assertNotIn("another-word", self.refused(p, "list_sources", "refused the user or the password"))

    def test_secrets_do_not_come_back(self):
        login = base64.b64encode(f"{USER}:{PASSWORD}".encode()).decode()
        bodies = {"1": f"echo {PASSWORD} {json.dumps(PASSWORD)}", "2": "<m><password>hunter22</password></m>",
                  "3": f"Authorization: Basic {login}", "4": "ACCT,/I/PROCESS,USER01/secretpw/BNK"}
        p = self.begin({"/queue/message": lambda r: {"body": bodies[r["query"]["id"]]}})
        for ident in bodies:
            text = self.accepted(p, "get_queue_message", name="ORDERS.IN", id=ident)
            for secret in (PASSWORD, "hunter22", login, "secretpw"):
                self.assertNotIn(secret, text)
            self.assertIn("credentials in this message are hidden" if ident != "1" else "[hidden]", text)
        p = self.begin({"/queue": (500, {}, {"detail": f"failed with {PASSWORD}"})})
        self.refused(p, "browse_queue", "failed with [hidden]", name="ORDERS.IN")

    def test_answers_are_bounded(self):
        body = "".join(f"{i:07d} " for i in range(20_000))
        p = self.begin({"/queue": {"rows": [{"id": str(i), "summary": "E"} for i in range(500)]}, "/queue/message": {"body": body}})
        first = self.accepted(p, "get_queue_message", name="ORDERS.IN", id="1")
        self.assertLess(len(first), 41_000)
        self.assertIn("offset=40000", first)
        self.assertTrue(self.accepted(p, "get_queue_message", name="ORDERS.IN", id="1", offset=40_000).startswith("0005000 "))
        self.assertLess(len(self.accepted(p, "browse_queue", name="ORDERS.IN", limit=30, include_body=True)), 41_000)
        self.refused(p, "browse_queue", "between", name="ORDERS.IN", limit=401)
        p = self.begin({"/queue/message": b'{"body":"' + b"x" * (17 * 1024 * 1024) + b'"}'})
        self.refused(p, "get_queue_message", "larger than the limit", name="ORDERS.IN", id="1")

    def test_redirects(self):
        other = Fake(self, lambda _r: (200, {}, {}))
        for target in (f"http://127.0.0.1:{other.port}{ROOT}", f"http://localhost:{other.port}/x", "https://evil.example/x", "/api/admin/purge",
                       f"{ROOT}/queue/delete"):
            with self.subTest(target):
                p = self.begin({"": (302, {"Location": target}, b"")})
                self.refused(p, "list_sources", "Refused")
                p = self.begin(login=(307, {"Location": target}, b""))
                self.refused(p, "list_sources", "redirect")
                self.assertEqual(len(self.fake.seen), 1)
        self.assertEqual(other.seen, [])

    def test_settings(self):
        for config, words in (({"service_url": "https://ops.example"}, "this machine"), ({"service_url": "http://10.0.0.5:80"}, "this machine"),
                              ({"service_url": "http://127.0.0.1.evil.example"}, "this machine"), ({"environment": "dev/../prod"}, "plain name"),
                              ({"username": ""}, "not set"), ({"password": ""}, "not set"), ({"password": "abc"}, "shorter than 4"),
                              ({"timeout_seconds": 1}, "between")):
            with self.subTest(config):
                self.refused(self.begin(**config), "list_sources", words)
                self.assertEqual(self.fake.seen, [])

    def test_answers_without_the_right_form(self):
        for body in (b"<html>", b"[1]", b'"x"'):
            self.assertTrue(re.search("not JSON|expected form", self.refused(self.begin({"": body}), "list_sources", "")))


if __name__ == "__main__":
    unittest.main()
