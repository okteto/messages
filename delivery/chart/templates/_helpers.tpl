{{/* Environment shared by every component of the delivery domain. */}}
{{- define "delivery.env" -}}
- name: NAMESPACE
  valueFrom:
    fieldRef:
      fieldPath: metadata.namespace
- name: DATABASE_URL
  value: postgres://delivery:delivery@delivery-postgresql:5432/delivery
- name: AMQP_URL
  value: amqp://delivery:delivery@delivery-rabbitmq:5672/delivery
# Other domains are reached through their API, by service name.
- name: ACCOUNTS_GRPC_ADDR
  value: accounts-grpc:9090
{{- end }}
