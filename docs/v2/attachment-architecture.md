# Attachments

## Rules

- Files live on the disk of the server (`AMC_DATA_DIR`, a volume in Compose), under the SHA-256 of their content. PostgreSQL holds only the description. The same content is stored once.
- Uploading a file is not delivering it. The file has a state (`PROCESSING`, `AVAILABLE`, `FAILED`), and each run has its own state for each file (`PENDING`, `DELIVERED`, `FAILED`, `UNSUPPORTED`) with the way it was given.
- `DELIVERED` is set only when the collector has written the message with the file to the running provider. Whether the agent took that message is the state of the message.
- A file goes only to the provider of the run it belongs to.

## Kinds

The content decides, not the name.

| Kind | Files | How an agent gets it |
| --- | --- | --- |
| image | PNG, JPEG, GIF, WebP and others | As a picture, if the provider takes that; otherwise as a file |
| pdf | PDF | As a document, otherwise as a file |
| text | Source code, Markdown, CSV, JSON, SVG and other UTF-8 text | As a file. The assistant has no file access and gets the text |
| office | DOCX, XLSX, PPTX | The text is extracted on upload; pictures and layout are lost, and the interface says so |

Refused with a reason: other archives, old Office formats, binary files, empty files, files above `AMC_MAX_UPLOAD_MB` (default 25).

## Way of a file

1. The browser sends the file (`POST /attachments`, raw body). The hash is computed while it is written to a temporary file.
2. The person sends a message or creates a task with the file IDs. The file is linked to it; a delivery `PENDING` is recorded with the run.
3. The collector of that machine fetches the file with its own token, checks the hash and keeps a private copy (mode 0600, removed after a time without use).
4. The adapter puts it into the input: picture, document, text or path.
5. The collector reports the result per file.

## Life

- A file belongs to one workspace. A file from the Inbox workspace moves to the workspace of its first use; other files cannot be used in another workspace. Conversations with the assistant are not bound to one.
- A file without use is removed after `attachment_days` (setting, default 30, 0 = never). A file in use stays until a person deletes it.
