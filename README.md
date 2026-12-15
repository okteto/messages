# Messages

Messages is a sample application for [Okteto Divert](https://www.okteto.com/docs/development/divert/). It is small on purpose: two Go subsystems that talk over gRPC, each with its own database, one queue, and a web page to use them. Each piece is there to exercise one pattern you meet when you adopt Divert in an application with gRPC, message queues and several databases.

> **Status:** the application is implemented and runs as a full replica. Divert and header propagation are not configured yet: the [Divert patterns](#divert-patterns) section describes the design.

## Architecture

![The architecture of Messages: one Okteto Namespace with the frontend, delivery and accounts subsystems. Three paths of one host lead to frontend, delivery-api and accounts-api. A message goes from delivery-api to RabbitMQ and to delivery-worker, and both call accounts-grpc.](docs/architecture.png)

The application has three subsystems. Each one owns its services, its database and its queue, and they share one host, `messages-<namespace>`, where each path leads to one subsystem.

## What happens when you send a message

On the web page you choose a type of message and the account that pays for it. Each type has a cost in credits:

| Type | Cost |
|---|---|
| Text | 1 credit |
| Photo | 5 credits |
| Video | 20 credits |

The application starts with two accounts: `personal`, with 100 credits, and `business`, with 1000 credits.

When you select **Send**, the page calls `POST /v2/messages`. The numbers match the ones in the diagram:

1. **`delivery-api` receives the request.** The path `/v2/messages` of the shared host leads to it.
2. **`accounts-grpc` authorizes the message.** `delivery-api` asks it, over gRPC, if the account exists and has enough credits for this type of message. If it doesn't, the request fails and nothing else happens.
3. **The message goes to the queue.** `delivery-api` stores the message as `queued` in its PostgreSQL, publishes it to RabbitMQ and answers the page. `delivery-worker` takes the message from the queue and delivers it. The delivery is simulated: the worker waits for half a second.
4. **`accounts-grpc` charges the account.** `delivery-worker` asks it, over gRPC, to deduct the cost of the message from the credits of the account. Then it stores the message as `sent`.

The page waits until the message is `sent`, and then shows the new credits of each account.

### Follow a message in the logs

Every service writes one line to its logs for each step, with its name, its namespace and the id of the message. To see which service handled a message, and in which namespace, read the logs of each service:

```console
$ kubectl logs deploy/delivery-api
INFO message queued service=delivery-api namespace=cindy message=faa6e5870599f56a account=business type=photo cost=5

$ kubectl logs deploy/accounts-grpc
INFO authorized service=accounts-grpc namespace=cindy message=faa6e5870599f56a account=business amount=5 balance=1000
INFO charged service=accounts-grpc namespace=cindy message=faa6e5870599f56a account=business amount=5 balance=995

$ kubectl logs deploy/delivery-worker
INFO message sent service=delivery-worker namespace=cindy message=faa6e5870599f56a account=business type=photo cost=5
```

## Components

Each subsystem is a folder with its Go code, its Helm chart and its Okteto Manifest. A subsystem owns everything it needs: its API, its workers, its database and its queue.

### delivery subsystem

Owns the messages, their status and the queue used to deliver them. No other subsystem reads its database or its queue.

| Component | What it does |
|---|---|
| `delivery-api` | REST API behind `/v2/messages`. Authorizes the message against `accounts-grpc`, stores it and publishes it to the queue. It also lists the types of message and their cost. |
| `delivery-worker` | Consumes the queue. Delivers each message, charges the account through `accounts-grpc` and updates the status of the message. |
| `delivery-postgresql` | PostgreSQL with the `delivery` database. The components create the schema with migrations at startup. |
| `delivery-rabbitmq` | RabbitMQ with the `delivery` vhost and the `send` queue. |

### accounts subsystem

Owns the accounts and their credits. Other subsystems reach this data only through its gRPC API.

| Component | What it does |
|---|---|
| `accounts-api` | REST API behind `/v2/accounts`. Returns the accounts and their credits. The web page uses it to show them. |
| `accounts-grpc` | Internal gRPC API with two methods: `Authorize` checks that an account can pay the cost of a message, and `Charge` deducts that cost when the message is delivered. It has no public endpoint. |
| `accounts-postgresql` | PostgreSQL with the `accounts` database. The components create the schema and the seed accounts with migrations at startup. |

### frontend subsystem

| Component | What it does |
|---|---|
| `frontend` | Serves the web page of the application. The page calls the REST APIs of the other subsystems from the browser: you choose a type of message and an account, send the message, and see the credits of each account. |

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

Open the `messages` endpoint of your Namespace, such as `https://messages-cindy.okteto.example.com`. Choose a type of message and an account, and select **Send**. The page tells you when the message is sent and updates the credits of the account.

You can also use the REST APIs directly. Send a message:

```bash
curl -X POST https://messages-cindy.okteto.example.com/v2/messages \
  -H "Content-Type: application/json" \
  -d '{"account_id": "business", "type": "photo"}'
```

Then read the message, with the `id` of the response, and the credits of the account:

```bash
curl https://messages-cindy.okteto.example.com/v2/messages/<id>
curl https://messages-cindy.okteto.example.com/v2/accounts/business
```

`GET /v2/messages/types` lists the types of message and their cost.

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
