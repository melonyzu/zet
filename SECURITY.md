# Security

Zet is a single-user local execution controller. It exposes an
authenticated browser workspace, CLI queue and workspace import,
capture, export and approval APIs. The first release has not
undergone an independent security audit.
Do not expose development HTTP or the execution server
directly to the internet.

The application is intended for a trusted administrator on a
personal computer. Trusted local execution is not a sandbox.
Online Docker bridge access is not a LAN egress firewall. The
[security model](docs/security-model.md) describes the execution boundary and residual risks.
The [backend foundation](docs/backend-foundation.md) and
[workspace management](docs/workspaces.md) describe the current
controls; these documents are not a security audit.

Report vulnerabilities privately to the repository owner
rather than publishing credentials, exploit details or sensitive
logs in a public issue. A dedicated reporting address has not
been established yet.
