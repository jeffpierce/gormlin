# Admin: Usage and limits

## Usage & limits

**Admin > Usage & limits** is where you set ceilings. A ceiling is a limit on one route and model: how many requests it may take, how much time it may run, or how much it may cost. At the top, **Open usage details** takes you to the Usage view, which shows what has actually been used. Below the ceilings is a panel of published model prices.

### Policy limits

One form edits all three kinds of ceiling, one route and model at a time.

1. **Route and model**: choose a route and model from the list. Each entry reads `model - account - mode`. An entry marked `saved, inventory not observed` has a saved limit but its model list was not seen just now. A line under the list says the account, its billing class and the execution mode.
2. **Ceiling unit**: `Requests`, `Elapsed time` or `Estimated API cost`. The fields below change with it.

When a route's model list could not be read, or the list of routes and models is incomplete, a message at the top of the form names the route and the reason, one line each. Choosing another route and model does not clear it; it changes only when the lists are read again (**Refresh models**). A message about the route and model you are editing, such as a refused save, sits below it and clears when you choose another one.

Every kind has an **Enabled** checkbox, a **UTC start** and a **UTC end**. Times are always UTC, to the second. The limit applies only inside that window; outside it, no limit applies. A route and model with no saved limit shows `This route and model has no saved limit yet. Set the limit and period, then save it.`

Pressing the Save button stores the rule as a new configuration revision and says which. If it is refused, your draft stays. The save buttons are disabled until you change something.

#### Requests

- **Request limit**: a whole number, zero or more.
- **Save request limit**.
- **Refresh saved configuration** rereads what is saved, **Refresh models** rereads the model lists, and **Refresh counts** reads the observed counts.

A short table explains how a request limit behaves:

| | |
| --- | --- |
| New sends | Use the saved setting. |
| Already accepted sends | Keep the setting they started with. |
| Counts | Include tool follow-up requests. |
| Uncertain outcome | A request whose result is not known still counts. |
| Balance | This is not a subscription balance. |
| Outside this UTC window | No limit applies. |

**Refresh counts** needs a valid window and shows **Observed count detail** for it: Occupied, Possible effect, Reserved, Held, Released and Unknown.

#### Elapsed time

- **Saved elapsed-time window**: a list of this route and model's windows, with **Add another window** at the end. New rules start disabled.
- **Elapsed limit (seconds)**: how long, in seconds (fractions allowed down to a millisecond).
- **Save elapsed-time limit**.
- **Refresh elapsed time** shows the **Observed elapsed-time measurement**: **Elapsed lower bound**, **Coverage** (`Complete` or `Incomplete`), **Qualified intervals** and **Open intervals**.

Overlapping work on the same lane is measured once.

#### Estimated API cost

- **Saved estimated-money window**, with **Add another window**. New rules start disabled.
- **Estimated API cost ceiling**: a non-negative decimal amount.
- **Currency**: a three-letter code.
- **Save estimated-money limit**.
- **Refresh estimated API cost** shows **Estimated API cost** with **Valued amount** (`at least ...` when coverage is incomplete), **Coverage**, and **Valued attempts**.

It is an estimate from published prices, not a bill. For some billing classes it is not applicable or not available, and the panel says so.

### What happens at a ceiling

When a turn would pass a request, time or estimated-cost ceiling, it is parked rather than sent. A card titled `A policy ceiling is waiting for your decision` appears on the Board (see [Work](work.md#needs-your-ruling)) with three choices:

- **Raise the ceiling**: enter a new, higher value for the rule that was hit (the form refuses a value that is not above the current one) and the turn goes ahead. For an estimated-cost ceiling the value is a decimal amount in the rule's currency (for example **New estimated API cost in USD**). When more than one ceiling held the turn, **Rule** picks the one to raise.
- **Send once**: let this one turn through and leave the ceiling as it is.
- **Cancel**.

For an estimated-cost ceiling, the Alerts table also says: `Reached; new work is stopped and held on the Board.`

### Published model pricing

Below the ceilings, **Published model pricing** shows where Gormlin's price estimates come from.

- A line says how refresh works: Gormlin checks at start-up and then at a regular interval, and refreshes a source when its last successful snapshot is older than a set age; a failed source is retried at the next check.
- **Refresh status** rereads it.
- Each vendor lists its retained pricing snapshots, with **Load more snapshots**. Select one to read its rate rows.
- **Inspect a retained estimate**: enter an estimate id you saw in saved usage evidence and press **Inspect estimate** to read that exact retained calculation. You can ask for a recalculation against a different snapshot; it creates a new linked estimate and leaves the original unchanged.

## Alerts & Ceilings

**Admin > Alerts & Ceilings** controls which events reach you when the window is not focused, and shows the state of every ceiling.

### The badge

A preview of the badge on Gormlin's icon: how many things are waiting on you (`Nothing waiting`, `Waiting for your ruling`, or `Dispatch stopped`). Running agents are the normal state and do not add to it. It is on only if the channel setting below enables it.

### Which events reach which channel

A grid of events down the side and channels across the top. Each cell is an on/off toggle; a cell the host cannot deliver reads `Unavailable`, and a note under the grid gives the host's own reason (for example, macOS notifications turned off in System Settings).

Events:

- A task parked on a hold
- A request ceiling was reached
- A task failed
- A job finished
- A conversation reached 80% or 100% of its token budget
- An agent sent you a notice
- A goal is blocked and waits for you

Channels: **In-app**, **Badge**, **OS toast**, **Discord** (set the Discord destination under [Integrations](admin-integrations.md#discord-operator-dm)).

Each click saves immediately. If it cannot be saved, a message says so and the toggle is unchanged.

### Ceilings, per lane

A table with one row per route and model that has a ceiling: **Lane**, **Measured in**, **Ceiling**, **Used this period**, and **When it's reached**. The used figure is a bar with a percentage, for a request ceiling `N of M requests`; for money it says `at least ...` when coverage is incomplete. **Refresh** rereads. **Review usage** opens the Usage view. A line shows when it was observed and whether the reading is complete. Set or change a ceiling under [Usage & limits](#policy-limits) above.


### Session token warnings

The **Session token budget** in [General](admin-general.md) is separate from admission ceilings: it never parks or stops a turn. Saving a raise, reduction or disable updates current standing and active alerts immediately, including idle conversations. A warning names the threshold reached, not the exact current percentage. Recorded partial usage can prove that a threshold was reached, but cannot prove that a conversation below it is within budget. Host-estimated crossings are labelled estimated. Already delivered threshold notifications keep their identity across configuration changes and restart.
