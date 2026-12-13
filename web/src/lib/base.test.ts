import { describe, expect, it } from "vitest";
import { appUrl, readBase, readInstanceLabel, routerBasepath, storageKey } from "./base";

function docWith(head: string): Document {
  const doc = document.implementation.createHTMLDocument("t");
  doc.head.innerHTML = head;
  return doc;
}

describe("readBase", () => {
  it("defaults to / without a tag", () => {
    expect(readBase(docWith(""))).toBe("/");
  });

  it("reads the meta tag", () => {
    expect(readBase(docWith('<meta name="milepost-base" content="/pv/">'))).toBe("/pv/");
  });

  it("adds a missing trailing slash", () => {
    expect(readBase(docWith('<meta name="milepost-base" content="/pv">'))).toBe("/pv/");
  });
});

describe("readInstanceLabel", () => {
  it("is null without a tag", () => {
    expect(readInstanceLabel(docWith(""))).toBeNull();
  });

  it("is null for empty content", () => {
    expect(readInstanceLabel(docWith('<meta name="milepost-instance" content="">'))).toBeNull();
  });

  it("reads the label", () => {
    expect(
      readInstanceLabel(docWith('<meta name="milepost-instance" content="wrathful-seal">')),
    ).toBe("wrathful-seal");
  });
});

describe("routerBasepath", () => {
  it("keeps / and trims the trailing slash otherwise", () => {
    expect(routerBasepath("/")).toBe("/");
    expect(routerBasepath("/pv/")).toBe("/pv");
  });
});

describe("storageKey", () => {
  it("keeps the legacy key under the root base", () => {
    expect(storageKey("milepost.preferences.v1", "/")).toBe("milepost.preferences.v1");
  });

  it("namespaces the key under another base", () => {
    expect(storageKey("milepost.preferences.v1", "/pv/")).toBe("milepost.preferences.v1@/pv/");
  });
});

describe("appUrl", () => {
  it("joins origin, the default base, and the path", () => {
    expect(appUrl("/p/MOD")).toBe(`${location.origin}/p/MOD`);
    expect(appUrl("p/MOD")).toBe(`${location.origin}/p/MOD`);
  });
});
