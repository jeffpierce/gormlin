# Admin: Usage and limits

## Usage & limits

**Admin > Usage & limits** is where you set ceilings. A ceiling is a limit on one route and model: how many requests it may take, how much time it may run, or how much it may cost. At the top, **Open usage details** takes you to the Usage view, which shows what has actually been used. Below the ceilings is a panel of published model prices.

### Policy limits

One form edits all three kinds of ceiling, one route and model at a time.

1. **Route and model**: choose a route and model from the list. Each entry reads `model · account`, plus `Native agent` when that mode applies. An entry marked `saved, inventory not observed` has a saved limit but its model list was not seen just now. A line under the list says the account, its billing class and, for that mode, the execution mode.
2. **Ceiling unit**: only the units that lane supports. A local lane offers `Elapsed time` alone. A subscription offers `Requests`, and a lane the host prices per token also offers `Estimated API cost`; a metered lane priced per token offers cost alone. The fields below change with it.

When a route's model list could not be read, or the list of routes and models is incomplete, a message at the top of the form names the route and the reason, one line each. Choosing another route and model does not clear it; it changes only when the lists are read again (**Refresh models**). A message about the route and model you are editing, such as a refused save, sits below it and clears when you choose another one; on the elapsed-time and estimated-cost forms, editing a field clears it too.

Every kind has an **Enabled** checkbox, a **UTC start**, a **UTC end** and a **Repeats** choice (`Once, over the whole window`, `Every day`, `Every week` or `Every month`). Times are always UTC, to the second. The limit applies only inside that window, and a repeating rule counts only its current period; outside the window, no limit applies. A route and model with no saved request limit shows `This route and model has no saved limit yet. Set the limit and period, then save it.`; the elapsed-time and estimated-money forms say no window is saved and that new rules start disabled.

Pressing the Save button stores the rule as a new configuration revision and says `Saved.` If it is refused, your draft stays. The save buttons are disabled until you change something.

#### Requests

- **Request limit**: a whole number, zero or more.
- **Save request limit**.
- **Refresh saved configuration** rereads what is saved, **Refresh models** rereads the model lists, and **Refresh counts** reads the observed counts.

A line under the form says `New sends use the saved setting; no limit applies outside this window.` A decision already made keeps the setting it was made under; the next decision, even inside an operation that is already running, uses the saved limit. The count is not a subscription balance. The **Request limit** field's tooltip says `Counts include tool follow-up requests. A send whose outcome is uncertain stays counted.` A request inside an operation that is already running is admitted at the limit rather than parked.

**Refresh counts** needs a valid window and shows **Observed count detail** for it: Occupied, Possible effect, Reserved, Held, Released and Unknown, plus **This period** for a rule that repeats.

#### Elapsed time

- **Saved elapsed-time window**: this route and model's saved windows, with **Add another window** at the end; with none saved, a line says so and new rules start disabled.
- **Elapsed limit (seconds)**: how long, in seconds (fractions allowed down to a millisecond).
- **Save elapsed-time limit**.
- **Refresh elapsed time** shows the **Observed elapsed-time measurement**: **Elapsed lower bound**, **Coverage** (`Complete` or `Incomplete`), **Intervals counted** and **Intervals still running**; a line under the heading says whether reaching the limit warns and work goes on or stops new work.

Overlapping work on the same lane is measured once.

#### Estimated API cost

- **Saved estimated-money window**, with **Add another window**; with none saved, a line says so and new rules start disabled.
- **Estimated API cost ceiling**: a non-negative decimal amount.
- **Currency**: a three-letter code.
- **Save estimated-money limit**.
- **Refresh estimated API cost** shows **Estimated API cost** with **Valued amount** (`at least ...` when coverage is incomplete), **Coverage**, **Attempts with a cost** and **Attempts with no cost**.

It is an estimate from published prices, not a bill. For some billing classes it is not applicable or not available, and the panel says so.

### What happens at a ceiling

When a turn would pass a request, estimated-cost or stopping elapsed-time ceiling, it is parked rather than sent; a local lane's elapsed-time ceiling only warns, so work goes on. A card on the Board (see [Work](work.md#needs-your-ruling)) names the model, reads `Parked`, and shows what was measured against each ceiling and its UTC window. It offers up to three choices:

- **Raise the ceiling** or **Raise ceilings** applies higher values to one or several rules in a single ruling. Fields you leave at their current values are skipped. For estimated API cost, enter a decimal amount in the rule's currency. The turn can resume once its limits allow it.
- **Send once**: let this one turn through and leave the ceiling as it is.
- **Cancel**.

A card with no ceiling it can raise, such as one held because its model has no published price, says so instead. Once an estimated-cost or a stopping elapsed-time ceiling is reached, the Alerts table says `Reached; new work is stopped and held on the Board.`; a warning-only lane says `Reached. Work goes on, since nothing is billed.`

### Published model pricing

Below the ceilings, **Published model pricing** shows where Gormlin's price estimates come from.

- A line says how refresh works: Gormlin checks at start-up and then at a regular interval, and refreshes a source when its last successful snapshot is older than a set age; a failed source is retried at the next check.
- **Refresh status** rereads it.
- Each vendor lists its retained pricing snapshots, with **Load more snapshots**. Select one to read its rate rows.
- **Inspect a retained estimate**: enter an estimate id you saw in saved usage evidence and press **Inspect estimate** to read that exact retained calculation. You can ask for a recalculation against a different snapshot; it creates a new linked estimate and leaves the original unchanged.

## Alerts & Ceilings

**Admin > Alerts & Ceilings** controls which events reach you when the window is not focused, and shows the state of every ceiling.

### The badge

A preview of the badge on Gormlin's icon: how many things are waiting on you (`Nothing waiting`, `Waiting for your ruling`, `Dispatch stopped`, or `Waiting state unavailable`). It counts task holds, blocked goals, schedules whose last run did not finish and parked policy ceilings; turning off an event's **Badge** switch below keeps it out of the count. Running agents and other routine outcomes are the normal state and do not add to it.

### Which events reach which channel

A grid of events down the side and channels across the top. Each cell is a toggle reading `On`, `Off` or `Not reported`; a cell the host cannot deliver reads `Unavailable`, one that does not apply to its event shows `—`, and a note under the grid gives the host's own reason (for example, macOS notifications turned off in System Settings).

Events:

- A task parked on a hold
- A cost ceiling was reached
- A task failed
- A job finished
- A conversation reached 80% or 100% of its token budget
- An agent sent you a notice
- A goal is blocked and waits for you
- A scheduled run did not finish

Channels: **In-app**, **Badge**, **OS toast**, **Discord** (set the Discord destination under [Integrations](admin-integrations.md#discord-operator-dm)).

Each click saves immediately. If it cannot be saved, a message says so and the toggle is unchanged.

### Ceilings, per lane

Rows are grouped under collapsible lane headings: a heading names the account and billing class and says how many ceilings its models have and how many are reached. Each row carries **Lane**, **Measured in**, **Ceiling**, **Used this period**, and **When it's reached**. The used cell is a bar beside the figure used: for a request ceiling the bar's accessible text reads `N of M requests`, and for time and money the figure is prefixed `at least` when coverage is incomplete. **Refresh** rereads. **Review usage** opens the Usage view. A line shows when the state was observed and names any details that are unavailable. Set or change a ceiling under [Usage & limits](#policy-limits) above.


### Session token warnings

The **Session token budget** in [General](admin-general.md) is separate from admission ceilings: it never parks or stops a turn. Saving a raise, reduction or disable updates current standing and active alerts immediately, including idle conversations. A warning names the threshold reached, not the exact current percentage. Recorded partial usage can prove that a threshold was reached, but cannot prove that a conversation below it is within budget. Host-estimated crossings are labelled estimated. Already delivered threshold notifications keep their identity across configuration changes and restart.
