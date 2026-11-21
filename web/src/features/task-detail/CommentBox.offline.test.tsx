import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { markNetworkError, markNetworkOk } from "../../lib/online";
import { getEntries } from "../../offline/queue";
import { renderWithProviders } from "../../test/render";
import { CommentBox } from "./CommentBox";
import { editorText, typeInEditor } from "../../test/editor";

test("aCommentWithoutImagesCanBePostedOfflineAndWaits", async () => {
  const user = userEvent.setup();
  renderWithProviders(<CommentBox id="MOD-1" />);
  markNetworkError();
  try {
    typeInEditor(screen.getByRole("textbox", { name: "Comment" }), "From the subway");
    expect(screen.getByRole("button", { name: "Attach images to the comment" })).toBeDisabled();

    await user.click(screen.getByRole("button", { name: "Post comment" }));

    await waitFor(() => expect(getEntries()).toHaveLength(1));
    expect(getEntries()[0]).toMatchObject({ kind: "comment", body: "From the subway" });
    expect(await screen.findByText("1 comment waiting to send")).toBeVisible();
    // The draft is cleared once the comment is safely queued.
    expect(editorText(screen.getByRole("textbox", { name: "Comment" }))).toBe("");
  } finally {
    markNetworkOk();
  }
});
