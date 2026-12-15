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
