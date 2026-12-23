# Release scope

v0.1.0, a single-user application running on a personal
computer. Linux is the initial target, with WSL2 and macOS
compatibility to be verified. No server or domain is required. No public signup, hosted account system, automatic
push, marketplace, fleet orchestration or agent-to-agent
delegation in this release.

A task is one prompt and one source: a pinned Git commit,
an imported folder snapshot, or an empty directory. A run is
one attempt by a configured CLI. Several runs can use the same
source without sharing their writable files. Git is optional.

| Part | Scope | Acceptance gate |
| --- | --- | --- |
| 01 | Research and design | Provider contracts, architecture and security model recorded. |
| 02 | Foundation | Server builds, migrates SQLite and persists authenticated sessions. |
| 03 | Sources and workspaces | Independent blank, folder and Git copies, source authorization, file review, diffs and cleanup tested. |
| 04 | CLI adapters and container runner | Named and custom CLI specifications, Docker resource policy, explicitly trusted local mode, cancellation and timeout. No automatic host fallback. |
| 05 | Jobs and live API | Persistent task/run lifecycle, parallel scheduling, log replay and streaming, restart reconciliation and test execution. |
| 06 | Workspace and review | Responsive UI, output and file inspection, comparison, explicit Git merge approval and folder/blank result export. |
| 07 | Personal-computer installation and security | Local installation, Docker Desktop/Engine setup, backups, restart behavior and security review. |
| 08 | Release | End-to-end verification, bug fixes, CI and documentation, full repository archive and publishing instructions. |

See [verification](verification.md) for the executed checks and
remaining runtime validation. The milestones describe the scope
of the initial release, not separate published versions.

## Definition of a usable first release

- An operator creates an account, imports an authorized Git
  repository or local folder, or starts a blank workspace.
- Only Git sources require a branch and exact commit.
- A task creates independent runs for the selected CLI
  configurations, including the named CLI catalog and custom configurations.
- Docker agents run with constrained CPU, memory, processes,
  time and workspace access; networking is off by default. A
  trusted local mode is explicitly enabled and is not a sandbox.
  An unavailable Docker runner never falls back to host execution. Tests use separate execution attempts.
- A disconnect or server restart does not lose task history
  or incorrectly declare an abandoned run successful.
- The operator compares actual captured output, test results,
  files and diffs. Git candidates additionally have commit
  history.
- A Git merge requires approval of exact commit IDs and
  modifies only a managed integration branch. Folder and blank
  outputs can be explicitly exported; originals are never
  automatically overwritten.
- The workspace works in a phone-sized browser.

License: MIT.
