"""iris-reader against a fake IRIS on this machine."""
import json
import shutil
import ssl
import tempfile
import unittest
from pathlib import Path

from harness import Fake, PluginTest, certificate

BASE = "/irf/api/v1.0.0"


class Iris(PluginTest):
    def begin(self, routes=None, **config):
        def answer(request):
            found = (routes or {}).get(request["path"].removeprefix(BASE), (404, {}, {"error": "no such route"}))
            found = found(request) if callable(found) else found
            return found if isinstance(found, tuple) else (200, {}, found)
        self.fake = fake = Fake(self, answer)
        self.addCleanup(lambda: self.only_reads(fake))
        return self.launch("iris-reader", {"base_url": f"http://127.0.0.1:{fake.port}{BASE}", "timeout_seconds": 30, **config})

    def only_reads(self, fake):
        for r in fake.seen:
            self.assertEqual((r["method"], r["body"]), ("GET", b""))
            self.assertTrue(r["path"].startswith(BASE + "/"), r["path"])
            if "meta" in r["path"].lower() or "cache" in r["path"].lower():
                self.assertRegex(r["path"], rf"^{BASE}/meta/queries/[A-Za-z0-9._-]+$")
            self.assertIsNone(r["headers"].get("Authorization"))

    def test_meta(self):
        meta = {"header": {"audit": {"versionNumber": "12"}}, "body": {"columns": [
            {"fieldName": "ID", "label": "customerId", "dataType": "string"}, {"fieldName": "HIDDEN"}]}}
        p = self.begin({"/meta/queries/ENQ.CUST-1": meta, "/meta/queries/ODD": {"body": 5}, "/meta/queries/BARE": {"body": {"columns": []}}},
                       company_id="BNK01")
        text = self.accepted(p, "get_enquiry_meta", enquiry="ENQ.CUST-1")
        self.assertIn("version 12", text)
        self.assertIn("0 | ID | customerId | string", text)
        self.assertNotIn("HIDDEN", text)
        self.assertEqual(self.fake.seen[0]["headers"].get("companyId"), "BNK01")
        self.assertIn("version unknown", self.accepted(p, "get_enquiry_meta", enquiry="BARE"))
        self.refused(p, "get_enquiry_meta", "form of an enquiry", enquiry="ODD")
        count = len(self.fake.seen)
        for bad in ("../../cache", "A/clear", "A?x=1", "", "A\n", ".hidden", "A%2fclear"):
            self.refused(p, "get_enquiry_meta", "", enquiry=bad)
        self.assertEqual(len(self.fake.seen), count)

    def test_route(self):
        rows = {"header": {"total": 90}, "body": [{"id": i} for i in range(90)]}
        p = self.begin({"/party/customers": rows, "/party/customers/1": {"body": {"name": "Đỗ"}}})
        text = self.accepted(p, "call_route", path="/party/customers/", query={"page_size": "90", "q": "a&b=c"})
        self.assertIn("20 of 90 row(s) of this answer [TRUNCATED]", text)
        self.assertEqual(json.loads(text.split("\n\n", 1)[1])["body"][-1], {"id": 19})
        self.assertEqual(self.fake.seen[0]["query"], {"page_size": "90", "q": "a&b=c"})
        self.assertIn("Đỗ", self.accepted(p, "call_route", path="party/customers/1"))
        self.refused(p, "call_route", "", path="party/customers", query={"a": 5})
        self.refused(p, "call_route", "HTTP 404", path="party/none")

    def test_routes_that_are_never_sent(self):
        p = self.begin()
        for bad in ("meta", "meta/queries", "META/queries/A", "meta/cache/clear", "party/../meta/cache", "party/%2e%2e/meta", "x/%6deta",
                    "x%2f..%2fmeta", "x/Cache/clear", "x;cache", "x/%2563ache", "party//customers", "http://evil.example/x", "x?y=1", "x#y",
                    "x\r\nX: y", "./meta/x"):
            with self.subTest(bad):
                self.refused(p, "call_route", "Refused", path=bad)
        self.assertEqual(self.fake.seen, [])

    def test_allowed_routes(self):
        p = self.begin({"/party/customers/1": {}, "/holdings": {}}, allowed_routes=" party/customers/ , holdings,")
        for good in ("party/customers/1", "holdings"):
            self.accepted(p, "call_route", path=good)
        for bad in ("party", "party/customersX", "holdings2", "order/x", "party/customers/../../order"):
            with self.subTest(bad):
                self.refused(p, "call_route", "", path=bad)
        self.assertEqual(len(self.fake.seen), 2)

    def test_redirects(self):
        other = Fake(self, lambda _r: (200, {}, {}))
        for target in (f"http://127.0.0.1:{other.port}{BASE}/x", f"http://localhost:{other.port}/x", "https://evil.example/x",
                       f"{BASE}/meta/cache/clear", "/other/app", "file:///etc/passwd"):
            with self.subTest(target):
                p = self.begin({"/a": (302, {"Location": target}, b"")}, company_id="BNK01")
                self.refused(p, "call_route", "Refused", path="a")
                self.assertEqual(len(self.fake.seen), 1)
        self.assertEqual(other.seen, [])
        p = self.begin({"/a": (302, {"Location": f"{BASE}/b"}, b""), "/b": {"ok": 1}})
        self.assertIn('"ok": 1', self.accepted(p, "call_route", path="a"))

    def test_answers_are_bounded(self):
        p = self.begin({"/a": {"body": [{"t": "x" * 1000}] * 200}, "/b": (500, {}, b"y" * 50_000), "/c": b"z" * (17 * 1024 * 1024),
                        "/d": b"<html>login</html>"})
        text = self.accepted(p, "call_route", path="a", max_rows=200)
        self.assertLess(len(text), 41_000)
        self.assertIn("[TRUNCATED: characters 0 to 40000", text)
        self.assertLess(len(self.refused(p, "call_route", "HTTP 500", path="b")), 1500)
        self.refused(p, "call_route", "larger than the limit", path="c")
        self.refused(p, "call_route", "not JSON", path="d")
        self.refused(p, "call_route", "between", path="a", max_rows=501)

    def test_settings(self):
        for config, words in (({"base_url": "http://iris.example/api"}, "https://"), ({"base_url": "ftp://127.0.0.1/x"}, "https://"),
                              ({"base_url": "https://u:canary-pw@iris.example/api"}, "must not hold"), ({"company_id": "A\nB"}, "letters and digits"),
                              ({"ca_file": __file__}, "cannot be read as PEM"), ({"timeout_seconds": 301}, "between")):
            with self.subTest(config):
                self.assertNotIn("canary-pw", self.refused(self.begin(**config), "call_route", words, path="a"))
                self.assertEqual(self.fake.seen, [])

    def test_certificate(self):
        folder = Path(tempfile.mkdtemp(prefix="amc-plugin-tls-"))
        self.addCleanup(shutil.rmtree, folder)
        authority, both = certificate(folder, ["127.0.0.1"])
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(both)
        fake = Fake(self, lambda _r: (200, {}, {"ok": 1}), context)
        config = {"base_url": f"https://127.0.0.1:{fake.port}"}
        self.refused(self.launch("iris-reader", config), "call_route", "CERTIFICATE_VERIFY_FAILED", path="a")
        self.assertEqual(fake.seen, [])
        self.accepted(self.launch("iris-reader", {**config, "ca_file": str(authority)}), "call_route", path="a")


if __name__ == "__main__":
    unittest.main()
