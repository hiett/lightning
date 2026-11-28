# @hiett/lightning-relay

A Relay network layer for [lightning](https://github.com/hiett/lightning)'s
live-query websocket. Queries, mutations and live queries share one socket.

## Install

```sh
npm install @hiett/lightning-relay relay-runtime
```

## Quick start

```ts
import { Environment, RecordSource, Store } from "relay-runtime";
import { createLightningNetwork } from "@hiett/lightning-relay";

export const environment = new Environment({
  network: createLightningNetwork({ url: "wss://api.example.com/graphql" }),
  store: new Store(new RecordSource()),
});
```

To fetch a token before connecting, pass `connect` instead of `url`:

```ts
createLightningNetwork({
  connect: async () => {
    const token = await getAccessToken();
    return new WebSocket(`wss://api.example.com/graphql?token=${token}`);
  },
});
```

To control the socket yourself, or share it between environments, pass a
`LightningConnection`:

```ts
const connection = new LightningConnection({ url: "wss://api.example.com/graphql" });
const network = createLightningNetwork({ connection });

connection.close(); // ends every subscription and rejects in-flight mutations
```

## Operations

| Relay operation | Sent as | Result |
| --- | --- | --- |
| query | `subscribe`, then `unsubscribe` | The first payload. |
| mutation | `mutate` | The result payload. |
| subscription | `subscribe` | A full payload each time the data changes. |

A Relay `subscription` is a live query. With `live.Plugin()` on the server,
every query field is also on the subscription root, so any query can be made
live by writing it as a subscription:

```graphql
subscription TasksLiveSubscription {
  tasks(first: 100) {
    edges { node { id title done } }
  }
}
```

Mutations are never queued: one sent while the socket is down rejects with
`lightning: not connected`. Queries and subscriptions wait for the socket and
are replayed after a reconnect. File uploads are not supported.

## Options

| Option | Default | |
| --- | --- | --- |
| `url` | | Server URL. One of `url` or `connect` is required. |
| `connect` | | `() => WebSocketLike \| Promise<WebSocketLike>`. Overrides `url`. |
| `webSocketImpl` | global `WebSocket` | For environments without one, e.g. `ws` in Node. |
| `connection` | | An existing `LightningConnection` to use. |
| `connectionTimeoutMs` | 30000 | Time allowed for `connect` and the socket to open. |
| `pingIntervalMs` | 30000 | Delay between a heartbeat reply and the next heartbeat. |
| `pingTimeoutMs` | 30000 | Time allowed for a heartbeat reply. |
| `initialReconnectDelayMs` | 1000 | First reconnect delay; doubles per attempt, with jitter. |
| `maxReconnectDelayMs` | 30000 | Ceiling for the reconnect delay. |
| `mutationTimeoutMs` | 10000 | Time allowed for a mutation's reply. |
| `queryTimeoutMs` | 30000 | Time allowed for a query's first payload. |
| `extensions` | | Sent with every subscribe and mutate. May be a function. |
| `autoConnect` | `true` | Set `false` for SSR or tests. |
| `logger` | | `{ warn(message, detail?) }`. |

## Protocol

One websocket, one JSON envelope per text frame. The client sends
`{id, type, message}`:

- `subscribe` with `{query, operationName, variables}` runs a query live.
- `unsubscribe` stops it.
- `mutate` with `{query, operationName, variables}` runs a mutation.
- `echo` is a heartbeat; the server echoes it back.

The server replies with:

- `update`: a diff against the last update for that id. The first is a full
  snapshot. An unchanged result sends nothing.
- `result`: a mutation's result.
- `error`: a message string. The id is finished.

A diff is a scalar (the new value), `[v]` (replaced by `v`), `[]` (deleted), or
an object of changes. For a list, the keys are indices into the reordered list,
and `"$"`, if present, says where each item came from: an old index, a
`[start, length]` run, or `-1` for a new item. Items are matched by `id`, or
`cursor` for connection edges.

```ts
import { merge } from "@hiett/lightning-relay";

merge(["a", "b", "c", "d"], { $: [[1, 3], -1], "3": "e" });
// => ["b", "c", "d", "e"]
```

`LightningConnection`, `merge` and `toJson` are exported for use without Relay.

## Development

```sh
npm install
npm run typecheck
npm test
npm run build
```
