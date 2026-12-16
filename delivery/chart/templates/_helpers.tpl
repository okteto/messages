{{/* Environment shared by every component of the delivery domain. */}}
{{- define "delivery.env" -}}
- name: NAMESPACE
  valueFrom:
    fieldRef:
      fieldPath: metadata.namespace
# The database and the queue belong to this subsystem, so their addresses have
# the namespace. A short name would resolve to the Shared Namespace when they
# are missing here.
- name: DATABASE_URL
  value: postgres://delivery:delivery@delivery-postgresql.{{ .Release.Namespace }}:5432/delivery
- name: AMQP_URL
  value: amqp://delivery:delivery@delivery-rabbitmq.{{ .Release.Namespace }}:5672/delivery
# Other subsystems are reached through their API, by short service name, so
# Okteto Divert can route the call to your namespace or to the Shared Namespace.
- name: ACCOUNTS_GRPC_ADDR
  value: accounts-grpc:9090
{{- end }}
