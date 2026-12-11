# Knowledge-base curation task

A daily scheduled task keeps the knowledge base tidy: it reads the recent items, fills in tags, importance,
status and a one-line summary, merges project duplicates, and reports exactly what changed. It is a normal
Persona routine run by a Claude Code launcher — no extra model or service is needed.

Who it serves: anyone whose knowledge base accumulates chats, projects, people, documents, meetings and
topics faster than they can tag them. It runs in the background and leaves a short report; the owner reviews
the changes, and anything ambiguous is left untouched rather than guessed.

This page is the task definition for [automatic retrieval](knowledge.md) and the curation run. The retrieval
side is built into `Service.Context` (`kb_inject.go`, setting `kb_inject`, on by default); curation is a
scheduled task the owner creates once.

## The task definition

Create a routine in **Routines** (the web `/routines` page or the assistant's scheduled-task editor), or with
`POST /api/v1/assistant/tasks`:

| Field | Value |
| --- | --- |
| Title | `Knowledge base curation` |
| Launcher | the built-in `claude` launcher, or the owner's custom Claude Code launcher by its stored name (for example the custom launcher displayed as `cus claude-1` has the stored slug `claude-1`) |
| Permission mode | `default` — **set it explicitly and never use `bypassPermissions`** |
| Repeat | `daily`, at a quiet hour such as `03:30` in the owner's time zone |
| Tools | `kb_search`, `kb_list`, `kb_get`, `kb_update` only — set by the prompt and, for a hard boundary, the operator policy below |
| Prompt | the block below |

```json
{
  "title": "Knowledge base curation",
  "repeat": "daily",
  "time": "03:30",
  "enabled": true,
  "launcher": "claude",
  "permission_mode": "default",
  "prompt": "<the curation prompt below>"
}
```

**Always send `permission_mode`.** An empty `permission_mode` does *not* mean the safe default: when a routine
executes, the mode is `task.permission_mode || manager default_permission_mode || "bypassPermissions"`
(`server/internal/assistant/schedule/schedule_execution.go`). If the manager's own default is unset, a routine
created without the field runs with `bypassPermissions` — every tool pre-approved, no phone gate. Set
`"permission_mode": "default"` in the JSON (and pick `default` in the editor) on every curation routine, including
duplicates and re-imports.

The schedule accepts `permission_mode` values `default`, `acceptEdits`, `plan`, `auto` and
`bypassPermissions`; this task uses `default`. A custom launcher's stored name follows the launcher-name rule
(`^[A-Za-z_][A-Za-z0-9_-]*$`, no spaces), so the JSON uses `claude-1`, never the display label `cus claude-1`.

### What `default` mode does to an unattended run

In `default` mode a tool that is not on the pre-approved `mcp__persona` family raises an approval request to the
owner's phone instead of running. The hub keeps the request open for up to 30 minutes per call
(`phoneConfirmWait` in `server/internal/hub/hub.go`); if nobody approves in time the call is refused and the run
receives the timeout/denial result. A 03:30 routine has no one watching, so any out-of-scope tool call can stall
the run for up to 30 minutes and then be denied — it never auto-approves. The four `kb_*` tools are part of the
pre-approved `mcp__persona` family, which is why the intended curation path does not wait on the phone. Keep the
prompt inside those four tools so the daily run neither blocks nor gets refused.

## Keeping the run to the four knowledge tools

The prompt below names exactly four tools, but a prompt is an instruction, not a sandbox. Today the schedule
model (`Task` / `TaskExecution`) has no per-task allowed-tool field, so there is no one-click hard allowlist on
a routine. The layers that do exist are:

1. **Permission mode `default`.** Unlike `bypassPermissions`, this does not switch the process into
   run-anything mode: built-in tools such as Bash/Write and tools from other MCP servers stay on Claude Code's
   approval path, which Persona relays to the owner's clients. The four `kb_*` tools are Persona tools and are
   pre-approved as part of the `mcp__persona` family, so the daily run can write without a tap.
2. **The curation prompt.** It scopes the model to the four tools and forbids creating items and rewriting
   source content. This is the primary control for the routine's behavior.
3. **A server-side tool-visibility policy (optional, hard).** `GET/PUT /api/v1/assistant/tool-visibility`
   (see [the operator tool-visibility section](assistant.md#mcp-tool-visibility-for-operators)) enforces an
   allowlist at both tool discovery and call admission, so it is a real boundary rather than a launch flag.
   A scheduled run's fresh conversation is an `ordinary` session, so an operator can set the `ordinary` role
   allowlist to exactly `kb_search`, `kb_list`, `kb_get`, `kb_update`. Caveat: a role policy applies to **every**
   ordinary conversation on that manager, not only this routine — topic chats and other non-main agents would
   lose the other tools too. Use it only if that global narrowing is intended; a per-session rule cannot target
   the routine because each run starts its own conversation.

### Why launcher extra arguments are not the boundary

A Persona-managed launcher can carry extra arguments, and a tempting recipe is
`--tools "" --allowedTools mcp__persona__kb_search,…`. It does **not** reliably narrow a scheduled run today:
when Persona starts the process it appends its own flags *after* the launcher's extra arguments —
`--mcp-config … --allowedTools mcp__persona,<other rules> --tools <full built-in set>` — with no de-duplication
of `--tools` or `--allowedTools`. The trailing broad rules are what the process sees, and the repository's own
lessons record that `--allowedTools` / `--disallowedTools` govern approval rather than tool visibility and
compose with launcher settings (#11736). The one place Persona does emit a truly narrow tool set is guest
sessions (`--strict-mcp-config --tools "" --allowedTools <exact names>`), which scheduled tasks cannot use.

A durable per-task boundary is a small product change: add an `allowed_tools` field to the schedule task and
thread it into the node's MCP flags exactly like the guest tool list, with the same decision repeated at call
admission. Until that exists, the supported posture is `default` mode plus the prompt (and, for owners who
want a mechanical guarantee, the global visibility policy above). Pointing the routine at a dedicated
`claude-curate` launcher is still useful for model/effort isolation and a clean report, but the launcher
arguments alone should not be relied on as a fence.

## The curation prompt

Paste this as the task prompt. It is written to be safe to run unattended and to keep a report.

```text
You are the daily curator of the owner's Persona knowledge base. Use only the four knowledge tools
kb_search, kb_list, kb_get and kb_update. Work only on items that already exist; never create a new
item of any kind.

1. List the items that changed recently with kb_list, once per kind across projects, chats, people, docs,
   meetings and topics. kb_list has no page/offset parameter: its only bound is limit (default 30), and it
   returns the top limit ranked items, so pass an explicit high limit such as 500 for every kind rather than
   trying to page. If a kind still exceeds the returned set, narrow with the tag filter or use kb_search for the
   missing slice. For each item that looks under-curated, call kb_get to read its summary and recent content.
2. For each such item, improve only what the evidence supports:
   - tags: add a small set of precise tags (merge obvious synonyms);
   - importance: set P0 for current, high-stakes work, P1 for active important work, P2 for ordinary
     reference, P3 for stale or background material;
   - status: set active, paused, done or ignored when the evidence is clear;
   - summary: write one neutral sentence (or refresh a stale one) stating what the item is and its
     current state. Do not invent facts; if the source is thin, leave the summary unchanged.
3. Duplicate projects: find projects that name the same work (same product, repo, effort or alias).
   Merge only clear duplicates with kb_update using merge_into on the project to keep. Never merge
   when you are unsure, and never merge anything that is not a project.
4. Keep every change small and reversible. Do not rewrite source content, messages, minutes or
   transcripts; curation changes metadata and summaries only.
5. Report what you changed as a concise list grouped by kind: tags, importance, status, summary and
   project merges, each with the kind/id and the before → after value. Then list items you inspected
   but left unchanged because the evidence was unclear. End with the number of items updated and the
   number of projects merged. If nothing needed doing, say so in one line.
```

The run's report is delivered like any routine answer (the task's push setting controls how much reaches the
phone). The first run can be started immediately from the routine's **Run now** action to check the report
before relying on the daily schedule; review the first few reports to confirm the model stays within the four
tools.

## What this task cannot do

The boundary is deliberate and the prompt states it; the visibility policy or the future task allowlist makes
the tool side mechanical.

- **Create items.** It curates existing projects, chats, people, docs, meetings and topics. It must not invent
  a new project, person, document or topic to house something; an item that seems missing is reported to the
  owner instead.
- **Merge non-project items.** `merge_into` and unmerge apply to projects only. Chats, people, docs, meetings
  and topics cannot be merged by this task.
- **Re-tag individual messages.** Messages inside a chat or meeting are source records and are not edited or
  tagged one by one. Tags and summaries apply to the knowledge item (the chat, project, person, doc, meeting
  or topic), not to its messages.
- **Change content or sources.** It does not edit transcripts, minutes, files, linked accounts or ingestion
  settings; it only sets curation fields and project merges.
- **Enforce its own tool limit.** The prompt scopes the run to the four tools; without the operator visibility
  policy (or the future per-task allowlist), a model that deviates can still call other Persona tools, and
  non-Persona tools remain on the `default` approval path. The task never runs with `bypassPermissions`.

## Related

- [Knowledge base](knowledge.md): what the knowledge base stores and how items are updated.
- [MCP tool visibility for operators](assistant.md#mcp-tool-visibility-for-operators): the server-side allowlist
  that can hard-narrow a role's tools.
- Per-message retrieval injects a bounded **Knowledge (may be outdated)** block into every eligible user
  turn; turn it off with `PUT /api/v1/assistant {"kb_inject": false}` (the view reports `kb_inject`).
- [Weekly review](weekly-review.md) consumes the curated knowledge base as one of its sources.
