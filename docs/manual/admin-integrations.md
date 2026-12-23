# Admin: Integrations

**Admin > Integrations** gathers everything Gormlin connects to besides model providers. From top to bottom the page holds: Web search (Brave), Palace MCP faces, Palace bootstrap profiles, Route pools, External MCP servers, Discord operator DM, a small summary card, and Skills directories.

## Web search (Brave)

The `web_search` tool uses a Brave Search API key. Here you can see whether one is saved and change it.

- A line says `A Brave key is saved.` or `No Brave key is saved.`
- Type a key into **Brave API key** (it reads **Replace Brave API key** when one is already saved) and press **Save key**. The key goes into the credential store and is never shown again. The next web search uses it.
- **Remove key** asks for confirmation (`Remove the saved Brave key? web_search stops working unless BRAVE_API_KEY is set.`, or `web_search then uses DuckDuckGo unless BRAVE_API_KEY is set.` when the DuckDuckGo box is ticked).
- The `BRAVE_API_KEY` environment variable is used only when no key is saved here.
- **Use DuckDuckGo when Brave can't answer** is off at first. When it is on and Brave fails or has no key, `web_search` reads DuckDuckGo's results page in the hidden browser that `fetch_page` uses, under the same site rules. The tool card then says the results are from DuckDuckGo and why Brave didn't answer; if both fail, the error gives both causes.

`ERR-WEB-SEARCH-RATE-LIMIT` means you can try again shortly. `ERR-WEB-SEARCH-QUOTA` means retrying now won't help. Wait for the monthly quota to reset (the message shows the date when available), add prepaid credit, or raise the monthly spending limit, depending on the reason shown. If Brave gives no reason, check the account's billing and limits. In the meantime, ask the agent to use the browser's `fetch_page` on a search engine's results page.

## Palace MCP faces

A face is a listener that exposes Gormlin's Palace tools over MCP to another program, for one standing agent. Each face has its own address and its own database access table. Faces are saved with **Save faces**.

For each face:

- **Stable face ID** and **Display label**.
- **Listen address (host:port)**. A non-loopback address is refused unless you tick **Allow non-loopback listen address**.
- **Role (standing agent whose tools this face serves)**, for example `agent:prime:main`. A face whose role is `agent:prime:main` acts as Prime: if you also expose the tool family, the program on the other end can add, edit and remove saved MCP servers (the `mcp` tool) and change which agents exist and what tools a role grants (writes to the agents database). A saved stdio MCP server runs any command on this machine, so only point a Prime face at a program you trust. A face for any other role is refused those changes.
- **Enabled**, and **Hook enabled**.
- **Exposed tool families, one exact family name per line**.
- **Database access**: **Default for every other database** (`none`, `read` or `write`; if omitted, it means `read`), plus any number of overrides. **Add database override** adds a row with an **Exact database name** and an **Access** level; **Remove override** deletes it. Database names must be non-blank, have no leading or trailing spaces, and be listed once.

**Add face** starts a new one; **Remove face** drops it from the draft. **Discard** reverts the draft; the bar shows `Saved configuration revision N` or `Unsaved changes`.

The panel also reports what is actually running, so you can tell a saved setting from a live one. **Refresh saved and runtime state** rereads both. For each face it shows `Serving`, `Failed` (with the cause) or `Not serving`, the observed address, and whether the live listener, families, hook and access match the saved settings (`Reported listener, families, hook and access match saved settings.` or `Reported face settings differ from saved settings.`). If the live state cannot be read, it says so and shows the start-up snapshot, labelled as a fallback.

Faces can also be started from the command line; see [Install](install.md#palace-tool-face).

## Palace bootstrap profiles

A profile names a set of Palace databases a standing profile covers, and optionally maps six bootstrap roles to specific databases. See [Memory](memory.md#how-agents-use-it) for what agents do with them.

Per profile: **Profile name**, a **Standing profile** checkbox, and **Databases covered by this profile, one exact name per line** (at most 16, no duplicates). Tick **Configure six-role bootstrap routing** to give each of the six roles (`personal`, `shared`, `about`, `project`, `sessions`, `handoff`) a whole database name (letters, digits, underscore or hyphen, up to 64 characters), or a blank. Without it, the profile has no roles and bootstrap keeps its explicit refusal to route roles for that profile.

A profile named `setup` is the one exception to naming a profile: its `about` role is used by every bootstrap that leaves the about role empty. A new profile's first start writes it, routing `about` to a database called `about` where agents keep notes about you. Change or remove its about role here to route those notes elsewhere or not at all.

**Add profile**, **Remove profile**, **Save profiles**, **Discard**, and **Reload saved settings**. There can be at most 64 profiles.

## Route pools

<!-- recheck: model-menu -->
<!-- recheck: cpu-decision -->
A route pool is a named list of exact models, each given a level. You can pick a pool in the chat model menu like any model, set it as the global default, or name it as an agent's model with `pool:NAME`. For each message, a small decision model that runs on this machine decides which level the message needs, and the pool's member at that level runs. How that decision works is described in [Auto routing](auto-routing.md).

Under the heading Admin lists the rules in force:

- Each member has a level: 0 implement, 1 reconcile, 2 join or 3 plan.
- For each message Gormlin asks the local decision model whether the message asks for any work, which level it needs, and how much care (effort). A message that does not ask for work (score below 0.5) is level 0; otherwise the most likely level wins. It reads the start and end of the message (at most 1 KB) and attachment names, never attachment contents.
- There are no other rules and no fallback. If Ollama or the model is missing, the send is refused with the reason.
- The first member at the decided level wins. If no member has that level, the member at the nearest level is used (the lower one on a tie).
- If a message has images, members whose model is observed not to accept images are skipped first.
- Effort `auto` is judged per message by the same decision model, apart from the level: low, medium, high or xhigh, limited to what the model accepts. An effort you set in the chat still wins.
- If the chosen member cannot run (signed out, rate limited, refused), the turn fails and names the member. Only with **On failure, try the next member** does the next one run, and every use is reported in the chat and the log.

### Vendor preference

Where several vendors could supply the model for a level, this order settles it. It reads: most preferred first. Use **Move up** and **Move down** on a vendor, then **Save order**; **Use default order** returns to the default (your direct accounts' vendors in the order you added them, then the rest alphabetically).

### Pools

Each pool shows its name, **Edit**, **Delete**, and a line such as `3 members: 0 model-a · 1 model-b · 3 model-c. On failure, the turn fails.` **Delete** removes it at once; chats and agents that still name it fail at the next message with a clear cause until you pick another model. If there are none: `No pools yet.`

**New pool** (or **Edit**) opens the editor:

- **Pool name**
- **On failure, try the next member (every use is reported)**
- For each member: **Member N model** (a model from your accounts that is currently usable), **Effort** (`Usual effort (chat, agent, Admin)`, `Auto (judged per message: low, medium, high or xhigh)`, `low`, `medium`, `high`, `xhigh`, `max`), and **Level** (`0 · implement`, `1 · reconcile`, `2 · join`, `3 · plan`). **Move up**, **Move down** and **Remove member** reorder or drop it.
- **Add member** (up to 16), **Cancel**, **Save pool**.

## External MCP servers

Connect other MCP servers so their tools are available to agents. Connections use host-managed MCP sessions. Secret values are never typed here: configured sources name host environment variables. Host-mode stdio servers also inherit the host environment.

**Add server** adds an unsaved row (at most 64 servers can be saved). Each row has:

- **Stable name** and **Transport**: `stdio`, `streamable HTTP` or `legacy SSE`.
- **Saved configuration enabled**.
- For `stdio`: **Command**, **Working directory**, **Launch mode** (`Host (unrestricted)`, or `Container` with a **Container image** such as `node:22-alpine`, which you must pull first and which runs with the working directory mounted), **Arguments, one argv entry per line**, and **Environment source, target variable=host variable** (one `name=value` pair per line, for example `NODE_ENV=NODE_ENV`). Host mode (saved as `os`) runs with your account's privileges and inherits Gormlin's host environment, including credentials, plus configured overrides. It does not hide Gormlin's data folder or OS credential stores. Container mode passes only configured host variables into the image; the runtime CLI excludes known inherited provider credentials unless explicitly configured. The image can supply its own environment.
- For HTTP and SSE: **HTTP URL** (credentials, query and fragment in a saved URL are hidden, and the saved URL stays as it is until you edit the field), **Header source, header name=host variable** (for example `Authorization=REMOTE_AUTH`), and **Bearer token host variable**.

Each saved server shows its runtime state (enabled or disabled, generation, when it was observed), or `Needs authentication` or `No runtime observation`, and buttons **Enable** / **Disable**, **Reconnect**, **Refresh catalog** (which lists the tools it offers) and **Remove**. Those act at once. Each server saves on its own: edits to a row wait for that row's **Save server**, and **Discard** reverts that row. **Remove** asks **Confirm remove** / **Keep server** for a saved server, then removes just that one; removing one that is already gone succeeds. After each save the list rereads what the host saved, so servers added or changed elsewhere meanwhile (by an agent, the Microsoft 365 sign-in or gormlin.json) stay as they are. **Refresh** rereads the saved list and live state. A name already saved, an edit of a server removed meanwhile, or an environment or header line that is not an exact `name=value` pair, is refused with the cause.

A server that does not answer within 15 seconds the first time it starts (a `uvx` or `npx` launch can be that slow while Gormlin is starting up) is tried once more a minute later on its own. If that also fails, or a server stops later, it stays unavailable until you press **Reconnect** or **Enable**.

Each conversation that calls a server's tools gets a session of its own on that server: a `stdio` server starts one process per conversation, and an HTTP or SSE server gets one MCP session per conversation at the same URL. Whatever the server keeps for its client (a game in progress, a selected account, an open file) is that conversation's alone, and so are its questions and the folder it is told. The session opens on the conversation's first call. It closes when the conversation is archived or deleted (once a reply still running has ended), after 30 minutes with no call (the conversation's next call opens a fresh one), and when the server is reconnected, disabled, edited or removed. If it stops on its own, only that conversation's call in flight fails, the server stays connected, and the conversation's next call opens a fresh session. The server's row describes its own connection, which lists tools, prompts and resources and serves calls made outside any conversation, and counts the conversations holding a session. A server that holds something only one copy may hold, such as one signed-in account's token cache or a lock, can be saved as shared (`"shared": true` in gormlin.json, or `shared` in an agent's `mcp` add or update): every conversation's calls then go through its one connection, as all servers did before. The Microsoft 365 setup writes its server entry shared, and an entry that runs the Microsoft 365 server without saying either way (one saved before this setting existed) is treated as shared; `"shared": false` turns that off. When an edit changes this setting, calls keep going the old way until the edited connection is up. This page keeps a saved server's shared setting when you edit the row.

Which tools an agent may call, and whether it must ask first, is set by permission rules (see [Tools and Security](admin-tools.md#security)).

During a tool call, a server can ask you a question: it opens in the same question card as an agent's own question, names the server, and your answer, **Decline** or **Dismiss** goes back to that server only. While it is open the conversation shows as waiting on you, and stopping the agent cancels it. A server that asks you to open a link shows the whole address, and it opens in Gormlin's Browser only when you choose **Open link**. A server is told one folder: the workspace folder of the conversation whose tool call it is serving (see [Workspace](admin-tools.md#workspace)), or none when there is no workspace. A server can also ask Gormlin to run a model for it: it runs on the conversation's own model and account and counts toward that conversation's usage and ceilings (the usage page marks the request with the server's name). Under Full access it runs without asking; under any other access tier you are asked each time with the permission card, unless your own rule or grant for `mcp.sample` already answers. The reply goes to the server only, and the tool call's result notes that the model was run.

A server's own instructions (its description of itself and how to use its tools) are shown to your agents with its tool list, marked as the server's text that never outranks your instructions. Agents can read a server's prompts and resources when they need them, under the same permission rules as calling that server's tools, and long ones are read a page at a time, never cut short. A connected server's row names what it offers besides tools, for example `Also offers its own instructions (2.1 KB), 3 prompts and 12 resources.`

## Microsoft 365

A Microsoft 365 connection (mail, calendar, files, Teams and the rest of the suite, reading and writing) runs as a host MCP server named "ms365" with unrestricted host access. Setup, sign-in, and the checklist your Microsoft 365 tenant administrator must complete are in [Microsoft 365 in Gormlin](teams-mcp.md).

## Discord operator DM

Lets Gormlin send you alerts by Discord direct message (the Discord column in [Alerts & Ceilings](admin-limits.md#alerts--ceilings)).

The card shows **Connection** (the observed state), **Configured** (Yes or No), **Bot identity**, **Credential generation** and **Observed** (when). A saved configuration and an observed connected session are shown separately.

To set it up fill in **Bound Discord user ID**, **Direct message channel ID** and **Bot token** (it reads `(leave blank to keep current)` once configured), tick **Enable connection**, and press **Save Discord settings**. The token goes straight into the protected credential store and is never read back.

**Delivery history** (with **Refresh history** and **Older receipts**) lists Discord deliveries with their status, destination, attempts and any failure cause. Each keeps the exact bot, user and DM destination it was sent to. For a delivery that is pending, interrupted or failed, **Reroute exact retained output** creates a new delivery to the currently connected destination; it never edits the old one, and the original stays in history. An interrupted delivery may already exist on Discord. The button is disabled unless Discord is configured and connected.

## Integration state card

A card with counts of **Providers**, **Accounts**, **Routes**, and a **State** indicator, and **Refresh integration state**. It is the same provider status Providers shows.

## Skills directories

Skills are folders of instructions an agent can load with its skill tool. Here you list where Gormlin looks for them.

- **One directory path per line**. New messages read skills from these directories; later directories override same-name skills from earlier ones.
- Leave the list empty to turn skill directories off. By default Gormlin uses the profile's skills folder.
- **Save directories** applies it; **Discard** reverts. The bar shows `Configuration revision N` and `Unsaved changes`.
