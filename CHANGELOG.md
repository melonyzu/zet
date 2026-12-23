# Changelog

## 0.1.0

- Record the first-release architecture and execution security model.
- Add the Go controller, SQLite migration journal and local account setup.
- Add password authentication, session rotation and revocation,
  CSRF checks, health endpoints and login rate limiting.
- Add backend tests, a process smoke test and a backend CI workflow.

- Add optional Git, approved folder and blank source imports.
- Add persistent independent workspaces, file previews, change
  detection, unified diffs and confirmed workspace cleanup.
- Add authorization, path validation, source limits and local
  Git integration tests.

- Add fourteen documented provider adapters and a custom CLI
  adapter, restricted Docker runner and opt-in trusted local runner.
- Add bounded stdout/stderr, credential redaction, timeout and
  cancellation, workspace reservations and a diagnostic run command.
- Expose the catalog and safe profile metadata through the authenticated API.

- Add persistent tasks, concurrent agent and test scheduling, atomic state
  transitions, cancellation, timeout outcomes and restart recovery.
- Add authenticated event replay and WebSocket streaming, exact task Git
  pins, and recovery confirmation for an uncertain execution stop.
- Add scheduler, WebSocket and compiled-controller integration tests.

- Add the embedded React/TypeScript browser workspace, responsive
  source and task navigation, output stream/replay, file review,
  result comparison and test controls.
- Add frozen file snapshots, safe controller-authored Git capture
  commits, atomic explicit merge approval and ZIP exports.
- Add frontend checks and browser integration tests.

- Add a user-local installer, version and doctor commands, optional
  user systemd service and container build artifact.
- Add exclusive controller locking, exact HTTP Host checks and
  daemon capability checks before container creation.
- Add private offline backup/restore with archive validation and
  restored-session revocation, installation smoke tests and release docs.

See the verification record for limitations of runtime testing.
