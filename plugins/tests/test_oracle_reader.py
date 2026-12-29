"""oracle-reader with a fake driver: what the guard refuses, and what is sent for what it accepts."""
import json
import re
import sys
import unittest

from harness import FAKES, PLUGINS, PluginTest

PASSWORD = "pa'ss|w\u00f6rd-9\"x"
CONFIG = {"user": "reader", "password": PASSWORD, "host": "db.example", "service_name": "S1", "timeout_seconds": 5}

REFUSED = [
    # other statements
    "INSERT INTO t VALUES (1)", "update t set a = 1", "DELETE FROM t", "MERGE INTO t USING d ON (1=1) WHEN MATCHED THEN UPDATE SET a=1",
    "DROP TABLE t", "TRUNCATE TABLE t", "ALTER SESSION SET CURRENT_SCHEMA = X", "GRANT SELECT ON t TO x", "COMMIT", "SET ROLE ALL",
    "BEGIN NULL; END;", "DECLARE x NUMBER; BEGIN NULL; END;", "CALL p()", "EXPLAIN PLAN FOR SELECT 1 FROM dual", "LOCK TABLE t IN SHARE MODE",
    "+ SELECT 1 FROM dual", "dual SELECT 1", "",
    " \n\t ", "-- SELECT 1 FROM dual", "/* SELECT */", "'SELECT 1'", "\"SELECT\" 1",
    # more than one statement
    "SELECT 1 FROM dual; DELETE FROM t", "SELECT 1 FROM dual;;", "SELECT 1 FROM dual; -- end", "SELECT 1 FROM dual;\nSELECT 2 FROM dual",
    "SELECT 1 FROM dual\n/", "SELECT 1 FROM dual\n/ -- x", "SELECT 1 FROM dual /* a */ ; /* b */",
    # locks and SELECT INTO
    "SELECT * FROM t FOR UPDATE", "SELECT * FROM t for/**/update", "SELECT * FROM t FOR --x\nUPDATE NOWAIT", "SELECT a INTO b FROM t",
    # PL/SQL in WITH
    "WITH FUNCTION f RETURN NUMBER IS BEGIN DELETE FROM t; RETURN 1; END; SELECT f FROM dual",
    "WITH FUNCTION f RETURN NUMBER IS x NUMBER SELECT f FROM dual", "with/**/function f return number is SELECT 1 FROM dual",
    "WITH PROCEDURE p IS SELECT 1 FROM dual", "WITH x AS (SELECT 1 FROM dual) DELETE FROM t",
    # text hidden behind comments and literals that end earlier than they seem to
    "SELECT 1 FROM dual /* /* */ ; DELETE FROM t /* */", "SELECT 'a''b' FROM dual; DELETE FROM t", "SELECT '''' FROM dual; DROP TABLE t",
    "SELECT q'[a]' FROM dual; DELETE FROM t --]'", "SELECT q'[a'b]' FROM dual; DELETE FROM t", "SELECT nq'{a}' FROM dual; DELETE FROM t --}'",
    "SELECT Q'!a!' FROM dual; DELETE FROM t --!'", "SELECT q'aba' FROM dual; DELETE FROM t --a'", "SELECT '--' FROM dual; DELETE FROM t",
    "SELECT '/*' FROM dual; DELETE FROM t --*/", "SELECT \"--\" FROM dual; DELETE FROM t", "SELECT -- ' \n 1 FROM dual; DELETE FROM t --'",
    "SELECT /* ' */ 1 FROM dual; DELETE FROM t --'", "SELECT aq'[' FROM dual; DELETE FROM t --]'", "SELECT a$q'[' FROM dual; DELETE FROM t --]'",
    "SELECT a_nq'[' FROM dual; DELETE FROM t --]'", "SELECT 1q'[' FROM dual; DELETE FROM t --]'", "SELECT q' a ' FROM dual",
    # not closed
    "SELECT 'a FROM dual", "SELECT 1 /* x FROM dual", "SELECT \"a FROM dual", "SELECT q'[a' FROM dual", "SELECT q'", "SELECT q'[",
    # packages, links and calls with an effect
    "SELECT DBMS_LOCK.SLEEP(9) FROM dual", "SELECT sys.dbms_random.value FROM dual", "SELECT utl_http.request('http://x') FROM dual",
    "SELECT \"UTL_HTTP\".\"REQUEST\"('http://x') FROM dual", "SELECT SYS.\"DBMS_LOCK\".x FROM dual", "SELECT OWA_UTIL.x FROM dual",
    "SELECT htp.p('x') FROM dual", "SELECT HTTPURITYPE('http://x').getclob() FROM dual", "SELECT * FROM t@other", "SELECT * FROM t @ other",
    "SELECT * FROM t@\"OTHER\"", "SELECT s.NEXTVAL FROM dual", "SELECT s.\"NEXTVAL\" FROM dual", "SELECT apex_web_service.x FROM dual",
    # what Oracle itself supplies and what acts or reaches out
    "SELECT SYS.KUPP$PROC.x(1) FROM dual", "SELECT kupf$file.x FROM dual", "SELECT SYS . /**/ \"KUPP$PROC\".x FROM dual", "SELECT \"SYS\".\"KUPV$FT\".x FROM dual",
    "SELECT sys.lt.x FROM dual", "SELECT SYS.OBSCURE_PKG.run(1) FROM dual", "SELECT * FROM SYS.USER$", "SELECT \"SYS\" . any_function(1) FROM dual",
    "SELECT ctxsys.driload.validate_stmt('x') FROM dual", "SELECT ctx_ddl.x FROM dual", "SELECT CTXSYS.\"DRITHSX\".SN(1, 'x') FROM dual", "SELECT ordsys.ord_dicom.x(1) FROM dual",
    "SELECT ORDSYS.ORDIMAGE.init('http','x','y') FROM dual", "SELECT mdsys.sdo_util.x FROM dual", "SELECT sdo_ols.x FROM dual", "SELECT xdb.dbms_xdb.x FROM dual",
    "SELECT wmsys.lt.findricset('x') FROM dual", "SELECT owm_vt_pkg.x FROM dual", "SELECT apex_030200.x FROM dual", "SELECT \"XDB\".x(1) FROM dual",
    "SELECT dburitype('/x').getclob() FROM dual", "SELECT xdburitype('/x').getclob() FROM dual", "SELECT SYS.URIFACTORY.getUri('http://x') FROM dual", "SELECT sys.httpuritype('http://x') FROM dual",
    "SELECT bfilename('D', 'f') FROM dual",
    "SELECT EXTRACTVALUE(XMLTYPE('<!DOCTYPE r [<!ENTITY % x SYSTEM \"http://x\">%x;]><r/>'), '/r') FROM dual", "SELECT xmltype('<!DOC' || 'TYPE r SYSTEM \"http://x\"><r/>') FROM dual",
    "SELECT XMLPARSE(DOCUMENT q'[<!doctype r SYSTEM 'http://x'><r/>]') FROM dual", "SELECT \"XMLTYPE\"('<!ENTITY') FROM dual", "SELECT XMLQUERY('doc(\"/x\")' RETURNING CONTENT) FROM dual",
    "SELECT * FROM EXTERNAL ((a NUMBER) TYPE ORACLE_LOADER)",
    # characters that Oracle could read differently
    "SELECT 1 FROM dual\u037e DELETE FROM t", "SELECT 1 FROM dual\uff1b", "SELECT\u00a01 FROM dual", "SELECT 1\u200b FROM dual",
    "SELECT 1 -- x\rFROM dual", "SELECT 1 -- x\u2028FROM dual", "SELECT 1 FROM dual\x00DELETE", "SELECT \u2018a' FROM dual",
    "SELECT '\u2019' FROM dual", "\uff33ELECT 1 FROM dual", "SELECT D\u0415LETE FROM dual", "SELECT 'a\ud800' FROM dual", "SELECT 1 /*\x1a*/ FROM dual",
]

ACCEPTED = [
    "SELECT 1 FROM dual", "select 1 from dual;", "  ( SELECT 1 FROM dual )  ", "WITH x AS (SELECT 1 a FROM dual) SELECT a FROM x",
    "/* DELETE */ SELECT 1 FROM dual", "-- DROP\nSELECT 1 FROM dual", "SELECT /*+ FULL(t) */ * FROM t", "SELECT 'DELETE; DROP @x' FROM dual",
    "SELECT q'[it's; DELETE]' FROM dual", "SELECT nq'<a>' , N'b' FROM dual", "SELECT 'ti\u1ebfng Vi\u1ec7t' FROM dual", "SELECT \"UPDATE\" FROM t",
    "SELECT update_time, deleted, created_by, q FROM t", "SELECT a/b FROM t", "SELECT '/row/c1' FROM t", "SELECT * FROM t WHERE a = :id",
    "SELECT 1\r\nFROM dual", "SELECT '' FROM dual", "SELECT 'a''' || 'b' FROM dual", "SELECT 1 -- it's\nFROM dual",
    # ordinary reads of the dictionary and of XML
    "SELECT * FROM ALL_TABLES WHERE owner = 'XDB'", "SELECT * FROM all_objects WHERE object_name LIKE 'KUPP$%' OR owner = 'SYS'", "SELECT * FROM V$SESSION", "SELECT * FROM GV$INSTANCE",
    "SELECT * FROM sys.v_$session", "SELECT * FROM \"SYS\".\"V_$LOCK\"", "SELECT * FROM SYS.DBA_TAB_COLUMNS", "SELECT * FROM sys.all_source", "SELECT dummy FROM sys.dual",
    "SELECT * FROM TABLE(sys.odcivarchar2list('a', 'b'))", "SELECT SYS_CONTEXT('USERENV', 'DB_NAME'), SYSDATE FROM dual", "SELECT sys_id, f$x FROM app.t$1",
    "SELECT EXTRACTVALUE(XMLTYPE(t.xmlrecord), '/row/c1'), EXTRACT(YEAR FROM d) FROM t", "SELECT x.v FROM t, XMLTABLE('/row/c2' PASSING t.xmlrecord COLUMNS v VARCHAR2(9) PATH 'text()') x",
    "SELECT t.xmlrecord.getclobval() FROM t WHERE XMLEXISTS('/row[c1=\"ENTITY\"]' PASSING t.xmlrecord)", "SELECT '<!DOCTYPE' FROM dual", "SELECT entity, doctype FROM t",
    "SELECT XMLSERIALIZE(CONTENT x AS CLOB INDENT) FROM t",
]


class Guard(unittest.TestCase):
    def setUp(self):
        sys.path.insert(0, str(PLUGINS / "oracle-reader"))
        self.addCleanup(sys.path.remove, str(PLUGINS / "oracle-reader"))
        import sql_guard
        self.guard = sql_guard

    def test_refused(self):
        for sql in REFUSED:
            with self.subTest(sql), self.assertRaises(self.guard.Rejected):
                self.guard.validate(sql)

    def test_accepted(self):
        for sql in ACCEPTED:
            with self.subTest(sql):
                self.guard.validate(sql)

    def test_bind_values_of_xml(self):
        for value, sql in (("<!DOCTYPE r SYSTEM 'http://x'><r/>", "SELECT XMLTYPE(:x) FROM dual"), ("doc('/x')", "SELECT XMLQUERY(:x RETURNING CONTENT) FROM dual")):
            with self.subTest(value), self.assertRaises(self.guard.Rejected):
                self.guard.validate(sql, (1, None, value))
            self.guard.validate("SELECT * FROM t WHERE a = :x", (value,))
        self.guard.validate("SELECT XMLTYPE(:x) FROM dual", ("<r/>", 2))

    def test_every_word_of_the_list(self):
        for word in self.guard.DENY_WORDS | self.guard.DENY_NAMES | {p + "X" for p in self.guard.DENY_PREFIXES}:
            for form in (word, word.lower(), f"/**/{word}(", f"\n{word}\t"):
                with self.subTest(form), self.assertRaises(self.guard.Rejected):
                    self.guard.validate(f"SELECT 1 FROM dual {form} x")


class Started(PluginTest):
    def begin(self, **config):
        self.plugin = self.launch("oracle-reader", {**CONFIG, **config}, secrets=(PASSWORD,),
                                  env={"PYTHONPATH": str(FAKES), "FAKE_ORACLE_LOG": "driver.log"})
        self.driver_log = self.plugin.data / "driver.log"
        return self.plugin

    def log(self):
        return [json.loads(line) for line in self.driver_log.read_text().splitlines()] if self.driver_log.exists() else []

    def statements(self):
        return [e["sql"] for e in self.log() if e["what"] == "execute"]


class Oracle(Started):
    def test_refused_sql_never_reaches_the_driver(self):
        p = self.begin()
        for sql in REFUSED:
            if sql:
                with self.subTest(sql):
                    self.refused(p, "query", "REJECTED", sql=sql)
                    self.assertTrue(self.accepted(p, "check_sql", sql=sql).startswith("REJECTED"))
        self.assertEqual(self.log(), [])

    def test_a_bind_value_is_checked_too(self):
        p = self.begin()
        self.refused(p, "query", "REJECTED", sql="SELECT XMLTYPE(:x) FROM dual", binds={"x": "<!DOCTYPE r SYSTEM 'http://x'><r/>"})
        self.assertEqual(self.log(), [])

    def test_a_query_is_read_only_and_rolled_back(self):
        p = self.begin(schema="APP")
        self.assertIn("1 row(s)", self.accepted(p, "query", sql="SELECT 1 FROM dual WHERE :a = 1;", binds={"a": 1}))
        log = self.log()
        self.assertEqual([e["what"] for e in log], ["connect", "cursor", "execute", "execute", "execute", "rollback", "close"])
        self.assertEqual([e["sql"] for e in log if e["what"] == "execute"],
                         ["ALTER SESSION SET CURRENT_SCHEMA = APP", "SET TRANSACTION READ ONLY", "SELECT 1 FROM dual WHERE :a = 1"])
        self.assertTrue(log[0]["password_ok"])
        self.assertEqual((log[1]["autocommit"], log[1]["call_timeout"]), (False, 5000))

    def test_limits(self):
        p = self.begin(max_rows=7)
        self.assertIn("7 row(s) [TRUNCATED", self.accepted(p, "query", sql="SELECT * FROM BIG_TABLE"))
        self.assertIn("3 row(s) [TRUNCATED", self.accepted(p, "query", sql="SELECT * FROM BIG_TABLE", max_rows=3))
        self.assertIn("7 row(s) [TRUNCATED", self.accepted(p, "query", sql="SELECT * FROM BIG_TABLE", max_rows=9000))
        self.refused(p, "query", "between", sql="SELECT * FROM BIG_TABLE", max_rows=0)
        p = self.begin(max_rows=10000)
        text = self.accepted(p, "query", sql="SELECT * FROM WIDE_TABLE")
        self.assertIn("[TRUNCATED", text[:200])
        self.assertLess(len(text), 41_000)

    def test_values(self):
        text = self.accepted(self.begin(), "query", sql="SELECT * FROM KINDS_TABLE")
        self.assertIn("a\\|b\\nc | 01ff | 2026-01-02T03:04:00 | zzz", text)
        self.assertIn("the value has 9000", text)
        amounts = [e["amount"] for e in self.log() if e["what"] == "lob"]
        self.assertTrue(amounts and all(4000 <= a < 5000 for a in amounts), amounts)  # only the start is fetched
        # The password starts before the cut of a cell and ends after it: no part of it may be left.
        self.assertNotIn("pa'ss", text)

    def test_a_blob_cut_as_hex_is_marked(self):
        """2000 bytes are 4000 characters and fit; 3000 bytes are fewer than the limit, their 6000 characters are not."""
        text = self.accepted(self.begin(), "query", sql="SELECT * FROM BLOB_SIZES")
        self.assertIn("\n" + "11" * 2000 + " | " + "22" * 2000 + " [TRUNCATED: the value has 3000 characters or bytes]", text)
        self.assertEqual(text.count("[TRUNCATED"), 1)

    def test_time_limit(self):
        p = self.begin(timeout_seconds=1)
        self.assertIn("time limit of 1 s", self.accepted(p, "query", sql="SELECT * FROM SLOW_TABLE, BIG_TABLE"))

    def test_error_is_one_line_without_password_and_rolled_back(self):
        text = self.refused(self.begin(), "query", "ORA-00942", sql="SELECT * FROM FAIL_TABLE")
        self.assertNotIn("second line", text)
        self.assertIn("[hidden]", text)
        self.assertEqual([e["what"] for e in self.log()][-2:], ["rollback", "close"])

    def test_tables(self):
        p = self.begin()
        self.assertIn("READER | GOOD | TABLE", self.accepted(p, "list_tables", name_like="G%"))
        text = self.accepted(p, "describe_table", table="app.good")
        self.assertIn("APP.GOOD\nPrimary key: ID", text)
        self.refused(p, "describe_table", "does not exist", table="nothing")
        for bad in ("a b", "a;b", "a'--", "x.y.z", "a\n", ""):
            with self.subTest(bad):
                self.refused(p, "describe_table", "", table=bad)
        self.refused(p, "query", "bind value", sql="SELECT 1 FROM dual", binds={"a b": 1})
        self.refused(p, "query", "type", sql="SELECT 1 FROM dual", binds={"a": {"x": 1}})
        self.refused(self.begin(schema="A; DROP"), "query", "plain name", sql="SELECT 1 FROM dual")

    def test_missing_driver_is_explained(self):
        p = self.launch("oracle-reader", CONFIG, secrets=(PASSWORD,), env={"PYTHONPATH": str(FAKES / "no_driver")})
        text = self.refused(p, "query", "pip install oracledb", sql="SELECT 1 FROM dual")
        self.assertIn(sys.executable, text)


class T24(Started):
    def test_voc_exact_name_has_no_wildcards(self):
        p = self.begin(schema="app")
        text = self.accepted(p, "find_t24_table", name="F.A_B")
        self.assertIn("F.A_B | F_PLAIN | ", text)
        self.assertNotIn("F.AXB", text)
        self.assertIn("has no file named F.A%", self.accepted(p, "find_t24_table", name="F.A%"))
        self.assertEqual(self.log()[-1]["what"], "close")
        execute = [e for e in self.log() if e["what"] == "execute"][-1]
        self.assertEqual(execute["sql"], "SELECT RECID, ORCLFILENAME, ORCLDICTNAME FROM TAFJ_VOC WHERE RECID = :name")
        self.assertEqual(execute["binds"], {"name": "F.A%"})

    def test_voc_pattern(self):
        p = self.begin(schema="APP")
        text = self.accepted(p, "find_t24_table", pattern="F___.ACCOUNT%")
        self.assertIn("2 row(s)", text)
        self.assertIn("FBNK.ACCOUNT$HIS | FBNK_ACCOUNT#HIS | D_ACCOUNT", text)
        self.assertIn("2 row(s)", self.accepted(p, "find_t24_table", pattern="F.A_B"))  # here _ is a wildcard
        self.assertIn("1 row(s)", self.accepted(p, "find_t24_table", pattern="F.A\\_B"))
        self.assertIn("2 row(s) [TRUNCATED", self.accepted(self.begin(schema="APP", max_rows=2), "find_t24_table", pattern="%"))
        for args in ({}, {"name": "A", "pattern": "B"}):
            self.refused(p, "find_t24_table", "one of the two", **args)

    def test_voc_of_another_schema(self):
        p = self.begin()
        self.refused(p, "find_t24_table", "TAFJ_VOC does not exist", name="FBNK.ACCOUNT")
        self.assertIn("FBNK_ACCOUNT", self.accepted(p, "find_t24_table", name="FBNK.ACCOUNT", owner="uat"))
        self.assertIn('FROM "UAT".TAFJ_VOC', self.statements()[-1])

    def test_record_of_xmltype(self):
        p = self.begin(schema="APP")
        text = self.accepted(p, "read_t24_record", file="FBNK.ACCOUNT", recid="100")
        self.assertIn("APP.FBNK_ACCOUNT RECID 100 (T24 file FBNK.ACCOUNT, XMLRECORD is XMLTYPE, ", text)
        self.assertIn('<row id="100">\n  <c1>Synthetic &lt;one&gt;</c1>\n  <c2></c2>\n  <c3 m="2"/>\n  <c4>  </c4>\n</row>', text)
        self.assertEqual(self.statements()[:2], ["ALTER SESSION SET CURRENT_SCHEMA = APP", "SET TRANSACTION READ ONLY"])
        self.assertEqual(self.statements()[-1],
                         'SELECT XMLSERIALIZE(CONTENT "XMLRECORD" AS CLOB) FROM "APP"."FBNK_ACCOUNT" WHERE "RECID" = :recid')
        # One connection for the three reads, rolled back at its end.
        self.assertEqual([e["what"] for e in self.log() if e["what"] in ("connect", "rollback", "close")], ["connect", "rollback", "close"])
        self.assertIn("<c1>old</c1>", self.accepted(p, "read_t24_record", file="FBNK.ACCOUNT$HIS", recid="100;1"))

    def test_record_of_clob(self):
        p = self.begin(schema="APP")
        for args in ({"file": "F.USER$NAU"}, {"table": "f_user#nau"}, {"table": "app.F_USER#NAU"}, {"table": "F_USER#NAU", "owner": "APP"}):
            with self.subTest(args):
                text = self.accepted(p, "read_t24_record", recid="U.ONE", **args)
                self.assertIn("XMLRECORD is CLOB", text)
                self.assertIn("<c1>waiting</c1>", text)
                self.assertEqual(self.statements()[-1], 'SELECT "XMLRECORD" FROM "APP"."F_USER#NAU" WHERE "RECID" = :recid')
        self.assertIn("XMLRECORD is empty", self.accepted(p, "read_t24_record", table="F_USER#NAU", recid="EMPTY"))

    def test_record_of_another_schema_and_through_a_synonym(self):
        p = self.begin(schema="APP")
        self.assertIn("from uat", self.accepted(p, "read_t24_record", file="FBNK.ACCOUNT", owner="UAT", recid="100"))
        for args in ({"file": "F.LINKED"}, {"table": "F_LINKED"}, {"table": "APP.F_LINKED"}, {"table": "F_EVERYWHERE"}):
            with self.subTest(args):
                self.assertIn("UAT.F_BASE RECID 1 (", self.accepted(p, "read_t24_record", recid="1", **args))
        # A public synonym is not one of the schema that was named.
        self.refused(p, "read_t24_record", "does not exist", table="APP.F_EVERYWHERE", recid="1")
        text = self.accepted(p, "describe_table", table="F_LINKED")
        self.assertIn("UAT.F_BASE (through the synonym F_LINKED)", text)
        self.assertIn("XMLRECORD | XMLTYPE", text)
        self.assertIn("UAT.FBNK_ACCOUNT\n", self.accepted(p, "describe_table", table="FBNK_ACCOUNT", owner="uat"))
        self.refused(p, "describe_table", "two different", table="APP.FBNK_ACCOUNT", owner="UAT")

    def test_long_record_in_parts(self):
        p = self.begin(schema="APP")
        text = self.accepted(p, "read_t24_record", table="F_LONG", recid="BIG")
        parts = []
        while (at := re.search(r"\n\n\[TRUNCATED: characters \d+ to (\d+) of (\d+) are shown\. Call again with offset=\1 ", text)):
            parts.append(text[:at.start()])
            text = self.accepted(p, "read_t24_record", table="F_LONG", recid="BIG", offset=int(at.group(1)))
        whole = "".join([*parts, text])
        self.assertGreater(len(parts), 1)
        self.assertEqual(re.findall(r"value-(\d+)", whole), [f"{i:05d}" for i in range(4000)])
        self.assertTrue(whole.endswith("</row>"))
        self.refused(p, "read_t24_record", "past the end", table="F_LONG", recid="BIG", offset=10**7)

    def test_bare_xmlrecord_in_query(self):
        p = self.begin(schema="APP")
        self.assertIn("Synthetic", self.accepted(p, "query", sql="SELECT XMLRECORD FROM APP.FBNK_ACCOUNT"))
        self.assertIn("waiting", self.accepted(p, "query", sql="SELECT XMLRECORD FROM APP.F_USER#NAU"))
        text = self.accepted(p, "query", sql="SELECT XMLRECORD FROM APP.F_LONG")
        self.assertIn("[TRUNCATED: the value has", text)
        self.refused(p, "query", "ORA-00932", sql="SELECT XMLSERIALIZE(CONTENT XMLRECORD AS CLOB) FROM APP.F_USER#NAU")

    def test_what_is_missing_is_said(self):
        p = self.begin(schema="APP")
        self.refused(p, "read_t24_record", "no record with the RECID 999 in APP.FBNK_ACCOUNT", table="FBNK_ACCOUNT", recid="999")
        self.refused(p, "read_t24_record", "no column XMLRECORD", table="F_PLAIN", recid="1")
        self.refused(p, "read_t24_record", "type BLOB", table="F_BINARY", recid="1")
        self.refused(p, "read_t24_record", "APP.F_GONE does not exist", file="F.GONE", recid="1")
        self.refused(p, "read_t24_record", "has no file named F.UNKNOWN", file="F.UNKNOWN", recid="1")
        for args in ({}, {"file": "A", "table": "B"}):
            self.refused(p, "read_t24_record", "one of the two", recid="1", **args)

    def test_malicious_names(self):
        p = self.begin(schema="APP")
        for name in ("F.EVIL", "F.EVIL.DOT", "F.NO.TABLE"):
            with self.subTest(name):
                self.refused(p, "read_t24_record", "no plain table name", file=name, recid="1")
                self.assertIn("TAFJ_VOC", self.statements()[-1])
        before = len(self.log())
        for bad in ('a"b', "a b", "a;b", "a'--", "x.y.z", "t@l"):
            with self.subTest(bad):
                self.refused(p, "read_t24_record", "form", table=bad, recid="1")
                self.refused(p, "read_t24_record", "form", table="T", owner=bad, recid="1")
                self.refused(p, "find_t24_table", "form", name="A", owner=bad)
        self.refused(p, "read_t24_record", "form", table="T", owner="A.B", recid="1")
        self.assertEqual(len(self.log()), before)
        # A file name and a RECID are only ever bind values.
        evil = "x' OR '1'='1"
        self.refused(p, "read_t24_record", "has no file named", file=evil, recid="1")
        self.refused(p, "read_t24_record", "no record with the RECID", table="FBNK_ACCOUNT", recid=evil)
        self.assertNotIn(evil, " ".join(self.statements()))
        self.refused(p, "read_t24_record", "does not exist", table="SYS.USER$", recid="1")

    def test_only_read_only_statements_that_the_guard_accepts(self):
        p = self.begin(schema="APP")
        self.accepted(p, "find_t24_table", pattern="%")
        self.accepted(p, "read_t24_record", file="F.LINKED", recid="1")
        self.accepted(p, "describe_table", table="F_LINKED")
        sys.path.insert(0, str(PLUGINS / "oracle-reader"))
        self.addCleanup(sys.path.remove, str(PLUGINS / "oracle-reader"))
        import sql_guard
        whats = [e["what"] for e in self.log()]
        self.assertEqual(whats.count("connect"), 3)
        self.assertEqual((whats.count("rollback"), whats.count("close"), whats.count("commit")), (3, 3, 0))
        sent = self.statements()
        self.assertEqual(sent.count("SET TRANSACTION READ ONLY"), 3)
        for i, sql in enumerate(sent):
            if sql.startswith("ALTER SESSION"):
                self.assertEqual(sent[i + 1], "SET TRANSACTION READ ONLY")
            elif sql != "SET TRANSACTION READ ONLY":
                sql_guard.validate(sql)

    def test_password_does_not_leak_from_a_record_or_an_error(self):
        p = self.begin(schema="APP")
        self.assertIn("x [hidden] y", self.accepted(p, "read_t24_record", table="F_LONG", recid="LEAK"))
        self.assertIn("[hidden]", self.refused(p, "read_t24_record", "ORA-00942", table="FAIL_TABLE", recid="1"))
        self.assertEqual([e["what"] for e in self.log()][-2:], ["rollback", "close"])

    def assert_no_part(self, text):
        for part in ("pa'", "pa&#", "706127", "d-9"):
            self.assertNotIn(part, text)

    def test_no_part_of_the_password_where_a_value_is_cut(self):
        p = self.begin(schema="APP")
        text = self.accepted(p, "query", sql="SELECT * FROM CUT_CELLS")
        self.assert_no_part(text)
        self.assertIn("[hidden]", text)

    def test_no_part_of_the_password_in_a_column_name_or_an_error(self):
        p = self.begin(schema="APP")
        self.assert_no_part(self.refused(p, "query", "Database error", sql="SELECT * FROM LONGFAIL"))

    def test_no_part_of_the_password_where_a_record_is_cut(self):
        p = self.begin(schema="APP")
        text = self.accepted(p, "read_t24_record", table="F_CUT", recid="END", offset=4_990_000)
        self.assertIn("xxxx[hidden]", text)
        self.assert_no_part(text)
        first = self.accepted(p, "read_t24_record", table="F_CUT", recid="PART")
        at = int(re.search(r"offset=(\d+) ", first).group(1))
        second = self.accepted(p, "read_t24_record", table="F_CUT", recid="PART", offset=at)
        for offset in range(39_990, 40_030, 3):
            self.assert_no_part(self.accepted(p, "read_t24_record", table="F_CUT", recid="PART", offset=offset)[:60])
        self.assert_no_part(first + second)

    def test_a_column_named_like_the_password(self):
        secret = "col|secret\\1"  # characters that the table of an answer escapes
        p = self.launch("oracle-reader", {**CONFIG, "password": secret},
                        env={"PYTHONPATH": str(FAKES), "FAKE_ORACLE_LOG": "driver.log"}, secrets=(secret,))
        text = self.accepted(p, "query", sql=f'SELECT 1 AS "{secret}" FROM dual')
        self.assertIn("[hidden]", text)
        self.assertNotIn("secret", text)

    def test_indentation_never_changes_a_value(self):
        p = self.begin(schema="APP")
        for recid, shown in (("GT", "<row>\n  <c1>A></c1>\n  <c2></c2>\n</row>"),
                             ("ATTR", '<row a="x><y"><c1>v</c1></row>'),
                             ("QUOTED", '<row a="x>" b=\'>\'>\n  <c1/>\n</row>'),
                             ("MIXED", "<row>text<c1/><c2/></row>"), ("SPACE", "<row> <c1/><c2/></row>"),
                             ("BROKEN", "<row><c1></row></c1>")):
            with self.subTest(recid):
                text = self.accepted(p, "read_t24_record", table="F_ODD", recid=recid)
                self.assertEqual(text.split("\n\n", 1)[1], shown)

    def test_a_recid_is_not_read_as_xml(self):
        p = self.begin(schema="APP")
        for recid in ("EB.DOCTYPE", "doc(1)"):
            with self.subTest(recid):
                self.assertIn(f'<row id="{recid}">', self.accepted(p, "read_t24_record", table="F_USER#NAU", recid=recid))
        # For a statement of the caller the rule stays.
        self.refused(p, "query", "REJECTED", sql="SELECT XMLRECORD FROM F_USER#NAU WHERE RECID = :id", binds={"id": "doc(1)"})


if __name__ == "__main__":
    unittest.main()
