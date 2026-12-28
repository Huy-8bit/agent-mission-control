"""The static check of a statement before it goes to the database. In doubt it refuses.

It reads the text the way Oracle does (comments, literals, quoted names) and then looks at the words that are left.
This is one layer of several, see README.md: it cannot know what a function that somebody created in the database does.
"""
from __future__ import annotations

import re
import unicodedata

DENY_WORDS = {
    # data and structure
    "INSERT", "UPDATE", "DELETE", "MERGE", "UPSERT", "CREATE", "ALTER", "DROP",
    "TRUNCATE", "RENAME", "GRANT", "REVOKE", "FLASHBACK", "PURGE",
    # transactions and locks (FOR UPDATE is refused by UPDATE)
    "COMMIT", "ROLLBACK", "SAVEPOINT", "LOCK",
    # PL/SQL: blocks, calls, WITH FUNCTION, SELECT INTO
    "BEGIN", "DECLARE", "EXEC", "EXECUTE", "CALL", "FUNCTION", "PROCEDURE", "INTO",
    # an inline external table can write log files and start a program
    "EXTERNAL", "PREPROCESSOR",
}
# Refused as a quoted name too: "UTL_HTTP"."REQUEST"(...) is the same call. NEXTVAL moves a sequence, for good.
DENY_NAMES = {
    "HTP", "HTF", "OWA", "NEXTVAL",
    # addresses that are fetched by a method, and files of the server
    "HTTPURITYPE", "DBURITYPE", "XDBURITYPE", "URITYPE", "FTPURITYPE", "URIFACTORY", "SYS_DBURIGEN", "BFILENAME", "XMLTRANSFORM",
    # schemas that Oracle supplies: their packages act, write files or reach the network
    "CTXSYS", "ORDSYS", "ORDPLUGINS", "ORDDATA", "SI_INFORMTN_SCHEMA", "MDSYS", "XDB", "WMSYS", "OLAPSYS", "DVSYS", "DVF", "LBACSYS", "EXFSYS",
    "DMSYS", "OJVMSYS", "GSMADMIN_INTERNAL", "GSMCATUSER", "SYSMAN", "DBSNMP", "OUTLN", "FLOWS_FILES", "ORDS_METADATA", "AUDSYS",
    "REMOTE_SCHEDULER_AGENT", "APPQOSSYS", "ORACLE_OCM", "DBSFWUSER", "GGSYS",
    # packages, types and functions of these schemas that have a public name
    "CTX_ADM", "CTX_ANL", "CTX_CLS", "CTX_DDL", "CTX_DOC", "CTX_ENTITY", "CTX_OUTPUT", "CTX_QUERY", "CTX_REPORT", "CTX_THES", "CTX_ULEXER", "CTX_TREE",
    "ORDAUDIO", "ORDDOC", "ORDIMAGE", "ORDVIDEO", "ORDSOURCE", "ORDDICOM", "ORD_AUDIO", "ORD_DICOM", "ORD_DOC", "ORD_IMAGE", "ORD_VIDEO",
    "SDO_ADMIN", "SDO_CSW_PROCESS", "SDO_GCDR", "SDO_GEOR", "SDO_GEOR_ADMIN", "SDO_GEOR_UTL", "SDO_NET", "SDO_NET_MEM", "SDO_OLS", "SDO_WFS_LOCK",
    "SDO_WFS_PROCESS", "SDO_WS_ROUTE", "SDO_UTIL", "SDO_CS", "SDO_TOPO", "SDO_TOPO_MAP", "SDO_RDF", "SEM_APIS", "SEM_MATCH",
    "OLAP_TABLE", "CUBE_TABLE", "WPG_DOCLOAD", "WPIUTL", "USER_LOCK", "DEBUG_EXTPROC", "OUTLN_PKG", "OUTLN_EDIT_PKG", "INITJVMAUX", "SQLJUTL",
}
DENY_PREFIXES = ("DBMS_", "UTL_", "OWA_", "OWM_", "APEX_", "WWV_", "PRVT_", "PRVTEMX_")
# KUPP$PROC, KUPF$FILE and so on: the inside of Data Pump, which writes files and starts processes.
_INNER_PACKAGE = re.compile(r"KUP[A-Z0-9_]*\$")
# After SYS. only what is known to be read: the dictionary, V$ views and the plain types.
_SYS_NAME = re.compile(r"(?<![A-Z0-9_$#])SYS\s*\.\s*([A-Z0-9_$#]*)")
_SYS_READ = re.compile(r"(?:(?:ALL|DBA|USER|CDB|ROLE|SESSION|TABLE|COLUMN|NLS|INDEX|RESOURCE|GLOBAL|PRODUCT|DATABASE|AUDIT)_[A-Z0-9_$#]*|G?V_?\$[A-Z0-9_$#]*"
                       r"|DUAL|DICT|DICTIONARY|DICT_COLUMNS|CAT|TAB|COLS|IND|OBJ|SYN|SEQ|XMLTYPE|ANYDATA|ODCI[A-Z0-9]*LIST|AWR_[A-Z0-9_$#]*)")
# XML that names a DOCTYPE can make the parser fetch an address or a file; the functions of XQuery and XSLT can open documents.
_XML = re.compile(r"XML|^EXTRACT|^EXISTSNODE$")
_XML_FETCH = re.compile(r"DOCTYPE|!\s*ENTITY|\b(?:doc|document|collection)\s*\(", re.IGNORECASE)
QUOTE_LIKE = "\u2018\u2019\u201a\u201b\u201c\u201d\u201e\u201f\u02b9\u02ba\u02bc\u02ee\u2032\u2033\u00b4\uff07\uff02"
MAX_SQL = 100_000

_WORD = re.compile(r"[A-Za-z_][A-Za-z0-9_$#]*")
_Q_PAIRS = {"[": "]", "{": "}", "(": ")", "<": ">"}


class Rejected(ValueError):
    pass


def _characters(sql: str) -> None:
    if len(sql) > MAX_SQL:
        raise Rejected(f"The SQL is longer than {MAX_SQL} characters")
    for c in sql:
        if c in "\t\n":
            continue
        # A lone carriage return, a zero-width sign and so on: Oracle may read them differently from this check.
        if unicodedata.category(c) in ("Cc", "Cf", "Cs", "Co", "Cn", "Zl", "Zp"):
            raise Rejected(f"The character U+{ord(c):04X} is not allowed")
        # The database may turn these into a real quote when it converts the character set.
        if c in QUOTE_LIKE:
            raise Rejected(f"The quote-like character U+{ord(c):04X} is not allowed; pass the text as a bind value")


def _skeleton(sql: str) -> tuple[str, list[str], list[str]]:
    """The text without comments, with literals and quoted names blanked; the quoted names; and the content of the literals."""
    out, names, literals, i, n = [], [], [], 0, len(sql)

    def until(mark: str, start: int, what: str) -> int:
        end = sql.find(mark, start)
        if end < 0:
            raise Rejected(f"Unterminated {what}")
        return end

    while i < n:
        c = sql[i]
        if sql.startswith("--", i):
            end = sql.find("\n", i)
            i = n if end < 0 else end
            out.append(" ")
        elif sql.startswith("/*", i):
            i = until("*/", i + 2, "/* comment") + 2
            out.append(" ")
        elif c == "'":
            start = i + 1
            i = until("'", i + 1, "string literal") + 1
            while sql[i:i + 1] == "'":  # two quotes are one quote inside the literal
                i = until("'", i + 1, "string literal") + 1
            literals.append(sql[start:i - 1])
            out.append("'?'")
        elif c == '"':
            end = until('"', i + 1, "quoted name")
            names.append(sql[i + 1:end])
            i = end + 1
            out.append('"?"')
        elif word := _WORD.match(sql, i):
            i = word.end()
            if word.group().upper() in ("Q", "NQ") and sql[i:i + 1] == "'":
                if out and (out[-1][-1].isalnum() or out[-1][-1] in "_$#"):
                    raise Rejected("A q'' literal needs a space before it")
                mark = sql[i + 1:i + 2]
                if not mark or mark.isspace() or not mark.isascii():
                    raise Rejected("Invalid delimiter of a q'' literal")
                start = i + 2
                i = until(_Q_PAIRS.get(mark, mark) + "'", start, "q'' literal") + 2
                literals.append(sql[start:i - 2])
                out.append("'?'")
            else:
                out.append(word.group())
        else:
            if not c.isascii():
                raise Rejected(f"The character U+{ord(c):04X} is only allowed in literals, quoted names and comments")
            out.append(c)
            i += 1
    return "".join(out), names, literals


def _with_names(skeleton: str, names: list[str]) -> str:
    """The skeleton with the quoted names put back as plain ones, so that "SYS"."X" reads as SYS.X."""
    left = iter(names)
    return re.sub(r'"\?"', lambda _: re.sub(r"[^A-Z0-9_$#]", "?", next(left).strip().upper()), skeleton.upper())


def validate(sql: str, values: tuple = ()) -> str:
    """Returns the statement without a last ';', or raises Rejected with the reason. values are its bind values."""
    text = sql.replace("\r\n", "\n")
    _characters(text)
    text = text.strip()
    if not text:
        raise Rejected("The SQL is empty")
    skeleton, names, literals = _skeleton(text)
    skeleton = skeleton.strip()
    if skeleton.endswith(";"):
        if not text.endswith(";"):
            raise Rejected("Put the last ';' at the very end (after any comment) or remove it")
        skeleton, text = skeleton[:-1].rstrip(), text[:-1].rstrip()
    if ";" in skeleton:
        raise Rejected("Only one statement is allowed (found ';' inside the SQL)")
    if skeleton.endswith("/"):
        raise Rejected("A '/' at the end (the SQL*Plus end mark) is not allowed")
    first = _WORD.match(skeleton.lstrip("( \t\n"))
    if not first or first.group().upper() not in ("SELECT", "WITH"):
        raise Rejected("Only SELECT or WITH ... SELECT statements are allowed")
    words = {w.upper() for w in _WORD.findall(skeleton)}
    if "SELECT" not in words:
        raise Rejected("The statement must contain SELECT")
    bad = sorted(words & DENY_WORDS)
    if bad:
        raise Rejected(f"Blocked keyword(s): {', '.join(bad)}")
    called = words | {n.strip().upper() for n in names}
    bad = sorted(w for w in called if w in DENY_NAMES or w.startswith(DENY_PREFIXES) or _INNER_PACKAGE.match(w))
    if bad:
        raise Rejected(f"Blocked schema(s), package(s) or function(s): {', '.join(bad)}")
    bad = sorted({n for n in _SYS_NAME.findall(_with_names(skeleton, names)) if not _SYS_READ.fullmatch(n)})
    if bad:
        raise Rejected(f"After SYS. only dictionary and V$ views are allowed, not: {', '.join(n or '?' for n in bad)}")
    if any(_XML.search(w) for w in called):
        # Joined, because '<!DOC' || 'TYPE' is one text for the database.
        given = "".join(literals) + "\n" + "\n".join(v for v in values if isinstance(v, str))
        if _XML_FETCH.search(given):
            raise Rejected("XML with a DOCTYPE or ENTITY, or a path with doc() or collection(), is not allowed: it can open files and addresses")
    if "@" in skeleton:
        raise Rejected("Database links (@) are not allowed")
    return text
