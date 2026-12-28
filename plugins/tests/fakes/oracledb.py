"""A stand-in for the Oracle driver. It writes what it is asked to FAKE_ORACLE_LOG and never opens a connection."""
import datetime
import json
import os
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


class Cursor:
    arraysize = 100
    description = None

    def __init__(self):
        self.rows = iter(())

    def execute(self, sql, binds=None):
        _log("execute", sql=sql, binds=binds)
        password = os.environ.get("ORACLE_READER_PASSWORD", "")
        if "FAIL_TABLE" in sql:
            raise DatabaseError(f"ORA-00942: table does not exist, user/{password}@db\nsecond line")
        if "SLOW_TABLE" in sql:
            time.sleep(1.2)
        columns, rows = ["N"], []
        if "BIG_TABLE" in sql:
            rows = ((i,) for i in range(10**9))
        elif "WIDE_TABLE" in sql:
            rows = (("x" * 3000,) for _ in range(10**9))
        elif "KINDS_TABLE" in sql:
            columns = ["T", "B", "D", "L", "E", "P"]
            rows = [("a|b\nc", b"\x01\xff", datetime.datetime(2026, 1, 2, 3, 4), Lob("z" * 9000), None, "x" * 3990 + password)]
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
