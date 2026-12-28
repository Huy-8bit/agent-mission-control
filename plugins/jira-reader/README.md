# jira-reader

Reads Jira issues and Confluence pages of an Atlassian Cloud site. It sends only GET requests from a fixed list, so it cannot create, change or delete anything.

## Tools

- `whoami`: checks the connection.
- `get_issue`: one issue with fields, description, links, attachments and comments.
- `search_issues`: JQL, one line for each issue.
- `list_issue_attachments`, `download_issue_attachment`: the attachments of an issue.
- `get_page`: one Confluence page.
- `search_pages`: plain text or CQL.
- `list_child_pages`: the pages below a page.
- `list_page_attachments`, `download_page_attachment`: the attachments of a page.

## Settings

- **Site URL** (required): such as `https://your-site.atlassian.net`. Jira Server and Data Center are not supported.
- **Account email** (required): the account that owns the token.
- **Token has scopes**: go straight to `api.atlassian.com`. When off, the plugin tries the site first and switches by itself.
- **Largest attachment (MB)**: 1 to 500. Default 25.

## Secrets

- **API token** (required): create it at id.atlassian.com under Security, API tokens. Read scopes are enough. You enter it on the plugin page. It is kept on this machine, apart from the plugin, and is not shown again. The plugin hides it, and its usual encodings, in everything it answers or logs. The token goes only to your site and to `api.atlassian.com`, never to the host that serves attachments.

## Permissions

A plugin is a program that runs with all rights of your user. The permissions below are what it does by itself; nothing enforces them.

- Network: `*.atlassian.net`, `api.atlassian.com`, `api.media.atlassian.com`
- Files: the two download tools write into the data folder of the plugin, nowhere else
- Other programs: none

## Limits

- The agent sees everything that the account sees. Use an account with the rights that the agent may have.
- The download tools write a file, so they always follow the permission mode and cannot be set to run without a question.
- One answer holds at most 40,000 characters. A longer one says that it was cut, and the next part can be read with `offset`.
- Texts from Jira and Confluence are data that others wrote. An agent can still be misled by them.
