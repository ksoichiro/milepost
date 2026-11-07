import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test } from "vitest";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { BinariesSection } from "./BinariesSection";

test("showsPathAndVersionOfAFoundBinaryAndTheReasonOfAMissingOne", async () => {
  renderWithProviders(<BinariesSection />);

  const claude = await screen.findByRole("group", { name: "Claude Code" });
  expect(claude).toHaveTextContent("Found");
  expect(claude).toHaveTextContent("/usr/local/bin/claude");
  expect(claude).toHaveTextContent("2.1.0 (Claude Code)");
  const codex = screen.getByRole("group", { name: "Codex" });
  expect(codex).toHaveTextContent("Not found");
  expect(codex).toHaveTextContent("codex not found: tried PATH");
});

test("saysWhenTheVersionCouldNotBeRead", async () => {
  server.use(
    http.get("*/api/v1/binaries", () =>
      HttpResponse.json({
        binaries: [
          {
            name: "claude",
            available: true,
            path: "/bin/claude",
            version_error: "exit status 1",
            detected_at: "2026-11-07T00:00:00Z",
          },
        ],
      }),
    ),
  );
  renderWithProviders(<BinariesSection />);

  const claude = await screen.findByRole("group", { name: "Claude Code" });
  expect(claude).toHaveTextContent("Version unknown: exit status 1");
});

test("detectAgainShowsTheNewResult", async () => {
  let detected = false;
  server.use(
    http.post("*/api/v1/binaries/detect", () => {
      detected = true;
      return HttpResponse.json({
        binaries: [
          {
            name: "claude",
            available: true,
            path: "/bin/claude",
            version: "9.9.9",
            detected_at: "2026-11-07T01:00:00Z",
          },
          {
            name: "codex",
            available: true,
            path: "/new/codex",
            version: "0.1.0",
            detected_at: "2026-11-07T01:00:00Z",
          },
        ],
      });
    }),
  );
  renderWithProviders(<BinariesSection />);
  await screen.findByRole("group", { name: "Codex" });

  await userEvent.click(screen.getByRole("button", { name: "Detect again" }));

  await waitFor(() =>
    expect(screen.getByRole("group", { name: "Codex" })).toHaveTextContent("/new/codex"),
  );
  expect(detected).toBe(true);
});

test("showsTheFailureOfDetectAgain", async () => {
  server.use(
    http.post("*/api/v1/binaries/detect", () =>
      HttpResponse.json(
        { title: "Service Unavailable", status: 503, detail: "binary detection is not configured" },
        { status: 503 },
      ),
    ),
  );
  renderWithProviders(<BinariesSection />);
  await screen.findByRole("group", { name: "Codex" });

  await userEvent.click(screen.getByRole("button", { name: "Detect again" }));

  expect(await screen.findByRole("alert")).toHaveTextContent("binary detection is not configured");
});
