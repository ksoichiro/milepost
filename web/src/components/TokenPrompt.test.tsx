import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import { authEvents } from "../api/client";
import { useProjects } from "../api/queries";
import { getPreferences } from "../lib/preferences";
import { renderWithProviders } from "../test/render";
import { server } from "../test/server";
import { TokenPrompt } from "./TokenPrompt";
import styles from "./TokenPrompt.module.css";

function ProjectCount() {
  const projects = useProjects();
  return <p>{projects.data ? `${projects.data.length} projects` : "no projects"}</p>;
}

describe("TokenPrompt", () => {
  it("opens on authRequired, saves the token and refetches with it", async () => {
    server.use(
      http.get("*/api/v1/projects", ({ request }) =>
        request.headers.get("Authorization") === "Bearer secret"
          ? HttpResponse.json([])
          : HttpResponse.json({ title: "Unauthorized", status: 401 }, { status: 401 }),
      ),
    );
    const user = userEvent.setup();
    renderWithProviders(
      <>
        <TokenPrompt />
        <ProjectCount />
      </>,
    );

    const input = await screen.findByLabelText("Access token");
    await user.type(input, "secret");
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(getPreferences().token).toBe("secret");
    expect(await screen.findByText("0 projects")).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByLabelText("Access token")).not.toBeInTheDocument());
  });

  it("stays closed until authRequired fires", async () => {
    renderWithProviders(<TokenPrompt />);
    expect(screen.queryByLabelText("Access token")).not.toBeInTheDocument();

    act(() => {
      authEvents.dispatchEvent(new Event("authRequired"));
    });

    expect(await screen.findByLabelText("Access token")).toBeInTheDocument();
  });

  // jsdom has no layout, so this pins the stylesheet hook: without the
  // module classes the portal renders unstyled below the fold while the
  // modal blocks the page.
  it("uses the module stylesheet for the overlay and the dialog", async () => {
    renderWithProviders(<TokenPrompt />);
    act(() => {
      authEvents.dispatchEvent(new Event("authRequired"));
    });

    const dialog = await screen.findByRole("dialog");
    expect(styles.dialog).toBeTruthy();
    expect(dialog).toHaveClass(styles.dialog!);
    expect(document.querySelector(`.${styles.overlay}`)).not.toBeNull();
  });
});
