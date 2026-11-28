import type { JsonValue } from "./merge.js";

/** The body of a `subscribe` or `mutate` envelope. */
export interface OperationMessage {
  query: string;
  operationName?: string;
  variables: Record<string, unknown>;
}

/** An envelope sent by the client. */
export type ClientEnvelope =
  | {
      type: "subscribe";
      id: string;
      message: OperationMessage;
      extensions?: Record<string, unknown>;
    }
  | {
      type: "mutate";
      id: string;
      message: OperationMessage;
      extensions?: Record<string, unknown>;
    }
  | {
      type: "unsubscribe";
      id: string;
    }
  | { type: "echo" };

/** An envelope sent by the server. */
export type ServerEnvelope =
  | {
      type: "update";
      id: string;
      /** A diff against the last update for this id; the first is a snapshot. */
      message: JsonValue;
      metadata?: Record<string, unknown>;
    }
  | {
      type: "result";
      id: string;
      /** A mutation's result, as a full snapshot. */
      message: JsonValue;
      metadata?: Record<string, unknown>;
    }
  | {
      type: "error";
      id: string;
      /** A plain string. The id is finished after an error. */
      message: string;
      metadata?: Record<string, unknown>;
    }
  | { type: "echo" };

/** Parses a socket frame, or returns undefined if it is not a server envelope. */
export function parseServerEnvelope(data: unknown): ServerEnvelope | undefined {
  if (typeof data !== "string") {
    return undefined;
  }

  let parsed: unknown;
  try {
    parsed = JSON.parse(data);
  } catch {
    return undefined;
  }

  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
    return undefined;
  }

  const envelope = parsed as {
    type?: unknown;
    id?: unknown;
    message?: unknown;
    metadata?: unknown;
  };

  if (envelope.type === "echo") {
    return { type: "echo" };
  }

  if (typeof envelope.id !== "string") {
    return undefined;
  }

  const metadata =
    typeof envelope.metadata === "object" &&
    envelope.metadata !== null &&
    !Array.isArray(envelope.metadata)
      ? (envelope.metadata as Record<string, unknown>)
      : undefined;

  switch (envelope.type) {
    case "update":
    case "result":
      return {
        type: envelope.type,
        id: envelope.id,
        // A missing message is an empty diff; a null one is a value.
        message: hasOwn(envelope, "message")
          ? (envelope.message as JsonValue)
          : {},
        metadata,
      };

    case "error":
      return {
        type: "error",
        id: envelope.id,
        message:
          typeof envelope.message === "string"
            ? envelope.message
            : "Internal server error",
        metadata,
      };

    default:
      return undefined;
  }
}

function hasOwn(object: object, key: string): boolean {
  return Object.prototype.hasOwnProperty.call(object, key);
}
