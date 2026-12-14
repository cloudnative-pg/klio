---
sidebar_position: 2
description: >-
  The security features Klio provides, with links to their
  configuration.
---

# Security Features

| Feature | Summary | Details |
| ------- | ------- | ------- |
| Encryption at rest | Base backups and WAL files are encrypted. In each tier, one encryption key protects both, and it is kept in an Age-encrypted file | [Encryption](../klio_server.md#encryption), [Age Encryption](../klio_server.md#age-encryption) |
| Encryption in transit | Base backup traffic and WAL streaming both use TLS | [Encryption in Transit](../klio_server.md#encryption-in-transit) |
| Client authentication | mTLS: the client certificate's Common Name decides which cluster's backups and WAL files the client can access | [Authentication](../klio_server.md#authentication) |
| Server verification | The plugin checks the server certificate against a CA bundle | [TLS configuration](../plugin_configuration.md#tls-configuration) |
| Credential rotation | Most credentials are read again when needed, without a restart | [Rotating Credentials](../klio_server.md#rotating-credentials) |
| Network exposure | The server listens on a fixed set of ports, which you can use in a NetworkPolicy | [Network Ports](../klio_server.md#network-ports) |
| Operator pod | By default, the operator runs as non-root, with the `RuntimeDefault` seccomp profile, no privilege escalation and all capabilities dropped | [Configuration Reference](../helm_chart.mdx#configuration-reference) |
