{{/* Environment shared by every component of the messages domain. */}}
{{- define "messages.env" -}}
- name: NAMESPACE
  valueFrom:
    fieldRef:
      fieldPath: metadata.namespace
- name: DATABASE_URL
  value: postgres://messages:messages@messages-postgresql:5432/messages
- name: AMQP_URL
  value: amqp://messages:messages@messages-rabbitmq:5672/messages
# Other domains are reached through their API, by service name.
- name: ACCOUNTS_GRPC_ADDR
  value: accounts-grpc:9090
{{- end }}
