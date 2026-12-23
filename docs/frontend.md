# Browser workspace

The production build uses React, TypeScript and Vite. Its compiled
assets are embedded in the Go binary with the webui build tag. The
controller serves the interface and authenticated API on the same
origin; a separate Node server is not needed at runtime.

## Build and test

Node 24 LTS is recommended (minimum Node 22.12), plus the Go version in
go.mod. Install pinned dependencies with npm ci; make build does this
automatically if needed, runs strict TypeScript checks and builds Vite
assets. Use make backend for a backend-only binary without the UI.

```sh
make build
make web-check
go test -tags webui ./internal/api
cd web
npx playwright install --with-deps chromium
npm run e2e
```

Playwright tests launch the compiled binary with temporary fixture
profiles, a local Git repository and a fresh initial account. The
fixtures execute real child processes. They do not impersonate agents.
Set CHROMIUM_PATH to a compatible installed Chromium if necessary.
The tests do not use provider credentials.

## Interface

The application opens at / on the configured loopback origin. Sign in
with the local account. Add an approved source or an empty workspace,
then create a task and choose one or more configured profiles. Trusted
local execution requires confirmation on every submission.

Select a task from the navigation. Each agent/test attempt is listed with
its actual state. Output is read-only and streamed using authenticated
WebSockets; the client falls back to cursor-based HTTP replay on
disconnect. Logs are rendered as text. The terminal initially displays
the most recent 300 stored events; earlier captured events are available
through Show earlier events. State and task lists refresh periodically.
File and diff review use the protected backend API; binary and
unsupported files are not interpreted by the browser.

The Compare results view shows each attempt's recorded state, duration,
exit code, changed-file count and real test outcomes. The Result tab
freezes the result, provides export and, for Git, the explicit merge
preview and approval. The navigation collapses on narrow viewports.
Native dialogs, labels, keyboard focus and light/dark system preference
are supported. No direct shell or interactive PTY is provided.

Zet serves only built static assets and JSON/ZIP responses, not agent
HTML. The frontend uses a restrictive content security policy, no
third-party fonts, scripts or analytics. Session cookies are HTTP-only;
the CSRF token is obtained from the authenticated session and kept in
memory. Login and task state are never stored in localStorage.

## Dependency references

- [React 19.3.1](https://github.com/react/react/releases)
- [Vite 8.4.5](https://github.com/vitejs/vite/releases/tag/v8.4.5)
- [TypeScript 7.1.2](https://github.com/microsoft/TypeScript/releases/tag/v7.1.2)
- [Playwright 1.66.1](https://github.com/microsoft/playwright/releases/tag/v1.66.1)

Exact transitive dependencies are recorded in web/package-lock.json.
