import { expect, test } from "vitest";
import { validateTaskListSearch } from "./search";

// The parameter carries the router's SearchSchemaInput brand, which a plain
// object literal does not have.
function validate(search: Record<string, unknown>) {
  return validateTaskListSearch(search as Parameters<typeof validateTaskListSearch>[0]);
}

test("acceptsAStringQuery", () => {
  expect(validate({ q: "open:true" }).q).toBe("open:true");
});

// The router parses ?q=42 as a number and ?q=true as a boolean, which are
// still filters the user typed.
test("keepsNumericAndBooleanQueriesAsText", () => {
  expect(validate({ q: 42 }).q).toBe("42");
  expect(validate({ q: true }).q).toBe("true");
});

test("fallsBackToDefaultsForMalformedValues", () => {
  expect(validate({ group: "bogus", q: { nested: 1 }, done: "maybe" })).toEqual({
    group: "priority",
    q: "",
    done: false,
  });
});

test("keepsAnExplicitTabAndDropsUnknownOnes", () => {
  expect(validate({ tab: "detail" }).tab).toBe("detail");
  expect(validate({ tab: "agent" }).tab).toBe("agent");
  expect(validate({ tab: "bogus" })).not.toHaveProperty("tab");
});

test("keepsAnAISearchIDAndDropsAnEmptyOne", () => {
  expect(validate({ ai: "01SEARCH1" }).ai).toBe("01SEARCH1");
  expect(validate({ ai: "" })).not.toHaveProperty("ai");
  expect(validate({ ai: 7 })).not.toHaveProperty("ai");
});
