import { screen } from "@testing-library/react";
import { expect, test } from "vitest";
import { renderWithProviders } from "../../test/render";
import { mockViewport } from "../../test/viewport";
import { AskFab } from "./AskFab";
import styles from "./AskFab.module.css";

test("phoneLinksToTheNewChatForm", async () => {
  mockViewport(390);
  renderWithProviders(<AskFab prefix="MOD" stacked={false} />, { route: "/p/MOD" });

  const link = await screen.findByRole("link", { name: "Ask about this project" });
  expect(link).toHaveAttribute("href", "/p/MOD/ask?new=true");
  // Toast.module.css keeps toasts above anything marked like this.
  expect(link).toHaveAttribute("data-fab", "");
  expect(link).not.toHaveClass(styles.stacked!);
});

test("stackedSitsAboveTheNewTaskButton", async () => {
  mockViewport(390);
  renderWithProviders(<AskFab prefix="MOD" stacked />, { route: "/p/MOD/milestones" });

  const link = await screen.findByRole("link", { name: "Ask about this project" });
  expect(link).toHaveClass(styles.stacked!);
  expect(link).toHaveAttribute("data-fab-stacked", "");
});

test("hiddenWhileTheTaskDetailIsOpen", async () => {
  mockViewport(390);
  renderWithProviders(
    <>
      <span>page</span>
      <AskFab prefix="MOD" stacked />
    </>,
    { route: "/p/MOD/tasks/MOD-1" },
  );

  await screen.findByText("page");
  expect(screen.queryByRole("link", { name: "Ask about this project" })).not.toBeInTheDocument();
});

test("hiddenOnTheAskPages", async () => {
  mockViewport(390);
  renderWithProviders(
    <>
      <span>page</span>
      <AskFab prefix="MOD" stacked={false} />
    </>,
    { route: "/p/MOD/ask/c1" },
  );

  await screen.findByText("page");
  expect(screen.queryByRole("link", { name: "Ask about this project" })).not.toBeInTheDocument();
});

test("hiddenOnWiderScreens", async () => {
  mockViewport(1280);
  renderWithProviders(
    <>
      <span>page</span>
      <AskFab prefix="MOD" stacked={false} />
    </>,
    { route: "/p/MOD" },
  );

  await screen.findByText("page");
  expect(screen.queryByRole("link", { name: "Ask about this project" })).not.toBeInTheDocument();
});
