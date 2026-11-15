# Microsoft 365 in Gormlin (over MCP)

Gormlin works with your Microsoft 365 work account (mail, calendar, files, Teams
and the rest of the suite, reading and writing) through a pinned release of
the open-source [ms-365-mcp-server](https://github.com/Softeria/ms-365-mcp-server)
(MIT, version 0.182.2). Gormlin runs it as an ordinary host stdio MCP
server named `ms365` with `--org-mode`, which serves the server's whole
work-account tool set. Nothing is filtered out and nothing is read-only: an
agent with this server can send mail and Teams messages and change calendar
entries and files as you. Host mode is unrestricted: it inherits Gormlin's host
environment, including credentials, and can access the data root and OS credential
stores with your account's privileges.

The server's own account tools are hidden from agents, so an agent cannot sign you in or out. Signing in and out happens only in Admin, under Integrations, Microsoft 365. The six account tools (login, logout, verify-login, list-accounts, select-account and remove-account) are dropped from the catalog by the server's `hidden_tools` setting, and a call to one is refused with `tool_hidden`.

## What you need

A Microsoft 365 work account, and stable Node.js 22 or newer with npm on this computer. The pinned dependency graph requires Node 22; Gormlin checks the resolved executable before setup, sign-in and server configuration, and installation enforces the lockfile engine requirements. Nothing is
registered or configured in your tenant for Gormlin: it signs in with the
server's own built-in application, the same one this server uses under a
Microsoft 365 plugin or Codex. There is no application ID or tenant ID to
enter.

An organization that approved its own application for this server saves that
application's ID once, as `client_id` in `<data root>-mcp/ms365/settings.json`.
Gormlin then signs in with it; users still type nothing. The tenant ID comes
from the same file, else from a Microsoft 365 entry in the user's Codex config,
else the general work-account address is used.

## In Gormlin

1. Admin, Integrations, **Microsoft 365**, **Sign in to Microsoft 365**. On
   first use Gormlin installs the pinned server (`npm ci --ignore-scripts` from
   an embedded lockfile; every package's sha512 is verified) and saves the
   `ms365` MCP server. Then your system browser opens the Microsoft sign-in.
2. Finish the sign-in in the browser; the page redirects to a loopback address
   and says it can be closed.
3. Admin shows **Signed in as** your sign-in name. **Check sign-in** re-verifies,
   **Sign out** clears the server's cache.

## Where the tokens are

The server keeps its own Microsoft token cache. Gormlin never reads, copies or
logs a token or authorization code.

- Folder: `<data root>-mcp/ms365/auth/` (beside the data root, not inside it).
  This location does not isolate the server from the data root.
- Files: `.token-cache.json` holds the MSAL cache encrypted with AES-256-GCM,
  with the key in `.cache-key` beside it. Both are written with permission 0600
  on macOS and Linux; on Windows the folder inherits your profile's access
  control. The server's keychain option is turned off, so the key is stored in a
  file; this is not an OS credential-store isolation guarantee. Anyone who can read
  your user folder can read both files.

## Failure causes Admin shows

- `npm_not_found` or `node_not_found`: Install could not find Node.js or npm. The panel says which PATH source it searched. On macOS Gormlin looks only after it has captured your login shell's environment, so a Homebrew Node is found. The Install receipt names the npm and node paths and where the PATH came from.

- `AADSTS65001`: admin consent is missing.
- `AADSTS50105`: you are not assigned to the app (check Assignment required and
  the group).
- `AADSTS700025`: Allow public client flows is off.
- `AADSTS50011`: the redirect URI `http://localhost` is not registered.
- `AADSTS53003`: Conditional Access blocked the sign-in.

Debug with `gormlin --debug=mcp.ms365`: install, configure, sign-in start and
outcome, verify and sign-out receipts, never tokens or codes.
