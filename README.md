# Messages

Messages is a sample application for [Okteto Divert](https://www.okteto.com/docs/development/divert/). It is small on purpose: two Go subsystems that talk over gRPC, each with its own database, one queue, and a web page to use them. Each piece is there to exercise one pattern you meet when you adopt Divert in an application with gRPC, message queues and several databases.

## Architecture

![The architecture of Messages: one Okteto Namespace with the frontend, delivery and accounts subsystems. Three paths of one host lead to frontend, delivery-api and accounts-api. A message goes from delivery-api to RabbitMQ and to delivery-worker, and both call accounts-grpc.](docs/architecture.png)

The application has three subsystems. Each one owns its services, its database and its queue, and they share one host, `messages-<namespace>`, where each path leads to one subsystem.

Each service logs one line for each step of a message, with its name, its namespace and the id of the message:

```
INFO authorized service=accounts-grpc namespace=cindy message=faa6e5870599f56a account=business amount=5 balance=1000
INFO message queued service=delivery-api namespace=cindy message=faa6e5870599f56a account=business type=photo cost=5
INFO charged service=accounts-grpc namespace=cindy message=faa6e5870599f56a account=business amount=5 balance=995
INFO message sent service=delivery-worker namespace=cindy message=faa6e5870599f56a account=business type=photo cost=5
```

## Deploy the Shared Namespace

The Shared Namespace runs the whole application. The Okteto Manifest in the root of the repository deploys the three subsystems, without Divert:

```bash
okteto namespace create staging
okteto deploy --wait
```

The Okteto Manifests of the subsystems use `staging` as the Shared Namespace. If yours has another name, set the `SHARED_NAMESPACE` variable when you deploy a subsystem, such as `--var SHARED_NAMESPACE=my-staging`.

## Deploy a subsystem with Divert

Create your own namespace, the Overlay Namespace, and deploy only the subsystem you change, with its Okteto Manifest:

```bash
okteto namespace create cindy
okteto deploy -f delivery/okteto.yaml --wait
```

Each subsystem has its own Okteto Manifest, and deploys everything it owns:

| Okteto Manifest | Your Overlay Namespace runs | The Shared Namespace serves |
|---|---|---|
| `frontend/okteto.yaml` | `frontend` | The delivery and accounts subsystems |
| `delivery/okteto.yaml` | `delivery-api`, `delivery-worker`, their PostgreSQL and their RabbitMQ | The frontend and accounts subsystems |
| `accounts/okteto.yaml` | `accounts-api`, `accounts-grpc` and their PostgreSQL | The frontend and delivery subsystems |

Requests with your divert header, `baggage: okteto-divert=cindy`, reach the services of your Overlay Namespace. The Shared Namespace serves every other request, and every service that you didn't deploy.

Every service forwards the `baggage` header to the gRPC calls it makes and to the messages it publishes, so the header reaches the last service of the chain.

### Deploy several subsystems in one Overlay Namespace

Divert composes. To change two subsystems at once, deploy both in the same Overlay Namespace:

```bash
okteto deploy -f accounts/okteto.yaml --wait
okteto deploy -f delivery/okteto.yaml --wait
```

The subsystems of your Overlay Namespace talk to each other. `delivery-api` and `delivery-worker` call `accounts-grpc` by its service name. That name resolves to your Overlay Namespace first, and to the Shared Namespace when you didn't deploy the service. So your delivery subsystem calls your accounts subsystem, and the Shared Namespace still serves the frontend.

The accounts and delivery subsystems are separate Development Environments, so you can add one to your Overlay Namespace, or redeploy it, without touching the other.
