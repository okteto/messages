# Messages

Messages is a sample application for [Okteto Divert](https://www.okteto.com/docs/development/divert/). It is small on purpose: two Go subsystems that talk over gRPC, each with its own database, one queue, and a web page to use them. Each piece is there to exercise one pattern you meet when you adopt Divert in an application with gRPC, message queues and several databases.

> **Status:** the application is implemented and runs as a full replica. Divert and header propagation are not configured yet: the [Divert patterns](#divert-patterns) section describes the design.

## Architecture

```mermaid
flowchart TB
    client(["Client"])

    subgraph gateway["Gateway: messages-NAMESPACE (shared host, routed by path)"]
        rfrontend["/"]
        rmessages["/v2/messages"]
        raccounts["/v2/accounts"]
    end

    subgraph frontendsub["frontend subsystem"]
        frontend["frontend (web page)"]
    end

    subgraph messages["delivery subsystem"]
        mapi["delivery-api (REST)"]
        mworker["delivery-worker"]
        queue[("delivery-rabbitmq")]
        mdb[("delivery-postgresql")]
    end

    subgraph accounts["accounts subsystem"]
        aapi["accounts-api (REST)"]
        agrpc["accounts-grpc (gRPC)"]
        adb[("accounts-postgresql")]
    end

    client --> rfrontend
    client --> rmessages
    client --> raccounts
    rfrontend --> frontend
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

You send a message on behalf of an account. The account pays for each message that is delivered. The web page sends messages and shows how each one was delivered, and it uses the same REST APIs as any other client:

1. `POST /v2/messages` reaches `delivery-api`. It calls `accounts-grpc` to check that the account exists and has enough balance, stores the message as `queued` and publishes it to its own queue.
2. `delivery-worker` consumes the message, delivers it (a simulated send), calls `accounts-grpc` to charge the account and marks the message as `sent`.
3. `GET /v2/messages/{id}` returns the message, its status and its route trace.
4. `GET /v2/accounts/{id}` returns the account and its current balance.

The application starts with two accounts: `demo`, with a balance of 1000, and `empty`, with no balance. Each delivered message costs 1.

### Route trace

Every hop that handles a message appends `<component>@<namespace>` to its trace, for both the synchronous hops and the ones that happen after the queue:

```json
{
  "id": "8f3c",
  "status": "sent",
  "trace": [
    "delivery-api@staging",
    "accounts-grpc@cindy",
    "delivery-worker@staging",
    "accounts-grpc@cindy"
  ]
}
```

The trace shows which namespace served each step of a request, so you can see where Divert sent it. The end-to-end tests assert on it.

## Components

Each subsystem is a folder with its Go code, its Helm chart and its Okteto Manifest. A subsystem owns everything it needs: its API, its workers, its database and its queue.

### delivery subsystem

Owns the messages, their status and the queue used to deliver them. No other subsystem reads its database or its queue.

| Component | What it does |
|---|---|
| `delivery-api` | REST API behind `/v2/messages`. Authorizes the request against `accounts-grpc`, stores the message and publishes it to the queue. |
| `delivery-worker` | Consumes the queue. Delivers each message, charges the account through `accounts-grpc` and updates the message status. |
| `delivery-postgresql` | PostgreSQL with the `delivery` database. The components create the schema with migrations at startup. |
| `delivery-rabbitmq` | RabbitMQ with the `delivery` vhost and the `send` queue. |

### accounts subsystem

Owns the accounts and their balances. Other subsystems reach this data only through its gRPC API.

| Component | What it does |
|---|---|
| `accounts-api` | REST API behind `/v2/accounts`. Returns an account and its balance. |
| `accounts-grpc` | Internal gRPC API with two methods: `Authorize` checks that an account can send a message, and `Charge` deducts the cost of a delivered message. It has no public endpoint. |
| `accounts-postgresql` | PostgreSQL with the `accounts` database. The components create the schema and the seed accounts with migrations at startup. |

### frontend subsystem

| Component | What it does |
|---|---|
| `frontend` | Serves the web page of the application. The page calls the REST APIs of the other subsystems from the browser, and shows, for each message, the services that handled it and the namespace where each one ran. |

### Gateway

Every subsystem shares one host, `messages-<namespace>`. Each one has its own `HTTPRoute`, matched by path prefix: `/v2/messages`, `/v2/accounts`, and `/` for the frontend.

## Deploy

The Okteto Manifest in the root of the repository deploys the whole application. It deploys the Okteto Manifest of each subsystem:

```bash
okteto deploy --wait
```

To deploy a single subsystem, use its own Okteto Manifest:

```bash
okteto deploy -f accounts/okteto.yaml
okteto deploy -f delivery/okteto.yaml
okteto deploy -f frontend/okteto.yaml
```

The Okteto Manifests don't set a `name`, so Okteto takes the name from the repository. Every subsystem you deploy in a Namespace is part of one Development Environment, `messages`. To remove it, with its volumes:

```bash
okteto destroy --volumes
```

`okteto destroy` removes the whole Development Environment, also when you pass the Okteto Manifest of a single subsystem.

## Try it

Open the `messages` endpoint of your Namespace, such as `https://messages-cindy.okteto.example.com`, and send a message from the page. The list shows the status of each message and its route trace.

You can also use the REST APIs directly. Send a message:

```bash
curl -X POST https://messages-cindy.okteto.example.com/v2/messages \
  -H "Content-Type: application/json" \
  -d '{"account_id": "demo", "to": "+15550100", "body": "Hello"}'
```

Then read the message, with the `id` of the response, and the balance of the account:

```bash
curl https://messages-cindy.okteto.example.com/v2/messages/<id>
curl https://messages-cindy.okteto.example.com/v2/accounts/demo
```

Run the end-to-end tests against your Namespace:

```bash
okteto test e2e
```

## Development

`accounts/proto` has the definition of the gRPC API of the accounts subsystem. Each subsystem keeps its own copy of the generated code, so it builds from its own folder. To regenerate it, install [buf](https://buf.build/docs/cli/installation/), `protoc-gen-go` and `protoc-gen-go-grpc`, and run:

```bash
make proto
```

## Divert patterns

> This section describes the design. It isn't implemented yet.

In Divert, a Shared Namespace runs the whole application. A developer deploys only the subsystem they are changing in their own overlay namespace. Requests that carry the `baggage: okteto-divert=<namespace>` header reach the overlay copy of a service when there is one, and the shared copy otherwise.

| Pattern | Where Messages exercises it |
|---|---|
| Path routing on a shared host | `/v2/messages` and `/v2/accounts` share `messages-<namespace>`. With the header, the path of the diverted subsystem goes to the overlay and the other path stays in the Shared Namespace. |
| gRPC between services | Divert only `accounts`. `delivery-api` keeps running in the Shared Namespace and its gRPC calls must reach the overlay `accounts-grpc`. |
| Fallback to the Shared Namespace | Divert only `delivery`. Its gRPC calls resolve to the shared `accounts-grpc`, because the overlay has none. |
| Header propagation over HTTP and gRPC | Every component copies the `baggage` header from the request it receives to the requests it makes, including the components you never deploy in your overlay. |
| Header propagation through a queue | `delivery-api` copies `baggage` into the headers of the message it publishes. `delivery-worker` reads it back and sends it on its gRPC call to `accounts-grpc`. |
| Service-owned queue | The `delivery` overlay deploys `delivery-api` and `delivery-worker` together with `delivery-rabbitmq`, so every message published in the overlay is consumed in the overlay. |
| Database per subsystem | An overlay deploys the PostgreSQL of the subsystem it changes, created empty by the migrations. The other subsystem keeps using its database in the Shared Namespace. |
| Dedicated endpoint | Each overlay gets its own endpoint for the shared host, which adds the divert header for you. |

### What an overlay deploys

| You are changing | The overlay deploys | Stays in the Shared Namespace |
|---|---|---|
| `delivery` | `delivery-api`, `delivery-worker`, `delivery-postgresql` and `delivery-rabbitmq` | `accounts-api`, `accounts-grpc` and `accounts-postgresql` |
| `accounts` | `accounts-api`, `accounts-grpc` and `accounts-postgresql` | `delivery-api`, `delivery-worker`, `delivery-postgresql` and `delivery-rabbitmq` |

The overlay runs the database and the broker of the subsystem under the same service names as in the Shared Namespace. A service name resolves to the overlay namespace first, so the components in the overlay connect to their own copies with the same configuration. The data starts empty: the migrations create the schema, and `accounts` creates its seed accounts.

## Not covered yet

Events that several subsystems consume from one shared exchange. This pattern needs routing at the message level, where each consumer filters messages by the divert header. It comes after the patterns above work end to end.
