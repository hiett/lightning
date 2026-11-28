import type { JsonValue } from "./merge.js";
import type { ClientEnvelope, OperationMessage } from "./protocol.js";
import { parseServerEnvelope } from "./protocol.js";

const WS_OPEN = 1;
const WS_CLOSING = 2;
const WS_CLOSED = 3;

/** A socket that stayed open this long is reconnected without backoff. */
const HEALTHY_CONNECTION_MS = 10_000;

export const ERROR_NOT_CONNECTED = "lightning: not connected";
export const ERROR_MUTATION_TIMEOUT = "lightning: mutation timed out";
export const ERROR_CLOSED = "lightning: connection closed";

const REASON_CONNECT_TIMEOUT = "connection timeout";
const REASON_PING_TIMEOUT = "ping timeout";
const REASON_CLOSE_CALLED = "close called";
const REASON_SOCKET_DEAD = "socket closed while connecting";

/** An error reported by the server in an `error` envelope. */
export class LightningServerError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "LightningServerError";
  }
}

/** The socket was down, or went down mid-flight. */
export class LightningConnectionError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "LightningConnectionError";
  }
}

/** The part of the WebSocket API this connection uses. */
export interface WebSocketLike {
  readonly readyState: number;
  send(data: string): void;
  close(code?: number, reason?: string): void;
}

/**
 * Opens a socket, which need not be open yet. May be async, e.g. to fetch a
 * token first.
 */
export type ConnectFunction = () => WebSocketLike | Promise<WebSocketLike>;

/** Receives warnings about unreadable frames, failed sends and throwing handlers. */
export interface Logger {
  warn(message: string, detail?: unknown): void;
}

/** Options for {@link LightningConnection}. Needs `url` or `connect`. */
export interface LightningConnectionOptions {
  /** Server URL, e.g. wss://example.com/graphql. Ignored if `connect` is set. */
  url?: string;
  /** Full control over how the socket is opened. Takes precedence over `url`. */
  connect?: ConnectFunction;
  /** WebSocket implementation, for environments without a global one. */
  webSocketImpl?: new (url: string) => WebSocketLike;

  /** How long `connect` and the socket's open event get, together. Default 30s. */
  connectionTimeoutMs?: number;
  /** Delay between a heartbeat reply and the next heartbeat. Default 30s. */
  pingIntervalMs?: number;
  /** How long a heartbeat reply may take before the socket is dead. Default 30s. */
  pingTimeoutMs?: number;

  /** First reconnect delay; doubles per failed attempt. Default 1s. */
  initialReconnectDelayMs?: number;
  /** Ceiling for the reconnect delay. Default 30s. */
  maxReconnectDelayMs?: number;

  /** How long a mutation waits for its reply. Default 10s. */
  mutationTimeoutMs?: number;

  /**
   * Sent as `extensions` with every subscribe and mutate. A function is called
   * per operation.
   */
  extensions?:
    | Record<string, unknown>
    | (() => Record<string, unknown> | undefined);

  /** Connect immediately. Default true; set false for SSR or tests. */
  autoConnect?: boolean;

  logger?: Logger;
}

/** Callbacks for one subscription. */
export interface SubscriptionHandlers {
  /** Called before every (re)subscribe. The next update is a full snapshot. */
  onReset(): void;
  /** A diff for this subscription. Apply it with merge(). */
  onUpdate(message: JsonValue): void;
  /** The server or close() ended the subscription. Nothing more arrives. */
  onError(error: Error): void;
}

/** Ends a subscription. */
export interface SubscriptionHandle {
  dispose(): void;
}

export type ConnectionStatus =
  | "idle"
  | "connecting"
  | "open"
  | "reconnecting"
  | "closed";

interface ActiveSubscription {
  request: OperationMessage;
  handlers: SubscriptionHandlers;
}

interface PendingMutation {
  resolve(message: JsonValue): void;
  reject(error: Error): void;
  timeout: ReturnType<typeof setTimeout>;
}

// Not in WebSocketLike: the DOM's and ws's event types are mutually unassignable.
interface SocketEventHandlers {
  onopen: (() => void) | null;
  onclose: (() => void) | null;
  onerror: (() => void) | null;
  onmessage: ((event: { data: unknown }) => void) | null;
}

/**
 * One websocket carrying many subscriptions and mutations, multiplexed by id.
 * Reconnects with backoff and replays every subscription on each new socket.
 */
export class LightningConnection {
  readonly #connectFunction: ConnectFunction;
  readonly #connectionTimeoutMs: number;
  readonly #pingIntervalMs: number;
  readonly #pingTimeoutMs: number;
  readonly #initialReconnectDelayMs: number;
  readonly #maxReconnectDelayMs: number;
  readonly #mutationTimeoutMs: number;
  readonly #extensionsOption: LightningConnectionOptions["extensions"];
  readonly #logger: Logger | undefined;

  readonly #subscriptions = new Map<string, ActiveSubscription>();
  readonly #mutations = new Map<string, PendingMutation>();

  #socket: WebSocketLike | undefined;
  #status: ConnectionStatus = "idle";
  #closed = false;

  /** Bumped per socket, so callbacks from a replaced socket are ignored. */
  #epoch = 0;

  #nextRequestId = 0;
  #reconnectAttempt = 0;
  #openedAtMs: number | undefined;

  #connectTimer: ReturnType<typeof setTimeout> | undefined;
  #sendPingTimer: ReturnType<typeof setTimeout> | undefined;
  #receivePingTimer: ReturnType<typeof setTimeout> | undefined;
  #reconnectTimer: ReturnType<typeof setTimeout> | undefined;

  constructor(options: LightningConnectionOptions = {}) {
    this.#connectFunction = resolveConnectFunction(options);
    this.#connectionTimeoutMs = options.connectionTimeoutMs ?? 30_000;
    this.#pingIntervalMs = options.pingIntervalMs ?? 30_000;
    this.#pingTimeoutMs = options.pingTimeoutMs ?? 30_000;
    this.#initialReconnectDelayMs = options.initialReconnectDelayMs ?? 1_000;
    this.#maxReconnectDelayMs = options.maxReconnectDelayMs ?? 30_000;
    this.#mutationTimeoutMs = options.mutationTimeoutMs ?? 10_000;
    this.#extensionsOption = options.extensions;
    this.#logger = options.logger;

    if (options.autoConnect !== false) {
      this.#maybeConnect();
    }
  }

  get status(): ConnectionStatus {
    return this.#status;
  }

  /**
   * Opens the socket, or reopens it after {@link close}. Subscriptions that
   * close() ended stay ended.
   */
  connect(): void {
    this.#closed = false;
    if (this.#status === "closed") {
      this.#status = "idle";
    }
    this.#reconnectAttempt = 0;
    this.#maybeConnect();
  }

  /**
   * Closes the socket and stops reconnecting. Every subscription gets onError
   * and every in-flight mutation rejects.
   */
  close(): void {
    this.#closed = true;
    this.#shutdownSocket(REASON_CLOSE_CALLED);
    this.#status = "closed";

    // Drained first, so a handler may dispose or subscribe again.
    const ended = [...this.#subscriptions.values()];
    this.#subscriptions.clear();

    const error = new LightningConnectionError(
      `${ERROR_CLOSED} (${REASON_CLOSE_CALLED})`,
    );
    for (const subscription of ended) {
      this.#safely("onError", () => {
        subscription.handlers.onError(error);
      });
    }
  }

  /**
   * Starts a subscription that survives reconnects. onReset may run before this
   * returns; onUpdate and onError never do. Throws if the connection is closed.
   */
  subscribe(
    request: OperationMessage,
    handlers: SubscriptionHandlers,
  ): SubscriptionHandle {
    if (this.#closed) {
      throw new LightningConnectionError(ERROR_CLOSED);
    }

    const id = this.#makeId();
    const subscription: ActiveSubscription = { request, handlers };
    this.#subscriptions.set(id, subscription);

    if (this.#status === "open") {
      this.#sendSubscribe(id, subscription);
    } else {
      this.#maybeConnect();
    }

    return {
      dispose: () => {
        if (!this.#subscriptions.delete(id)) {
          return;
        }
        this.#send({ id, type: "unsubscribe" });
      },
    };
  }

  /**
   * Runs a mutation and resolves with its `result` message. Rejects at once if
   * the socket is not open: mutations are never queued or retried.
   */
  mutate(request: OperationMessage): Promise<JsonValue> {
    if (this.#status !== "open") {
      return Promise.reject(new LightningConnectionError(ERROR_NOT_CONNECTED));
    }

    const id = this.#makeId();
    this.#send({
      id,
      type: "mutate",
      message: request,
      extensions: this.#extensions(),
    });

    return new Promise<JsonValue>((resolve, reject) => {
      const timeout = setTimeout(() => {
        this.#mutations.delete(id);
        reject(new LightningConnectionError(ERROR_MUTATION_TIMEOUT));
      }, this.#mutationTimeoutMs);

      this.#mutations.set(id, { resolve, reject, timeout });
    });
  }

  #maybeConnect(): void {
    if (this.#closed || this.#status !== "idle") {
      return;
    }
    void this.#openSocket();
  }

  async #openSocket(): Promise<void> {
    if (this.#closed || this.#status === "connecting" || this.#status === "open") {
      return;
    }

    this.#status = "connecting";
    const epoch = ++this.#epoch;

    this.#connectTimer = setTimeout(() => {
      this.#fail(epoch, REASON_CONNECT_TIMEOUT);
    }, this.#connectionTimeoutMs);

    let socket: WebSocketLike;
    try {
      socket = await this.#connectFunction();
    } catch (error) {
      this.#fail(epoch, `connect failed: ${describeError(error)}`);
      return;
    }

    if (epoch !== this.#epoch) {
      closeQuietly(socket);
      return;
    }

    this.#socket = socket;

    // Its close event fired before we were listening.
    if (socket.readyState === WS_CLOSING || socket.readyState === WS_CLOSED) {
      this.#fail(epoch, REASON_SOCKET_DEAD);
      return;
    }

    const events = socket as unknown as SocketEventHandlers;
    events.onopen = () => {
      if (epoch === this.#epoch) {
        this.#handleOpen();
      }
    };
    events.onmessage = (event) => {
      if (epoch === this.#epoch) {
        this.#handleMessage(event.data);
      }
    };
    events.onerror = () => {
      this.#fail(epoch, "socket error");
    };
    events.onclose = () => {
      this.#fail(epoch, "socket closed");
    };

    if (socket.readyState === WS_OPEN) {
      this.#handleOpen();
    }
  }

  #handleOpen(): void {
    if (this.#status === "open") {
      return;
    }
    this.#status = "open";
    this.#openedAtMs = Date.now();
    this.#clearConnectTimer();
    this.#schedulePing();

    for (const [id, subscription] of this.#subscriptions) {
      this.#safely("resubscribe", () => {
        this.#sendSubscribe(id, subscription);
      });
    }
  }

  #sendSubscribe(id: string, subscription: ActiveSubscription): void {
    subscription.handlers.onReset();

    this.#send({
      id,
      type: "subscribe",
      message: subscription.request,
      extensions: this.#extensions(),
    });
  }

  #handleMessage(data: unknown): void {
    const envelope = parseServerEnvelope(data);
    if (envelope === undefined) {
      this.#logger?.warn("lightning: unrecognized frame", data);
      return;
    }

    if (envelope.type === "echo") {
      this.#handleEcho();
      return;
    }

    switch (envelope.type) {
      case "update": {
        this.#subscriptions.get(envelope.id)?.handlers.onUpdate(envelope.message);
        return;
      }

      case "result": {
        const mutation = this.#mutations.get(envelope.id);
        if (mutation !== undefined) {
          this.#settleMutation(envelope.id, mutation);
          mutation.resolve(envelope.message);
        }
        return;
      }

      case "error": {
        const error = new LightningServerError(envelope.message);

        // The server has already ended this subscription.
        const subscription = this.#subscriptions.get(envelope.id);
        if (subscription !== undefined) {
          this.#subscriptions.delete(envelope.id);
          subscription.handlers.onError(error);
        }

        const mutation = this.#mutations.get(envelope.id);
        if (mutation !== undefined) {
          this.#settleMutation(envelope.id, mutation);
          mutation.reject(error);
        }
        return;
      }
    }
  }

  #settleMutation(id: string, mutation: PendingMutation): void {
    clearTimeout(mutation.timeout);
    this.#mutations.delete(id);
  }

  // The server neither pings nor times out reads; this echo finds dead sockets.
  #schedulePing(): void {
    this.#clearPingTimers();
    this.#sendPingTimer = setTimeout(() => {
      this.#sendPing();
    }, this.#pingIntervalMs);
  }

  #sendPing(): void {
    this.#sendPingTimer = undefined;
    this.#send({ type: "echo" });

    this.#receivePingTimer = setTimeout(() => {
      this.#failCurrent(REASON_PING_TIMEOUT);
    }, this.#pingTimeoutMs);
  }

  #handleEcho(): void {
    this.#schedulePing();
  }

  #fail(epoch: number, reason: string): void {
    if (epoch !== this.#epoch) {
      return;
    }
    this.#failCurrent(reason);
  }

  #failCurrent(reason: string): void {
    const wasHealthy =
      this.#openedAtMs !== undefined &&
      Date.now() - this.#openedAtMs >= HEALTHY_CONNECTION_MS;

    this.#shutdownSocket(reason);
    this.#scheduleReconnect(wasHealthy);
  }

  #shutdownSocket(reason: string): void {
    this.#epoch++;

    this.#clearConnectTimer();
    this.#clearPingTimers();
    if (this.#reconnectTimer !== undefined) {
      clearTimeout(this.#reconnectTimer);
      this.#reconnectTimer = undefined;
    }

    const socket = this.#socket;
    this.#socket = undefined;
    this.#status = "idle";
    this.#openedAtMs = undefined;
    if (socket !== undefined) {
      closeQuietly(socket);
    }

    if (this.#mutations.size > 0) {
      const error = new LightningConnectionError(
        `lightning: connection closed (${reason})`,
      );
      for (const mutation of this.#mutations.values()) {
        clearTimeout(mutation.timeout);
        mutation.reject(error);
      }
      this.#mutations.clear();
    }
  }

  #scheduleReconnect(wasHealthy: boolean): void {
    if (this.#closed) {
      return;
    }

    if (wasHealthy) {
      this.#reconnectAttempt = 0;
    }
    const delay = wasHealthy ? 0 : this.#backoffDelay();
    this.#status = "reconnecting";

    this.#reconnectTimer = setTimeout(() => {
      this.#reconnectTimer = undefined;
      this.#status = "idle";
      void this.#openSocket();
    }, delay);
  }

  #backoffDelay(): number {
    const windowMs = Math.min(
      this.#maxReconnectDelayMs,
      this.#initialReconnectDelayMs * 2 ** this.#reconnectAttempt,
    );
    this.#reconnectAttempt++;

    return windowMs / 2 + Math.random() * (windowMs / 2);
  }

  #clearConnectTimer(): void {
    if (this.#connectTimer !== undefined) {
      clearTimeout(this.#connectTimer);
      this.#connectTimer = undefined;
    }
  }

  #clearPingTimers(): void {
    if (this.#sendPingTimer !== undefined) {
      clearTimeout(this.#sendPingTimer);
      this.#sendPingTimer = undefined;
    }
    if (this.#receivePingTimer !== undefined) {
      clearTimeout(this.#receivePingTimer);
      this.#receivePingTimer = undefined;
    }
  }

  #send(envelope: ClientEnvelope): void {
    const socket = this.#socket;
    if (socket === undefined || socket.readyState !== WS_OPEN) {
      return;
    }

    try {
      socket.send(JSON.stringify(envelope));
    } catch (error) {
      this.#logger?.warn("lightning: send failed", error);
    }
  }

  #extensions(): Record<string, unknown> | undefined {
    const extensions = this.#extensionsOption;
    if (typeof extensions !== "function") {
      return extensions;
    }

    try {
      return extensions();
    } catch (error) {
      this.#logger?.warn("lightning: extensions() threw", error);
      return undefined;
    }
  }

  #safely(what: string, run: () => void): void {
    try {
      run();
    } catch (error) {
      this.#logger?.warn(`lightning: ${what} threw`, error);
    }
  }

  #makeId(): string {
    return (this.#nextRequestId++).toString();
  }
}

function resolveConnectFunction(
  options: LightningConnectionOptions,
): ConnectFunction {
  if (options.connect !== undefined) {
    return options.connect;
  }

  const url = options.url;
  if (url === undefined) {
    throw new Error("lightning: one of `url` or `connect` is required");
  }

  // Without the annotation the type widens and `new impl(url)` does not compile.
  const impl: (new (url: string) => WebSocketLike) | undefined =
    options.webSocketImpl ??
    (typeof WebSocket === "undefined" ? undefined : WebSocket);
  if (impl === undefined) {
    throw new Error(
      "lightning: no global WebSocket; pass `webSocketImpl` or `connect`",
    );
  }

  return () => new impl(url);
}

function closeQuietly(socket: WebSocketLike): void {
  try {
    socket.close();
  } catch {
    // Some implementations throw when closing a dead socket.
  }
}

function describeError(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
