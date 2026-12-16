{{/* Environment shared by every component of the delivery domain. */}}
{{- define "delivery.env" -}}
- name: NAMESPACE
  valueFrom:
    fieldRef:
      fieldPath: metadata.namespace
# The addresses have the namespace to avoid writes to the shared database and
# the shared queue. With Divert, a short name such as "delivery-postgresql"
# resolves to the Shared Namespace when the service is missing in this namespace.
- name: DATABASE_URL
  value: postgres://delivery:delivery@delivery-postgresql.{{ .Release.Namespace }}:5432/delivery
- name: AMQP_URL
  value: amqp://delivery:delivery@delivery-rabbitmq.{{ .Release.Namespace }}:5672/delivery
# Other subsystems are reached through their API, by short service name, so
# Okteto Divert can route the call to your namespace or to the Shared Namespace.
- name: ACCOUNTS_GRPC_ADDR
  value: accounts-grpc:9090
{{- end }}
