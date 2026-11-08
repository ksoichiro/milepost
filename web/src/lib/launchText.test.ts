import { expect, test } from "vitest";
import { renderLaunchText, renderProjectLaunchText } from "./launchText";

test("substitutesAllPlaceholders", () => {
  const text = renderLaunchText(
    "{id}: {title} ({url}) again {id}",
    { display_id: "MOD-1", title: "Add ore" },
    "http://x/p/MOD/tasks/MOD-1",
  );
  expect(text).toBe("MOD-1: Add ore (http://x/p/MOD/tasks/MOD-1) again MOD-1");
});

test("defaultTemplate", () => {
  for (const template of [undefined, ""]) {
    const text = renderProjectLaunchText(template, { display_id: "MOD-2", title: "t" }, "u");
    expect(text).toBe("MOD-2 をやって");
  }
});

test("titleContainingPlaceholderIsNotExpandedTwice", () => {
  const text = renderLaunchText("{title} {id}", { display_id: "A-1", title: "{id}" }, "u");
  expect(text).toBe("{id} A-1");
});
