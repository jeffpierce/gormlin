# Microsoft 365 in Gormlin (over MCP)

Gormlin works with your Microsoft 365 work account (mail, calendar, files, Teams
and the rest of the suite, reading and writing) through a pinned release of
the open-source [ms-365-mcp-server](https://github.com/Softeria/ms-365-mcp-server)
(MIT, version 0.179.1). Gormlin runs it as an ordinary sandboxed stdio MCP
server named `ms365` with `--org-mode`, which serves the server's whole
work-account tool set. Nothing is filtered out and nothing is read-only: an
agent with this server can send mail and Teams messages and change calendar
entries and files as you.

The server's own account tools are hidden from agents, so an agent cannot sign you in or out. Signing in and out happens only in Admin, under Integrations, Microsoft 365. The six account tools (login, logout, verify-login, list-accounts, select-account and remove-account) are dropped from the catalog by the server's `hidden_tools` setting, and a call to one is refused with `tool_hidden`.

## What you need

Use the application your tenant already approved for Microsoft 365: the one
your Microsoft 365 plugin and Codex sign in with. Do not create a new app
registration, group or admin consent for Gormlin.

1. Find that application in the Microsoft Entra admin center under
   **Enterprise applications** and copy its **Application (client) ID**.
2. Copy your **Directory (tenant) ID**. Neither ID is a secret.

Gormlin signs in as you through that application, in your system browser, and
uses the permissions it already has. Admin under Integrations, Microsoft 365
lists the permissions the pinned server asks for at sign-in.

## In Gormlin

1. Admin, Integrations, **Microsoft 365**. Paste the client ID and
   the tenant ID (a GUID, a verified domain, or `organizations`).
2. **Install and configure**. Gormlin runs `npm ci --ignore-scripts` from an
   embedded lockfile (every package's sha512 is verified), saves the `teams`
   MCP server, and shows the permission list the server needs.
3. **Sign in**. Your system browser opens the Microsoft sign-in. Finish it
   there; the page redirects to a loopback address and says it can be closed.
4. Admin shows **Signed in as** your sign-in name. **Check sign-in** re-verifies,
   **Sign out** clears the server's cache.

## Where the tokens are

The server keeps its own Microsoft token cache. Gormlin never reads, copies or
logs a token or authorization code.

- Folder: `<data root>-mcp/ms365/auth/` (beside the data root, not inside it,
  because sandboxed servers cannot read the data root).
- Files: `.token-cache.json` holds the MSAL cache encrypted with AES-256-GCM,
  with the key in `.cache-key` beside it. Both are written with permission 0600
  on macOS and Linux; on Windows the folder inherits your profile's access
  control. The key is a file because the sandbox hides OS credential stores from
  servers, so the server's keychain option is turned off. Anyone who can read
  your user folder can read both files.

## Failure causes Admin shows

- `npm_not_found` or `node_not_found`: Install could not find Node.js or npm. The panel says which PATH source it searched. On macOS Gormlin looks only after it has captured your login shell's environment, so a Homebrew Node is found. The Install receipt names the npm and node paths and where the PATH came from.

- `AADSTS700016`: the client ID is not registered in that tenant.
- `AADSTS65001`: admin consent is missing.
- `AADSTS50105`: you are not assigned to the app (check Assignment required and
  the group).
- `AADSTS700025`: Allow public client flows is off.
- `AADSTS50011`: the redirect URI `http://localhost` is not registered.
- `AADSTS53003`: Conditional Access blocked the sign-in.

Debug with `gormlin --debug=mcp.ms365`: install, configure, sign-in start and
outcome, verify and sign-out receipts, never tokens or codes.
