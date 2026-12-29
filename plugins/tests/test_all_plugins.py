"""What holds for every plugin: the manifest rules, the copies of the shared files and the protocol."""
import json
import re
import unittest

from harness import NAMES, PLUGINS, PluginTest, manifest, mcp_server


class Layout(unittest.TestCase):
    def test_every_folder_is_tested(self):
        self.assertEqual(NAMES, sorted(p.parent.parent.name for p in PLUGINS.glob("*/.claude-plugin/plugin.json")))

    def test_shared_files_are_the_same(self):
        for name in ("mcp_stdio.py", "safe_http.py", "redact.py"):
            copies = list(PLUGINS.glob(f"*/{name}"))
            self.assertGreater(len(copies), 1, name)
            self.assertEqual(len({c.read_bytes() for c in copies}), 1, f"the copies of {name} differ")

    def test_manifest_rules(self):
        for name in NAMES:
            with self.subTest(name):
                m, server = manifest(name), mcp_server(name)
                self.assertEqual(m["name"], name)
                self.assertRegex(name, r"^[a-z0-9][a-z0-9-]{0,39}$")
                self.assertRegex(m["version"], r"^\d+\.\d+\.\d+$")
                self.assertTrue(m["description"])
                self.assertLessEqual(set(m), {"name", "version", "description", "author", "license", "network", "userConfig", "metadata"})
                mc = m["metadata"]["missionControl"]
                self.assertEqual(mc["schema"], 1)
                self.assertIn(mc["permissions"]["files"], ("none", "read", "write"))
                self.assertIs(mc["permissions"]["commands"], False)
                self.assertTrue(mc["permissions"]["reason"])
                self.assertEqual(set(server), {"command", "args", "env"})
                config = m.get("userConfig", {})
                for key, field in config.items():
                    self.assertLessEqual({"type", "title", "description"}, set(field), key)
                    if re.search(r"secret|token|password", key):
                        self.assertTrue(field.get("sensitive"), key)
                sensitive = {k for k, v in config.items() if v.get("sensitive")}
                in_env = set(re.findall(r"\$\{user_config\.(\w+)\}", json.dumps(server["env"])))
                elsewhere = set(re.findall(r"\$\{user_config\.(\w+)\}", json.dumps([server["command"], server["args"]])))
                self.assertEqual(in_env | elsewhere, set(config))
                self.assertFalse(elsewhere & sensitive)
                if server["command"] != "python3":
                    field = re.fullmatch(r"\$\{user_config\.(\w+)\}", server["command"]).group(1)
                    self.assertEqual(config[field]["type"], "file")
                for entry in (PLUGINS / name).iterdir():
                    self.assertTrue(entry.name in (".claude-plugin", ".mcp.json", "README.md") or entry.suffix == ".py", entry)

    def test_readme_names_everything(self):
        for name in NAMES:
            with self.subTest(name):
                text, m = (PLUGINS / name / "README.md").read_text(encoding="utf-8"), manifest(name)
                for tool in m["metadata"]["missionControl"]["tools"]:
                    self.assertIn(f"`{tool['name']}`", text)
                for field in m.get("userConfig", {}).values():
                    self.assertIn(f"**{field['title']}**" + (" (required)" if field.get("required") else ""), text)
                for part in ("## Settings", "## Secrets", "## Permissions", "## Limits"):
                    self.assertIn(part, text)
        self.assertIn("Use an account with SELECT rights only", (PLUGINS / "oracle-reader" / "README.md").read_text(encoding="utf-8"))

    def test_no_company_names(self):
        for path in PLUGINS.rglob("*"):
            if path.is_file() and "__pycache__" not in path.parts and path != PLUGINS / "tests" / "test_all_plugins.py":
                self.assertNotRegex(path.read_text(encoding="utf-8"), r"(?i)galaxy|finx|vikki|\bWTI-|/Users/|VN0010001", str(path))


class Protocol(PluginTest):
    def test_tools_are_those_of_the_manifest(self):
        for name in NAMES:
            with self.subTest(name):
                plugin = self.launch(name)
                tools = plugin.ask("tools/list")["result"]["tools"]
                declared = manifest(name)["metadata"]["missionControl"]["tools"]
                self.assertEqual([(t["name"], t["annotations"]["readOnlyHint"]) for t in tools],
                                 [(t["name"], t["read_only"]) for t in declared])
                for t in tools:
                    self.assertIs(t["inputSchema"]["additionalProperties"], False)
                    self.assertLessEqual(set(t["inputSchema"]["required"]), set(t["inputSchema"]["properties"]))
                    self.refused(plugin, t["name"], "", surprise=1)

    def test_without_settings_every_plugin_starts_and_says_what_is_missing(self):
        first = {"jira-reader": ("whoami", {}), "oracle-reader": ("query", {"sql": "SELECT 1 FROM dual"}),
                 "mq-reader": ("list_sources", {}), "iris-reader": ("get_enquiry_meta", {"enquiry": "A"}),
                 "tafj-logs": ("list_como", {}), "amazonmq-reader": ("list_queues", {}), "kafka-reader": ("list_topics", {})}
        for name, (tool, args) in first.items():
            with self.subTest(name):
                self.refused(self.launch(name), tool, "not set", **args)

    def test_messages_that_are_not_right(self):
        plugin = self.launch("hello")
        for raw, code in ((b"{nonsense\n", -32700), (b"[]\n", -32600), (b'"x"\n', -32600), (b"\xff\xfe\n", -32700),
                          (b"[" * 100_000 + b"\n", -32700), (b'{"id":1,"method":"ping"}\n', -32600),
                          (b'{"jsonrpc":"2.0","id":null,"method":"ping"}\n', -32600),
                          (b'{"jsonrpc":"2.0","id":[],"method":"tools/call"}\n', -32600),
                          (b'{"jsonrpc":"2.0","id":1,"method":"ping","params":[]}\n', -32602),
                          (b'{"jsonrpc":"2.0","id":1,"method":"resources/list"}\n', -32601),
                          (b'{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"no"}}\n', -32602),
                          (b'{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":["x"]}}\n', -32602),
                          (b"x" * (5 * 1024 * 1024) + b"\n", -32600)):
            with self.subTest(raw[:60]):
                plugin.send(raw)
                self.assertEqual(plugin.receive()["error"]["code"], code)
        self.assertEqual(plugin.ask("ping")["result"], {})

    def test_version_is_agreed(self):
        plugin = self.launch("hello")
        for asked, given in (("2024-11-05", "2024-11-05"), ("1999-01-01", "2025-06-18")):
            self.assertEqual(plugin.ask("initialize", {"protocolVersion": asked})["result"]["protocolVersion"], given)


class Hello(PluginTest):
    def test_answers(self):
        plugin = self.launch("hello", {"greeting": "Xin chào", "sample_secret": "hidden-value-1"}, secrets=("hidden-value-1",))
        self.assertEqual(self.accepted(plugin, "say_hello", name="Lan"), "Xin chào, Lan!")
        self.assertEqual(self.accepted(plugin, "secret_status"), "The sample secret is set.")
        # Even when the agent itself says the secret, it does not come back.
        self.assertEqual(self.accepted(plugin, "say_hello", name="hidden-value-1"), "Xin chào, [hidden]!")
        self.refused(plugin, "say_hello", "required")
        self.refused(plugin, "say_hello", "type string", name=5)
        self.refused(plugin, "say_hello", "too short", name="")

    def test_place_holder_that_nobody_filled_in(self):
        plugin = self.launch("hello", {"greeting": "${user_config.greeting}", "sample_secret": "${user_config.sample_secret}"})
        self.assertEqual(self.accepted(plugin, "say_hello", name="A"), "Hello, A!")
        self.assertEqual(self.accepted(plugin, "secret_status"), "The sample secret is not set.")

    def test_short_secret_is_refused(self):
        self.refused(self.launch("hello", {"sample_secret": "abc"}), "secret_status", "shorter than 4")


if __name__ == "__main__":
    unittest.main()
