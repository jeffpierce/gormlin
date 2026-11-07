# Microsoft Teams in Gormlin (read-only, over MCP)

Gormlin reads your Teams chats, teams and channels through a pinned release of
the open-source [ms-365-mcp-server](https://github.com/Softeria/ms-365-mcp-server)
(MIT, version 0.179.1). Gormlin runs it as an ordinary sandboxed stdio MCP
server named `teams` with `--org-mode --read-only` and only the read tools for
chats, chat messages, teams, channels and channel messages. Built-in Teams
tools replace this after 1.0.

Agents see only the 14 read tools. The server's own account tools are hidden from them, so an agent cannot sign you in or out. Signing in and out happens only in Admin, under Integrations, Microsoft Teams. The six account tools (login, logout, verify-login, list-accounts, select-account and remove-account) are dropped from the catalog by the server's `hidden_tools` setting, and a call to one is refused with `tool_hidden`. Admin shows the server with 14 tools.

## What you need

- Node.js 18 or newer on the machine (it brings npm). Nothing is installed
  globally and no administrator rights are used.
- A Microsoft Entra app registration for Gormlin (below), consented by a tenant
  admin. You cannot use OpenAI's registration; Gormlin's is its own.

## One-time tenant admin checklist

This mirrors how the ChatGPT Teams connector is set up: delegated Microsoft
Graph permissions, one admin consent, then access limited to an Entra group.

1. Entra admin center, **App registrations**, **New registration**. Name it
   Gormlin. Supported account types: this organizational directory only (single tenant).
2. **Authentication**, **Add a platform**, **Mobile and desktop applications**.
   Add the redirect URI `http://localhost` (Entra ignores the loopback port).
   Under Advanced settings set **Allow public client flows** to **Yes**. There is
   no client secret.
3. **API permissions**, **Add a permission**, **Microsoft Graph**, **Delegated
   permissions**. The exact list is shown in Admin under Integrations, Microsoft
   Teams (it is what the pinned server requests with the read tools enabled):
   `Channel.ReadBasic.All`, `ChannelMessage.Read.All`, `Chat.ReadBasic`,
   `ChatMember.Read`, `ChatMessage.Read`, `Team.ReadBasic.All` and `User.Read`
   (plus the default `offline_access`). Then **Grant admin consent for
   your tenant**.
4. **Enterprise applications**, Gormlin, **Properties**: set **Assignment
   required** to **Yes**. Then **Users and groups**: assign the same Entra group
   that the ChatGPT Teams connector uses. Only members can sign in.
5. Copy the **Application (client) ID** and the **Directory (tenant) ID**. Neither
   is a secret.

## In Gormlin

1. Admin, Integrations, **Microsoft Teams (read-only)**. Paste the client ID and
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
