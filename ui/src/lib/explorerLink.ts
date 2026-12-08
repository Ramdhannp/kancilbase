/** Deep link API Explorer: `#/api-explorer/<collection>/<endpoint>` agar bisa dibagikan & dibuka dari halaman lain. */
export function explorerHref(collection?: string, endpoint?: string): string {
  let h = "#/api-explorer";
  if (collection) h += `/${encodeURIComponent(collection)}`;
  if (collection && endpoint) h += `/${encodeURIComponent(endpoint)}`;
  return h;
}

export function parseExplorerHash(hash: string): { collection?: string; endpoint?: string } {
  const m = /^#\/api-explorer(?:\/([^/?]+))?(?:\/([^/?]+))?/.exec(hash);
  if (!m) return {};
  const dec = (s?: string) => {
    if (!s) return undefined;
    try {
      return decodeURIComponent(s);
    } catch {
      return undefined;
    }
  };
  return { collection: dec(m[1]), endpoint: dec(m[2]) };
}
