import { expect, test } from "vitest";
import { sessionLink } from "./sessionLink";

const origin = "https://fuda.example";

test("helpChatUsesTheHelpRoute", () => {
  expect(sessionLink({ origin, pathname: "/help" }, "c1", { tab: "ask" })).toBe(
    "https://fuda.example/help/c1",
  );
});

test("projectAskUsesTheAskRoute", () => {
  expect(
    sessionLink({ origin, pathname: "/p/FUDA/ask" }, "c1", { prefix: "FUDA", tab: "ask" }),
  ).toBe("https://fuda.example/p/FUDA/ask/c1");
});

test("taskPageKeepsTheTaskAndSetsTabAndSession", () => {
  expect(
    sessionLink({ origin, pathname: "/p/FUDA/tasks/TSK-42" }, "c1", {
      prefix: "FUDA",
      tab: "agent",
    }),
  ).toBe("https://fuda.example/p/FUDA/tasks/TSK-42?tab=agent&session=c1");
});
