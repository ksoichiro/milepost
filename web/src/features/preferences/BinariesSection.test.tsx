import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test } from "vitest";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { BinariesSection } from "./BinariesSection";

test("showsPathAndVersionOfAFoundBinaryAndTheReasonOfAMissingOne", async () => {
  renderWithProviders(<BinariesSection />, { route: "/preferences" });

  const claude = await screen.findByRole("group", { name: "Claude Code" });
  expect(claude).toHaveTextContent("Found");
  expect(claude).toHaveTextContent("/usr/local/bin/claude");
  expect(claude).toHaveTextContent("2.1.0 (Claude Code)");
  const codex = screen.getByRole("group", { name: "Codex" });
  expect(codex).toHaveTextContent("Not found");
  expect(codex).toHaveTextContent("codex not found: tried PATH");
});

// A server that leaves the AI work to runners has neither program.
test("explainsThatTheResultIsThisServersOwnWhenBothAreMissing", async () => {
  server.use(
    http.get("*/api/v1/binaries", () =>
      HttpResponse.json({
        binaries: ["claude", "codex"].map((name) => ({
          name,
          available: false,
          reason: `${name} not found: tried PATH`,
          detected_at: "2026-11-07T00:00:00Z",
        })),
      }),
    ),
  );
  renderWithProviders(<BinariesSection />, { route: "/preferences" });

  expect(await screen.findByRole("group", { name: "Claude Code" })).toHaveTextContent("Not found");
  expect(screen.getByRole("group", { name: "Codex" })).toHaveTextContent("Not found");
  const section = screen.getByRole("region", { name: "Claude Code and Codex" });
  expect(section).toHaveTextContent("found on this server's own machine");
  expect(section).toHaveTextContent("Work on another runner uses the programs on that machine");
  expect(screen.getByRole("link", { name: "Runners" })).toHaveAttribute(
    "href",
    "/preferences#runners",
  );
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
  renderWithProviders(<BinariesSection />, { route: "/preferences" });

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
  renderWithProviders(<BinariesSection />, { route: "/preferences" });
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
  renderWithProviders(<BinariesSection />, { route: "/preferences" });
  await screen.findByRole("group", { name: "Codex" });

  await userEvent.click(screen.getByRole("button", { name: "Detect again" }));

  expect(await screen.findByRole("alert")).toHaveTextContent("binary detection is not configured");
});
