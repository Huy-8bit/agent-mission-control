# Telegram and self-update

## Connect a bot

`amc telegram --chat=<chat ID>` asks for the token, checks it, writes it into `.env` and starts the server again.

| Variable | Meaning |
| --- | --- |
| `TELEGRAM_BOT_TOKEN` | Token from BotFather. A secret; `.env` is not in git. |
| `TELEGRAM_CHAT_ID` | The chat that the bot works in, until it is moved to a private chat. For a new bot this can be your own Telegram ID. |
| `TELEGRAM_USER_IDS` | Who may give orders, separated by commas. Default: the owner of the chat. |
| `TELEGRAM_LANGUAGE` | `vi` (default) or `en`. |

- The server only calls out (long polling). No port is opened.
- Channel: a post does not name its author, so orders are taken only while everybody who can post may give orders. The bot must be an administrator that can post.
- Group: with Group Privacy on, a bot sees only commands and replies to it.
- Readers of the chat see everything the bot writes. Reports carry the title and state of a task. Results, steps and commands of other agents are sent only after a button is pressed.
- State is the row `telegram` of the table `settings`. The token is never stored there or logged.

## Move to a private chat

1. Install the version that has this function with `/capnhat` or in Settings › System health, if it is not running yet.
2. Open the bot in Telegram and press **Start**, or write anything to it.
3. Press **Dùng chat riêng này** (Use this private chat). The token and `.env` stay as they are.

- The button is offered only to people in `TELEGRAM_USER_IDS`, or without that list to the owner of the configured chat. Anybody else is refused once and sees only their own Telegram ID.
- The bot works in one chat at a time. Orders, answers, reports, approvals and pictures move together, and requests that are still open are asked again. The old chat gets one notice and is then ignored.
- The bot does not need the channel any more. `/kenh` brings it back there; the private conversation does not go on in the channel.
- The move survives a restart. It ends when `TELEGRAM_CHAT_ID` changes or the person is no longer in `TELEGRAM_USER_IDS`.

## Commands

The menu button of Telegram lists them. `/menu` shows the same as buttons.

| Command | What it does |
| --- | --- |
| `/tasks` (also `/viec`) | Tasks in three tabs: open, not run yet, recent. A number opens a task. |
| `/inbox` | What needs you, by the rules of the inbox in the web app. A 🔐 number opens a request for permission. |
| `/usage` (also `/hanmuc`) | Limits of the plan: used, left and time to the reset, as the provider reports them. Tokens from the logs stand below, marked as an estimate. |
| `/giao [request]` | New task |
| `/anh [page]` | Picture of a page. The button **Ảnh trang** lets you choose one. |
| `/moi` | New conversation with the assistant |
| `/nangcap <request>`, `/capnhat` | Change Mission Control, install the new version |
| `/help` | How it works |

Other text goes to the assistant.

## Buttons

- A button changes its own message into the next screen, so the chat stays short. A message that is too old to change gets a new one.
- **Task**: progress, stop, continue, run, result, approve, write to the agent. A button is there only if the state of the task and the provider allow it.
- **Tiến độ** (Progress) shows the counts, the last five steps and the last words of the agent. The last message opened this way updates itself every five seconds while the task runs, for at most 30 minutes and until a restart of the server.
- **Results** and answers of the assistant that are long show their beginning. **Xem thêm** (Show more) opens all of it in pages.
- **Nhắn agent** (Write to it) takes the next message of the person who pressed it, within ten minutes, or a reply at any time. A reply to a message about a task also goes to its agent. For a task in stages it goes to the stage that ran last.
- **Permission**: the exact action is shown before the buttons for yes and no. If it is too long, the message says how much is missing.

## New task

1. Send `/giao` with the request, or press **Task mới** and write it.
2. Choose the project. Only projects with a folder are offered. The last one is used again.
3. Look at the draft, which says who does the work. **Đổi người làm** (Who works) goes from automatic (a main agent with workers, unless the request is one short question) to a main agent with workers to one agent. Then press **Tạo và chạy** (Create and run) or **Chỉ tạo** (Only create). Nothing exists before that.

- The permission mode is always the most careful one of the provider, whatever the default of the workspace is. Each other mode, such as the automatic one, needs a second yes. It holds for this task only and is dropped when the project changes.
- There is one draft at a time. The buttons of an older one do nothing.

## Pictures

| Way | Who says yes |
| --- | --- |
| `/anh`, or `/anh inbox`, `tasks`, `activity`, `agents`, `analytics`, or the button of a page | The person who writes or presses |
| Ask the assistant; it uses `send_page_picture` | The usual button for a change |
| An agent or a person at the machine: `amc send-image --caption="..." <file>` | A button in the chat. Until then the chat sees only the file name, the size and the title of the task |

- Pictures go only to the chat in use. A page shows real names of projects and tasks, and every reader of the chat sees it.
- The collector takes the picture of a page with Chrome, Chromium, Edge or Brave, in an empty profile. It opens only the listed pages of its own server. This needs `AMC_LOGIN=off` and does not work on Windows.
- `send-image` reads only PNG and JPEG files in the allowed folders of the collector or in a folder for temporary files, after following links. It refuses hidden files, names that look like a secret (`.env`, token, credential, password, key) and folders such as `.ssh`.
- The server checks the content too and makes the picture anew from its pixels, so a renamed text file is refused and hidden data is lost. Nobody checks what the picture shows.
- A picture goes as a photo. One that is over 10 MB or much longer than wide goes as a file, so it stays readable.
- At most five pictures wait for a yes, for an hour, in memory. A restart forgets them.

## Self-update

`/nangcap`, or Settings › System health, starts a normal task in the source folder. Installing its result needs a person, in Telegram or in the settings.

In Telegram:

1. **Start.** Send `/capnhat` at any time, press **Cập nhật tool** on a finished task that changed the source, or press **Xem và cập nhật** on the report about new code.
2. **Look.** The bot shows the commit, the number of files that are not committed, and the files that are newer than the version that runs. While a run is active it names the runs and offers no installation.
3. **Press Cập nhật ngay.** Only what was shown is installed. If the source has changed since then, the bot shows it again.
4. **Result.** The bot says that the new version runs, that nothing was replaced, that the old version came back, or that it does not know which version runs, with the error.

- The report about new code comes when nothing runs and the source was quiet for five minutes. It comes once for the same code, at most once an hour for the same installed version, and again after three days. It holds only numbers. Names of files are sent after a button is pressed or `/capnhat` is written.
- New code means files that are newer than the collector program that runs. Documents, tests and scripts do not count. Installing only the server or only the collector by hand can make this wrong. A deleted file is seen until the deletion is committed.
- The collector compares the source once more when it takes the order. A file that is changed by hand after that, while the version is being built, can still get in.
- Only people who may give orders can press the button. The audit log keeps their Telegram ID.
- The assistant has no function for it, and `amc self-update` refuses inside a task. With `AMC_LOGIN=off` the server trusts every program on this machine, so a program outside a task could still call the API. `AMC_LOGIN=on` asks every caller for a login or a token.
- If neither the new nor the old server runs, the bot is silent too. Type `amc` at the machine.

`amc self-update` does the work on the machine of the collector: back up the database to `backups/update-*.dump` (three are kept), build, start the new version on a copy of the data, replace the server, replace the collector. If the trial fails, nothing changes. If the new server does not start, the old image comes back. A migration that has run stays, so migrations must only add. The log is `updater/update.log` in the state directory.
