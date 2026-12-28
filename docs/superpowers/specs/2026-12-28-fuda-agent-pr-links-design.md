# Agent toolbar pull request links

Show every pull request recorded on the task in the Agent toolbar, using the
existing status icon and PR number. Include reference, merged and closed pull
requests regardless of the selected session or its state. Keep the existing
session-based Finish and Merge and finish selection unchanged.

Use the toolbar's wrapping layout at narrow widths. Each link opens GitHub in
a new tab and identifies its full URL and status in its title. Refresh GitHub
status when a nonempty toolbar mounts or reconnects, as the Detail tab does.
Poll the task every five seconds while the toolbar is mounted so newly recorded
pull requests appear even before the agent's turn ends. Existing watched PR
polling continues to supply status updates.

## How the owner uses it

Open a task's Agent tab. PR numbers and status icons appear in the session
toolbar above the conversation. Press a number to inspect its changes on GitHub
in a new tab, then return to milepost to continue the conversation or merge.
All recorded PRs appear, including references that are not merge candidates.
No PR links appear when the task has none. Conversation scrolling keeps the
toolbar visible and narrow layouts wrap the links.
