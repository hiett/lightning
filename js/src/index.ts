/** A Relay network layer for lightning's live-query websocket. */

export {
  createLightningNetwork,
  ERROR_QUERY_TIMEOUT,
  ERROR_UPLOADABLES,
} from "./network.js";
export type { LightningNetworkOptions } from "./network.js";

export {
  LightningConnection,
  LightningConnectionError,
  LightningServerError,
  ERROR_CLOSED,
  ERROR_MUTATION_TIMEOUT,
  ERROR_NOT_CONNECTED,
} from "./connection.js";
export type {
  ConnectFunction,
  ConnectionStatus,
  LightningConnectionOptions,
  Logger,
  SubscriptionHandle,
  SubscriptionHandlers,
  WebSocketLike,
} from "./connection.js";

export { merge, toJson } from "./merge.js";
export type {
  JsonObject,
  JsonScalar,
  JsonValue,
  MergeValue,
} from "./merge.js";

export { parseServerEnvelope } from "./protocol.js";
export type {
  ClientEnvelope,
  OperationMessage,
  ServerEnvelope,
} from "./protocol.js";
