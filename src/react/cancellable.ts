import type { Cancellable } from "mygo-runtime";

/** Calls a bound Go method with an optional AbortSignal; falls back cleanly when tests spy on the method. */
export function callWithSignal<A extends unknown[], R>(
  fn: Cancellable<A, R> | ((...args: A) => Promise<R>),
  signal: AbortSignal | undefined,
  ...args: A
): Promise<R> {
  if (signal && "with" in fn && typeof fn.with === "function") {
    return fn.with({ signal })(...args);
  }
  return fn(...args);
}

/** Reports whether an error came from aborting an AbortController/AbortSignal. */
export function isAbortError(err: unknown, signal?: AbortSignal): boolean {
  if (signal?.aborted) return true;
  return (err instanceof DOMException || err instanceof Error) && err.name === "AbortError";
}
