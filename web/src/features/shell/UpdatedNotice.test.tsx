import { screen, waitFor } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { queryKeys } from "../../api/queries";
import { UpdatedNotice } from "./UpdatedNotice";

test("shows the reload notice only after the version changes, and never reloads by itself", async () => {
  const reload = vi.fn();
  vi.stubGlobal("location", { ...window.location, reload });
  server.use(
    http.get("*/api/v1/health", () => HttpResponse.json({ status: "ok", version: "aaa" })),
  );
  const { queryClient } = renderWithProviders(<UpdatedNotice />);
  await waitFor(() => expect(queryClient.getQueryData(queryKeys.serverVersion)).toBeDefined());
  expect(screen.queryByText(/Updated to/)).not.toBeInTheDocument();

  server.use(
    http.get("*/api/v1/health", () => HttpResponse.json({ status: "ok", version: "bbb" })),
  );
  await queryClient.refetchQueries({ queryKey: queryKeys.serverVersion });
  expect(await screen.findByRole("status")).toHaveTextContent("Updated to bbb");
  expect(reload).not.toHaveBeenCalled();
  vi.unstubAllGlobals();
});
