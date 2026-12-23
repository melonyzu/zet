# Backend foundation

This document describes the authentication and controller foundation. For current source
and workspace operations see [workspace management](workspaces.md).

The second milestone implements the local controller's account
and database boundary. It does not expose repository, task,
agent or execution endpoints. Those features are added in later
milestones.

## Dependencies

The official Go distribution checksum was verified against
the release catalog. The build uses Go 1.27.5. Module versions
were resolved through the Go module proxy and are pinned in
go.mod and go.sum:

- modernc.org/sqlite v1.64.0: SQLite without cgo.
- golang.org/x/crypto v0.62.0: Argon2id.
- golang.org/x/term v0.49.0: non-echoing password prompt.

Use `go mod verify` to check the module cache. Release links:
https://go.dev/dl/, https://pkg.go.dev/modernc.org/sqlite,
https://pkg.go.dev/golang.org/x/crypto/argon2 and
https://pkg.go.dev/golang.org/x/term.

## Configuration

The CLI reads a JSON file; unknown fields are rejected.
Relative data paths are resolved relative to the config file.

| Field | Meaning |
| --- | --- |
| listen | Loopback address and port. Default 127.0.0.1:8080. |
| public_origin | Exact scheme, host and optional port for same-origin requests. Required. |
| data_dir | Private storage directory. Default ./data. |
| session_ttl | Absolute session lifetime. Default 12h; 5m–168h. |
| development_http | Explicit development opt-in. HTTP only on loopback with matching listen port. |

Production configuration uses an HTTPS public origin and
Secure, HttpOnly, SameSite=Strict host-scoped cookies. The
controller still listens only on loopback; a local reverse
proxy must terminate TLS. Part 9 will provide it. Keep the
development mode private and do not forward its port publicly.

## Initial setup

Run `zet init-user --config zet.json --username admin` from an
SSH terminal or the local machine. The CLI prompts twice for a
password without echo. Use a long unique password. The username
is 3–32 lowercase ASCII characters from a–z,
digits, dot, underscore and hyphen; it must start with a letter
or digit. Passwords are 12–256 bytes and are never accepted as
a command-line argument. For unattended setup, the optional
`--password-stdin` consumes one bounded line; use a secure pipe,
not a literal password in shell history.

Only one initial account is supported. A conditional insert
makes repeated or concurrent setup fail. There is no public
registration or browser setup route. There is no password
recovery yet; keep a secure backup of your credentials and
database.

## Persistence

The storage package creates a private database directory and
file; it refuses a permissive or symlinked database file.
SQLite uses WAL, enforced foreign keys, a busy timeout, immediate
write transactions and one open connection for this small
initial workload. The migrations are embedded in the executable.
A migration journal stores the version, name and SHA-256
checksum. Older binaries reject a newer or modified migration
history rather than trying to downgrade the database.

Migration 0001 creates users and sessions. User IDs are UUIDv4.
Password hashes store random salts and fixed, bounded Argon2id
parameters (64 MiB, 3 passes, one lane, 32-byte key). Verification
does not accept other cost parameters; a future password-hash
migration should explicitly support old and new values.

Session cookies contain 256 bits of randomness, not a user ID
or serialized credential. The database stores the SHA-256 digest
of the session token, the user ID, an independent CSRF token,
and absolute expiry. Successful re-login rotates the cookie and
revokes a prior presented token. Logout revokes the database row.
Expired sessions are not accepted and are periodically pruned.

For backups before the deployment milestone, stop the
controller, then copy the entire private data directory including
SQLite companion files. Back up the configuration separately.
Do not copy only an active WAL-mode database file. Restore into
a stopped controller with private permissions.

## HTTP API

All responses are JSON envelopes: successful replies contain
`data`, errors contain `error.code` and `error.message`.
Endpoint method mismatches return 405 with Allow. Inputs are
bounded and unknown JSON fields rejected.

| Method | Path | Authentication |
| --- | --- | --- |
| GET | /healthz | None |
| GET | /readyz | None; backend readiness only |
| GET | /api/v1/auth/csrf | None, pre-login nonce |
| POST | /api/v1/auth/login | Exact Origin and pre-login CSRF token |
| GET | /api/v1/auth/session | Session cookie |
| POST | /api/v1/auth/logout | Session cookie, exact Origin and session CSRF |

Login flow:

1. GET the pre-login CSRF endpoint. It sets a random HttpOnly
   cookie and returns the matching token in JSON. Store the
   token in temporary client state, not the URL.
2. POST credentials as JSON (`username` and `password`) with
   the pre-login cookie and `X-CSRF-Token` header. Browser
   clients send their Origin automatically. Non-browser clients
   must send the configured origin explicitly.
3. Successful login sets the session cookie, deletes the login
   nonce cookie and returns user metadata, `csrf_token` (now
   bound to the session), and `expires_at`.
4. GET the session endpoint after reload to restore the user
   and session CSRF token. POST logout with the current token
   in the header and the session cookie.

Cookies are Secure and use the __Host- prefix in HTTPS mode.
Development HTTP uses unprefixed cookies on loopback. Session
responses carry no password hash or raw session token. Requests
without valid origin/session/CSRF credentials are rejected.
There is no cross-origin API access by design.

Login requests are limited to five per TCP peer and thirty
globally per minute, with at most two simultaneous password
verifications. The limiter is process-local and does not
trust forwarded IP headers. Behind a reverse proxy, peers
share the proxy's budget; this is acceptable for the
single-operator first release. A restart resets the limiter.
Unknown usernames follow the same expensive verification path
as a known user with an incorrect password.

## Development and limitations

Run the Go checks and the process smoke test from the project
root. The smoke test creates a temporary database, uses a
synthetic password and local HTTP port, and restarts the
compiled process to check session persistence. The tests do
not require provider accounts.

The server's readiness endpoint currently covers the database
and initial account only. No Docker or agent service is running.
The API server serves no static pages, so navigating to / will
return a JSON 404 rather than a fake dashboard. The later
frontend milestone will replace that behavior and update the
content security policy for its same-origin assets.
