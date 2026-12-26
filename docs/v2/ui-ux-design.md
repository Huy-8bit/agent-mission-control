# Interface

- **Order**: what needs the person, what runs, what is finished; numbers and raw data come last and on demand.
- **Colours**: amber needs you, blue runs, red error, green done, grey for everything else. What is selected is neutral grey, links are blue. Always with an icon or a word. The values are tokens in `styles.css`, for light and dark.
- **Density**: comfortable or compact, one attribute on the page. **Language**: Vietnamese and English, complete in both (a test checks it).
- **Panels** can be resized and closed; sizes, drafts and the mode of the assistant are remembered in the browser.
- **States**: loading, empty with a next step, error with retry, disconnected (last known data stays, marked), read-only.
- **Honesty**: unknown is written as unknown, estimates are marked, progress needs a source. A control that would do nothing is not shown.
- **Live updates** change the data in place. They do not close, scroll or reset anything.
- **Keyboard**: `⌘K` palette, `/` search, `g` + key for pages, `n` new task, `i` assistant, `?` all shortcuts.

Linear, Datadog, Langfuse and n8n were looked at for how they solve similar tasks. Nothing of their design was copied.
