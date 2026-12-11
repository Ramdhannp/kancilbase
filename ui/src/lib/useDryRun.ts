import { useEffect, useRef, useState } from "react";
import { ApiError } from "@/lib/http";
import type { SchemaResult } from "@/lib/schemaApi";

export interface DryRunState {
  result: SchemaResult | null;
  error: ApiError | null;
  loading: boolean;
}

/**
 * Pratinjau perubahan skema dari server (`?dryRun=true`): dihitung ulang (ditunda `delay` ms) setiap
 * `key` berubah selama `enabled`; permintaan lama dibatalkan. `run` dipegang lewat ref supaya
 * hanya `key` yang memicu panggilan.
 */
export function useDryRun(run: (signal: AbortSignal) => Promise<SchemaResult>, key: string, enabled: boolean, delay = 350): DryRunState {
  const [state, setState] = useState<DryRunState>({ result: null, error: null, loading: false });
  const runRef = useRef(run);
  runRef.current = run;

  useEffect(() => {
    if (!enabled) {
      setState({ result: null, error: null, loading: false });
      return;
    }
    const ctrl = new AbortController();
    setState((s) => ({ ...s, loading: true }));
    const t = window.setTimeout(() => {
      runRef
        .current(ctrl.signal)
        .then((result) => !ctrl.signal.aborted && setState({ result, error: null, loading: false }))
        .catch((e: unknown) => {
          if (ctrl.signal.aborted || (e instanceof DOMException && e.name === "AbortError")) return;
          setState({ result: null, error: e instanceof ApiError ? e : new ApiError(0, "Pratinjau gagal dimuat."), loading: false });
        });
    }, delay);
    return () => {
      window.clearTimeout(t);
      ctrl.abort();
    };
  }, [key, enabled, delay]);

  return state;
}
