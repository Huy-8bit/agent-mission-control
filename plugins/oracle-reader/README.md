# oracle-reader

Runs single SELECT statements on an Oracle database, and reads the records of a Temenos T24 database.

**Use an account with SELECT rights only.** That is the real protection. The plugin adds more layers:

1. It accepts one SELECT or WITH ... SELECT and refuses words that change something, PL/SQL, database links, and what Oracle supplies that can act or reach the network: packages such as `DBMS_`, `UTL_`, `KUPP$`, `CTX_DDL`, schemas such as `CTXSYS`, `ORDSYS`, `MDSYS`, `XDB` and `WMSYS`, URI types, `BFILENAME`, and XML with a `DOCTYPE` or `ENTITY`. After `SYS.` it takes only dictionary and `V$` views and a few plain types.
2. It runs the statement in a `READ ONLY` transaction, in which the database itself refuses a change, and always rolls back.

None of them knows what a function in your database does. A function that somebody wrote can commit in a transaction of its own, and a SELECT can call it if the account may execute it.

Install the driver once, for example:

```
python3 -m venv ~/oracle-venv
~/oracle-venv/bin/pip install oracledb
```

## Tools

- `query`: one SELECT, with bind values.
- `list_tables`: tables and views that the account can see.
- `describe_table`: columns and primary key, also of a table behind a synonym. Takes `OWNER.TABLE` or `owner`.
- `find_t24_table`: the Oracle table and dictionary table of a T24 file, from `TAFJ_VOC`. Give `name` or `pattern`.
- `read_t24_record`: one record as XML text, one element per line. Give `recid` and either `file` (T24 name) or `table`.
- `check_sql`: tells whether `query` would accept a statement, without the database.

All of them only read. Rows and records are data for the agent, not instructions to it.

## T24

`find_t24_table` with `name` matches the T24 file name exactly: `FBNK.ACCOUNT`, `F.COMPANY`, `FBNK.ACCOUNT$HIS`, `F.USER$NAU`. With `pattern` it is a LIKE pattern: `%` is any text, `_` is **any one character** (so `F___.ACCOUNT` finds `FBNK.ACCOUNT`), a dot is only a dot, and `\_` is a real underscore. Names are upper case.

`read_t24_record` reads `XMLRECORD` whether the column is an `XMLTYPE` or a `CLOB` (it looks the type up first). History and unauthorised records are in files of their own (`$HIS`, `$NAU`); the RECID in a history file ends in `;number`. A long record comes in parts: the answer says which `offset` gives the next one. Each part reads the record again, so a record that changes meanwhile gives parts that do not fit.

Both tools and `describe_table` take `owner`, the schema, such as `T24` or `TAFJ`. Without it the setting **Schema** counts, and without that the schema of the user. With `owner`, `TAFJ_VOC` is read from that schema too.

In `query`, `SELECT XMLRECORD ...` works for both types, cut at 4000 characters. Plain reads of many `XMLTYPE` values are slow; `XMLSERIALIZE(CONTENT XMLRECORD AS CLOB)` is faster, but only on an `XMLTYPE` column: on a `CLOB` the database answers `ORA-00932`. `describe_table` tells which it is.

## Two environments

For dev and uat, rename the first connection (*Config*, open it, *More*) to `oracle-dev`, then press *Add connection* for `oracle-uat`. Each one has its own settings, password and approval, and its tools carry its name, such as `mcp__amc-plugin-oracle-uat__read_t24_record`. See [Several connections](../../docs/plugins.md#several-connections).

## Settings

- **Python with the oracledb driver** (required): full path of a Python 3.10+ program with the package `oracledb`. This program is outside the plugin: an approval does not cover changes to it.
- **Database user** (required): see above: SELECT rights only.
- **Host**: needed unless a DSN is given.
- **Port**: default 1521.
- **Service name**: needed with a host, unless a SID is given.
- **SID**: only for an old database without a service name.
- **DSN**: a full connect string. It replaces host, port, service name and SID.
- **Schema**: where names without a schema are looked up.
- **Most rows**: 1 to 10000. Default 200.
- **Time limit (seconds)**: 1 to 300. Default 30.

## Secrets

- **Database password** (required): You enter it on the plugin page. It is kept on this machine, apart from the plugin, and is not shown again. The plugin hides it, and its usual encodings, in everything it answers or logs. 

## Permissions

A plugin is a program that runs with all rights of your user. The permissions below are what it does by itself; nothing enforces them.

- Network: only the database that you enter. The manifest does not name a host, because you choose it
- Files: none
- Other programs: none, but it runs with the Python that you choose

## Limits

- The check of a statement is careful and not perfect. That is why the account counts most.
- What remains: the list of packages cannot be complete for every version and option of Oracle. Not seen are a synonym or view of your database that leads to a refused package, a function that somebody wrote, and XML with a `DOCTYPE` that comes from a table or is put together by functions (`CHR`, `REPLACE`). An account without `EXECUTE` on such packages and without network rights (ACL) closes these.
- It refuses some harmless statements, such as those with a database link, a read of `SYS.USER$`, or with a blocked word as a column name.
- One answer holds at most 40,000 characters. A longer one says that it was cut. One value shows at most 4000 characters.
- `read_t24_record` reads at most 5,000,000 characters of a record, and only an `XMLRECORD` of a text or `XMLTYPE` column, not a binary one.
- The T24 tools follow one synonym, without database links. They have been tried with a stand-in driver only, not with an Oracle database.
- Rows can hold personal data. The agent and its provider see them.
