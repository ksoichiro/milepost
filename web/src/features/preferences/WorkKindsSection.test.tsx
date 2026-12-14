import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { workKind, workKinds, writes } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { WorkKindsSection } from "./WorkKindsSection";

afterEach(() => {
  vi.restoreAllMocks();
});

test("addsAPresetAndHidesItsButton", async () => {
  const user = userEvent.setup();
  renderWithProviders(<WorkKindsSection />);
  await user.click(await screen.findByRole("button", { name: "Add review" }));
  await screen.findByTestId("work-kind-review");
  expect(writes).toContainEqual({
    method: "POST",
    id: "work-kinds",
    body: expect.objectContaining({
      name: "review",
      agent_instructions: "Answer the review comments.",
    }) as unknown,
  });
  expect(screen.queryByRole("button", { name: "Add review" })).toBeNull();
  expect(screen.getByLabelText("review agent instructions")).toHaveValue(
    "Answer the review comments.",
  );
});

test("addsANamedKindAndEditsItsInstructions", async () => {
  const user = userEvent.setup();
  renderWithProviders(<WorkKindsSection />);
  await user.type(await screen.findByLabelText("New work kind"), "spike");
  await user.click(screen.getByRole("button", { name: "Add" }));
  const field = await screen.findByLabelText("spike refine instructions");
  await user.type(field, "Keep the body short.");
  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: expect.stringMatching(/^wk/) as unknown,
      body: { refine_instructions: "Keep the body short." },
    }),
  );
});

test("deletesAfterConfirming", async () => {
  const user = userEvent.setup();
  workKinds.push(workKind(1, { name: "review" }));
  vi.spyOn(window, "confirm").mockReturnValue(true);
  renderWithProviders(<WorkKindsSection />);
  await screen.findByTestId("work-kind-review");
  await user.click(screen.getByRole("button", { name: "Delete" }));
  await waitFor(() => expect(screen.queryByTestId("work-kind-review")).toBeNull());
  expect(writes).toContainEqual({ method: "DELETE", id: "wk1", body: null });
});

test("addsThePresetWithItsAutoStartSetting", async () => {
  const user = userEvent.setup();
  renderWithProviders(<WorkKindsSection />);
  await user.click(await screen.findByRole("button", { name: "Add decision" }));
  await screen.findByTestId("work-kind-decision");
  expect(writes).toContainEqual({
    method: "POST",
    id: "work-kinds",
    body: expect.objectContaining({ name: "decision", skip_auto_start: true }) as unknown,
  });
  expect(screen.getByRole("checkbox", { name: "Leave out of automatic starts" })).toBeChecked();
});

test("changesWhetherAKindIsLeftOutOfAutomaticStarts", async () => {
  const user = userEvent.setup();
  workKinds.push(workKind(1, { name: "spike" }));
  renderWithProviders(<WorkKindsSection />);
  const box = await screen.findByRole("checkbox", { name: "Leave out of automatic starts" });
  expect(box).not.toBeChecked();
  await user.click(box);
  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "wk1",
      body: { skip_auto_start: true },
    }),
  );
  await waitFor(() => expect(box).toBeChecked());
});
