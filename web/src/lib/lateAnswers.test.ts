import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { createLateAnswerRefetch } from "./lateAnswers";

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

// Plays the worker: every read is answered from its cache after 3 seconds and
// the network answer arrives after `latencyMs`, which reports it to the page.
function slowServer(latencyMs: Record<string, number>) {
  const client = new QueryClient();
  const starts: Record<string, number[]> = {};
  const onLateAnswer = createLateAnswerRefetch(client);
  const open = (key: string) => {
    const queryFn = async () => {
      const startedAt = Date.now();
      (starts[key] ??= []).push(startedAt);
      setTimeout(() => onLateAnswer(startedAt), latencyMs[key]);
      await new Promise((done) => setTimeout(done, 3_000));
      return key;
    };
    return new QueryObserver(client, { queryKey: [key], queryFn }).subscribe(() => {});
  };
  return { client, starts, open };
}

test("aLateAnswerRefetchesOnceAndTheRefetchDoesNotStartAnother", async () => {
  const { starts, open } = slowServer({ projects: 4_000 });
  open("projects");

  await vi.advanceTimersByTimeAsync(60_000);

  expect(starts.projects).toHaveLength(2);
});

test("readsWithDifferentDelaysDoNotKeepEachOtherGoing", async () => {
  const { starts, open } = slowServer({ projects: 4_000, tasks: 20_000, labels: 9_000 });
  open("projects");
  open("tasks");
  open("labels");

  await vi.advanceTimersByTimeAsync(60_000);
  const settled = Object.values(starts).flat().length;
  await vi.advanceTimersByTimeAsync(300_000);

  // One refetch for each of the three first answers.
  expect(starts.projects).toHaveLength(4);
  expect(Object.values(starts).flat()).toHaveLength(settled);
});

test("aReadStartedDuringTheRefetchStillGetsItsLateAnswer", async () => {
  const { starts, open } = slowServer({ projects: 4_000, detail: 4_000 });
  open("projects");
  await vi.advanceTimersByTimeAsync(5_000);
  // The owner opens a task while the refetch is running.
  open("detail");

  await vi.advanceTimersByTimeAsync(60_000);

  expect(starts.detail).toHaveLength(2);
});

test("aReadAfterTheRefetchGetsItsLateAnswer", async () => {
  const { client, starts, open } = slowServer({ projects: 4_000 });
  open("projects");
  await vi.advanceTimersByTimeAsync(30_000);
  expect(starts.projects).toHaveLength(2);

  void client.invalidateQueries({ queryKey: ["projects"] });
  await vi.advanceTimersByTimeAsync(30_000);

  expect(starts.projects).toHaveLength(4);
});
