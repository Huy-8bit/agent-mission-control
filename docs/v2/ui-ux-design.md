# Interface

- **Order**: what needs the person, what runs, what is finished; numbers and raw data come last and on demand.
- **Show, then say**: an icon, a shape or a tint tells things apart before the words are read. An icon never stands without a word or a label. Words are plain, not technical.
- **Actions**: one primary action in a view, filled in ink (black on light, white on dark). Everything else is outlined or quiet.
- **Colours**: hue is reserved for state: amber needs you, blue runs, red error, green done. Main actions and where you are use ink and neutral grey; links are blue. Roles differ by icon and word, not by colour. Grey for everything else. Always with an icon or a word. The values are tokens in `styles.css`, for light and dark; each state has a soft tint (`bg-run-soft`, `bg-ok-soft`, `bg-warn-soft`, `bg-err-soft`). Text reaches WCAG AA (4.5:1) on the backgrounds it is used on.
- **Shape**: cards are rounded (`rounded-xl`) with a light shadow (`shadow-card`); only what floats has `shadow-pop`. Controls are about 32 px high.
- **Shared parts** (`components/`): `RoleAvatar` and `roleLook` show who works (a tile with the icon and tint of the role); `ModelBadge` shows the model and one to three bars for its strength, only where the strength was said and never guessed from the name; `StatusPill` shows a state as icon and word on its tint; `Meter` shows a known share. Unknown is written as unknown.
- **Density**: comfortable or compact, one attribute on the page. **Language**: Vietnamese and English, complete in both (a test checks it).
- **Panels** can be resized and closed; sizes, drafts and the mode of the assistant are remembered in the browser.
- **Phones**: a bar at the bottom takes the place of the sidebar, with Today, Tasks, New task, AI team and a menu for the rest.
- **States**: loading, empty with a next step, error with retry, disconnected (last known data stays, marked), read-only.
- **Honesty**: unknown is written as unknown, estimates are marked, progress needs a source. A control that would do nothing is not shown.
- **Live updates** change the data in place. They do not close, scroll or reset anything.
- **Keyboard**: `⌘K` palette, `/` search, `g` + key for pages, `n` new task, `i` assistant, `?` all shortcuts.

Linear, Datadog, Langfuse and n8n were looked at for how they solve similar tasks. Nothing of their design was copied.
