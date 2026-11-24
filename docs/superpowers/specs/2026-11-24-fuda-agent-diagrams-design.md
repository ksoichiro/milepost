# fuda agent diagrams design

Date: 2026-11-24

## 1. Goal

Agents explain flows, plans and numbers that read better as a picture than
as prose. The owner wants those replies drawn as diagrams and charts in the
web UI, much as chat products draw charts, without giving agent-written text
a way to run code in the page.

## 2. What the agents can send

Neither backend has a rich-content type to build on:

- Claude Code (`claude -p --output-format stream-json`) streams the content
  blocks of the Messages API: `text`, `thinking`, `tool_use`, `tool_result`
  and `image`. There is no HTML or chart block. Claude.ai artifacts are a
  feature of the claude.ai app, not of the CLI.
- Codex app-server completes items such as `agentMessage`, `reasoning`,
  `commandExecution`, `fileChange`, `mcpToolCall` and `webSearch`
  (`internal/agent/codex/translate.go` maps the ones fuda shows). None of
  them carries HTML or a chart.

So rich output has to travel inside the Markdown text, as a fenced code
block that the web UI interprets.

## 3. Decisions

### 3.1 Mermaid fences

A fenced code block with the language `mermaid` is drawn as a diagram.
Mermaid covers the cases that come up in agent replies: flowcharts,
sequence and state diagrams, Gantt charts, pie charts and bar and line
charts (`xychart-beta`). Both backends can write it with no change on their
side.

- The library loads on the first diagram (a dynamic import), so the entry
  bundle does not grow. The service worker precaches its chunks like the
  other assets, so diagrams also draw offline once the app was updated.
- Mermaid runs with `securityLevel: "strict"`, which escapes HTML in labels
  and drops click handlers.
- The SVG Mermaid returns is never inserted into the page. It is shown as an
  `<img>` with a `data:image/svg+xml` URL. A browser runs no script, event
  handler or external load inside an SVG image, so markup that got past
  Mermaid still cannot reach the page. Labels are drawn as SVG text
  (`htmlLabels: false`), because an image cannot use the page's fonts for
  HTML labels.
- The diagram follows the light or dark color scheme and is drawn again
  when it changes.
- While the library loads, and when the source does not render (a syntax
  error, or offline before the chunks were cached), the fence stays an
  ordinary code block. The rest of the reply renders as before. A drawn
  diagram keeps its source in a collapsed "Source" block under it.

### 3.2 Where diagrams are drawn

`Markdown` takes a `diagrams` flag. It is on for text agents write and the
owner reads:

- agent replies in the Agent tab and in every Ask chat (`AgentMarkdown`),
- comments on a task,
- Markdown files opened in the File tab.

It is off for the task description, which anyone edits in place in the
live Markdown editor, and for the other Markdown views (refine proposals,
permission plans).

### 3.3 Telling the agents

The instruction appended to every session (`internal/agent/ask_prompt.txt`,
sent to task sessions, chats and Ask about fuda on both backends) says that
fuda draws ```mermaid fences and does not render HTML.

### 3.4 HTML

Raw HTML stays unrendered. Rendering agent-written HTML, either isolated in
a sandboxed iframe or sanitized into the page, is a separate decision with
its own trade-offs and is not part of this design.
