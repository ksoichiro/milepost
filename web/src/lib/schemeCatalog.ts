import { fetchScheme, type Base16Colors } from "./base16";

// The scheme files of tinted-theming/schemes, for picking one by name instead
// of finding its URL. The list comes from the GitHub API, which allows 60
// requests an hour without a token, so the colors of each entry are read from
// raw.githubusercontent.com instead, which that limit does not count.

const repo = "tinted-theming/schemes";
const ref = "spec-0.11";
const systems = ["base16", "base24"] as const;

export type SchemeSystem = (typeof systems)[number];

export type CatalogScheme = { name: string; system: SchemeSystem; url: string };

export function catalogApiUrl(system: SchemeSystem): string {
  return `https://api.github.com/repos/${repo}/contents/${system}?ref=${ref}`;
}

// Built here rather than taken from download_url, so the list cannot point
// fetchScheme anywhere but this repository.
function rawUrl(system: SchemeSystem, file: string): string {
  return `https://raw.githubusercontent.com/${repo}/${ref}/${system}/${encodeURIComponent(file)}`;
}

async function fetchDirectory(
  system: SchemeSystem,
  fetcher: typeof fetch,
): Promise<CatalogScheme[]> {
  let response: Response;
  try {
    response = await fetcher(catalogApiUrl(system), {
      credentials: "omit",
      headers: { accept: "application/vnd.github+json" },
    });
  } catch {
    throw new Error("Could not reach GitHub.");
  }
  if (response.status === 403 || response.status === 429) {
    throw new Error(
      `GitHub answered ${response.status}. It allows 60 requests an hour without a token: try again later, or paste a URL below.`,
    );
  }
  if (!response.ok) throw new Error(`GitHub answered ${response.status}.`);
  const entries: unknown = await response.json().catch(() => null);
  if (!Array.isArray(entries)) throw new Error("GitHub sent an unexpected answer.");
  return entries.flatMap((entry: unknown) => {
    if (typeof entry !== "object" || entry === null) return [];
    const { name, type } = entry as Record<string, unknown>;
    if (type !== "file" || typeof name !== "string" || !name.endsWith(".yaml")) return [];
    return [{ name: name.slice(0, -".yaml".length), system, url: rawUrl(system, name) }];
  });
}

// Both directories, sorted by name, base16 before base24 for the same name.
export async function fetchSchemeCatalog(fetcher: typeof fetch = fetch): Promise<CatalogScheme[]> {
  const lists = await Promise.all(systems.map((system) => fetchDirectory(system, fetcher)));
  return lists
    .flat()
    .sort((a, b) => a.name.localeCompare(b.name) || a.system.localeCompare(b.system));
}

let cached: Promise<CatalogScheme[]> | null = null;

// Fetched once per page session to stay within the rate limit. A failure is
// not kept, so Retry asks GitHub again.
export function loadSchemeCatalog(fetcher: typeof fetch = fetch): Promise<CatalogScheme[]> {
  if (cached === null) {
    const pending = fetchSchemeCatalog(fetcher);
    cached = pending;
    pending.catch(() => {
      if (cached === pending) cached = null;
    });
  }
  return cached;
}

const colorsByUrl = new Map<string, Promise<Base16Colors>>();

// The swatches ask for the entries in view, so scrolling back does not fetch
// again. A failure is not kept, so the entry can try again when shown again.
export function loadSchemeColors(
  url: string,
  fetcher: typeof fetch = fetch,
): Promise<Base16Colors> {
  let pending = colorsByUrl.get(url);
  if (pending === undefined) {
    const loading = fetchScheme(url, fetcher).then((palette) => palette.colors);
    pending = loading;
    colorsByUrl.set(url, loading);
    loading.catch(() => {
      if (colorsByUrl.get(url) === loading) colorsByUrl.delete(url);
    });
  }
  return pending;
}

// For tests, which share the module between cases.
export function resetSchemeCatalog(): void {
  cached = null;
  colorsByUrl.clear();
}

export function filterSchemes(list: CatalogScheme[], query: string): CatalogScheme[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return list;
  return list.filter((scheme) => {
    const name = scheme.name.toLowerCase();
    return words.every((word) => name.includes(word));
  });
}
