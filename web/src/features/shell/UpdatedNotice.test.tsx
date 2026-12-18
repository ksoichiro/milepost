import { screen, waitFor } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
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

async function showNotice() {
  server.use(
    http.get("*/api/v1/health", () => HttpResponse.json({ status: "ok", version: "aaa" })),
  );
  const { queryClient } = renderWithProviders(<UpdatedNotice />);
  await waitFor(() => expect(queryClient.getQueryData(queryKeys.serverVersion)).toBeDefined());
  server.use(
    http.get("*/api/v1/health", () => HttpResponse.json({ status: "ok", version: "bbb" })),
  );
  await queryClient.refetchQueries({ queryKey: queryKeys.serverVersion });
  return screen.findByRole("button", { name: "Reload" });
}

function stubServiceWorker(installing: object | null) {
  const container = Object.assign(new EventTarget(), {
    controller: {},
    getRegistration: () =>
      Promise.resolve({ installing, waiting: null, update: () => Promise.resolve() }),
  });
  Object.defineProperty(navigator, "serviceWorker", { configurable: true, value: container });
  return container;
}

afterEach(() => {
  Reflect.deleteProperty(navigator, "serviceWorker");
  vi.unstubAllGlobals();
});

test("Reload waits for the new worker to take control before reloading", async () => {
  const reload = vi.fn();
  vi.stubGlobal("location", { ...window.location, reload });
  const container = stubServiceWorker({});
  const button = await showNotice();

  await userEvent.click(button);

  const waiting = await screen.findByRole("button", { name: /Loading the new version/ });
  expect(waiting).toBeDisabled();
  expect(reload).not.toHaveBeenCalled();
  container.dispatchEvent(new Event("controllerchange"));
  await waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
});

test("Reload reloads at once when no new worker is found", async () => {
  const reload = vi.fn();
  vi.stubGlobal("location", { ...window.location, reload });
  stubServiceWorker(null);
  const button = await showNotice();

  await userEvent.click(button);

  await waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
});
