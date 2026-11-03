import { describe, expect, it } from "vitest";
import { labelTerm, withLabelFilter } from "./filter";

describe("labelTerm", () => {
  it("labelTermQuotesNamesThatNeedIt", () => {
    expect(labelTerm("bug")).toBe("label:bug");
    expect(labelTerm("needs design")).toBe('label:"needs design"');
    expect(labelTerm("a:b")).toBe('label:"a:b"');
  });
});

describe("withLabelFilter", () => {
  it("withLabelFilterAppendsToOtherTerms", () => {
    expect(withLabelFilter("", "bug")).toBe("label:bug");
    expect(withLabelFilter("priority:P0", "bug")).toBe("priority:P0 label:bug");
  });

  it("withLabelFilterReplacesEarlierLabelTerms", () => {
    expect(withLabelFilter('label:old priority:P0 label:"two words"', "bug")).toBe(
      "priority:P0 label:bug",
    );
  });

  it("withLabelFilterKeepsNegatedTermsAndQuotedText", () => {
    expect(withLabelFilter('-label:wip "label:x y"', "bug")).toBe(
      '-label:wip "label:x y" label:bug',
    );
  });

  it("withLabelFilterToleratesNonText", () => {
    expect(withLabelFilter(undefined, "bug")).toBe("label:bug");
  });
});
