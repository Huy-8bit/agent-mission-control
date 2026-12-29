"""kafka-reader against a fake Kafka UI on this machine."""
import json
import sys
import unittest

from harness import FAKES, Fake, PluginTest, manifest

sys.path.insert(0, str(FAKES))
from kafka_ui import ALLOWED, CLUSTER, ROOT, FakeKafkaUi, message, stream  # noqa: E402

SESSION = "canary/sess+ion=88"
COOKIE = f"SESSION={SESSION}; theme=dark"
TOPIC = "/orders.events"
CALLS = (("describe_topic", {}), ("consumer_groups", {}), ("read_messages", {}), ("search_messages", {"text": "x"}))


class Kafka(PluginTest):
    def begin(self, routes=None, topics=None, per_page=100, needs="", config=None):
        fake = self.fake = FakeKafkaUi(self, routes, per_page=per_page, cookie=needs,
                                       **({} if topics is None else {"topics": topics}))
        self.addCleanup(lambda: self.only_reads(fake))
        return self.launch("kafka-reader", {"ui_url": f"http://127.0.0.1:{fake.port}", "cluster": CLUSTER, **(config or {})},
                           secrets=(SESSION, COOKIE))

    def only_reads(self, fake):
        for r in fake.seen:
            self.assertEqual((r["method"], r["body"]), ("GET", b""))
            self.assertRegex(r["path"], rf"\A{ALLOWED.pattern}\Z")

    def asked_about_topics(self):
        return [p for p in self.fake.paths() if p != ROOT]

    def test_list_topics_reads_every_page(self):
        p = self.begin(per_page=2)
        text = self.accepted(p, "list_topics")
        for part in ("3 topics", "- orders.errors", "- orders.events", "- payments.events"):
            self.assertIn(part, text)
        self.assertEqual([(r["query"]["page"], r["query"]["showInternal"]) for r in self.fake.seen], [("1", "false"), ("2", "false")])
        self.assertNotIn("payments", self.accepted(p, "list_topics", name_contains="ORDERS"))
        self.assertEqual(self.accepted(p, "list_topics", name_contains="nothing"),
                         "No topic matches.\nInternal topics are not listed.")

    def test_a_topic_on_a_later_page_is_found(self):
        p = self.begin({"/payments.events": {"partitions": []}}, per_page=1)
        self.assertIn("messages=unknown", self.accepted(p, "describe_topic", topic="payments.events"))

    def test_very_long_topic_list_is_marked(self):
        endless = {"": lambda r: {"pageCount": 500, "topics": [{"name": f"t{r['query']['page']}"}]}}
        text = self.accepted(self.begin(endless), "list_topics")
        self.assertIn("[TRUNCATED: only the first 10000 topics", text)
        self.assertEqual(len(self.fake.seen), 100)

    def test_describe_topic(self):
        parts = [{"partition": 0, "offsetMin": 5, "offsetMax": 12}, {"partition": 1, "offsetMin": 0, "offsetMax": 0}]
        p = self.begin({TOPIC: {"partitions": parts}})
        text = self.accepted(p, "describe_topic", topic="orders.events")
        for part in ("partitions=2 | messages=7", "partition 0 | first offset=5 | end offset=12 | messages=7",
                     "partition 1 | first offset=0 | end offset=0 | messages=0"):
            self.assertIn(part, text)
        p = self.begin({TOPIC: {"partitions": [parts[0], {"partition": 1, "offsetMax": 3}]}})
        text = self.accepted(p, "describe_topic", topic="orders.events")
        self.assertIn("partitions=2 | messages=unknown", text)
        self.assertIn("partition 1 | first offset=unknown | end offset=3 | messages=unknown", text)

    def test_consumer_groups(self):
        groups = [{"groupId": "billing", "state": "STABLE", "members": 2, "consumerLag": 0},
                  {"groupId": "audit", "state": "EMPTY", "members": 0, "messagesBehind": 9},
                  {"groupId": "new", "consumerLag": None}]
        p = self.begin({TOPIC + "/consumer-groups": groups})
        text = self.accepted(p, "consumer_groups", topic="orders.events")
        for part in ("billing | state=STABLE | members=2 | lag=0", "audit | state=EMPTY | members=0 | lag=9",
                     "new | state=unknown | members=unknown | lag=unknown"):
            self.assertIn(part, text)
        p = self.begin({TOPIC + "/consumer-groups": []})
        self.assertIn("no consumer group", self.accepted(p, "consumer_groups", topic="orders.events"))

    def test_read_messages_from_events_and_from_an_array(self):
        rows = [message(1, "older", headers={"eventType": "Made"}), message(2, None, partition=1, key=None)]
        array = json.dumps([{"type": "MESSAGE", "message": m} for m in rows] + [{"type": "DONE"}]).encode()
        for body in (stream(rows), array, stream(rows).replace(b"\n", b"\r\n")):
            with self.subTest(body[:12]):
                p = self.begin({TOPIC + "/messages/v2": (200, {}, body)})
                text = self.accepted(p, "read_messages", topic="orders.events", limit=7)
                self.assertLess(text.index("1. 1:2 | timestamp=2030-01-01T00:00:02.000Z"), text.index("2. 0:1 | "))
                for part in ("key: (none)", "value: (none)", "key: k1", "header eventType: Made", "value: older"):
                    self.assertIn(part, text)
                self.assertEqual(self.fake.seen[-1]["query"], {"mode": "LATEST", "limit": "7"})

    def test_search_passes_the_filter_and_says_what_it_covers(self):
        p = self.begin({TOPIC + "/messages/v2": (200, {}, stream([message(3, "order AB-1")]))})
        text = self.accepted(p, "search_messages", topic="orders.events", text="AB-1&limit=999")
        self.assertIn("covers only what Kafka UI returned", text)
        self.assertIn("order AB-1", text)
        self.assertEqual(self.fake.seen[-1]["query"], {"mode": "LATEST", "limit": "20", "stringFilter": "AB-1&limit=999"})
        p = self.begin({TOPIC + "/messages/v2": (200, {}, stream([]))})
        text = self.accepted(p, "search_messages", topic="orders.events", text="zz")
        self.assertIn("no matching message. This covers only", text)

    def test_unknown_topic_is_never_asked_for(self):
        p = self.begin()
        for tool, args in CALLS:
            for name in ("orders.event", "Orders.events", "orders.events ", "orders.events/consumer-groups", "..",
                         "orders.events?x=1", "%2e%2e"):
                with self.subTest(tool=tool, name=name):
                    self.refused(p, tool, "nothing was read", topic=name, **args)
        self.assertEqual(self.asked_about_topics(), [])

    def test_listed_names_that_would_leave_the_paths_are_refused(self):
        p = self.begin(topics=["..", "a/consumer-groups", "a?b"])
        for name in ("..", "a/consumer-groups", "a?b"):
            self.refused(p, "describe_topic", "nothing was read", topic=name)
        self.assertEqual(self.asked_about_topics(), [])

    def test_allowed_topics(self):
        p = self.begin(config={"topic_pattern": "orders.*"})
        self.assertNotIn("payments", self.accepted(p, "list_topics"))
        del self.fake.seen[:]
        for tool, args in CALLS:
            self.refused(p, tool, "Allowed topics", topic="payments.events", **args)
        self.assertEqual(self.fake.seen, [])

    def test_no_tool_writes(self):
        tools = manifest("kafka-reader")["metadata"]["missionControl"]["tools"]
        self.assertTrue(all(t["read_only"] for t in tools))
        p = self.begin()
        for tool in ("send_message", "delete_topic", "reset_offsets"):
            answer = p.ask("tools/call", {"name": tool, "arguments": {}})
            self.assertEqual(answer["error"]["code"], -32602)
        self.assertEqual(self.fake.seen, [])

    def test_client_refuses_other_requests(self):
        """The list of requests of the plugin itself, below the tools."""
        import subprocess
        code = """
import server
ui = server.kafka()
for method, path in (("POST", ui.root), ("DELETE", ui.root + "/a"), ("PUT", ui.root + "/a/messages/v2"),
                     ("GET", "/api/clusters"), ("GET", ui.root + "/a/messages"), ("GET", ui.root + "/a/config"),
                     ("GET", ui.root + "/../x"), ("GET", "/api/clusters/other/topics")):
    try:
        ui.client.request(method, path)
    except server.ToolError as exc:
        assert str(exc).startswith("Refused"), exc
    else:
        raise AssertionError((method, path))
"""
        fake = Fake(self, lambda _r: (200, {}, {}))
        subprocess.run([sys.executable, "-B", "-c", code], check=True, cwd=FAKES.parent.parent / "kafka-reader",
                       env={"KAFKA_READER_URL": f"http://127.0.0.1:{fake.port}", "KAFKA_READER_CLUSTER": CLUSTER})
        self.assertEqual(fake.seen, [])

    def test_cut_answers_are_marked(self):
        long = "".join(f"{i:07d} " for i in range(2000))
        headers = {f"h{i}": "v" * 600 for i in range(40)}
        p = self.begin({TOPIC + "/messages/v2": (200, {}, stream([message(1, long, headers=headers)]))})
        text = self.accepted(p, "read_messages", topic="orders.events", value_chars=100)
        for part in ("[TRUNCATED: 15900 more characters]", "[TRUNCATED: 10 more headers]", "[TRUNCATED: 100 more characters]"):
            self.assertIn(part, text)
        p = self.begin({TOPIC + "/messages/v2": (200, {}, stream([message(i, long) for i in range(5)]))})
        text = self.accepted(p, "read_messages", topic="orders.events", value_chars=30000)
        self.assertIn("offset=40000", text)
        self.assertLess(len(text), 41_000)
        self.assertNotEqual(self.accepted(p, "read_messages", topic="orders.events", value_chars=30000, offset=40000)[:100], text[:100])
        self.assertIn("sent more than 2", self.accepted(p, "read_messages", topic="orders.events", limit=2))
        self.refused(p, "read_messages", "between", topic="orders.events", limit=201)
        p = self.begin({TOPIC + "/messages/v2": (200, {}, b"data:" + b"x" * (17 * 1024 * 1024))})
        self.refused(p, "read_messages", "larger than the limit", topic="orders.events")

    def test_cookie_is_sent(self):
        p = self.begin(needs=COOKIE, config={"cookie": "Cookie: " + COOKIE})
        self.assertIn("orders.events", self.accepted(p, "list_topics"))

    def test_sign_in_is_needed(self):
        page = (200, {"Content-Type": "text/html"}, b"<html>sign in</html>")
        for routes in (None, {"": (403, {}, {})}, {"": page}, {"": (302, {"Location": "/login"}, b"")}):
            with self.subTest(routes):
                p = self.begin(routes, needs="SESSION=other" if routes is None else "")
                self.assertIn("is probably needed", self.refused(p, "list_topics", "login cookie"))
                p = self.begin(routes, needs="SESSION=other" if routes is None else "", config={"cookie": COOKIE})
                self.refused(p, "list_topics", "probably expired or wrong")

    def test_redirect_to_another_host_is_refused(self):
        other = Fake(self, lambda _r: (200, {}, {}))
        for target in (f"http://127.0.0.1:{other.port}{ROOT}", f"http://localhost:{other.port}/x", "https://evil.example/x",
                       "/api/clusters/local%20test/brokers"):
            with self.subTest(target):
                p = self.begin({"": (302, {"Location": target}, b"")}, config={"cookie": COOKIE})
                self.refused(p, "list_topics", "Refused")
                self.assertEqual(len(self.fake.seen), 1)
        self.assertEqual(other.seen, [])

    def test_secret_does_not_come_back(self):
        echo = f"{COOKIE} | {SESSION} | {json.dumps(SESSION)}"
        rows = [message(1, echo, key=SESSION, headers={"Cookie": COOKIE, SESSION: "x", "password": "hunter22"}),
                message(2, "x" * 95 + SESSION)]
        p = self.begin({TOPIC + "/messages/v2": (200, {}, stream(rows)), TOPIC: (500, {}, {"message": f"bad {echo}"}),
                        TOPIC + "/consumer-groups": [{"groupId": SESSION, "state": COOKIE}]},
                       topics=["orders.events", SESSION], config={"cookie": COOKIE})
        answers = [self.accepted(p, "read_messages", topic="orders.events", value_chars=100),
                   self.accepted(p, "search_messages", topic="orders.events", text="x"),
                   self.accepted(p, "consumer_groups", topic="orders.events"), self.accepted(p, "list_topics"),
                   self.refused(p, "describe_topic", "HTTP 500", topic="orders.events")]
        for text in answers:
            self.assertIn("[hidden]", text)
            for secret in (SESSION, "canary/", "hunter22"):
                self.assertNotIn(secret, text)

    def test_two_copies(self):
        first = self.begin(topics=["orders.events"])
        second = self.begin(topics=["payments.events"])
        self.assertNotIn("payments", self.accepted(first, "list_topics"))
        self.assertIn("payments.events", self.accepted(second, "list_topics"))

    def test_settings(self):
        for config, words in (({"ui_url": ""}, "not set"), ({"ui_url": "http://kafka-ui.example.com"}, "https://"),
                              ({"ui_url": "https://u:p@kafka-ui.example.com"}, "must not hold"), ({"cluster": ""}, "not set"),
                              ({"cluster": "a/b"}, "plain name"), ({"timeout_seconds": 1}, "between"),
                              ({"cookie": "abc"}, "shorter than 4"), ({"ca_file": "/no/such.pem"}, "PEM")):
            with self.subTest(config):
                p = self.begin(config=config)
                self.refused(p, "list_topics", words)
                self.assertEqual(self.fake.seen, [])

    def test_answers_without_the_right_form(self):
        for body, words in ((b"nonsense", "is not JSON"), (b"[1]", "expected form"), ({"topics": 5}, "expected form"),
                            ({"topics": [1]}, "expected form")):
            with self.subTest(body):
                self.refused(self.begin({"": body}), "list_topics", words)

    def test_unfinished_stream_without_messages_is_an_error(self):
        done = b'data:{"type": "DONE"}\n\n'
        phase = b'data:{"type":"PHASE"}\n\n'
        for body in (b"", phase, b'{"message":"no"}', b"[1]", b"[]", b"[{", b'data:{"type":"MESSAGE"}\n\n' + done,
                     b"data:{nonsense\n\n" + done, b'data:{"type":"OTHER"}\n\n', b"event:error\ndata:boom\n\n" + done,
                     b'data:{"type":"ERROR","error":"broker is down"}\n\n' + done, b": keepalive\n\n"):
            for tool, args in (("read_messages", {}), ("search_messages", {"text": "x"})):
                with self.subTest(body=body, tool=tool):
                    p = self.begin({TOPIC + "/messages/v2": (200, {}, body)})
                    self.refused(p, tool, "does not mean that there is no message", topic="orders.events", **args)

    def test_unfinished_stream_with_messages_is_marked(self):
        whole = stream([message(1, "kept")])
        done = b'data:{"type": "DONE"}\n\n'
        cut = whole.removesuffix(done)
        error = f'data:{json.dumps({"type": "ERROR", "error": "failed for " + SESSION})}\n\n'.encode()
        for body, reason in ((cut, "without its closing event"), (cut + b'data:{"type":"MESS', "could not be read"),
                             (cut + b"data:{nonsense\n\n" + done, "could not be read"),
                             (cut + error + done, "reported an error (failed for [hidden])"),
                             (cut + b"event: error\n\n" + done, "reported an error"),
                             (json.dumps([{"type": "MESSAGE", "message": message(1, "kept")}]).encode(), "closing event")):
            for tool, args in (("read_messages", {}), ("search_messages", {"text": "x"})):
                with self.subTest(body=body, tool=tool):
                    p = self.begin({TOPIC + "/messages/v2": (200, {}, body)}, config={"cookie": COOKIE})
                    text = self.accepted(p, tool, topic="orders.events", **args)
                    self.assertIn("[INCOMPLETE: ", text)
                    self.assertIn(reason, text)
                    self.assertIn("value: kept", text)
                    self.assertNotIn(SESSION, text)

    def test_fewer_messages_than_asked(self):
        p = self.begin({TOPIC + "/messages/v2": (200, {}, stream([message(1, "one")]))})
        text = self.accepted(p, "read_messages", topic="orders.events", limit=50)
        self.assertIn("Kafka UI returned 1 messages, newest first (asked for at most 50). The topic may hold others.", text)
        self.assertNotIn("INCOMPLETE", text)
        p = self.begin({TOPIC + "/messages/v2": (200, {}, stream([]))})
        self.assertIn("does not show that the topic holds none", self.accepted(p, "read_messages", topic="orders.events"))

    def test_plain_http_to_another_machine_says_why(self):
        p = self.begin(config={"ui_url": "http://kafka-ui.example.com"})
        text = self.refused(p, "list_topics", "unencrypted")
        self.assertIn("CA certificate file", text)
        self.assertEqual(self.fake.seen, [])

    def test_missing_fields_are_not_null(self):
        def bare(offset, **fields):
            return {"partition": 0, "offset": offset, "timestamp": f"2030-01-01T00:00:0{offset}.000Z", **fields}
        rows = [bare(4, key=None, value=None), bare(3, content="from content"), bare(2), bare(1, key="k", value="")]
        p = self.begin({TOPIC + "/messages/v2": (200, {}, stream(rows))})
        blocks = self.accepted(p, "read_messages", topic="orders.events").split("timestamp=")[1:]
        self.assertIn("key: (none)\n  value: (none)", blocks[0])
        self.assertIn("key: unknown: the answer has no key field\n  value: from content", blocks[1])
        self.assertIn("value: unknown: the answer has no value field", blocks[2])
        self.assertNotIn("(none)", "".join(blocks[1:]))

    def test_hidden_and_internal_topics_are_told(self):
        p = self.begin(config={"topic_pattern": "orders.*"})
        text = self.accepted(p, "list_topics")
        for part in ("2 topics", "1 more topics are hidden by 'Allowed topics'", "Internal topics are not listed"):
            self.assertIn(part, text)
        text = self.refused(p, "describe_topic", "nothing was read", topic="orders.missing")
        for part in ("1 topics are hidden by 'Allowed topics'", "Internal topics are not listed"):
            self.assertIn(part, text)
        self.assertIn("Internal topics are not listed", self.accepted(self.begin(), "list_topics"))

    def test_topic_beyond_the_page_limit_is_not_said_to_be_missing(self):
        endless = {"": lambda r: {"pageCount": 500, "topics": [{"name": f"t{r['query']['page']}"}]}}
        p = self.begin(endless)
        text = self.refused(p, "describe_topic", "Only the first 10000 topics of the cluster were checked", topic="t400")
        self.assertNotIn("There is no topic", text)
        self.assertEqual(self.asked_about_topics(), [])

    def test_other_forms_of_the_cookie_are_hidden(self):
        sent = "SESSION=canary%2Fsess%2Bion%3D88; theme=system"
        forms = [SESSION, "canary%2fsess%2bion%3d88", "canary\\/sess+ion=88", "canary%2Fsess%2Bion%3D88"]
        rows = [message(1, " | ".join(forms) + " | the system works")]
        p = self.begin({TOPIC + "/messages/v2": (200, {}, stream(rows))}, config={"cookie": sent})
        text = self.accepted(p, "read_messages", topic="orders.events")
        self.assertNotIn("canary", text)
        self.assertIn("the system works", text)

    def test_cookies_of_the_server_are_not_kept_and_hidden(self):
        made = "made-by-server/77"
        listed = (200, {"Set-Cookie": f"srv={made}; Path=/"}, {"pageCount": 1, "topics": [{"name": "orders.events"}]})
        rows = [message(1, f"echo {made} end")]
        for config in ({}, {"cookie": COOKIE}):
            with self.subTest(config):
                p = self.begin({"": listed, TOPIC + "/messages/v2": (200, {}, stream(rows))}, config=config)
                for _ in range(2):
                    text = self.accepted(p, "read_messages", topic="orders.events")
                    self.assertIn("echo [hidden] end", text)
                self.assertEqual({r["headers"].get("Cookie") for r in self.fake.seen}, {config.get("cookie")})

    def test_timestamps_with_any_fraction(self):
        """Python 3.10 reads only 3 or 6 digits of a fraction, so that is imitated here."""
        import subprocess
        code = """
import datetime, re, server
class Old(datetime.datetime):
    @classmethod
    def fromisoformat(cls, text):
        found = re.search(r"[.]([0-9]+)", text)
        if found and len(found.group(1)) not in (3, 6):
            raise ValueError(text)
        return datetime.datetime.fromisoformat(text)
server.datetime = Old
whole = server._age({"timestamp": "2030-01-01T00:00:02Z"})[0]
for digits in ("1", "12", "123", "1234", "123456", "123456789"):
    age = server._age({"timestamp": "2030-01-01T00:00:02." + digits + "Z"})[0]
    assert abs(age - whole - float("0." + digits[:6])) < 1e-5, (digits, age - whole)
"""
        subprocess.run([sys.executable, "-B", "-c", code], check=True, cwd=FAKES.parent.parent / "kafka-reader", env={})

    def test_unknown_event_type_is_only_a_remark(self):
        done = b'data:{"type": "DONE"}\n\n'
        extra = b'data:{"type":"EMIT_THROTTLING"}\n\n'
        for rows in ([message(1, "kept")], []):
            with self.subTest(rows=len(rows)):
                body = stream(rows).removesuffix(done) + extra + done
                p = self.begin({TOPIC + "/messages/v2": (200, {}, body)})
                text = self.accepted(p, "read_messages", topic="orders.events")
                self.assertNotIn("INCOMPLETE", text)
                self.assertIn("[Note: events of an unknown kind were ignored: EMIT_THROTTLING]", text)

    def test_secrets_are_hidden_before_a_text_is_cut(self):
        done = b'data:{"type": "DONE"}\n\n'
        kind = f'data:{json.dumps({"type": "x" * 55 + SESSION})}\n\n'.encode()
        name = "n" * 190 + " ghp_" + "A" * 30  # a token that is only known by its form
        rows = [message(1, "kept", headers={name: "v"})]
        p = self.begin({TOPIC + "/messages/v2": (200, {}, stream(rows).removesuffix(done) + kind + done)},
                       config={"cookie": COOKIE})
        text = self.accepted(p, "read_messages", topic="orders.events")
        self.assertIn("events of an unknown kind were ignored: " + "x" * 55, text)
        self.assertIn("header " + "n" * 190, text)
        self.assertNotIn(SESSION[:5], text)
        self.assertNotIn("ghp_", text)

    def test_reading_a_file_is_declared(self):
        permissions = manifest("kafka-reader")["metadata"]["missionControl"]["permissions"]
        self.assertEqual(permissions["files"], "read")
        self.assertIn("CA certificate", permissions["reason"])


if __name__ == "__main__":
    unittest.main()
