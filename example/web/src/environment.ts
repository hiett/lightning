import { Environment, RecordSource, Store } from "relay-runtime";
import { createLightningNetwork } from "@hiett/lightning-relay";

const url = import.meta.env.VITE_LIGHTNING_URL ?? "ws://localhost:8080/graphql/live";

export const environment = new Environment({
  network: createLightningNetwork({ url }),
  store: new Store(new RecordSource()),
});
