// The shared JSON request, free of shell state so either shell can use a route
// without loading the other's store (TS-08.R190).
export async function json<T>(input: RequestInfo, init?: RequestInit): Promise<T> {
  const response = await fetch(input, init);
  if (!response.ok) {
    // Session routes return the §7.7 nested envelope { error: { code, message } };
    // surface that message so callers can show a meaningful toast instead of a
    // bare status line. Fall back to the status text if the body isn't JSON.
    let message = `${response.status} ${response.statusText}`;
    let code = "";
    let details: Record<string, unknown> | undefined;
    try {
      const body = (await response.json()) as { error?: { code?: string; message?: string; details?: Record<string, unknown> } };
      code = body?.error?.code ?? "";
      details = body?.error?.details;
      if (body?.error?.message) message = body.error.message;
    } catch {
      /* non-JSON body — keep the status line */
    }
    // status lets a reader tell an unknown record (404) from a failed read.
    throw Object.assign(new Error(message), { status: response.status, code, details });
  }
  return (await response.json()) as T;
}
