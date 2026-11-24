import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import type { TaskDetail } from "../../api/types";
import { tasks } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { Activity } from "./Activity";
import { CommentBody } from "./CommentActions";
import { CommentBox } from "./CommentBox";
import { TaskBody } from "./TaskBody";
import { editorText } from "../../test/editor";

type Schemas = components["schemas"];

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

const base = tasks[0] as Schemas["Task"];
const taskId = base.display_id;

function png(name = "a.png") {
  return new File([new Uint8Array([137, 80, 78, 71])], name, { type: "image/png" });
}

function detail(images: Schemas["Image"][]): TaskDetail {
  return {
    ...base,
    body: "text",
    parent: base,
    children: [],
    related: [],
    comments: [],
    activity: [],
    refinements: [],
    pull_requests: [],
    branches: [],
    agent_sessions: [],
    images,
  };
}

function comment(images: Schemas["Image"][], body = "hello"): Schemas["Comment"] {
  return {
    id: "01CMTIMG",
    task_id: base.id,
    body,
    actor: "owner",
    created_at: "2026-10-24T11:01:00.000000000Z",
    updated_at: "2026-10-24T11:01:00.000000000Z",
    images,
  };
}

const image = (id: string): Schemas["Image"] => ({ id, media_type: "image/png" });

// jsdom cannot decode a video either: the frames come from a stub.
const extractVideoFrames = vi.fn<(file: File, count: number) => Promise<File[]>>();
vi.mock("../../lib/videoFrames", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../lib/videoFrames")>();
  return {
    ...actual,
    extractVideoFrames: (file: File, count: number) => extractVideoFrames(file, count),
  };
});

function captureUploads() {
  const uploaded: number[] = [];
  let n = 0;
  server.use(
    http.post(`*/api/v1/tasks/${taskId}/images`, async ({ request }) => {
      uploaded.push((await request.arrayBuffer()).byteLength);
      n += 1;
      return HttpResponse.json({ id: `new${n}`, media_type: "image/png", size: 4 });
    }),
  );
  return uploaded;
}

function serveImages() {
  server.use(
    http.get(`*/api/v1/tasks/${taskId}/images/:image`, () =>
      HttpResponse.arrayBuffer(new Uint8Array([137, 80, 78, 71]).buffer, {
        headers: { "Content-Type": "image/png" },
      }),
    ),
  );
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

test("description shows its images as thumbnails", async () => {
  serveImages();
  renderWithProviders(
    <TaskBody
      task={detail([image("a.png"), image("b.png")])}
      onSave={vi.fn()}
      onSaveImages={vi.fn()}
    />,
  );
  expect(await screen.findAllByRole("button", { name: "Open image" })).toHaveLength(2);
});

test("description upload by the picker saves the ids with the new one last", async () => {
  const uploaded = captureUploads();
  serveImages();
  const onSaveImages = vi.fn().mockResolvedValue(undefined);
  renderWithProviders(
    <TaskBody task={detail([image("a.png")])} onSave={vi.fn()} onSaveImages={onSaveImages} />,
  );
  await userEvent.upload(fileInput(), png());
  await waitFor(() => expect(onSaveImages).toHaveBeenCalledWith(["a.png", "new1"]));
  expect(uploaded).toEqual([4]);
});

test("description paste and drop upload too", async () => {
  captureUploads();
  const onSaveImages = vi.fn().mockResolvedValue(undefined);
  renderWithProviders(<TaskBody task={detail([])} onSave={vi.fn()} onSaveImages={onSaveImages} />);
  const box = screen.getByRole("textbox", { name: "Body" });
  // fireEvent-style custom events carry the files the way a browser does.
  const paste = new Event("paste", { bubbles: true, cancelable: true });
  Object.assign(paste, { clipboardData: { files: [png("p.png")] } });
  box.dispatchEvent(paste);
  await waitFor(() => expect(onSaveImages).toHaveBeenCalledWith(["new1"]));

  const drop = new Event("drop", { bubbles: true, cancelable: true });
  Object.assign(drop, { dataTransfer: { types: ["Files"], files: [png("d.png")] } });
  // Dropped on the editor, the file is attached and its text not inserted.
  box.dispatchEvent(drop);
  await waitFor(() => expect(onSaveImages).toHaveBeenCalledTimes(2));
  expect(editorText(box)).toBe(detail([]).body ?? "");
});

test("description rejects an unsupported file with an error", async () => {
  captureUploads();
  const onSaveImages = vi.fn().mockResolvedValue(undefined);
  renderWithProviders(<TaskBody task={detail([])} onSave={vi.fn()} onSaveImages={onSaveImages} />);
  await userEvent.upload(fileInput(), new File(["x"], "notes.txt", { type: "text/plain" }), {
    applyAccept: false,
  });
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "notes.txt is not a PNG, JPEG, GIF or WebP image",
  );
  expect(onSaveImages).not.toHaveBeenCalled();
});

test("description remove drops the id from the saved list", async () => {
  serveImages();
  const onSaveImages = vi.fn().mockResolvedValue(undefined);
  renderWithProviders(
    <TaskBody
      task={detail([image("a.png"), image("b.png")])}
      onSave={vi.fn()}
      onSaveImages={onSaveImages}
    />,
  );
  const remove = await screen.findAllByRole("button", { name: "Remove image" });
  await userEvent.click(remove[0]!);
  expect(onSaveImages).toHaveBeenCalledWith(["b.png"]);
});

test("description drops the thumbnail when saving the images fails", async () => {
  captureUploads();
  const onSaveImages = vi.fn().mockRejectedValue(new Error("boom"));
  renderWithProviders(<TaskBody task={detail([])} onSave={vi.fn()} onSaveImages={onSaveImages} />);
  await userEvent.upload(fileInput(), png("gone.png"));
  expect(await screen.findByRole("alert")).toHaveTextContent("boom");
  expect(screen.queryByRole("button", { name: "Remove gone.png" })).not.toBeInTheDocument();
});

test("description saves two uploads one after the other, the later list last", async () => {
  captureUploads();
  const order: string[] = [];
  let release: () => void = () => undefined;
  const onSaveImages = vi.fn((ids: string[]) => {
    order.push(`start ${ids.join(",")}`);
    // The first write stays open until released.
    const done = order.length === 1 ? new Promise<void>((r) => (release = r)) : Promise.resolve();
    return done.then(() => {
      order.push(`end ${ids.join(",")}`);
    });
  });
  renderWithProviders(<TaskBody task={detail([])} onSave={vi.fn()} onSaveImages={onSaveImages} />);
  await userEvent.upload(fileInput(), [png("a.png"), png("b.png")]);
  await waitFor(() => expect(onSaveImages).toHaveBeenCalledTimes(1));
  // The second write waits for the first.
  await new Promise((r) => setTimeout(r, 50));
  expect(onSaveImages).toHaveBeenCalledTimes(1);
  release();
  await waitFor(() => expect(onSaveImages).toHaveBeenCalledTimes(2));
  expect(onSaveImages).toHaveBeenLastCalledWith(["new1", "new2"]);
  expect(order[1]).toMatch(/^end /);
});

test("description removes a just uploaded image from the saved list too", async () => {
  captureUploads();
  const onSaveImages = vi.fn().mockResolvedValue(undefined);
  renderWithProviders(<TaskBody task={detail([])} onSave={vi.fn()} onSaveImages={onSaveImages} />);
  await userEvent.upload(fileInput(), png("fresh.png"));
  await waitFor(() => expect(onSaveImages).toHaveBeenCalledWith(["new1"]));
  await userEvent.click(screen.getByRole("button", { name: "Remove fresh.png" }));
  await waitFor(() => expect(onSaveImages).toHaveBeenLastCalledWith([]));
});

test("only an open comment editor listens for file drags on the window", async () => {
  const add = vi.spyOn(window, "addEventListener");
  const dragListeners = () =>
    add.mock.calls.filter(([type]) => type === "dragover" || type === "drop").length;
  renderWithProviders(<CommentBody taskId={taskId} comment={comment([])} editable />);
  expect(dragListeners()).toBe(0);
  await userEvent.click(screen.getByRole("button", { name: "Edit" }));
  expect(dragListeners()).toBe(2);
});

test("a new comment posts its uploaded image ids, even without text", async () => {
  captureUploads();
  const posted: unknown[] = [];
  server.use(
    http.post(`*/api/v1/tasks/${taskId}/comments`, async ({ request }) => {
      posted.push(await request.json());
      return HttpResponse.json(comment([]));
    }),
  );
  renderWithProviders(<CommentBox id={taskId} />);
  expect(screen.getByRole("button", { name: "Post comment" })).toBeDisabled();
  await userEvent.upload(fileInput(), png());
  const post = screen.getByRole("button", { name: "Post comment" });
  await waitFor(() => expect(post).toBeEnabled());
  await userEvent.click(post);
  await waitFor(() => expect(posted).toEqual([{ body: "", image_ids: ["new1"] }]));
  await waitFor(() => expect(post).toBeDisabled());
});

test("a new comment rejects a file and stays unpostable until it is removed", async () => {
  captureUploads();
  renderWithProviders(<CommentBox id={taskId} />);
  await userEvent.type(screen.getByRole("textbox", { name: "Comment" }), "hi");
  await userEvent.upload(fileInput(), new File(["x"], "notes.txt", { type: "text/plain" }), {
    applyAccept: false,
  });
  expect(await screen.findByRole("alert")).toHaveTextContent("notes.txt is not a PNG");
  expect(screen.getByRole("button", { name: "Post comment" })).toBeDisabled();
  await userEvent.click(screen.getByRole("button", { name: "Remove notes.txt" }));
  expect(screen.getByRole("button", { name: "Post comment" })).toBeEnabled();
});

test("a comment shows its images and edit sends the replaced list", async () => {
  captureUploads();
  serveImages();
  const patched: unknown[] = [];
  server.use(
    http.patch("*/api/v1/comments/01CMTIMG", async ({ request }) => {
      patched.push(await request.json());
      return HttpResponse.json(comment([]));
    }),
  );
  renderWithProviders(
    <CommentBody taskId={taskId} comment={comment([image("a.png"), image("b.png")])} editable />,
  );
  expect(await screen.findAllByRole("button", { name: "Open image" })).toHaveLength(2);

  await userEvent.click(screen.getByRole("button", { name: "Edit" }));
  const remove = await screen.findAllByRole("button", { name: "Remove image" });
  await userEvent.click(remove[0]!);
  await userEvent.upload(fileInput(), png());
  const save = screen.getByRole("button", { name: "Save" });
  await waitFor(() => expect(save).toBeEnabled());
  await userEvent.click(save);
  await waitFor(() => expect(patched).toEqual([{ body: "hello", image_ids: ["b.png", "new1"] }]));
});

test("activity describes an images change", () => {
  const entry: Schemas["Activity"] = {
    id: "01ACTIMG",
    task_id: base.id,
    actor: "owner",
    field: "images",
    old_value: null,
    new_value: null,
    at: "2026-10-24T12:00:00.000000000Z",
  };
  renderWithProviders(
    <Activity comments={[]} activity={[entry]} refinements={[]} task={detail([])} />,
  );
  expect(screen.getByText(/owner changed the images/)).toBeInTheDocument();
});

test("a video in the description is saved as its frames", async () => {
  extractVideoFrames.mockImplementation(async (_file, count) =>
    Array.from(
      { length: count },
      (_, i) =>
        new File([new Uint8Array([255, 216])], `move-frame-${i + 1}.jpg`, { type: "image/jpeg" }),
    ),
  );
  const uploaded = captureUploads();
  const onSaveImages = vi.fn().mockResolvedValue(undefined);
  renderWithProviders(<TaskBody task={detail([])} onSave={vi.fn()} onSaveImages={onSaveImages} />);
  const clip = new File([new Uint8Array([0, 0, 0, 24])], "move.mp4", { type: "video/mp4" });
  await userEvent.upload(fileInput(), clip);
  await waitFor(() => expect(uploaded).toHaveLength(4));
  expect(extractVideoFrames).toHaveBeenCalledWith(expect.objectContaining({ name: "move.mp4" }), 4);
  expect(fileInput().accept).toContain("video/mp4");
  await waitFor(() =>
    expect(onSaveImages).toHaveBeenLastCalledWith(["new1", "new2", "new3", "new4"]),
  );
});

test("an unreadable video in the description shows a notice", async () => {
  extractVideoFrames.mockRejectedValue(new Error("bad.mp4 could not be read as a video"));
  captureUploads();
  renderWithProviders(<TaskBody task={detail([])} onSave={vi.fn()} onSaveImages={vi.fn()} />);
  const clip = new File([new Uint8Array([0])], "bad.mp4", { type: "video/mp4" });
  await userEvent.upload(fileInput(), clip);
  expect(await screen.findByText("bad.mp4 could not be read as a video")).toBeInTheDocument();
});

test("a video takes only the free slots of the part", async () => {
  extractVideoFrames.mockImplementation(async (_file, count) =>
    Array.from(
      { length: count },
      (_, i) => new File([new Uint8Array([255, 216])], `v-${i}.jpg`, { type: "image/jpeg" }),
    ),
  );
  captureUploads();
  const nine = Array.from({ length: 9 }, (_, i) => image(`i${i}.png`));
  renderWithProviders(<TaskBody task={detail(nine)} onSave={vi.fn()} onSaveImages={vi.fn()} />);
  const clip = new File([new Uint8Array([0])], "move.mp4", { type: "video/mp4" });
  await userEvent.upload(fileInput(), clip);
  await waitFor(() => expect(extractVideoFrames).toHaveBeenCalledWith(expect.anything(), 1));
  expect(await screen.findByText("At most 10 images can be attached")).toBeInTheDocument();
});
