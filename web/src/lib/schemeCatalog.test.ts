import { afterEach, describe, expect, it, vi } from "vitest";
import {
  catalogApiUrl,
  fetchSchemeCatalog,
  filterSchemes,
  loadSchemeCatalog,
  loadSchemeColors,
  resetSchemeCatalog,
  type CatalogScheme,
} from "./schemeCatalog";

function listing(dir: string, names: string[]) {
  return JSON.stringify([
    ...names.map((name) => ({ name, type: "file", path: `${dir}/${name}` })),
    { name: "README.md", type: "file", path: `${dir}/README.md` },
    { name: "drafts", type: "dir", path: `${dir}/drafts` },
  ]);
}

function catalogFetcher(base16: string[], base24: string[]) {
  return vi.fn((input: RequestInfo | URL) =>
    Promise.resolve(
      new Response(
        String(input).includes("/base24") ? listing("base24", base24) : listing("base16", base16),
      ),
    ),
  );
}

afterEach(() => resetSchemeCatalog());

describe("fetchSchemeCatalog", () => {
  it("lists the YAML files of base16 and base24 with their raw URLs", async () => {
    const fetcher = catalogFetcher(["nord.yaml", "ayu-dark.yaml"], ["nord.yaml"]);
    const list = await fetchSchemeCatalog(fetcher);
    expect(fetcher).toHaveBeenCalledWith(
      catalogApiUrl("base16"),
      expect.objectContaining({ credentials: "omit" }),
    );
    expect(fetcher).toHaveBeenCalledWith(catalogApiUrl("base24"), expect.anything());
    expect(list).toEqual([
      {
        name: "ayu-dark",
        system: "base16",
        url: "https://raw.githubusercontent.com/tinted-theming/schemes/spec-0.11/base16/ayu-dark.yaml",
      },
      {
        name: "nord",
        system: "base16",
        url: "https://raw.githubusercontent.com/tinted-theming/schemes/spec-0.11/base16/nord.yaml",
      },
      {
        name: "nord",
        system: "base24",
        url: "https://raw.githubusercontent.com/tinted-theming/schemes/spec-0.11/base24/nord.yaml",
      },
    ]);
  });

  it("explains each failure", async () => {
    await expect(fetchSchemeCatalog(vi.fn().mockRejectedValue(new TypeError("x")))).rejects.toThrow(
      "Could not reach GitHub.",
    );
    await expect(
      fetchSchemeCatalog(vi.fn().mockResolvedValue(new Response("", { status: 403 }))),
    ).rejects.toThrow(/GitHub answered 403\. It allows 60 requests an hour/);
    await expect(
      fetchSchemeCatalog(vi.fn().mockResolvedValue(new Response("", { status: 500 }))),
    ).rejects.toThrow("GitHub answered 500.");
    await expect(
      fetchSchemeCatalog(vi.fn().mockResolvedValue(new Response('{"message":"x"}'))),
    ).rejects.toThrow("GitHub sent an unexpected answer.");
  });
});

describe("loadSchemeCatalog", () => {
  it("fetches once and serves the list from memory after that", async () => {
    const fetcher = catalogFetcher(["nord.yaml"], []);
    const first = await loadSchemeCatalog(fetcher);
    const second = await loadSchemeCatalog(fetcher);
    expect(second).toBe(first);
    expect(fetcher).toHaveBeenCalledTimes(2);
  });

  it("fetches again after a failure", async () => {
    const failing = vi.fn().mockResolvedValue(new Response("", { status: 403 }));
    await expect(loadSchemeCatalog(failing)).rejects.toThrow(/403/);
    const fetcher = catalogFetcher(["nord.yaml"], []);
    await expect(loadSchemeCatalog(fetcher)).resolves.toHaveLength(1);
  });
});

describe("filterSchemes", () => {
  const scheme = (name: string): CatalogScheme => ({ name, system: "base16", url: name });
  const list = ["gruvbox-dark-hard", "gruvbox-light-soft", "nord", "tokyo-night-dark"].map(scheme);

  it("keeps the names that contain every word, ignoring case", () => {
    expect(filterSchemes(list, "  ").map((s) => s.name)).toHaveLength(4);
    expect(filterSchemes(list, "Gruv").map((s) => s.name)).toEqual([
      "gruvbox-dark-hard",
      "gruvbox-light-soft",
    ]);
    expect(filterSchemes(list, "dark gruv").map((s) => s.name)).toEqual(["gruvbox-dark-hard"]);
    expect(filterSchemes(list, "solarized")).toEqual([]);
  });
});

describe("loadSchemeColors", () => {
  const url = "https://raw.githubusercontent.com/tinted-theming/schemes/spec-0.11/base16/a.yaml";
  const yaml = Array.from({ length: 16 }, (_, index) => {
    const key = `base0${index.toString(16).toUpperCase()}`;
    return `${key}: "#${index.toString(16).repeat(6)}"`;
  }).join("\n");

  it("fetches a file once and shares its colors", async () => {
    const fetcher = vi.fn(() => Promise.resolve(new Response(yaml)));
    const first = await loadSchemeColors(url, fetcher);
    expect(first).toMatchObject({ base00: "#000000", base0F: "#ffffff" });
    expect(await loadSchemeColors(url, fetcher)).toBe(first);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it("forgets a failure so the file can be asked for again", async () => {
    const failing = vi.fn(() => Promise.resolve(new Response("", { status: 429 })));
    await expect(loadSchemeColors(url, failing)).rejects.toThrow(/429/);
    const fetcher = vi.fn(() => Promise.resolve(new Response(yaml)));
    await expect(loadSchemeColors(url, fetcher)).resolves.toMatchObject({ base00: "#000000" });
  });
});
