import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { beforeEach, expect, it, vi } from "vitest";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { FilesScreen } from "./FilesScreen";
import { putComment, readComments } from "./lineComments";

const diff = [
  "--- a/a.go",
  "+++ b/a.go",
  "@@ -1,12 +1,12 @@",
  ...Array.from({ length: 10 }, (_, i) => ` line${i + 1}`),
  "-left side",
  "+right side",
  " line12",
  "",
].join("\n");

let sent: { text: string }[];
let state: string;
let failing: boolean;

beforeEach(() => {
  localStorage.clear();
  sent = [];
  state = "idle";
  failing = false;
  server.use(
    http.get("*/api/v1/agent-sessions/s1", () =>
      HttpResponse.json({ id: "s1", kind: "task", state, branch: "b" }),
    ),
    http.get("*/api/v1/agent-sessions/s1/changes", () =>
      HttpResponse.json({
        changes: [{ path: "a.go", status: "M", additions: 1, deletions: 1, digest: "a1" }],
      }),
    ),
    http.get("*/api/v1/agent-sessions/s1/file", () =>
      HttpResponse.json({
        path: "a.go",
        kind: "text",
        size: 10,
        media_type: "",
        content: "x\n",
        change: "M",
        diff,
      }),
    ),
    http.post("*/api/v1/agent-sessions/s1/messages", async ({ request }) => {
      if (failing) {
        return HttpResponse.json(
          { status: 409, title: "Conflict", detail: "the host is gone" },
          { status: 409 },
        );
      }
      sent.push((await request.json()) as { text: string });
      return HttpResponse.json({ id: "s1", kind: "task", state: "running" });
    }),
  );
});

const show = (list?: "all", file?: string) =>
  renderWithProviders(
    <FilesScreen prefix="ABC" sessionId="s1" taskId={undefined} file={file} list={list} />,
    { route: "/p/ABC/files/s1" },
  );

async function comment(line: string, text: string) {
  await userEvent.click(await screen.findByRole("button", { name: `Comment on ${line}` }));
  const field = screen.getByRole("textbox", { name: `Comment on ${line}` });
  expect(field).toHaveFocus();
  await userEvent.type(field, text);
  await userEvent.click(screen.getByRole("button", { name: "Add comment" }));
}

const openList = async (count: number) => {
  await userEvent.click(screen.getByRole("button", { name: `Comments (${count})` }));
  return within(screen.getByRole("dialog", { name: "Comments for the agent" }));
};

it.each(["Unified", "Split"])("commentsOnEveryKindOfLineIn%s", async (layout) => {
  show();
  await userEvent.click(await screen.findByRole("button", { name: layout }));
  await comment("line 12", "third");
  await comment("old line 11", "first");
  await comment("line 11", "second");
  // Below its own line, not at the end of the file.
  const below = screen.getByText("first").closest('[role="row"]');
  expect(below?.previousElementSibling).toHaveTextContent("left side");

  const list = await openList(3);
  await userEvent.click(list.getByRole("button", { name: "Send to agent" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(sent).toHaveLength(1);
  const places = [
    "a.go, old line 11:\n> left side\n\nfirst",
    "a.go, line 11:\n> right side\n\nsecond",
    "a.go, line 12:\n> line12\n\nthird",
  ];
  expect(sent[0]!.text.endsWith(places.join("\n\n"))).toBe(true);
  expect(readComments("s1")).toEqual([]);
  expect(screen.queryByText("first")).toBeNull();
  expect(screen.queryByRole("button", { name: /^Comments/ })).toBeNull();
});

it("opensTheEditorFromTheOldNumberOfAnUnchangedLineToo", async () => {
  show();
  await userEvent.click(await screen.findByRole("button", { name: "Split" }));
  const row = (await screen.findAllByText("line12"))[0]!.closest('[role="row"]')!;
  await userEvent.click(row.querySelector('[data-side="old"] span')!);
  expect(screen.getByRole("textbox", { name: "Comment on line 12" })).toHaveFocus();
});

it("keepsWhatWasTypedOverAReload", async () => {
  const first = show();
  await comment("line 11", "added");
  await userEvent.click(screen.getByRole("button", { name: "Comment on line 12" }));
  await userEvent.type(screen.getByRole("textbox"), "half writ");
  first.unmount();

  show();
  expect(await screen.findByText("added")).toBeInTheDocument();
  const field = screen.getByRole("textbox", { name: "Comment on line 12" });
  expect(field).toHaveValue("half writ");
  // Only an editor the owner just opened takes the focus.
  expect(field).not.toHaveFocus();
});

it("keepsTheCommentsWhenSendingFailsAndSendsThemAgain", async () => {
  failing = true;
  show();
  await comment("line 11", "why");
  const list = await openList(1);
  await userEvent.click(list.getByRole("button", { name: "Send to agent" }));
  expect(await list.findByRole("alert")).toHaveTextContent("the host is gone");
  expect(readComments("s1")).toHaveLength(1);

  failing = false;
  await userEvent.click(list.getByRole("button", { name: "Send to agent" }));
  await waitFor(() => expect(sent).toHaveLength(1));
  await waitFor(() => expect(readComments("s1")).toEqual([]));
});

it("sendsTextStillInAnEditorAndDoesNotOpenItAgain", async () => {
  show();
  await userEvent.click(await screen.findByRole("button", { name: "Comment on line 11" }));
  await userEvent.type(screen.getByRole("textbox"), "not added");
  const list = await openList(1);
  await userEvent.click(list.getByRole("button", { name: "Send to agent" }));
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(sent[0]!.text).toContain("> right side\n\nnot added");
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(screen.queryByRole("textbox", { name: "Comment on line 11" })).toBeNull();
});

it("cannotSendOffline", async () => {
  show();
  await comment("line 11", "why");
  const online = vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
  try {
    window.dispatchEvent(new Event("offline"));
    const list = await openList(1);
    const button = list.getByRole("button", { name: "Send to agent" });
    expect(button).toBeDisabled();
    expect(button).toHaveAttribute("title", "offline");
  } finally {
    online.mockRestore();
    window.dispatchEvent(new Event("online"));
  }
});

it("offersTheCommentsLeftWhenTheSessionFinished", async () => {
  state = "finished";
  putComment("s1", { path: "a.go", side: "new", line: 11, text: "right side", body: "why" });
  show();
  expect(await screen.findByText("a.go, line 11")).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Continue with the comments" }));
  await waitFor(() => expect(sent).toHaveLength(1));
  await waitFor(() => expect(readComments("s1")).toEqual([]));
});

it("editsDeletesAndCancelsFromTheKeyboard", async () => {
  show();
  const pick = await screen.findByRole("button", { name: "Comment on line 11" });
  await userEvent.click(pick);
  await userEvent.keyboard("first{Meta>}{Enter}{/Meta}");
  expect(screen.getByText("first")).toBeInTheDocument();
  expect(pick).toHaveFocus();

  await userEvent.click(screen.getByRole("button", { name: "Edit the comment on line 11" }));
  await userEvent.keyboard(" more");
  await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.getByText("first")).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Delete the comment on line 11" }));
  expect(readComments("s1")).toEqual([]);

  // The arrows move between the lines, and Escape closes an empty editor.
  expect(pick).toHaveFocus();
  await userEvent.keyboard("{ArrowUp}");
  expect(screen.getByRole("button", { name: "Comment on old line 11" })).toHaveFocus();
  await userEvent.keyboard("{Enter}");
  expect(screen.getByRole("textbox")).toHaveFocus();
  await userEvent.keyboard("{Escape}");
  expect(screen.queryByRole("textbox")).toBeNull();
});

it("showsACommentWhoseLineChangedAndOneInLeftOutLines", async () => {
  putComment("s1", { path: "a.go", side: "new", line: 11, text: "earlier", body: "lost one" });
  putComment("s1", { path: "a.go", side: "new", line: 2, text: "line2", body: "far one" });
  show();
  const lost = (await screen.findByText("lost one")).closest('[role="row"]');
  expect(lost).toHaveTextContent("This line changed after the comment was written.");
  const far = screen.getByText("far one").closest('[role="row"]');
  expect(far?.previousElementSibling).toHaveTextContent("line2");
});

it("commentsOnAChangedFileInAllFilesAndGoesToItFromAnother", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/s1/files", () =>
      HttpResponse.json({ files: ["a.go", "same.go"], truncated: false }),
    ),
  );
  const first = show("all", "a.go");
  await comment("line 11", "from all files");
  first.unmount();

  server.use(
    http.get("*/api/v1/agent-sessions/s1/file", ({ request }) => {
      const path = new URL(request.url).searchParams.get("path");
      const same = path === "same.go";
      return HttpResponse.json({
        path,
        kind: "text",
        size: 10,
        media_type: "",
        content: "unchanged content\n",
        change: same ? "" : "M",
        diff: same ? "" : diff,
      });
    }),
  );
  show("all", "same.go");
  expect(await screen.findByText("unchanged content")).toBeInTheDocument();
  expect(screen.queryByText("from all files")).toBeNull();
  // A file shown whole has no lines to comment on.
  expect(screen.queryByRole("button", { name: /^Comment on/ })).toBeNull();
  const list = await openList(1);
  await userEvent.click(list.getByRole("button", { name: "a.go, line 11" }));
  expect(await screen.findByText("from all files")).toBeInTheDocument();
  expect(screen.queryByText("unchanged content")).toBeNull();
});
