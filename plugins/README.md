# Plugins and skills

**This is the plugin folder.** Copy the folder of a plugin or a skill to here, then restart the tool or press *Look again* on the page *Plugins & skills*. How to write and approve one: [docs/plugins.md](../docs/plugins.md). Each one is off until you approve it on the machine.

The samples below come with Mission Control. Each folder has a README with its settings, permissions and limits. Enter your own addresses, accounts and secrets; none are in this folder.

| Plugin | What it does |
| --- | --- |
| `hello` | A minimal template: one setting, one optional secret, two tools |
| `jira-reader` | Reads Jira issues and Confluence pages. GET only. Two tools save attachments into the data folder of the plugin |
| `oracle-reader` | Single SELECT statements in an Oracle read-only transaction, and T24 records: finds the table of a T24 file in TAFJ_VOC and reads a record by its RECID as XML. Needs a Python with the `oracledb` driver, which you choose |
| `iris-reader` | Definition of enquiries and GET routes of a Temenos IRIS API |
| `mq-reader` | Browses queues and topics through a T24 OPS service on the same machine |
| `kafka-reader` | Topics, offsets, consumer groups with lag, and messages through the REST API of Kafka UI. GET only: it joins no group and commits no offset |
| `amazonmq-reader` | Browses Amazon MQ queues through the web pages of the T24 MQ UI. T24 OPS need not run. Opens only queues that are in the list |
| `tafj-logs` | COMO files and TAFJ logs through the TAFJEE console |

For two environments, such as dev and uat, add a connection for each on the page *Config*, as [docs/plugins.md](../docs/plugins.md#several-connections) describes. Settings, secrets, approval and switches are separate for each.

The samples need Python 3.10 or newer on the machine. `make test-plugins` runs them against fake services on ports 17400-17499. `oracle-reader`, `amazonmq-reader` and `kafka-reader` were also tried against real systems, with one reading call each.

`mcp_stdio.py` (and `safe_http.py`, `redact.py` where used) is copied into each plugin, because a plugin must work alone.

## From the T24 tools

The tools of the T24 project were read only; the originals are unchanged.

| Tool there | Here |
| --- | --- |
| Reading with `atlassian.py` | `jira-reader` |
| Reading COMO files and TAFJ logs (`como_read.py`) | `tafj-logs` |
| Reading queues and topics (`mq_read_queue.py`) | `mq-reader` |
| `iris.sh meta` and `call` | `iris-reader` |
| Reading the database (`rec.py`, `dump.py`, `tb_read.py`) | Replaced by `oracle-reader` with its own read-only connection. `find_t24_table` and `read_t24_record` return a record as XML with elements c1, c2, ..., without field names |
| Reading Kafka UI (`kafkaui.py`) | `kafka-reader` |
| Reading the T24 MQ UI (`mqui.py`) | `amazonmq-reader` |

Not converted:

- **Jira and Confluence writes** (comment, delete a comment, describe, transition, create a sub-task, publish pages) and **every tool that writes to T24** (OFS apply, enquiry write, teller, service control, resolving errors, activating a product). Their safety is the approval framework of their own project: request, review, backup, rollback. A plugin has none of that.
- **The `t24` reader** (`rec`, `dump`, `find` and the scripts that it runs): it needs Docker access to a running T24 OPS container and the code inside it, so it is not portable.
- **Enquiries and checks through OFS or inside that container** (`enq.py`, `enq_run.py`, `ofs_probe.py`, `ofs_validate_lines.py`, `cob_state.py`, `if_catalog.py`): the same reason; OFS also is the channel that writes. Some of the database checks can be done by hand with `oracle-reader`.
- **`iris.sh clear`**: it changes the server.
- **Helpers for files of that project** (`.rec` style and column tools, `git_as_me.sh`, the sign-in helper): not access to a system, or tied to one person.
