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
  (Mermaid's HTML label plugin is not registered), because an image cannot
  use the page's fonts for HTML labels.
- The diagram follows the light or dark color scheme and is drawn again
  when it changes.
- While the library loads, the fence stays an ordinary code block. When the
  source does not render (a syntax error, or the library cannot load:
  offline before the chunks were cached, or a page left open across a
  deploy), the code block stays and a short note above it says "Could not
  draw this diagram", so a failure is not mistaken for a plain code block.
  The reason (the exception) goes to the browser console as a warning. The
  rest of the reply renders as before. A drawn diagram keeps its source in a
  collapsed "Source" block under it.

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
fuda draws ```mermaid fences and ```html fences (3.4), and how to choose
between them by what is being explained:

- Relations, call order, state transitions, schedules, data models and
  numbers compared by a measure: Mermaid.
- Subjects whose shape, position, count or proportion carries the meaning
  (a physics or maths concept, a memory or data layout, a screen layout, a
  timeline to scale): a purpose-drawn inline SVG in an ```html fence.
  Boxes joined by arrows cannot show "two electrons on the inner shell,
  eight on the next", a picture can.

For such an illustration it adds short drawing rules: an `<svg viewBox=...>`
at 100% width so it stays readable at phone width, colours from the theme
variables (`var(--fg)`, `var(--accent)`, ...) so it reads in light and dark,
a legend or a short caption with little text inside the picture, and inline
script is fine for generating repeated marks such as dots or ticks.

Choosing by subject replaced "prefer Mermaid for anything it can draw".
That rule made agents force shaped concepts into flowcharts, because
Mermaid can draw boxes for anything.

### 3.4 HTML

A fenced code block with the language `html` is drawn in a sandboxed
iframe, for illustrations and the cases Mermaid cannot express. Sanitizing agent HTML into the
page was rejected: the iframe keeps whatever the agent writes away from the
page instead of trusting a filter.

- `<iframe sandbox="allow-scripts" srcdoc=...>` with no `allow-same-origin`.
  The frame has an opaque origin, so its scripts cannot reach the page, the
  token, `localStorage`, cookies or the API. Without `allow-forms`,
  `allow-popups` and `allow-top-navigation` it cannot submit, open or
  navigate anything either.
- The srcdoc starts with a `<meta http-equiv="Content-Security-Policy">`
  (`default-src 'none'; script-src 'unsafe-inline'; style-src
  'unsafe-inline'; img-src data:; form-action 'none'; base-uri 'none'`).
  The server sends no CSP header, and a header on the page would not
  govern a srcdoc frame anyway. Loads that break the policy only log a
  console warning, the rest of the reply still renders.
- Scope is the same as 3.2 (the `diagrams` flag). An empty fence stays an
  ordinary code block, and a drawn block keeps its source in a collapsed
  "Source" block under it.
- Height: a script fuda appends to the srcdoc posts the body height to the
  page with `postMessage`. The page accepts a message only when
  `event.source` is that iframe's `contentWindow` (the origin is `"null"`,
  so it cannot tell frames apart). The frame is capped at 80% of the
  viewport height and scrolls inside.
- Theme: the CSS variables of `tokens.css` that are set at that moment
  (`--bg`, `--fg`, `--accent`, ...) are copied into the srcdoc with
  `color-scheme`, and the body uses them. A change of theme rebuilds the
  srcdoc, with the same subscription the Mermaid block uses. The agent can
  use `var(--accent)` and so on to follow the theme.
- No chart library is bundled. External loads are blocked, so the agent
  writes plain HTML, CSS, inline script, SVG or canvas. Bundling a library
  (Chart.js, say) is a separate task if Mermaid plus plain HTML proves not
  enough, because every frame would carry the whole library.
- The agent instruction (3.3) says that `html` fences are drawn in an
  isolated frame without network access, and that they are the choice for
  illustrations of shaped subjects and for what Mermaid cannot express
  (custom layouts, mock-ups, interactive widgets), while relations and
  flows stay in Mermaid.
