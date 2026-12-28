# oracle-reader

Runs single SELECT statements on an Oracle database.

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
- `describe_table`: columns and primary key.
- `check_sql`: tells whether `query` would accept a statement, without the database.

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
- Rows can hold personal data. The agent and its provider see them.
