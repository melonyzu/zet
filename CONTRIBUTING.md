# Contributing

Keep changes focused and include tests for behavior changes.
Use standard Go formatting and avoid adding a dependency when
the standard library provides an appropriate implementation.

Run the checks before opening a pull request:

```sh
make check
make race
make smoke
make smoke-runner
make smoke-jobs
make smoke-release
make web-check
cd web && npx playwright install chromium && npm run e2e
```

Migration files are immutable once shipped. Add a new numbered
migration for schema changes; do not edit an applied migration.
Keep provider credentials and local data out of the repository.

The [roadmap](docs/roadmap.md) describes the intended structure.
Document limitations and avoid claiming an external provider
or deployment was tested unless the test ran.
