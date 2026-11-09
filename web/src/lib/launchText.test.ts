import { expect, test } from "vitest";
import { renderLaunchText } from "./launchText";

test("substitutesAllPlaceholders", () => {
  const text = renderLaunchText(
    "{id}: {title} ({url}) again {id} in {language}",
    { display_id: "MOD-1", title: "Add ore" },
    "http://x/p/MOD/tasks/MOD-1",
    "Japanese",
  );
  expect(text).toBe("MOD-1: Add ore (http://x/p/MOD/tasks/MOD-1) again MOD-1 in Japanese");
});

test("titleContainingPlaceholderIsNotExpandedTwice", () => {
  const text = renderLaunchText("{title} {id}", { display_id: "A-1", title: "{id}" }, "u", "en");
  expect(text).toBe("{id} A-1");
});
