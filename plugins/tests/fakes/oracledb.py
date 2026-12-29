"""A stand-in for the Oracle driver. It writes what it is asked to FAKE_ORACLE_LOG and never opens a connection."""
import datetime
import json
import os
import re
import time


def _log(what, **more):
    with open(os.environ["FAKE_ORACLE_LOG"], "a", encoding="utf-8") as f:
        f.write(json.dumps({"what": what, **more}) + "\n")


class DatabaseError(Exception):
    pass


class Lob:
    def __init__(self, value):
        self.value = value

    def size(self):
        return len(self.value)

    def read(self, offset=1, amount=None):
        _log("lob", amount=amount)
        return self.value[offset - 1:offset - 1 + amount]


def _row(ident, *values):
    return f'<row id="{ident}">' + "".join(f"<c{i}>{v}</c{i}>" for i, v in enumerate(values, 1)) + "</row>"


# A made up T24: (owner, table) -> (data type of XMLRECORD or None, records). PASSWORD_HERE becomes the password.
TABLES = {
    ("APP", "FBNK_ACCOUNT"): ("XMLTYPE", {"100": '<row id="100"><c1>Synthetic &lt;one&gt;</c1><c2></c2><c3 m="2"/><c4>  </c4></row>'}),
    ("APP", "FBNK_ACCOUNT#HIS"): ("XMLTYPE", {"100;1": _row("100;1", "old")}),
    ("APP", "F_USER#NAU"): ("CLOB", {"U.ONE": _row("U.ONE", "waiting"), "EMPTY": None,
                                   "EB.DOCTYPE": _row("EB.DOCTYPE", "a type of document"), "doc(1)": _row("doc(1)", "one")}),
    ("APP", "F_LONG"): ("CLOB", {"BIG": _row("BIG", *(f"value-{i:05d}" for i in range(4000))),
                                 "LEAK": _row("LEAK", "x PASSWORD_HERE y")}),
    ("APP", "F_PLAIN"): (None, {}),
    # The password lies across the limit of a record, and across the end of the first part of an answer.
    ("APP", "F_CUT"): ("CLOB", {"END": "x" * 4_999_990 + "PASSWORD_HERE" + "y" * 50,
                                "PART": "x" * 39_900 + "PASSWORD_HERE" + "y" * 500}),
    # Values that hold what looks like the boundary of two tags.
    ("APP", "F_ODD"): ("CLOB", {"GT": '<row><c1>A></c1><c2></c2></row>', "ATTR": '<row a="x><y"><c1>v</c1></row>',
                                "QUOTED": '<row a="x>" b=\'>\'><c1/></row>', "MIXED": "<row>text<c1/><c2/></row>",
                                "SPACE": "<row> <c1/><c2/></row>", "BROKEN": "<row><c1></row></c1>"}),
    ("APP", "FAIL_TABLE"): ("XMLTYPE", {}),  # reading it fails with an error that names the password
    ("APP", "F_BINARY"): ("BLOB", {}),
    ("UAT", "FBNK_ACCOUNT"): ("CLOB", {"100": _row("100", "from uat")}),
    ("UAT", "F_BASE"): ("XMLTYPE", {"1": _row("1", "behind a synonym")}),
}
# TAFJ_VOC of each schema: RECID, ORCLFILENAME, ORCLDICTNAME
VOC = {
    "APP": [("FBNK.ACCOUNT", "FBNK_ACCOUNT", "D_ACCOUNT"), ("FBNK.ACCOUNT$HIS", "FBNK_ACCOUNT#HIS", "D_ACCOUNT"),
            ("F.USER$NAU", "F_USER#NAU", "D_USER"), ("F.A_B", "F_PLAIN", None), ("F.AXB", "F_BINARY", None),
            ("F.LINKED", "F_LINKED", None), ("F.NO.TABLE", None, "D_NONE"), ("F.GONE", "F_GONE", None),
            ("F.EVIL", 'X" WHERE 1=1; DROP TABLE t --', None), ("F.EVIL.DOT", "SYS.USER$", None)],
    "UAT": [("FBNK.ACCOUNT", "FBNK_ACCOUNT", "D_ACCOUNT")],
}
SYNONYMS = {("APP", "F_LINKED"): ("UAT", "F_BASE"), ("PUBLIC", "F_EVERYWHERE"): ("UAT", "F_BASE")}


def _like(pattern, text):
    """Oracle LIKE with ESCAPE '\\'."""
    parts = re.findall(r"\\.|.", pattern, re.DOTALL)
    regex = "".join(".*" if c == "%" else "." if c == "_" else re.escape(c[-1]) for c in parts)
    return re.fullmatch(regex, text, re.DOTALL) is not None


def _t24(sql, binds, schema):
    """(columns, rows) of a statement about the made up T24, or None for any other statement."""
    if "TAFJ_VOC" in sql:
        owner = re.search(r'FROM (?:"([^"]+)"\.)?TAFJ_VOC', sql).group(1) or schema
        if owner not in VOC:
            raise DatabaseError("ORA-00942: table or view does not exist")
        exact = "RECID = :name" in sql
        rows = [r for r in VOC[owner] if (r[0] == binds["name"] if exact else _like(binds["name"], r[0]))]
        if sql.startswith("SELECT ORCLFILENAME"):
            return ["ORCLFILENAME"], [(r[1],) for r in rows]
        return ["RECID", "ORCLFILENAME", "ORCLDICTNAME"], sorted(rows)
    if "all_synonyms" in sql:
        owners = [binds["owner"]] + (["PUBLIC"] if "OR owner = 'PUBLIC'" in sql else [])
        return ["TABLE_OWNER", "TABLE_NAME"], [SYNONYMS[o, binds["name"]] for o in owners if (o, binds["name"]) in SYNONYMS]
    if "all_tab_columns" in sql:
        key = (binds["owner"], binds["name"])
        if key not in TABLES:
            return None
        kind = TABLES[key][0]
        columns = [("RECID", "VARCHAR2")] + ([("XMLRECORD", kind)] if kind else [])
        if "data_length" in sql:
            return (["COLUMN_NAME", "DATA_TYPE", "DATA_LENGTH", "DATA_PRECISION", "DATA_SCALE", "NULLABLE"],
                    [(c, t, 255, None, None, "N") for c, t in columns])
        if "data_type" in sql:
            return ["COLUMN_NAME", "DATA_TYPE"], columns
        return ["COLUMN_NAME"], [(c,) for c, _ in columns]
    at = re.search(r'FROM (?:"?([A-Za-z]+)"?\.)?"?([A-Za-z][\w$#]*)', sql)
    key = at and ((at.group(1) or schema).upper(), at.group(2).upper())
    if key not in TABLES or "XMLRECORD" not in sql:
        return None
    kind, records = TABLES[key]
    if "XMLSERIALIZE" in sql and kind != "XMLTYPE":
        raise DatabaseError("ORA-00932: inconsistent datatypes: expected - got CLOB")
    password = os.environ.get("ORACLE_READER_PASSWORD", "")
    found = [records[binds["recid"]]] if binds and binds.get("recid") in records else []
    if not binds:
        found = list(records.values())
    # The driver gives a LOB for a CLOB and for a serialised record; a bare XMLType may come as text.
    wrap = Lob if kind == "CLOB" or "XMLSERIALIZE" in sql else str
    return ["XMLRECORD"], [(None if v is None else wrap(v.replace("PASSWORD_HERE", password)),) for v in found]


class Cursor:
    arraysize = 100
    description = None
    schema = None

    def __init__(self):
        self.rows = iter(())

    def execute(self, sql, binds=None):
        _log("execute", sql=sql, binds=binds)
        password = os.environ.get("ORACLE_READER_PASSWORD", "")
        if "LONGFAIL" in sql:
            raise DatabaseError("e" * 495 + password)
        if "FAIL_TABLE" in sql:
            raise DatabaseError(f"ORA-00942: table does not exist, user/{password}@db\nsecond line")
        if "SLOW_TABLE" in sql:
            time.sleep(1.2)
        columns, rows = ["N"], []
        if sql.startswith("ALTER SESSION SET CURRENT_SCHEMA = "):
            self.schema = sql.rsplit(" ", 1)[1].upper()
        made_up = _t24(sql, binds, self.schema or "READER")
        if made_up:
            columns, rows = made_up
        elif "BIG_TABLE" in sql:
            rows = ((i,) for i in range(10**9))
        elif "WIDE_TABLE" in sql:
            rows = (("x" * 3000,) for _ in range(10**9))
        elif "KINDS_TABLE" in sql:
            columns = ["T", "B", "D", "L", "E", "P"]
            rows = [("a|b\nc", b"\x01\xff", datetime.datetime(2026, 1, 2, 3, 4), Lob("z" * 9000), None, "x" * 3990 + password)]
        elif "BLOB_SIZES" in sql:
            columns = ["SMALL", "LARGE"]
            rows = [(Lob(b"\x11" * 2000), Lob(b"\x22" * 3000))]
        elif "CUT_CELLS" in sql:
            secret = password.encode()
            columns = ["CLOB", "TEXT", "RAW", "BLOB", "SHIFTED", "SHORT"]
            rows = [(Lob("x" * 3990 + password + "y" * 50), "x" * 3990 + password + "y" * 50,
                     b"\0" * 1995 + secret + b"\0" * 50, Lob(b"\0" * 1995 + secret + b"\0" * 5000),
                     # Hiding the first ones makes the text shorter, which moves what follows towards the start.
                     Lob(password * 200 + "x" * 1190 + password * 3), secret)]
        elif ' AS "' in sql:
            columns, rows = [sql.split('"')[1]], [(1,)]
        elif "all_tab_columns" in sql:
            columns = ["COLUMN_NAME", "DATA_TYPE", "DATA_LENGTH", "DATA_PRECISION", "DATA_SCALE", "NULLABLE"]
            rows = [("ID", "NUMBER", 22, 10, 0, "N")] if binds["name"] == "GOOD" else []
        elif "all_constraints" in sql:
            rows = [("ID",)]
        elif "all_objects" in sql:
            columns, rows = ["OWNER", "OBJECT_NAME", "OBJECT_TYPE"], [(binds["owner"], "GOOD", "TABLE")]
        elif "SELECT" in sql.upper():
            rows = [(1,)]
        self.description = [(c,) for c in columns]
        self.rows = iter(rows)

    def fetchone(self):
        return next(self.rows, None)


class Connection:
    autocommit = True
    call_timeout = 0

    def cursor(self):
        _log("cursor", autocommit=self.autocommit, call_timeout=self.call_timeout)
        return Cursor()

    def commit(self):
        _log("commit")

    def rollback(self):
        _log("rollback")

    def close(self):
        _log("close")


def makedsn(host, port, sid=None, service_name=None):
    return f"{host}:{port}/{service_name or sid}"


def connect(user, password, dsn, tcp_connect_timeout):
    _log("connect", user=user, dsn=dsn, password_ok=password == os.environ["ORACLE_READER_PASSWORD"])
    return Connection()
