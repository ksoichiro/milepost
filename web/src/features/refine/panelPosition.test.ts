import { expect, test } from "vitest";
import { panelPosition } from "./panelPosition";

function rect(top: number, bottom: number): DOMRect {
  return { top, bottom, left: 300, right: 340 } as DOMRect;
}

test("topbarPanelOpensBelowATriggerInTheUpperHalf", () => {
  window.innerHeight = 800;
  window.innerWidth = 400;
  expect(panelPosition("topbar", rect(4, 40))).toEqual({ top: 44, right: 60 });
});

test("topbarPanelOpensAboveATriggerInTheLowerHalf", () => {
  window.innerHeight = 800;
  window.innerWidth = 400;
  expect(panelPosition("topbar", rect(760, 796))).toEqual({ bottom: 44, right: 60 });
});

test("railPanelOpensBesideTheTrigger", () => {
  window.innerHeight = 800;
  expect(panelPosition("rail", rect(760, 796))).toEqual({ left: 348, bottom: 4 });
});
