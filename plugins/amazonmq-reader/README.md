# amazonmq-reader

Looks at Amazon MQ (ActiveMQ) queues through the web pages of the T24 MQ UI. T24 OPS does not have to run. It only browses: nothing is taken off a queue, moved or deleted, nothing is sent, and a queue that the UI does not list is never opened.

## Tools

All are read only.

- `list_queues`: queues with depth, consumers, producers, enqueued and dequeued (1 and 60 minutes) and the time of these statistics. `name_contains` filters. A value that the page does not have is `unknown`, not 0.
- `browse_queue`: the oldest messages of one queue, oldest first. It says when the UI stopped browsing, so that newer messages are not visible.
- `read_message`: one message by its id: headers, JMS properties, body.
- `search_messages`: a text in one queue. It says when not the whole queue was searched.

## Settings

- **MQ UI address** (required): such as `https://mq-ui.example`. `https` only; plain `http` only to this machine.
- **MQ UI user** (required): the user of the sign-in form. Use an account that may only read.
- **Queue pattern**: optional, such as `demo.*` (`*` any text, `?` one character). Only queues whose whole name matches are listed and opened. Upper and lower case differ. Empty means all.
- **CA certificate (PEM)**: needed for a self-signed certificate or a private authority. Certificates are always checked.
- **Time limit (seconds)**: for one request, 5 to 280. Default 60.
- **Largest page (MB)**: 1 to 64. Default 16.

## Secrets

- **MQ UI password** (required): You enter it on the plugin page. It is kept on this machine, apart from the plugin, and is not shown again. It is sent only in the sign-in form to the address above. The plugin hides it, each cookie value of 8 characters or more that the UI sets (such as the session cookie), and their usual encodings, in everything it answers or logs.

## Install

1. This folder is in the plugin folder of the tool. Restart the tool, or press *Look again* on the page *Plugins & skills*.
2. Fill in the settings and the password, save, and tick the tools that may run without a question.
3. Approve it in the window on that machine, switch it on where you need it and press *Test*. *Test* does not sign in; ask an agent to use `list_queues` to check the address and the account.

Details: [docs/plugins.md](../../docs/plugins.md#install-and-approve).

### Two environments

One connection reads one MQ UI. For two, such as dev and uat: rename the first one (*Config*, open it, *More*), for example to `amazonmq-dev`, then press *Add connection* for `amazonmq-uat`. Each one has its own address, user, password, pattern and approval. The agent sees the tools as `mcp__amc-plugin-amazonmq-dev__list_queues` and so on.

## Difference to mq-reader

`mq-reader` asks a T24 OPS service on this machine and also reads topics and saved messages. This plugin talks to the MQ UI itself, only about Amazon MQ queues, and searches one queue at a time. Both can be installed.

## Permissions

A plugin is a program that runs with all rights of your user. The permissions below are what it does by itself; nothing enforces them.

- Network: the address in the settings. The sign-in (`POST /login`) is the only POST; everything else is a GET of `/queues`, `/queue` or `/message`. No redirect is followed; one that names another host is an error.
- Files: reads the CA certificate, when you choose one. Writes none.
- Other programs: none

## Limits

- Opening an unknown queue can make the broker create it. So before each `/queue` and `/message` request the list is read again and the exact name must be in it. A queue that is deleted in the moment between the two requests, or that the UI still lists although the broker no longer has it, can still be created again.
- A queue can be opened only when its name in the list is a link whose text is that name, and every character of it can be seen. A name with a control or invisible character, or with bytes that are not UTF-8, is listed but never opened.
- A banner of a page (such as a warning that the list may be incomplete) is shown with the answer as "Note on the page".
- The UI browses the oldest messages only, 400 at most. Newer ones can be neither listed nor searched.
- Passwords and tokens inside messages are hidden where their form is known. Other personal data is not hidden.
- One answer holds at most 40,000 characters. A longer one says that it was cut and can be read on with `offset`.
- Not tried against a real system. The tests use a fake that was written after the code of an existing reader of these pages, so the real pages may differ; in that case the plugin refuses rather than guesses.
