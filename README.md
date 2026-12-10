# Messages

Messages is a sample application for [Okteto Divert](https://www.okteto.com/docs/development/divert/). It is small on purpose: two Go domains that talk over gRPC, one queue and one database per domain. Each piece is there to exercise one pattern you meet when you adopt Divert in an application with gRPC, message queues and several databases.

> **Status:** this README describes the design. The code lands in follow-up commits.

## Architecture

```mermaid
flowchart TB
    client(["Client"])

    subgraph gateway["Gateway: api-NAMESPACE (shared host, routed by path)"]
        rmessages["/v2/messages"]
        raccounts["/v2/accounts"]
    end

    subgraph messages["messages domain"]
        mapi["messages-api (REST)"]
        mworker["messages-worker"]
    end

    subgraph accounts["accounts domain"]
        aapi["accounts-api (REST)"]
        agrpc["accounts-grpc (gRPC)"]
    end

    queue[("RabbitMQ: vhost messages")]

    subgraph postgres["PostgreSQL (one instance)"]
        mdb[("messages database")]
        adb[("accounts database")]
    end

    client --> rmessages
    client --> raccounts
    rmessages --> mapi
    raccounts --> aapi

    mapi -->|"gRPC Authorize"| agrpc
    mapi -->|"publish"| queue
    queue -->|"consume"| mworker
    mworker -->|"gRPC Charge"| agrpc

    mapi --> mdb
    mworker --> mdb
    aapi --> adb
    agrpc --> adb
```

## What the app does

You send a message on behalf of an account. The account pays for each message that is delivered.

1. `POST /v2/messages` reaches `messages-api`. It calls `accounts-grpc` to check that the account exists and has enough balance, stores the message as `queued` and publishes it to its own queue.
2. `messages-worker` consumes the message, delivers it (a simulated send), calls `accounts-grpc` to charge the account and marks the message as `sent`.
3. `GET /v2/messages/{id}` returns the message, its status and its route trace.
4. `GET /v2/accounts/{id}` returns the account and its current balance.

### Route trace

Every hop that handles a message appends `<component>@<namespace>` to its trace, for both the synchronous hops and the ones that happen after the queue:

```json
{
  "id": "8f3c",
  "status": "sent",
  "trace": [
    "messages-api@staging",
    "accounts-grpc@cindy",
    "messages-worker@staging",
    "accounts-grpc@cindy"
  ]
}
```

The trace shows which namespace served each step of a request, so you can see where Divert sent it. The end-to-end tests assert on it.

## Components

### messages domain

Owns the messages, their status and the queue used to deliver them. No other domain reads its database or its queue.

| Component | What it does |
|---|---|
| `messages-api` | REST API behind `/v2/messages`. Authorizes the request against `accounts-grpc`, stores the message and publishes it to the `messages` vhost. |
| `messages-worker` | Consumes the queue in the `messages` vhost. Delivers each message, charges the account through `accounts-grpc` and updates the message status. |

### accounts domain

Owns the accounts and their balances. Other domains reach this data only through its gRPC API.

| Component | What it does |
|---|---|
| `accounts-api` | REST API behind `/v2/accounts`. Returns an account and its balance. |
| `accounts-grpc` | Internal gRPC API with two methods: `Authorize` checks that an account can send a message, and `Charge` deducts the cost of a delivered message. It has no public endpoint. |

### Infrastructure

| Component | What it does |
|---|---|
| Gateway | Exposes both REST APIs on one shared host, `api-<namespace>`. Each API has its own `HTTPRoute`, matched by path prefix. |
| PostgreSQL | One instance with one database per domain: `messages` and `accounts`. Each domain creates its own schema with migrations at startup, and `accounts` seeds a demo account. |
| RabbitMQ | One instance with one vhost per domain that needs a queue. Today that is the `messages` vhost. |

## Divert patterns

In Divert, a Shared Namespace runs the whole application. A developer deploys only the domain they are changing in their own overlay namespace. Requests that carry the `baggage: okteto-divert=<namespace>` header reach the overlay copy of a service when there is one, and the shared copy otherwise.

| Pattern | Where Messages exercises it |
|---|---|
| Path routing on a shared host | `/v2/messages` and `/v2/accounts` share `api-<namespace>`. With the header, the path of the diverted domain goes to the overlay and the other path stays in the Shared Namespace. |
| gRPC between services | Divert only `accounts`. `messages-api` keeps running in the Shared Namespace and its gRPC calls must reach the overlay `accounts-grpc`. |
| Fallback to the Shared Namespace | Divert only `messages`. Its gRPC calls resolve to the shared `accounts-grpc`, because the overlay has none. |
| Header propagation over HTTP and gRPC | Every component copies the `baggage` header from the request it receives to the requests it makes, including the components you never deploy in your overlay. |
| Header propagation through a queue | `messages-api` copies `baggage` into the headers of the message it publishes. `messages-worker` reads it back and sends it on its gRPC call to `accounts-grpc`. |
| Service-owned queue | The `messages` overlay deploys `messages-api` and `messages-worker` together with their own RabbitMQ, so every message published in the overlay is consumed in the overlay. |
| Database per domain | An overlay deploys its own PostgreSQL with the database of the domain it changes, created empty by the migrations. The other domain keeps using its database in the Shared Namespace. |
| Dedicated endpoint | Each overlay gets its own endpoint for the shared host, which adds the divert header for you. |

### What an overlay deploys

| You are changing | The overlay deploys | Stays in the Shared Namespace |
|---|---|---|
| `messages` | `messages-api`, `messages-worker`, PostgreSQL with the `messages` database and RabbitMQ with the `messages` vhost | `accounts-api`, `accounts-grpc` and their database |
| `accounts` | `accounts-api`, `accounts-grpc` and PostgreSQL with the `accounts` database | `messages-api`, `messages-worker`, their database and RabbitMQ |

The overlay runs its own PostgreSQL and RabbitMQ under the same service names as in the Shared Namespace. A service name resolves to the overlay namespace first, so the components in the overlay connect to their own copies with the same configuration. The data starts empty: the migrations create the schema, and `accounts` seeds its demo account.

## Not covered yet

Events that several domains consume from one shared exchange. This pattern needs routing at the message level, where each consumer filters messages by the divert header. It comes after the patterns above work end to end.
