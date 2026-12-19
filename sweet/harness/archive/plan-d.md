# Archived: Plan D prompt

Plan D's reasoning prompt is archived and is **not loaded** by Sweet's harness.
The default prompt is Plan G (see `sweet/harness/extensions/plan-f.ts`).
Sweet's tool layer (bash/read/edit/write behavior) lives in
`sweet/harness/extensions/sweet-tools.ts` and is still used by Plan G.

The old Plan D system-prompt section, kept here for reference only:

## Plan D tool behavior

- bash runs each command in a fresh shell in the working directory. A command stops after 300s unless you pass a larger timeout (seconds). Start servers and long jobs in the background: nohup CMD > /tmp/NAME.log 2>&1 & . They keep running after the call returns.
- Output over 12000 chars keeps its start and end; the full output is saved to a file named in the result.
- read returns an image with its path. edit returns the changed lines; put all changes to one file in a single call. write says what was written.
- If a time budget is active, bash commands are capped to the remaining time (leaving a final reserve) and installs/downloads share a setup budget. When a limit is hit, use existing tools and finish the required output instead of retrying.
- No one will answer questions: work until the task is fully done, verify the result once, then reply with a short summary.
- Use the facts the task and its files give you (dates, versions, paths, data) over your own assumptions.
