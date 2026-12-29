# kafka-reader

Reads Kafka through the REST API of Kafka UI (Kafbat), with no other service in between. It only reads: every request is a GET, no consumer group is joined, no offset is committed and nothing is sent.

## Tools

- `list_topics`: the topics of the cluster, filtered by a part of the name.
- `describe_topic`: each partition with its first offset, end offset (that of the next message) and message count.
- `consumer_groups`: the groups that read a topic, with state, members and lag. A lag that Kafka UI does not give is shown as unknown.
- `read_messages`: the newest messages of a topic with partition:offset, timestamp, key, headers and value.
- `search_messages`: a text in the messages of one topic, with the filter of Kafka UI.

## Settings

- **Kafka UI address** (required): such as `https://kafka-ui.example.com`, with its path if it is not at the root. Plain `http` is accepted only for this machine.
- **Cluster name** (required): the name of the cluster as Kafka UI shows it.
- **Allowed topics**: a pattern with `*` and `?`, such as `orders.*`. Other topics are neither listed nor read. Default `*`.
- **Time limit (seconds)**: 5 to 280. Default 60.
- **CA certificate file**: a PEM file with the authority that signed the certificate of Kafka UI, when this machine does not know it. Certificates are always checked; there is no way to switch that off.

## Secrets

- **Login cookie**: only if Kafka UI asks for a sign-in. Sign in with a browser, open the developer tools, and copy the value of the `Cookie` header of a request to `/api/`. It expires; enter a new one when the tools say so. It is kept on this machine, apart from the plugin. The plugin hides it, each of its cookie values of 8 characters or more, and their usual encodings (also percent-decoded and with escaped slashes), in everything it answers or logs. It is sent only to the address above. Cookies that Kafka UI sets are not kept or sent back, and their values are hidden in the same way.

## Install

1. This folder is in the plugin folder of the tool. Restart the tool, or press *Look again* on the page *Plugins & skills*.
2. On the page *Config* open the connection, fill in the settings and save. You may tick the tools that run without a question.
3. *Approve* on the machine, switch it on where you need it, and press *Test*.

See [docs/plugins.md](../../docs/plugins.md). Python 3.10 or newer is needed.

## Two environments

For two environments, such as dev and uat, make two connections:

1. On the page *Config* open the connection and fill in the settings of dev. Rename it under *More*, for example to `kafka-dev`.
2. Press *Add connection*, give it the name `kafka-uat`, and fill in the settings of uat.

Each one has its own settings, cookie and approval. The agent sees the tools as `mcp__amc-plugin-kafka-dev__list_topics` and so on.

## Permissions

A plugin is a program that runs with all rights of your user. The permissions below are what it does by itself; nothing enforces them.

- Network: the Kafka UI of the settings. Only GET, only the list of topics, one topic, its consumer groups and its messages under `/api/clusters/<cluster>/topics`. A redirect to another host is refused.
- Files: reads only the CA certificate file, when you choose one; writes none
- Other programs: none

Use a Kafka UI account, or a Kafka UI, that may only read, where you can.

## Limits

- A topic is looked up in the list before anything is asked about it. An unknown one is refused.
- Internal topics of Kafka are never listed or read. Topics outside **Allowed topics** are hidden; the list and the refusal of an unknown name say how many topics the pattern hides.
- Plain `http` is accepted only for this machine (`127.0.0.1`, `localhost`). Elsewhere the login cookie and the messages would cross the network unencrypted, so a Kafka UI that offers only `http` cannot be read.
- There is no switch to skip the certificate check. For a certificate of an internal authority, name its PEM file in **CA certificate file**.
- When Kafka UI reports an error, sends something that cannot be read, or ends without its closing event, the answer is marked `[INCOMPLETE: ...]`, or is an error if no message arrived. Fewer messages than asked for does not show that the topic holds no more.
- At most 10,000 topics, 1000 partitions, 500 groups and 200 messages in one call. A value is cut after `value_chars` characters (2000, at most 30,000), a key and a header after 500, and at most 30 headers are shown. Every cut is marked.
- One answer holds at most 40,000 characters; read on with `offset`, which asks Kafka UI again, so new messages can shift the text. An answer of Kafka UI above 16 MB is refused: ask for fewer messages.
- A search covers only what Kafka UI returned within the limit. No hit does not mean that the text is nowhere in the topic.
- Passwords and tokens inside messages are hidden where their form is known. Other personal data is not hidden.
- Not tried against a real Kafka UI. The form of the answers was taken from how one client of Kafbat Kafka UI reads them, and the tests use a fake service. In particular not checked: the sign-in cookie, which parts of a message the filter of Kafka UI searches, and whether the lag it reports for a topic covers only that topic.
