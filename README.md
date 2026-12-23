# Getting Started with Okteto Divert

This sample shows how to use [Okteto Divert](https://www.okteto.com/docs/application-environments/divert/) in an application with gRPC, a message queue, and several databases. Messages sends messages and charges them to an account. It has three subsystems, each one with its own services, database, and queue: `frontend`, `delivery`, and `accounts`.

![The architecture of Messages: one Okteto Namespace with the frontend, delivery and accounts subsystems. Three paths of one host lead to frontend, delivery-api and accounts-api. A message goes from delivery-api to RabbitMQ and to delivery-worker, and both call accounts-grpc.](docs/architecture.png)

Okteto deploys the three subsystems in a Shared Namespace with the Okteto Manifest at the root of the repository. The Okteto Manifest of each subsystem deploys only that subsystem in an Overlay Namespace, and Divert routes the requests with your divert header to it.

Follow the [Getting Started with Divert](https://www.okteto.com/docs/application-environments/divert/quickstart/) guide.
