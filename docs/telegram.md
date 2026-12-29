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
| `/may` (also `/computers`, `/machines`) | The computers: what runs on them, and sleep, restart or shut down, each after a confirmation. Who may do it: the people in `TELEGRAM_USER_IDS`; if that list is empty, the owner of the private chat, or in a group its creator |
| `/plugins` (also `/plugin`) | The [plugins](plugins.md): see them, and switch approved ones on or off |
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
- **Đổi quyền** (Permissions) on a task shows the mode now, the modes of its provider, and whether a change counts now or from the next run. A running agent that can take the change is told at once. Any mode but the most careful one needs a second yes (**Đồng ý dùng**, Yes, use it). A change that is sent but not confirmed yet is shown as such, and **Xem kết quả đổi quyền** (Check the change) asks for the outcome. Requests for permission that wait are not answered by a change; the agent asks again if it needs to.

## New task

1. Send `/giao` with the request, or press **Task mới** and write it.
2. Choose the project. Only projects with a folder are offered. The last one is used again.
3. Choose the AI tool, if more than one can work in the folder of the project. A tool that cannot work now is named with its reason and has no button.
4. Look at the draft, which says the tool, the model that the run will get and why (chosen by the project, or for the main agent), the permissions and who does the work. **Đổi công cụ AI** (AI tool) and **Đổi model** (Model) change them. **Đổi người làm** (Who works) goes from automatic (a main agent with workers, unless the request is one short question) to a main agent with workers to one agent. Then press **Tạo và chạy** (Create and run) or **Chỉ tạo** (Only create). Nothing exists before that.

- The permission mode is always the most careful one of the provider, whatever the default of the workspace is. Each other mode, such as the automatic one, needs a second yes. It holds for this task only and is dropped when the project changes.
- Models and permission modes are those of the chosen tool. **Tự động** (Automatic) as a model leaves it to the rules of every run: the model of the project, else a strong one for a main agent, else the default of the tool.
- Another tool or project drops both choices, and the buttons shown before that, also a second yes, stop working. What is gone or cannot work at the time of **Tạo và chạy** is not replaced silently: nothing is created and the bot says why.
- A tool without approvals never asks during a run, so nothing comes to Telegram to approve. The bot says so, and also when the tool has no automatic mode.
- A request of the assistant to create a task shows the tool, model and permissions that it names.
- A request of the assistant to change a task, a workflow, a role or the settings shows what uses it, why a yes would be refused, and each value before and after. Long texts are cut from the place where they differ, and the message says how much is missing.
- There is one draft at a time. The buttons of an older one do nothing.

## Plugins

`/plugins` lists the plugins with their state, where they are on, and their machine. A plugin shows its description, tools, hosts and declared permissions, and the names of its secrets (never values). Switch it on or off everywhere, or under **Theo workspace** (By workspace) for one workspace; projects only in the web app. Every switch needs a second press. That yes works once, for 60 seconds, and only if the plugin and the setting are still as shown. Only an approved plugin can be switched on. Switching off everywhere leaves it on in a workspace or project with an *on* of its own: the question and the result name these places, and **Tắt ở tất cả các nơi** (Switch off in all places) switches them all off after a question and a second press of its own. Adding, settings, approval and removal are not possible here. A request of the assistant to switch a plugin shows the same information. Tested with a simulated bot only.

## Power actions

`/may` lists the machines with their state and the number of running tasks; with only one machine it opens that at once. A machine shows what runs there and the actions that work now: 😴 Ngủ (Sleep), 🔁 Khởi động lại (Restart), 📴 Tắt máy (Shut down). Choosing one shows the machine, the tasks and sessions that it interrupts or pauses, and what nobody can do from the chat afterwards. Then the yes button, 😴 Có, cho máy ngủ / 🔁 Có, khởi động lại / 📴 Có, tắt máy (Yes, put it to sleep / Yes, restart it / Yes, shut it down), or Không (No).

- The yes works once, and only for 60 seconds after the question was shown. A press that comes later, or a second press, does nothing; the message says so, and you start again from `/may`. If other tasks run by then, the question is shown again with the new list.
- The yes starts the countdown of 30 seconds. ✖️ Huỷ (Cancel) stops it until then. Once the machine is carrying it out, Cancel is too late.
- Same rules as in the web app (see [user guide](user-guide.md#sleep-restart-or-shut-down-a-machine)): nobody can wake the machine from the chat, and a shutdown can be stopped by an app with unsaved work.

A request made in the web app or by the assistant is announced in this chat, with the machine, the action and who asked. Its message has a Cancel button while it can still be cancelled, and it is updated with the outcome: waiting, counting down, the system accepted it, failed (with the reason), cancelled, expired or unknown. If the request was not made by a person of this chat, it says *Was it not you? Press Cancel now.*

A request of the assistant is shown with its Allow (Cho phép) button. That yes counts only for 60 seconds after the message was sent; an older Allow press is not counted and the question is shown again.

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
