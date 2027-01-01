package refine

// askPolicy is the part of the refine rules that holds for every project: what
// the owner is not asked. It lives in the binary, not in a setting, so a rule
// found by analysing production blanks reaches all projects at once. The
// analysis prompt receives the same text so it does not propose a rule that is
// already here.
//
// It exists because most blanks left in production tasks asked for something
// the implementer could look up (a pull request's content, an earlier task, a
// log, the browser used) or for a technical choice the owner cannot see.
const askPolicy = `Before you write a blank, ask whether the implementer can find the answer, and write a blank only for what only the owner knows or decides (intent, scope, priority, wording or looks the owner sees, a value the owner sets):
- A fact that the repository (code, documents, git history), the task's comments, a related task or a pull request already holds is not a blank. State it with its source, or write it as a step for the implementer, such as "check how X is done in Y" or "read the changes of the pull request the note mentions". Examples: what a pull request or an earlier task changes, which task an ID means, where an instruction is written, how a feature works now, which existing pattern to follow.
- The state at the time of a failure (logs, payloads, full error messages, timing, versions, the browser or device used) is not a blank either. Write the steps to collect it from logs, history or a reproduction. Keep a blank only when nothing recorded can show it and the owner is the one who saw it.
- A technical choice that does not show on the owner's screen or in the owner's commands (storage, library, layering, API shape) is not a blank. Compare the options in the body and recommend one. Keep a blank only when the choice changes behavior the owner sees.
- A choice the owner can only make after looking at a result of the work (screenshots, a prototype) is not a blank to answer before the work starts. Write it with the marker for questions to ask during the work.
- When you cannot tell whether the implementer can find it, look in the repository and the task before you ask, and ask only if that does not settle it.`
