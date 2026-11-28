import { Network, Observable } from "relay-runtime";
import type {
  CacheConfig,
  GraphQLResponse,
  RequestParameters,
  UploadableMap,
  Variables,
} from "relay-runtime";

import {
  LightningConnection,
  LightningConnectionError,
  type LightningConnectionOptions,
  type SubscriptionHandle,
} from "./connection.js";
import { merge, toJson, type MergeValue } from "./merge.js";
import type { OperationMessage } from "./protocol.js";

export const ERROR_QUERY_TIMEOUT = "lightning: query timed out";
export const ERROR_UPLOADABLES =
  "lightning: file uploads are not supported by this protocol; the websocket " +
  "carries JSON text frames only. Upload out of band and send the result as a " +
  "variable.";
const ERROR_NOT_AN_OBJECT =
  "lightning: server sent a payload that is not an object";

/** Options for {@link createLightningNetwork}: the connection's, plus these. */
export interface LightningNetworkOptions extends LightningConnectionOptions {
  /** A connection to use instead of opening one, e.g. to share a socket. */
  connection?: LightningConnection;

  /** How long a query waits for its first payload, socket included. Default 30s. */
  queryTimeoutMs?: number;
}

/**
 * Builds a Relay `Network` backed by a lightning websocket. Queries and
 * mutations resolve once; subscriptions are live queries that emit the query's
 * full payload each time its data changes.
 *
 * ```ts
 * const environment = new Environment({
 *   network: createLightningNetwork({ url: "wss://example.com/graphql" }),
 *   store: new Store(new RecordSource()),
 * });
 * ```
 */
export function createLightningNetwork(
  options: LightningNetworkOptions = {},
): ReturnType<typeof Network.create> {
  const connection = options.connection ?? new LightningConnection(options);
  const queryTimeoutMs = options.queryTimeoutMs ?? 30_000;

  const fetchFn = (
    request: RequestParameters,
    variables: Variables,
    _cacheConfig: CacheConfig,
    uploadables?: UploadableMap | null,
  ): Promise<GraphQLResponse> => {
    if (uploadables != null && Object.keys(uploadables).length > 0) {
      return Promise.reject(new Error(ERROR_UPLOADABLES));
    }

    let operation: OperationMessage;
    try {
      operation = toOperationMessage(request, variables);
    } catch (error) {
      return Promise.reject(asError(error));
    }

    if (request.operationKind === "mutation") {
      return connection.mutate(operation).then((message) =>
        // A result is wrapped as a replacement; merge unwraps it.
        toGraphQLResponse(merge(undefined, message)),
      );
    }

    return fetchOnce(connection, operation, queryTimeoutMs);
  };

  const subscribeFn = (request: RequestParameters, variables: Variables) =>
    Observable.create<GraphQLResponse>((sink) => {
      // Declared before subscribe(), which may call onReset synchronously.
      let payload: MergeValue;

      let handle: SubscriptionHandle;
      try {
        handle = connection.subscribe(toOperationMessage(request, variables), {
          onReset: () => {
            payload = undefined;
          },
          onUpdate: (message) => {
            payload = merge(payload, message);
            sink.next(toGraphQLResponse(payload));
          },
          onError: (error) => {
            sink.error(error);
          },
        });
      } catch (error) {
        sink.error(asError(error));
        return;
      }

      return () => {
        handle.dispose();
      };
    });

  return Network.create(fetchFn, subscribeFn);
}

/** Runs a query: subscribe, take the first payload, unsubscribe. */
function fetchOnce(
  connection: LightningConnection,
  operation: OperationMessage,
  timeoutMs: number,
): Promise<GraphQLResponse> {
  return new Promise<GraphQLResponse>((resolve, reject) => {
    let settled = false;

    const handle = connection.subscribe(operation, {
      onReset: () => {},
      onUpdate: (message) => {
        if (claim()) {
          resolve(toGraphQLResponse(merge(undefined, message)));
        }
      },
      onError: (error) => {
        if (claim()) {
          reject(error);
        }
      },
    });

    const timeout = setTimeout(() => {
      if (claim()) {
        reject(new LightningConnectionError(ERROR_QUERY_TIMEOUT));
      }
    }, timeoutMs);

    // More updates can arrive before the unsubscribe lands; the first wins.
    function claim(): boolean {
      if (settled) {
        return false;
      }
      settled = true;
      clearTimeout(timeout);
      handle.dispose();
      return true;
    }
  });
}

function toOperationMessage(
  request: RequestParameters,
  variables: Variables,
): OperationMessage {
  if (request.text == null) {
    throw new Error(
      `lightning: operation "${request.name}" has no query text. Persisted ` +
        "queries are not supported by this protocol; build without " +
        "--persist-output.",
    );
  }

  return {
    query: request.text,
    operationName: request.name,
    variables: variables as Record<string, unknown>,
  };
}

function toGraphQLResponse(payload: MergeValue): GraphQLResponse {
  // A copy, so Relay never holds the merge state the next diff applies to.
  const data = toJson(payload);

  if (data === null || typeof data !== "object" || Array.isArray(data)) {
    return { errors: [{ message: ERROR_NOT_AN_OBJECT }] };
  }

  return { data } as unknown as GraphQLResponse;
}

function asError(error: unknown): Error {
  return error instanceof Error ? error : new Error(String(error));
}
