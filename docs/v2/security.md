# Security of V2

The base is in [../security.md](../security.md). V2 adds files, live messages and imported settings.

| Risk | Control |
| --- | --- |
| A file that pretends to be another type | The content decides. Text files are never served as a web page: always as a download, or as plain text in the page |
| Scripts in a preview | Only images and PDF open inline, with a policy that allows no scripts; `nosniff` |
| Path traversal | Files are stored under their hash. A name is cleaned and never part of a path on the server; the copy on the machine is named with its ID |
| Zip bombs | Archives are refused. Office files: limits for the number of parts, the unpacked size (100 MB) and the text (2 MB); nothing of them is written to disk |
| Too large uploads | Limit checked before and while reading |
| Another machine reads a file | The collector's token gets a file only for its own active run |
| Mixing workspaces | A file, a knowledge project and a scope from another workspace are refused by the server |
| Files as instructions | The text around a file says that it is data. The assistant can change nothing without an approval |
| A message reaches the wrong run | The way is agreed before sending (`mechanism`), the ID makes a retry harmless |
| Imported roles and workflows | Same checks as input by hand; nothing is overwritten without a notice |
| Files leave the machine | Only to the provider of the run, through its own client |

Not covered: files are not scanned for malware, and not encrypted by Mission Control. The redaction of secrets applies to recorded events, not to files and messages that a person sends on purpose.
