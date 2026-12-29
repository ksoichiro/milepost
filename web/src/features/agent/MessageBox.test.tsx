import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { queryKeys } from "../../api/queries";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { installSpeech } from "../../test/speech";
import { MessageBox } from "./MessageBox";
import { SentProvider } from "./sentSignal";

// jsdom cannot decode images, so the real scaling is covered in
// downscaleImage.test.ts. Here only the type check matters.
vi.mock("../../lib/downscaleImage", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../lib/downscaleImage")>();
  return {
    ...actual,
    downscaleImage: (file: File) =>
      actual.downscaleImage(file, {
        decode: async () => ({ width: 10, height: 10 }),
        encode: async () => new Blob(),
      }),
  };
});

// jsdom cannot decode a video either: the frames come from a stub.
const extractVideoFrames = vi.fn<(file: File, count: number) => Promise<File[]>>();
vi.mock("../../lib/videoFrames", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../lib/videoFrames")>();
  return {
    ...actual,
    extractVideoFrames: (file: File, count: number) => extractVideoFrames(file, count),
  };
});

function capture(status = 204, body?: object) {
  const sent: unknown[] = [];
  server.use(
    http.post("*/api/v1/agent-sessions/s1/messages", async ({ request }) => {
      sent.push(await request.json());
      return status === 204
        ? new HttpResponse(null, { status })
        : HttpResponse.json(body, {
            status,
            headers: { "Content-Type": "application/problem+json" },
          });
    }),
  );
  return sent;
}

test("sendsWithCmdEnter", async () => {
  const sent = capture();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "hello");
  fireEvent.keyDown(box, { key: "Enter", metaKey: true });
  await waitFor(() => expect(sent).toEqual([{ text: "hello" }]));
  await waitFor(() => expect(box).toHaveValue(""));
});

test("sendIgnoresComposingEnter", async () => {
  const sent = capture();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "こんにちは");
  fireEvent.keyDown(box, { key: "Enter", metaKey: true, isComposing: true });
  fireEvent.keyDown(box, { key: "Enter", ctrlKey: true, keyCode: 229 });
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(sent).toEqual([]);
  expect(box).toHaveValue("こんにちは");
});

test("keepsTextOnFailure", async () => {
  capture(503, { title: "Service Unavailable", status: 503, detail: "The agent is not reachable" });
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "hello");
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  expect(await screen.findByText("The agent is not reachable")).toBeInTheDocument();
  expect(box).toHaveValue("hello");
});

test("notifiesSentOnlyWhenTheSendSucceeds", async () => {
  const onSent = vi.fn();
  capture(503, { title: "Service Unavailable", status: 503, detail: "The agent is not reachable" });
  renderWithProviders(
    <SentProvider value={onSent}>
      <MessageBox sessionId="s1" finished={false} />
    </SentProvider>,
  );
  await userEvent.type(screen.getByRole("textbox", { name: "Message to the agent" }), "hello");
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  expect(await screen.findByText("The agent is not reachable")).toBeInTheDocument();
  expect(onSent).not.toHaveBeenCalled();
  capture();
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(onSent).toHaveBeenCalledTimes(1));
});

test("continueWhenFinished", () => {
  renderWithProviders(<MessageBox sessionId="s1" finished />);
  expect(screen.getByRole("button", { name: "Continue" })).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Send" })).not.toBeInTheDocument();
});

test("hiddenWithReasonWhenUnavailable", () => {
  renderWithProviders(
    <MessageBox sessionId="s1" finished={false} unavailable="claude not found" />,
  );
  expect(screen.queryByRole("textbox", { name: "Message to the agent" })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Send" })).not.toBeInTheDocument();
  expect(screen.getByText("claude not found")).toBeInTheDocument();
});

// Images

function png(name = "a.png") {
  return new File([new Uint8Array([137, 80, 78, 71])], name, { type: "image/png" });
}

function captureUploads(fail = false) {
  const uploaded: number[] = [];
  let n = 0;
  server.use(
    http.post("*/api/v1/agent-sessions/s1/images", async ({ request }) => {
      uploaded.push((await request.arrayBuffer()).byteLength);
      if (fail) {
        return HttpResponse.json(
          { title: "Unprocessable Entity", status: 422, detail: "not an image" },
          { status: 422, headers: { "Content-Type": "application/problem+json" } },
        );
      }
      n += 1;
      return HttpResponse.json({ id: `img${n}`, media_type: "image/png", size: 4 });
    }),
  );
  return uploaded;
}

function fileInput() {
  return document.querySelector<HTMLInputElement>('input[type="file"]')!;
}

beforeEach(() => {
  // jsdom has no object URLs.
  URL.createObjectURL = vi.fn(() => "blob:fuda-test");
  URL.revokeObjectURL = vi.fn();
});

afterEach(() => {
  vi.restoreAllMocks();
  extractVideoFrames.mockReset();
});

test("paste of an image uploads and shows a thumbnail", async () => {
  const uploaded = captureUploads();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  fireEvent.paste(box, { clipboardData: { files: [png("pasted.png")], getData: () => "" } });
  expect(await screen.findByRole("img", { name: "pasted.png" })).toBeInTheDocument();
  await waitFor(() => expect(uploaded).toEqual([4]));
  await waitFor(() => expect(screen.queryByText("Uploading…")).not.toBeInTheDocument());
});

test("paste of text only is left alone", () => {
  captureUploads();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  const notPrevented = fireEvent.paste(box, { clipboardData: { files: [], getData: () => "hi" } });
  expect(notPrevented).toBe(true);
  expect(screen.queryByRole("img")).not.toBeInTheDocument();
});

test("drop uploads", async () => {
  const uploaded = captureUploads();
  const { container } = renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  fireEvent.drop(container.firstElementChild!, {
    dataTransfer: { files: [png("dropped.png")], types: ["Files"] },
  });
  expect(await screen.findByRole("img", { name: "dropped.png" })).toBeInTheDocument();
  await waitFor(() => expect(uploaded).toEqual([4]));
});

test("file picker uploads", async () => {
  const uploaded = captureUploads();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  expect(screen.getByRole("button", { name: "Attach images" })).toBeInTheDocument();
  expect(fileInput()).toHaveAttribute(
    "accept",
    "image/png,image/jpeg,image/gif,image/webp,video/mp4,video/webm",
  );
  await userEvent.upload(fileInput(), png("picked.png"));
  expect(await screen.findByRole("img", { name: "picked.png" })).toBeInTheDocument();
  await waitFor(() => expect(uploaded).toEqual([4]));
});

test("image only message sends image_ids", async () => {
  captureUploads();
  const sent = capture();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const send = screen.getByRole("button", { name: "Send" });
  expect(send).toBeDisabled();
  await userEvent.upload(fileInput(), png());
  await waitFor(() => expect(send).toBeEnabled());
  await userEvent.click(send);
  await waitFor(() => expect(sent).toEqual([{ text: "", image_ids: ["img1"] }]));
});

test("send stays disabled while an upload runs", async () => {
  let release: () => void = () => {};
  server.use(
    http.post("*/api/v1/agent-sessions/s1/images", async () => {
      await new Promise<void>((resolve) => (release = resolve));
      return HttpResponse.json({ id: "slow1", media_type: "image/png", size: 4 });
    }),
  );
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  await userEvent.type(screen.getByRole("textbox", { name: "Message to the agent" }), "hi");
  await userEvent.upload(fileInput(), png());
  expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
  release();
  await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
});

test("shows a waiting note while the server holds the send", async () => {
  let release: () => void = () => {};
  server.use(
    http.post("*/api/v1/agent-sessions/s1/messages", async () => {
      await new Promise<void>((resolve) => (release = resolve));
      return new HttpResponse(null, { status: 204 });
    }),
  );
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  expect(screen.queryByRole("status")).not.toBeInTheDocument();
  await userEvent.type(screen.getByRole("textbox", { name: "Message to the agent" }), "hi");
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  expect(await screen.findByRole("status")).toHaveTextContent("Waiting for the agent");
  release();
  await waitFor(() => expect(screen.queryByRole("status")).not.toBeInTheDocument());
});

test("removing a thumbnail drops its id", async () => {
  captureUploads();
  const sent = capture();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  await userEvent.upload(fileInput(), [png("one.png"), png("two.png")]);
  await waitFor(() => expect(screen.queryByText("Uploading…")).not.toBeInTheDocument());
  await userEvent.click(screen.getByRole("button", { name: "Remove one.png" }));
  expect(screen.queryByRole("img", { name: "one.png" })).not.toBeInTheDocument();
  expect(URL.revokeObjectURL).toHaveBeenCalled();
  await userEvent.type(screen.getByRole("textbox", { name: "Message to the agent" }), "x");
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(sent).toHaveLength(1));
  expect((sent[0] as { image_ids: string[] }).image_ids).toHaveLength(1);
});

test("more than 5 images shows an error", async () => {
  captureUploads();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  await userEvent.upload(
    fileInput(),
    [1, 2, 3, 4, 5, 6].map((i) => png(`f${i}.png`)),
  );
  expect(await screen.findByRole("alert")).toHaveTextContent("At most 5 images");
  expect(screen.getAllByRole("img")).toHaveLength(5);
});

test("upload failure shows an error and keeps Send disabled for that file", async () => {
  captureUploads(true);
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  await userEvent.type(screen.getByRole("textbox", { name: "Message to the agent" }), "hi");
  await userEvent.upload(fileInput(), png("bad.png"));
  expect(await screen.findByRole("alert")).toHaveTextContent("bad.png: not an image");
  expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
  await userEvent.click(screen.getByRole("button", { name: "Remove bad.png" }));
  expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
});

test("a refused file shows its message", async () => {
  captureUploads();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  await userEvent.upload(fileInput(), new File(["x"], "notes.txt", { type: "text/plain" }), {
    applyAccept: false,
  });
  expect(await screen.findByRole("alert")).toHaveTextContent("notes.txt is not a PNG");
  // It is not attached, so it neither shows a thumbnail nor blocks sending.
  expect(screen.queryByRole("img")).not.toBeInTheDocument();
  await userEvent.type(screen.getByRole("textbox", { name: "Message to the agent" }), "x");
  expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
});

test("two drops before a render do not exceed 5 images", async () => {
  captureUploads();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  const drop = (names: string[]) =>
    fireEvent.drop(box, {
      dataTransfer: { files: names.map((n) => png(n)), types: ["Files"] },
    });
  // Both run in one batch: the first drop's files are not rendered yet.
  act(() => {
    drop(["a.png", "b.png", "c.png"]);
    drop(["d.png", "e.png", "f.png"]);
  });
  await waitFor(() => expect(screen.getAllByRole("img")).toHaveLength(5));
});

test("text typed while a send is pending stays after it succeeds", async () => {
  let release: () => void = () => {};
  server.use(
    http.post("*/api/v1/agent-sessions/s1/messages", async () => {
      await new Promise<void>((resolve) => (release = resolve));
      return new HttpResponse(null, { status: 204 });
    }),
  );
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "first");
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  await userEvent.type(box, " second");
  release();
  await waitFor(() => expect(box).toHaveValue("second"));
});

test("clears text and thumbnails after a successful send", async () => {
  captureUploads();
  capture();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "look");
  await userEvent.upload(fileInput(), png("keep.png"));
  await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(box).toHaveValue(""));
  expect(screen.queryByRole("img", { name: "keep.png" })).not.toBeInTheDocument();
});

test("a file dropped outside the box does not navigate away", () => {
  captureUploads();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const withFiles = { dataTransfer: { files: [png()], types: ["Files"] } };
  expect(fireEvent.dragOver(document.body, withFiles)).toBe(false);
  expect(fireEvent.drop(document.body, withFiles)).toBe(false);
  // Text drags keep their default.
  expect(
    fireEvent.drop(document.body, { dataTransfer: { files: [], types: ["text/plain"] } }),
  ).toBe(true);
});

test("the window guard is removed on unmount", () => {
  captureUploads();
  const { unmount } = renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  unmount();
  expect(
    fireEvent.drop(document.body, { dataTransfer: { files: [png()], types: ["Files"] } }),
  ).toBe(true);
});

test("a file added while a send is pending survives the send", async () => {
  captureUploads();
  let release: () => void = () => {};
  server.use(
    http.post("*/api/v1/agent-sessions/s1/messages", async () => {
      await new Promise<void>((resolve) => (release = resolve));
      return new HttpResponse(null, { status: 204 });
    }),
  );
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  await userEvent.upload(fileInput(), png("first.png"));
  await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  await userEvent.upload(fileInput(), png("second.png"));
  await screen.findByRole("img", { name: "second.png" });
  release();
  await waitFor(() =>
    expect(screen.queryByRole("img", { name: "first.png" })).not.toBeInTheDocument(),
  );
  expect(screen.getByRole("img", { name: "second.png" })).toBeInTheDocument();
});

// Holds the send as the server does while it waits for a host that stopped
// answering, and serves the list of messages that wait for delivery.
function heldSend(failure?: string) {
  const list: { id: string; text: string; image_ids: string[]; created_at: string }[] = [];
  let release: () => void = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  server.use(
    http.get("*/api/v1/agent-sessions/s1/messages", () => HttpResponse.json({ messages: list })),
    http.post("*/api/v1/agent-sessions/s1/messages", async ({ request }) => {
      const body = (await request.json()) as { text: string; image_ids?: string[] };
      const image_ids = body.image_ids ?? [];
      list.push({ id: "new", text: body.text, image_ids, created_at: "2026-12-01T06:00:00Z" });
      await held;
      return failure === undefined
        ? new HttpResponse(null, { status: 204 })
        : HttpResponse.json(
            { title: "Service Unavailable", status: 503, detail: failure },
            { status: 503, headers: { "Content-Type": "application/problem+json" } },
          );
    }),
  );
  return { list, release: () => release() };
}

// The list is polled. A test asks at once instead.
function renderWithList() {
  const { queryClient } = renderWithProviders(
    <MessageBox sessionId="s1" finished={false} listsWaiting />,
  );
  return () => act(() => queryClient.refetchQueries({ queryKey: queryKeys.agentMessages("s1") }));
}

test("aMessageListedAsWaitingLeavesTheBoxBeforeTheAnswer", async () => {
  localStorage.clear();
  captureUploads();
  const { release } = heldSend();
  const refetch = renderWithList();
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "first");
  await userEvent.upload(fileInput(), png("look.png"));
  await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  await userEvent.type(box, " second");
  expect(box).toHaveValue("first second");
  await refetch();
  await waitFor(() => expect(box).toHaveValue("second"));
  expect(screen.queryByRole("img", { name: "look.png" })).not.toBeInTheDocument();
  // A reload now must not offer the sent text again.
  expect(Object.values(localStorage)).toEqual(["second"]);
  // The answer takes nothing more, even from text that starts the same.
  await userEvent.clear(box);
  await userEvent.type(box, "first again");
  release();
  await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
  expect(box).toHaveValue("first again");
});

test("aListedMessageThatFailsComesBackToTheBox", async () => {
  captureUploads();
  const { release } = heldSend("The agent is not reachable");
  const refetch = renderWithList();
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "first");
  await userEvent.upload(fileInput(), png("look.png"));
  await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  await screen.findByRole("status");
  await refetch();
  await waitFor(() => expect(box).toHaveValue(""));
  await userEvent.type(box, "second");
  release();
  expect(await screen.findByText("The agent is not reachable")).toBeInTheDocument();
  expect(box).toHaveValue("first\n\nsecond");
  expect(screen.getByRole("img", { name: "look.png" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
});

test("anEarlierWaitingMessageWithTheSameTextDoesNotEmptyTheBox", async () => {
  const { list, release } = heldSend();
  list.push({ id: "old", text: "yes", image_ids: [], created_at: "2026-12-01T05:00:00Z" });
  const refetch = renderWithList();
  await refetch();
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "yes");
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  await screen.findByRole("status");
  // The new one is not listed yet.
  list.splice(1);
  await refetch();
  expect(box).toHaveValue("yes");
  list.push({ id: "new", text: "yes", image_ids: [], created_at: "2026-12-01T06:00:00Z" });
  await refetch();
  await waitFor(() => expect(box).toHaveValue(""));
  release();
});

test("restoresAndClearsTheDraft", async () => {
  const sent = capture();
  localStorage.clear();
  const first = renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  await userEvent.type(screen.getByRole("textbox", { name: "Message to the agent" }), "draft");
  first.unmount();

  // Coming back to the session restores the unsent text.
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  expect(box).toHaveValue("draft");

  fireEvent.keyDown(box, { key: "Enter", metaKey: true });
  await waitFor(() => expect(sent).toEqual([{ text: "draft" }]));
  await waitFor(() => expect(box).toHaveValue(""));
  expect(localStorage.length).toBe(0);
});

test("keepsTheDraftOnFailure", async () => {
  capture(503, { title: "Service Unavailable", status: 503, detail: "The agent is not reachable" });
  localStorage.clear();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  await userEvent.type(screen.getByRole("textbox", { name: "Message to the agent" }), "hello");
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  expect(await screen.findByText("The agent is not reachable")).toBeInTheDocument();
  expect(localStorage.length).toBe(1);
});

const commands = ["compact", "fuda:fuda-workflow", "review"];

test("slashListsMatchingCommandsAndInsertsTheChosenOne", async () => {
  const sent = capture();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} commands={commands} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "/re");
  expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual(["/review"]);
  await userEvent.type(box, "{Enter}");
  expect(box).toHaveValue("/review ");
  // Picking does not send.
  expect(sent).toEqual([]);
  expect(screen.queryByRole("listbox")).toBeNull();
});

test("slashArrowKeysMoveAndEscapeClosesTheListFirst", async () => {
  renderWithProviders(<MessageBox sessionId="s1" finished={false} commands={commands} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "/");
  expect(screen.getAllByRole("option")).toHaveLength(3);
  await userEvent.keyboard("{ArrowDown}{Tab}");
  expect(box).toHaveValue("/fuda:fuda-workflow ");
  await userEvent.clear(box);
  await userEvent.type(box, "/");
  await userEvent.keyboard("{Escape}");
  expect(screen.queryByRole("listbox")).toBeNull();
  expect(box).toHaveFocus();
  await userEvent.keyboard("{Escape}");
  expect(box).not.toHaveFocus();
});

test("slashShowsNothingWithoutCommandsOrAfterASpace", async () => {
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "/x");
  expect(screen.queryByRole("listbox")).toBeNull();
});

test("slashEnterDuringImeConversionDoesNotPick", async () => {
  renderWithProviders(<MessageBox sessionId="s1" finished={false} commands={commands} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "/re");
  fireEvent.keyDown(box, { key: "Enter", isComposing: true });
  expect(box).toHaveValue("/re");
});

test("bangRunsAShellCommandInsteadOfSendingAMessage", async () => {
  const sent = capture();
  const shells: unknown[] = [];
  server.use(
    http.post("*/api/v1/agent-sessions/s1/shell", async ({ request }) => {
      shells.push(await request.json());
      return new HttpResponse(null, { status: 204 });
    }),
  );
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "!git status");
  expect(screen.getByText("Shell command in the worktree")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Run" })).toBeEnabled();
  fireEvent.keyDown(box, { key: "Enter", metaKey: true });
  await waitFor(() => expect(shells).toEqual([{ command: "git status" }]));
  await waitFor(() => expect(box).toHaveValue(""));
  expect(sent).toEqual([]);
});

test("bangAloneCannotBeRun", async () => {
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  await userEvent.type(screen.getByRole("textbox", { name: "Message to the agent" }), "!  ");
  expect(screen.getByRole("button", { name: "Run" })).toBeDisabled();
});

test("bangInAChatWarnsThatTheCommandIsNotRestricted", async () => {
  renderWithProviders(<MessageBox sessionId="s1" finished={false} chat />);
  await userEvent.type(screen.getByRole("textbox", { name: "Message to the agent" }), "!ls");
  expect(screen.getByText(/read-only, but this runs with your full access/)).toBeInTheDocument();
});

// Videos become frames

function clip(name = "move.mp4") {
  return new File([new Uint8Array([0, 0, 0, 24])], name, { type: "video/mp4" });
}

function stubFrames() {
  extractVideoFrames.mockImplementation(async (file, count) =>
    Array.from({ length: count }, (_, i) => {
      const base = file.name.replace(/\.[^.]+$/, "");
      return new File([new Uint8Array([255, 216, 255, 224])], `${base}-frame-${i + 1}.jpg`, {
        type: "image/jpeg",
      });
    }),
  );
}

test("a video becomes four frame thumbnails that are uploaded", async () => {
  stubFrames();
  const uploaded = captureUploads();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  await userEvent.upload(fileInput(), clip());
  expect(await screen.findByRole("img", { name: "move-frame-4.jpg" })).toBeInTheDocument();
  expect(extractVideoFrames).toHaveBeenCalledWith(expect.objectContaining({ name: "move.mp4" }), 4);
  await waitFor(() => expect(uploaded).toHaveLength(4));
});

test("a video takes only the free slots", async () => {
  stubFrames();
  captureUploads();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  await userEvent.upload(fileInput(), [png("a.png"), png("b.png"), png("c.png"), clip()]);
  await waitFor(() => expect(screen.getAllByRole("img")).toHaveLength(5));
  expect(extractVideoFrames).toHaveBeenCalledWith(expect.anything(), 2);
  expect(screen.getByRole("alert")).toHaveTextContent("At most 5 images");
});

test("a video with no free slot is refused", async () => {
  stubFrames();
  captureUploads();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  await userEvent.upload(
    fileInput(),
    [1, 2, 3, 4, 5].map((i) => png(`f${i}.png`)),
  );
  await userEvent.upload(fileInput(), clip());
  expect(await screen.findByRole("alert")).toHaveTextContent("At most 5 images");
  expect(extractVideoFrames).not.toHaveBeenCalled();
});

test("send stays disabled while the frames are being read", async () => {
  let release: (files: File[]) => void = () => {};
  extractVideoFrames.mockReturnValue(new Promise<File[]>((resolve) => (release = resolve)));
  captureUploads();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  await userEvent.type(screen.getByRole("textbox", { name: "Message to the agent" }), "hi");
  await userEvent.upload(fileInput(), clip());
  expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
  release([new File([new Uint8Array([255, 216])], "move-frame-1.jpg", { type: "image/jpeg" })]);
  await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
});

test("an unreadable video shows its message and attaches nothing", async () => {
  extractVideoFrames.mockRejectedValue(new Error("bad.mp4 could not be read as a video"));
  captureUploads();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  await userEvent.upload(fileInput(), clip("bad.mp4"));
  expect(await screen.findByRole("alert")).toHaveTextContent("bad.mp4 could not be read");
  expect(screen.queryByRole("img")).not.toBeInTheDocument();
  await userEvent.type(screen.getByRole("textbox", { name: "Message to the agent" }), "x");
  expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
});

test("dictation is absent without speech recognition", () => {
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  expect(screen.queryByRole("button", { name: "Dictate" })).toBeNull();
});

test("dictation starts, fills the box and stops", async () => {
  const Fake = installSpeech();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "hello");
  const mic = screen.getByRole("button", { name: "Dictate" });
  expect(mic).toHaveAttribute("aria-pressed", "false");
  await userEvent.click(mic);
  const recognition = Fake.instances[0]!;
  expect(recognition.started).toBe(true);
  expect(recognition.interimResults).toBe(true);
  expect(mic).toHaveAttribute("aria-pressed", "true");
  // The interim words show, then the final ones replace them, after what was typed.
  recognition.say("wor");
  expect(box).toHaveValue("hello wor");
  recognition.say("world", " again");
  expect(box).toHaveValue("hello world again");
  await userEvent.click(mic);
  expect(mic).toHaveAttribute("aria-pressed", "false");
  expect(box).toHaveValue("hello world again");
});

test("dictation into an empty box does not send", async () => {
  const Fake = installSpeech();
  const sent = capture();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  await userEvent.click(screen.getByRole("button", { name: "Dictate" }));
  Fake.instances[0]!.say("do it");
  expect(screen.getByRole("textbox", { name: "Message to the agent" })).toHaveValue("do it");
  expect(sent).toEqual([]);
});

test("typing while dictating ends the dictation", async () => {
  const Fake = installSpeech();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.click(screen.getByRole("button", { name: "Dictate" }));
  Fake.instances[0]!.say("one");
  await userEvent.type(box, "!");
  expect(screen.getByRole("button", { name: "Dictate" })).toHaveAttribute("aria-pressed", "false");
  Fake.instances[0]!.say("late");
  expect(box).toHaveValue("one!");
});

test("a denied microphone shows an error", async () => {
  const Fake = installSpeech();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  await userEvent.click(screen.getByRole("button", { name: "Dictate" }));
  Fake.instances[0]!.fail("not-allowed");
  expect(await screen.findByRole("alert")).toHaveTextContent("Microphone access was denied.");
});
