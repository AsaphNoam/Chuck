import type { AgentState } from "../api/types";
import { checkPaired, PhoneAPIError } from "./api";
import {
  admitReasoning,
  beginHydration,
  clearMessageRefresh,
  onAgentState,
  onInputRecoveryChanged,
  onMessageRecency,
  onNewMessage,
  parseEnvelope,
  publishSnapshot,
} from "./connectionEvents";
import { useConnection } from "./connectionStore";

export { watchReasoning, type OpenTranscript } from "./connectionEvents";
export { useConnection, type PhoneLink } from "./connectionStore";

// The phone's view of its link to the Mac (FS-20 §3). A plain EventSource with
// the device cookie; the desktop SharedWorker is not used (TS-13.R14).

const PAIRED_KEY = "chuck.paired";
export const rememberPaired = (paired: boolean) =>
  paired ? localStorage.setItem(PAIRED_KEY, "1") : localStorage.removeItem(PAIRED_KEY);
export const wasPaired = () => localStorage.getItem(PAIRED_KEY) === "1";

/** Events that can change what Home shows. */
const homeEvents = ["state_update", "task_update", "pipeline_update", "notification", "question_actions"];

// Connection recovery (FS-20.R51–R53, TS-13.R27–R28). One owner per page: at
// most one source, one health read and one deadline (liveness, opening,
// hydration or retry). The server pings every 10 s; a hydrated stream with no
// ping for livenessMs is stale. Every callback checks its generation, so work
// from a replaced attempt can neither reopen access nor overwrite newer state.
export const livenessMs = 25_000;
const healthTimeoutMs = 5_000;
export const retryDelaysMs = [5_000, 10_000, 20_000, 40_000, 60_000];

let source: EventSource | null = null;
let generation = 0;
let started = false;
/** An attempt is between its health read and its completed hydration. */
let attempting = false;
let hydrated = false;
let hydratingAgents: Record<string, AgentState> | null = null;
let lastPing = 0;
let timer: number | undefined;
let health: AbortController | null = null;
/** Consecutive attempts that failed to hydrate; reset only by hydration. */
let failures = 0;
let retryPending = false;
/** A genuine hidden/offline → visible/online transition may advance one retry. */
let mayAdvance = false;

const visible = () => document.visibilityState !== "hidden";

function setTimer(ms: number, gen: number, fire: () => void) {
  window.clearTimeout(timer);
  timer = window.setTimeout(() => {
    timer = undefined;
    if (gen === generation && started && visible()) fire();
  }, ms);
}

function clearTimer() {
  window.clearTimeout(timer);
  timer = undefined;
}

function closeSource() {
  clearMessageRefresh();
  source?.close();
  source = null;
  hydrated = false;
  hydratingAgents = null;
}

/** start begins (or, once paired, restarts) the page's connection owner. */
export function start() {
  if (!started) {
    started = true;
    failures = 0;
    document.addEventListener("visibilitychange", onVisibility);
    window.addEventListener("pageshow", onReturn);
    window.addEventListener("online", onReturn);
    window.addEventListener("offline", onOffline);
    window.addEventListener("pagehide", onPageHide);
  }
  if (!attempting && !hydrated) void attempt();
  return disconnect;
}

/** disconnect releases the owner's timers, source and health read (teardown, unpair). */
export function disconnect() {
  started = false;
  generation++;
  attempting = false;
  retryPending = false;
  clearTimer();
  health?.abort();
  health = null;
  closeSource();
  document.removeEventListener("visibilitychange", onVisibility);
  window.removeEventListener("pageshow", onReturn);
  window.removeEventListener("online", onReturn);
  window.removeEventListener("offline", onOffline);
  window.removeEventListener("pagehide", onPageHide);
}

function onVisibility() {
  if (visible()) onReturn();
  else pause(false);
}

function onOffline() {
  mayAdvance = true;
}

function onPageHide() {
  pause(true);
}

// Hidden: stop checks and retries, keep backoff and cached state. A healthy
// hydrated stream may stay open; anything else is closed (TS-13.R28).
function pause(closeHealthy: boolean) {
  mayAdvance = true;
  clearTimer();
  if (attempting) {
    generation++;
    attempting = false;
    health?.abort();
    health = null;
    retryPending = true;
  }
  if (closeHealthy || !hydrated) {
    closeSource();
    // Cached state is not live: actions stay gated until a replacement hydrates.
    if (useConnection.getState().link === "connected") useConnection.getState().setLink("reconnecting");
  }
}

/** onReturn is the one liveness check for visible, pageshow and online signals. */
function onReturn() {
  if (!started || !visible()) return;
  const advance = mayAdvance;
  mayAdvance = false;
  if (attempting) return; // an opening or hydration keeps its remaining deadline
  if (source && hydrated) {
    const left = livenessMs - (Date.now() - lastPing);
    if (left > 0) armLiveness(left);
    else lost();
    return;
  }
  if (retryPending && timer !== undefined && !advance) return;
  void attempt();
}

function armLiveness(ms = livenessMs) {
  setTimer(ms, generation, () => {
    if (Date.now() - lastPing >= livenessMs) lost();
    else armLiveness(livenessMs - (Date.now() - lastPing));
  });
}

/** lost replaces a stream that was live; the first attempt runs at once. */
function lost() {
  closeSource();
  if (useConnection.getState().link === "connected") useConnection.getState().setLink("reconnecting");
  void attempt();
}

/** failed ends an attempt that did not hydrate and schedules the next one. */
function failed(gen: number) {
  if (gen !== generation) return;
  attempting = false;
  health = null;
  closeSource();
  failures++;
  retryPending = true;
  if (visible()) setTimer(retryDelaysMs[Math.min(failures, retryDelaysMs.length) - 1], gen, () => void attempt());
}

// One serialized attempt: the pairing/reachability read, then a new stream
// that must hydrate. Health success never marks the phone connected.
async function attempt() {
  if (!started || attempting || !visible()) return;
  const gen = ++generation;
  attempting = true;
  retryPending = false;
  clearTimer();
  closeSource();
  const { setLink } = useConnection.getState();
  const abort = new AbortController();
  health = abort;
  const timeout = window.setTimeout(() => abort.abort(), healthTimeoutMs);
  try {
    await checkPaired(abort.signal);
  } catch (error) {
    if (gen !== generation) return;
    if (error instanceof PhoneAPIError && error.status === 401) {
      disconnect();
      setLink("unpaired");
      return;
    }
    setLink("unreachable");
    failed(gen);
    return;
  } finally {
    window.clearTimeout(timeout);
  }
  if (gen !== generation) return;
  health = null;
  if (useConnection.getState().link === "unreachable") setLink("reconnecting");
  open(gen);
}

function open(gen: number) {
  const { setLink, bump } = useConnection.getState();
  const stream = new EventSource("/api/events", { withCredentials: true });
  source = stream;
  const current = () => gen === generation && source === stream;
  hydratingAgents = {};
  setTimer(livenessMs, gen, () => failed(gen)); // opening budget
  stream.onopen = () => {
    if (!current()) return;
    hydratingAgents = {};
    hydrated = false;
    beginHydration();
    if (useConnection.getState().link === "connected") setLink("reconnecting");
    // Hydration budget: pings cannot extend it; only completed hydration clears it.
    setTimer(livenessMs, gen, () => failed(gen));
  };
  stream.onerror = () => {
    if (!current()) return;
    // Close so the server's retry: 2000 cannot run a competing native loop.
    if (attempting) return failed(gen);
    closeSource();
    clearTimer();
    if (useConnection.getState().link === "connected") setLink("reconnecting");
    if (visible()) void attempt();
  };
  // A ping only records receipt; the liveness deadline rearms from it on expiry.
  stream.addEventListener("ping", () => {
    if (current()) lastPing = Date.now();
  });
  function onLiveEvent(type: string, handle: (event: Event) => void) {
    stream.addEventListener(type, (event) => {
      if (current() && !hydratingAgents) handle(event);
    });
  }
  // Live state changes bump Home before applying the row. Snapshot rows
  // coalesce into the single bump after hydration (TS-13.R29).
  for (const type of homeEvents) onLiveEvent(type, bump);
  stream.addEventListener("state_update", (event) => {
    if (!current()) return;
    const envelope = parseEnvelope(event);
    if (envelope?.agent_id !== "__hydrated__") {
      onAgentState(envelope, hydratingAgents);
      return;
    }
    const agents = hydratingAgents ?? {};
    hydratingAgents = null;
    hydrated = true;
    attempting = false;
    failures = 0;
    lastPing = Date.now();
    publishSnapshot(agents);
    if (visible()) armLiveness();
    else clearTimer();
    setLink("connected");
    bump();
  });
  onLiveEvent("runtime_activity", admitReasoning);
  onLiveEvent("message_recency", onMessageRecency);
  onLiveEvent("input_recovery_changed", onInputRecoveryChanged);
  onLiveEvent("question_actions", onNewMessage);
  onLiveEvent("new_message", onNewMessage);
}
