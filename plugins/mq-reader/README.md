# mq-reader

Looks at the messages of queues and topics through a T24 OPS service on this machine. It only browses: nothing is taken off a queue, nothing is sent, and no consumer group is joined.

## Tools

- `list_sources`: queues and topics with their depth.
- `browse_queue`: the oldest messages on a queue.
- `get_queue_message`: one message on a queue.
- `read_topic`: the newest messages of a topic.
- `search_messages`: a text in all queues and topics.
- `list_saved_messages`, `get_saved_message`: messages that T24 OPS saved earlier.

## Settings

- **T24 OPS address** (required): such as `http://127.0.0.1:PORT`. Only this machine is accepted.
- **Environment** (required): the name of the one environment that the plugin may read, such as `dev`.
- **T24 OPS user** (required): use an account that may only read messages.
- **Time limit (seconds)**: 5 to 280. Default 60.

## Secrets

- **T24 OPS password** (required): You enter it on the plugin page. It is kept on this machine, apart from the plugin, and is not shown again. The plugin hides it, and its usual encodings, in everything it answers or logs. It is sent only to the address above.

## Permissions

A plugin is a program that runs with all rights of your user. The permissions below are what it does by itself; nothing enforces them.

- Network: `127.0.0.1` and `localhost`. The sign-in is the only POST; everything else is a GET from a fixed list
- Files: none
- Other programs: none

## Limits

- Browsing an unknown queue can make a broker create it. So each name is looked up in the list first, and an unknown one is refused.
- Passwords and tokens inside messages are hidden where their form is known. Other personal data is not hidden.
- One answer holds at most 40,000 characters. A longer one says that it was cut; one message can be read on with `offset`. An answer above 16 MB is refused.
