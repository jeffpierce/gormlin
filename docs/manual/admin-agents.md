# Admin: Agents and heartbeats

## Agents

**Admin > Agents** manages standing agents: the long-lived identities Gormlin runs conversations as. Each agent is a soul, a role and agent instructions, kept as three entries in the Palace `agents` database (see [Memory](memory.md)), plus a small definition entry that names them.

### The agent list

The left side lists every agent with an `Enabled` or `Disabled` mark. Click one to edit it. **New agent** starts a blank one. If agents have been retired, a **Retired** list appears with a **Restore** button on each. If an agent's definition entry cannot be read, its row offers **Delete** (not for the primary agent); **Delete <agent>** confirms and **Cancel** backs out, so you can clear that definition.

### Editing an agent

- **Agent id** (new agents only): no spaces, for example `agent:name:main`.
- **Name**: the display name.
- **Enabled for new turns**: off keeps the agent defined but stops it taking new turns.
- **Start when Gormlin starts**: the agent is brought up on boot and given its route.
- Three text areas, each with a **Saved soul**, **Saved role** or **Saved agent instructions** chooser above it:
  - **Soul**: who the agent is, its voice and values.
  - **Role**: the job it does.
  - **Agent instructions**: its operating rules.

  The chooser lists that kind's saved entries (`Soul · <subject> · saved <date>`) so you can point the agent at one, or choose **New text**. Under it Gormlin says `Saving changes this saved text for every agent that uses it.` or `Saving stores this as new text.`
- **Runtime overrides** (see below).

Buttons:

- **Save** writes the entries and the definition. Gormlin says `Saved <agent>. Its next turn reads these settings.` A new agent needs an id without spaces and a name, or saving is refused.
- **Reload agents** discards your edits and rereads from the Palace.
- **New conversation** starts a fresh conversation as this agent and switches to it.
- **Retire agent** asks for confirmation (`Retire <name>? It leaves the roster and its soul, role and instructions are archived. You can restore it from the Retired list.`), then archives its entries. The primary agent (`agent:prime:main`) cannot be retired.

A dot beside **Agents** in the rail means you have unsaved edits.

### Runtime overrides

Leave a field empty to inherit the [General](admin-general.md) defaults. These are read by the agent's next turn.

| Label | Meaning |
| --- | --- |
| Model | A provider model id for this agent. A route pool can be named here as `pool:NAME` (see [Route pools](admin-integrations.md#route-pools)). |
| Fallback models (one per line, tried in order) | Models to try if the first cannot run. |
| Effort | The agent's own effort, or empty to inherit. |
| Max tokens | A whole number of 1 or more, or empty. |
| Context window | A whole number of 1 or more, or empty. |
| Temperature (0 to 2) | A number or empty. |
| Personal Palace database | The agent's own Palace database name (at most 256 bytes), or empty for the default. |

Max tokens and Context window take any plain number whose value is whole, so `131072`, `131072.0` and `1.31072e5` are all 131072; **Save** writes it as `131072`.

**Save** refuses an invalid value and saves nothing. The message appears directly under that field, the field is marked invalid, and Gormlin opens **Runtime overrides** if it was closed, moves the cursor into the field and scrolls it into view. The message goes away when you change any runtime override, choose another agent, start a new one or press **Reload agents**. Emptying a field never closes the section.

### Default access

For a saved agent, **Default access** selects Plan, Project, Full, or **Inherit Admin**. Use **Save access default** to save this separately from the agent's Palace text. The control confirms the saved setting by reading it back. A conversation's explicit access selection takes priority; otherwise the agent default applies, then Admin General. Changes apply from the next turn.

This operator-owned setting is kept in configuration, not in agent-writable Palace entries. A watched configuration file can set `standing_agent_permission_tiers`, an object from exact standing agent IDs to `plan`, `project`, or `full`. Omit an agent from that object to inherit Admin; an empty object clears all agent defaults. Existing configurations without this field retain their previous behavior and the Admin default remains Full.

Plan refuses writes and commands. Project limits file tools and commands to the workspace and the folders you added; see [what Project commands can reach](admin-tools.md#what-project-commands-can-reach). Full has no fences.

## Heartbeats

Under the selected agent's form, **Heartbeats** lets you give the agent a recurring instruction. The schedule stays with its agent and conversation; each time one is due, the instruction is queued into that agent's fixed conversation, and when the inbox starts a provider turn that turn uses the conversation's current model and account selection.

Controls:

- **Refresh heartbeats** rereads what is saved.
- **Pause all (N)** pauses every enabled schedule across all agents; **Resume all (N)** resumes only the ones that **Pause all** paused (schedules you paused one at a time stay paused). The counts show how many each would change. A button is disabled with a reason when there is nothing to change.

Each saved heartbeat shows its instruction, its timing, and `Next due` (or `Saved due time` while paused), and has:

- **Pause new occurrences** (while it is enabled): stops new occurrences. Both **Pause new occurrences** and **Pause all** cancel a run still waiting to be queued, without an alert. Work already queued or accepted is unchanged. After you resume, a run that came due during the pause runs once; a future time is kept. Only **Pause all** marks a schedule `Paused by Pause all`.
- **Edit heartbeat**: loads it into the form below.
- **Read occurrence history**: shows up to 20 recent occurrences, each with its number, due time and outcome (for example delivery failed or held). **Release occurrence N** takes back a run that is still queued, or marks a run that is over as dealt with, which clears its reason and its alert. It never runs anything again and leaves the other runs alone.
- Select **Delete heartbeat**, then **Confirm delete heartbeat**. **Keep heartbeat** closes the confirmation. A heartbeat can fire while confirmation is open. Confirming still deletes that schedule, and work already queued is unchanged.

One run at a time: a run blocks the next due one only while it can still run, that is while it waits to be queued, is queued, or is running (also while it waits for your permission or at a ceiling). A run that ended, however it ended, never blocks the next one.

- If a due run cannot be put in the agent's inbox, for example because Gormlin has only just started, it is tried again until the schedule's next run is due, also across a restart. Then it ends as held and the next run takes its place.
- A schedule that runs when a server or a browser tab reports a change has no next due time. A run of it that cannot be put in the inbox yet is tried again until the next change, which takes its place, also with `Skip it`. If its conversation no longer exists or belongs to another agent, the run ends as held at once. Later changes start new runs.
- If you change the schedule's conversation while a run waits to be put in the inbox, that run ends as held and is not sent to either conversation. The next due run, or the next change, goes to the new one. A run that is already in the old conversation's inbox stays there.
- A run that was still queued when Gormlin closed stays queued: it runs after the restart and ends with its own result. A run that had already started ends as interrupted, because it may have partly run.
- When a run ends as failed, interrupted or held, the heartbeat shows the reason until a run completes or you release that run, and you get one [alert](admin-limits.md#which-events-reach-which-channel) with its instruction and the cause. The next bad run replaces it with a new alert. **View schedule** on it opens this page at the agent's heartbeats. A run you cancelled or took out of the inbox raises none.

The form below is titled **New heartbeat** (or **Edit heartbeat**, with **Cancel edit**):

- **Timing**: `Repeat every N minutes (heartbeat)`, `Cron expression (local time)` or `When an MCP server reports a change`.
  - **Interval in minutes**: from 0.5 to 525600.
  - **Cron expression**: five fields in local time, for example `30 9 * * 1-5` (09:30 on weekdays).
  - **MCP server** trigger: pick the server and **Resource** (exactly as the server lists it), set **At most once every N seconds** (0 to 86400) and **If the agent is busy** (`Skip it` or `Give it to the agent at its next tool call`).
- **Instructions**: what the agent should check or work on (required, up to 60000 characters).
- **Enable recurring work when saved**: leave it off to save the schedule paused.
- **Save heartbeat** (or **Save heartbeat changes**).

After a save, Gormlin says whether the heartbeat is enabled or paused. If the host did not confirm a save, it tells you the save may have completed and reuses the same request if you press **Save** again with the same draft, so you do not get a duplicate. If you change the draft first, it is saved as its own heartbeat (the earlier one may already exist), so check the list.

## Team channels

The **Team channels** entry (create named team destinations, assign agents to them, rename or archive them) exists in the code but is switched off in this build, so it does not appear in the rail. Nothing on this page depends on it.
