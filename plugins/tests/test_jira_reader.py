"""jira-reader against a fake Atlassian behind real TLS. The host names are mapped to this machine by the test."""
import base64
import json
import shutil
import ssl
import tempfile
import unittest
from pathlib import Path

from harness import Fake, PluginTest, certificate

TOKEN = "canary/token+value=77"
EMAIL = "reader@example.com"
LOGIN = "Basic " + base64.b64encode(f"{EMAIL}:{TOKEN}".encode()).decode()
SITE, GATEWAY, MEDIA, EVIL = "example.atlassian.net", "api.atlassian.com", "api.media.atlassian.com", "evil.example"


def doc(text):
    return {"type": "doc", "content": [{"type": "paragraph", "content": [{"type": "text", "text": text}]}]}


class Jira(PluginTest):
    @classmethod
    def setUpClass(cls):
        cls.folder = Path(tempfile.mkdtemp(prefix="amc-plugin-tls-"))
        cls.addClassCleanup(shutil.rmtree, cls.folder)
        cls.authority, both = certificate(cls.folder, [SITE, GATEWAY, MEDIA, EVIL])
        cls.context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        cls.context.load_cert_chain(both)

    def begin(self, routes, scoped=False, **config):
        """routes: {(host, path): answer or function of the request}"""
        def answer(request):
            if request["path"] == "/_edge/tenant_info":
                return 200, {}, {"cloudId": "11111111-2222"}
            if request["path"].endswith("/rest/api/3/myself"):
                ok = request["headers"].get("Authorization") == LOGIN and (not scoped or request["host"] == GATEWAY)
                return (200, {}, {"displayName": "Reader"}) if ok else (401, {}, {"message": f"bad token {TOKEN}"})
            found = routes.get((request["host"], request["path"]), (404, {}, {"errorMessages": ["Issue does not exist"]}))
            found = found(request) if callable(found) else found
            return found if isinstance(found, tuple) else (200, {}, found)
        self.fake = Fake(self, answer, self.context)
        hosts = ",".join(f"{h}:443={self.fake.port}" for h in (SITE, GATEWAY, MEDIA, EVIL))
        self.plugin = self.launch("jira-reader", {"site_url": f"https://{SITE}/", "email": EMAIL, "api_token": TOKEN, **config},
                                  secrets=(TOKEN, f"{EMAIL}:{TOKEN}"), env={"FAKE_HOSTS": hosts, "SSL_CERT_FILE": str(self.authority)})
        self.addCleanup(self.only_reads)
        return self.plugin

    def only_reads(self):
        for r in self.fake.seen:
            self.assertEqual((r["method"], r["body"]), ("GET", b""))
            if r["host"] not in (SITE, GATEWAY) or r["path"] == "/_edge/tenant_info":
                self.assertIsNone(r["headers"].get("Authorization"), r)
                self.assertIsNone(r["headers"].get("Cookie"), r)

    def test_issue(self):
        base = "/rest/api/3/issue/ABC-1"
        fields = {"summary": "A bug", "status": {"name": "Open"}, "description": doc("Say hello"), "customfield_1": "x",
                  "customfield_2": "0", "assignee": None, "issuelinks": [{"type": {"inward": "blocks"}, "inwardIssue": {"key": "ABC-2"}}],
                  "attachment": [{"id": "7", "filename": "a.txt", "size": 3}], "subtasks": [{"key": "ABC-3", "fields": {"summary": "s"}}]}
        p = self.begin({(SITE, base): {"fields": fields, "names": {"customfield_1": "Team"}}, (SITE, base + "/remotelink"): [],
                        (SITE, base + "/comment"): {"total": 1, "comments": [{"author": {"displayName": "Lan"}, "body": doc("Xin chào")}]}})
        for name in ("abc-1", f"https://{SITE}/browse/ABC-1?x=1", f"https://{SITE}/browse/abc-1", f"https://{SITE}/browse/Abc-1/#x"):
            text = self.accepted(p, "get_issue", issue=name)
        for part in ("# ABC-1: A bug", "Status: Open", "Say hello", "- Team: x", "blocks ABC-2", "- 7 | a.txt", "Xin chào"):
            self.assertIn(part, text)
        self.assertNotIn("customfield_2", text)
        self.assertNotIn("Comments", self.accepted(p, "get_issue", issue="ABC-1", include_comments=False))
        for bad in ("../../x", "ABC-1/transitions", "ABC", "https://other.example/browse/ABC-1", "ABC-1?x"[:-2] + "%2f.."):
            with self.subTest(bad):
                self.refused(p, "get_issue", "", issue=bad)
        for bad in ("https://[/browse/ABC-1", f"https://{SITE}/BROWSE/abc-1", f"https://{SITE}/browse/abc-1/transitions"):
            with self.subTest(bad):
                self.refused(p, "get_issue", "not an issue key", issue=bad)

    def test_long_page_is_read_in_parts(self):
        text = "".join(f"{i:06d} " for i in range(15_000))
        p = self.begin({(SITE, "/wiki/api/v2/pages/5"): {"title": "T", "body": {"atlas_doc_format": {"value": json.dumps(doc(text))}}}})
        first = self.accepted(p, "get_page", page="5")
        self.assertIn("offset=40000", first)
        whole = first.split("\n\n[TRUNCATED")[0]
        for offset in (40_000, 80_000):
            whole += self.accepted(p, "get_page", page=f"https://{SITE}/wiki/spaces/A/pages/5/T", offset=offset).split("\n\n[TRUNCATED")[0]
        self.assertTrue(whole.endswith("014999 "), whole[-50:])
        self.refused(p, "get_page", "past the end", page="5", offset=10**7)

    def test_search(self):
        def issues(r):
            self.assertEqual(r["query"]["jql"], "project = ABC")
            return {"issues": [{"key": f"ABC-{i}", "fields": {"summary": "two\nlines"}} for i in range(int(r["query"]["maxResults"]))],
                    "nextPageToken": "n"}
        p = self.begin({(SITE, "/rest/api/3/search/jql"): issues,
                        (SITE, "/wiki/rest/api/search"): lambda r: {"results": [{"title": r["query"]["cql"]}], "totalSize": 1},
                        (SITE, "/wiki/api/v2/pages/5/children"): lambda r: {"results": [{"id": "6", "title": "Child"}], "_links": {
                            "next": "https://evil.example/x?cursor=c2"} if not r["query"].get("cursor") else {}}})
        text = self.accepted(p, "search_issues", jql="project = ABC", limit=150)
        self.assertEqual(text.count("two lines"), 150)
        self.assertIn("[TRUNCATED: there are more than 150", text)
        self.assertIn('text ~ "say \\"hi\\""', self.accepted(p, "search_pages", query='say "hi"'))
        self.assertEqual(self.accepted(p, "list_child_pages", page="5").count("6 | Child"), 2)

    def test_scoped_token_goes_to_the_gateway(self):
        for config in ({}, {"use_api_gateway": "true"}):
            p = self.begin({(GATEWAY, "/ex/confluence/11111111-2222/wiki/api/v2/pages/5"): {"title": "Gate"}}, scoped=True, **config)
            self.assertIn("api.atlassian.com", self.accepted(p, "whoami"))
            self.assertIn("# Gate", self.accepted(p, "get_page", page="5"))
        self.assertFalse([r for r in self.fake.seen if r["host"] == SITE and r["headers"].get("Authorization")])

    def test_wrong_token(self):
        p = self.begin({}, api_token="another-token")
        self.refused(p, "whoami", "refused the email or the API token")

    def attachment(self, content, name="a.txt"):
        return {(SITE, "/rest/api/3/issue/ABC-1"): {"fields": {"attachment": [{"id": "7", "filename": name}]}},
                (SITE, "/rest/api/3/attachment/content/7"): content}

    def test_download_follows_to_the_media_host_without_token(self):
        routes = self.attachment((303, {"Location": f"https://{MEDIA}/file/1?token=t", "Set-Cookie": "a=b; Domain=atlassian.com"}, b""),
                                 name="../../.ssh/ch\u00eca\u202ekh\u00f3a.txt")
        routes[(MEDIA, "/file/1")] = b"saved text"
        p = self.begin(routes)
        text = self.accepted(p, "download_issue_attachment", issue="ABC-1", attachment_id="7")
        self.assertIn("saved text", text)
        files = [f for f in p.data.rglob("*") if f.is_file()]
        self.assertEqual([f.parent for f in files], [p.data / "data" / "downloads" / "ABC-1"])
        self.assertTrue(files[0].name.startswith("7-") and "/" not in files[0].name and "\u202e" not in files[0].name, files)
        self.assertEqual(files[0].stat().st_mode & 0o077, 0)
        self.assertEqual([r["path"] for r in self.fake.seen if r["host"] == MEDIA], ["/file/1"])
        self.refused(p, "download_issue_attachment", "no attachment", issue="ABC-1", attachment_id="8")

    def test_redirects_that_are_refused(self):
        for target in (f"https://{EVIL}/x", f"http://{SITE}/rest/api/3/myself", f"http://{MEDIA}/x", f"https://{MEDIA}:8443/x",
                       "/rest/api/3/user/search", "//evil.example/x", f"https://{SITE}@{EVIL}/x", "file:///etc/passwd",
                       "/rest/api/3/issue/../../../secure/x", f"https://{EVIL}\\@{MEDIA}/x"):
            with self.subTest(target):
                p = self.begin(self.attachment((302, {"Location": target}, b"")))
                self.refused(p, "download_issue_attachment", "Refused", issue="ABC-1", attachment_id="7")
                self.assertFalse([r for r in self.fake.seen if r["host"] == EVIL])
                self.assertFalse([f for f in p.data.rglob("*") if f.is_file()])

    def test_token_stays_off_after_a_foreign_host_sends_back(self):
        routes = self.attachment((302, {"Location": f"https://{MEDIA}/a"}, b""))
        routes[(MEDIA, "/a")] = (302, {"Location": f"https://{SITE}/rest/api/3/attachment/content/9"}, b"")
        routes[(SITE, "/rest/api/3/attachment/content/9")] = b"x"
        p = self.begin(routes)
        self.accepted(p, "download_issue_attachment", issue="ABC-1", attachment_id="7")
        self.assertIsNone(self.fake.seen[-1]["headers"].get("Authorization"))

    def test_download_limits(self):
        p = self.begin(self.attachment(b"x" * (1024 * 1024 + 1)), max_download_mb=1)
        self.refused(p, "download_issue_attachment", "larger than the limit", issue="ABC-1", attachment_id="7")
        self.assertFalse([f for f in p.data.rglob("*") if f.is_file()])
        p = self.begin(self.attachment((200, {"Content-Length": "100"}, b"short")))
        self.fake.server.RequestHandlerClass.protocol_version = "HTTP/1.0"
        self.refused(p, "download_issue_attachment", "", issue="ABC-1", attachment_id="7")
        self.assertFalse([f for f in p.data.rglob("*") if f.is_file()])

    def test_page_attachment(self):
        good = {"id": "att9", "title": "b.bin", "downloadLink": "/download/attachments/5/b%20c.bin?version=1"}
        bad = {"id": "att8", "title": "x", "downloadLink": "/download/attachments/5/../../../rest/api/content/5"}
        off = {"id": "att7", "title": "x", "downloadLink": "https://evil.example/x"}
        p = self.begin({(SITE, "/wiki/api/v2/pages/5/attachments"): {"results": [good, bad, off]},
                        (SITE, "/wiki/download/attachments/5/b%20c.bin"): b"\0\1"})
        self.assertIn("- att9 | b.bin", self.accepted(p, "list_page_attachments", page="5"))
        self.assertIn("not a text file", self.accepted(p, "download_page_attachment", page="5", attachment_id="att9"))
        for ident in ("att8", "att7"):
            self.refused(p, "download_page_attachment", "does not accept", page="5", attachment_id=ident)

    def test_errors_do_not_show_the_token(self):
        for body in ({"errorMessages": [f"token {TOKEN} for {LOGIN}"]}, {"errors": {"a": TOKEN}}, [1], b"<html>"):
            p = self.begin({(SITE, "/rest/api/3/issue/ABC-1"): (400, {}, body)})
            self.refused(p, "get_issue", "HTTP 400", issue="ABC-1")
        # A service that repeats what it got cannot make the plugin say it either.
        p = self.begin({(SITE, "/wiki/api/v2/pages/5"): lambda r: {"title": r["headers"]["Authorization"]}})
        self.assertIn("[hidden]", self.accepted(p, "get_page", page="5"))

    def test_site_address(self):
        for bad in ("http://example.atlassian.net", "https://evil.example", "https://example.atlassian.net.evil.example",
                    "https://u:p@example.atlassian.net", "https://example.atlassian.net/x", "https://evil.example#.atlassian.net", "ftp://x"):
            with self.subTest(bad):
                self.refused(self.begin({}, site_url=bad), "whoami", "Site URL")
                self.assertEqual(self.fake.seen, [])

    def test_unknown_certificate_is_refused(self):
        p = self.begin({})
        q = self.launch("jira-reader", p.config, env={"FAKE_HOSTS": f"{SITE}:443={self.fake.port}"}, secrets=(TOKEN,))
        self.refused(q, "whoami", "CERTIFICATE_VERIFY_FAILED")
        self.assertEqual(self.fake.seen, [])


if __name__ == "__main__":
    unittest.main()
