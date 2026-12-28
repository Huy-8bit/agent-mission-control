"""oracle-reader with a fake driver: what the guard refuses, and what is sent for what it accepts."""
import json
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


class Oracle(PluginTest):
    def begin(self, **config):
        self.plugin = self.launch("oracle-reader", {**CONFIG, **config}, secrets=(PASSWORD,),
                                  env={"PYTHONPATH": str(FAKES), "FAKE_ORACLE_LOG": "driver.log"})
        self.driver_log = self.plugin.data / "driver.log"
        return self.plugin

    def log(self):
        return [json.loads(line) for line in self.driver_log.read_text().splitlines()] if self.driver_log.exists() else []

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
        self.assertIn([4000], [[e["amount"]] for e in self.log() if e["what"] == "lob"])
        # The password starts before the cut of a cell and ends after it: no part of it may be left.
        self.assertNotIn("pa'ss", text)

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


if __name__ == "__main__":
    unittest.main()
