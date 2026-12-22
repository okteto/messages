# Messages

Messages is a sample application for [Okteto Divert](https://www.okteto.com/docs/application-environments/divert/quickstart/). It is small on purpose: two Go subsystems that talk over gRPC, each with its own database, one queue, and a web page to use them. Each piece is there to exercise one pattern you meet when you adopt Divert in an application with gRPC, message queues and several databases.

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

The Shared Namespace runs the whole application. The Okteto Manifest in the root of the repository deploys the three subsystems. It deploys the Okteto Manifest of each one with `--divert=false`, which ignores its `divert` section:

```bash
okteto namespace create staging
kubectl annotate namespace staging divert.okteto.com=true
okteto deploy --wait
```

The annotation adds the sidecar of Okteto Divert to every pod of the namespace. The sidecar routes the calls between services by their `baggage` header. Annotate the namespace before you deploy: a pod that is already running gets the sidecar when it is created again.

To choose pod by pod, set the same annotation on a pod: `"false"` leaves the pod without the sidecar, and `"true"` adds it in a namespace without the annotation. In this application, PostgreSQL and RabbitMQ have it set to `"false"`. Do the same for your data stores, and for any other pod that makes no HTTP or gRPC calls to other services: the sidecar has nothing to route there, and the pod runs with one container less.

## Deploy a subsystem with Divert

Create your own namespace, the Overlay Namespace, and deploy only the subsystem you change, with its Okteto Manifest:

```bash
okteto namespace create cindy
okteto deploy -f delivery/okteto.yaml --wait
```

The `divert` section of that Okteto Manifest lists the services of the Shared Namespace that the subsystem replaces. The Shared Namespace is `staging` unless you set another one, with `--var SHARED_NAMESPACE=<namespace>`.

Send your requests to the host of the Shared Namespace with your divert header, `baggage: okteto-divert=cindy`:

```bash
curl -H "baggage: okteto-divert=cindy" https://messages-staging.<your Okteto domain>/v2/messages
```

Requests with the header reach the services of your Overlay Namespace. The Shared Namespace serves every other request, and every service that you didn't deploy. In a browser, use an extension that adds the header to your requests.

Every service forwards the `baggage` header to the gRPC calls it makes and to the messages it publishes, so the header reaches the last service of the chain.

> **Recommendation:** to avoid writes to the shared database, address the databases and queues that a subsystem owns with their namespace, such as `delivery-postgresql.cindy`. With Divert, a short name such as `delivery-postgresql` resolves to the Shared Namespace when the database is missing in your Overlay Namespace, and your code would write to the shared database without any error. With the namespace in the address, the service fails to start instead. Keep short names for the services of other subsystems, such as `accounts-grpc`: that is what lets Divert route those calls.

### Deploy several subsystems in one Overlay Namespace

Divert composes. To change two subsystems at once, deploy both in the same Overlay Namespace:

```bash
okteto deploy -f accounts/okteto.yaml --wait
okteto deploy -f delivery/okteto.yaml --wait
```

The subsystems of your Overlay Namespace talk to each other. `delivery-api` and `delivery-worker` call `accounts-grpc` by its service name. That name resolves to your Overlay Namespace first, and to the Shared Namespace when you didn't deploy the service. So your delivery subsystem calls your accounts subsystem, and the Shared Namespace still serves the frontend.

The accounts and delivery subsystems are separate Development Environments, so you can add one to your Overlay Namespace, or redeploy it, without touching the other.

### Isolate the data of the shared accounts services

If you deploy only the delivery subsystem, your messages are charged by the `accounts-grpc` service of the Shared Namespace. To keep those charges out of the shared database, create a branch of the accounts database for your Overlay Namespace:

```bash
okteto deploy -f accounts/branch/okteto.yaml
```

A branch is a copy of the accounts database in the same PostgreSQL server. The application chooses the database, not Divert: for each request, the data access layer of the accounts services ([`branches.go`](accounts/internal/store/branches.go)) reads the divert key from the `baggage` header and uses the branch of that key. Requests without a key, or whose key has no branch, use the shared database.

```bash
curl https://messages-staging.<your Okteto domain>/v2/accounts                                      # the shared balances
curl -H "baggage: okteto-divert=cindy" https://messages-staging.<your Okteto domain>/v2/accounts    # the balances of cindy
```

- **Start again from the current data:** a branch doesn't get the later changes of the shared database. Deploy it again with `--var BRANCH_COMMAND=reset`.
- **Delete the branch:** run `okteto destroy -f accounts/branch/okteto.yaml` before you delete your namespace. Deleting the namespace doesn't run the destroy commands, so the branch would stay in the shared server. For the next hour, the accounts services reject the requests with your key, so a message that is still in a queue isn't charged to the shared database.
- **Change the schema:** the shared accounts services run the shared code, which can fail with the schema of your branch. Deploy the accounts subsystem in your Overlay Namespace instead.

Branches use the `clone` method of PostgreSQL 18. In a filesystem with reflinks, such as XFS, they are copy-on-write: a branch takes milliseconds and only uses disk for the data that changes. In other filesystems, each branch is a full copy, which is fine for the size of this database. To use XFS, create a StorageClass with `csi.storage.k8s.io/fstype: xfs`, and set it when you deploy the Shared Namespace for the first time:

```bash
okteto deploy --wait --var POSTGRESQL_STORAGE_CLASS=<your XFS StorageClass>
```
