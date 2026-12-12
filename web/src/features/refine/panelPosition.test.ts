import { expect, test } from "vitest";
import { panelPosition, panelPositionFor } from "./panelPosition";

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

test("railPanelOpensBesideTheRailWhenGivenItsRightEdge", () => {
  window.innerHeight = 800;
  expect(panelPosition("rail", rect(760, 796), 240)).toEqual({ left: 248, bottom: 4 });
});

test("panelPositionForUsesTheEnclosingAsideForTheRail", () => {
  window.innerHeight = 800;
  const aside = document.createElement("aside");
  aside.getBoundingClientRect = () => ({ right: 240 }) as DOMRect;
  const button = document.createElement("button");
  button.getBoundingClientRect = () => rect(760, 796);
  aside.appendChild(button);
  expect(panelPositionFor("rail", button)).toEqual({ left: 248, bottom: 4 });
  expect(panelPositionFor("topbar", button)).toEqual({ bottom: 44, right: 60 });
});
