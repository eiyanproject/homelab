# Shared CI workflows (HOME-13 to HOME-18)

Reusable workflows any repo calls with one `uses:` line. Order everywhere:
format + lint -> types -> build -> unit tests with a coverage gate ->
integration (optional) -> dependency audit -> Semgrep. Every one also has
`workflow_dispatch`, so it can be run by hand.

| Workflow | Checks |
|---|---|
| `python.yml` | ruff format --check, ruff check, mypy, pytest --cov with `coverage-min`, optional integration, pip-audit, Semgrep |
| `rust.yml` | cargo fmt --check, clippy -D warnings, build, cargo-llvm-cov `--fail-under-lines`, optional integration, cargo audit, Semgrep |
| `go.yml` | gofmt -l (fails on output), go vet, golangci-lint, build, go test -cover with a gate, optional integration, govulncheck, Semgrep |
| `typescript.yml` | eslint (or the repo's own linter, via `lint-command`), tsc --noEmit, build, unit tests, optional Playwright smoke test (Chromium), npm audit, Semgrep |
| `mutation.yml` | weekly: cargo-mutants / mutmut / gremlins; lists survivors in the run summary, never blocks |

## Calling one

```yaml
# .github/workflows/ci.yml in a system repo
name: CI
on:
  push: { branches: [main] }
  pull_request:
  workflow_dispatch:
jobs:
  python:
    uses: eiyanproject/homelab/.github/workflows/python.yml@main
    with:
      package: myapp
      coverage-min: 62                          # today's number; only ever raise it
      integration-command: pytest -m integration
      runs-on: '["self-hosted","homelab"]'      # or leave out for GitHub-hosted
```

Weekly mutation tests:

```yaml
on:
  schedule: [{ cron: "0 18 * * 0" }]   # Monday 03:00 JST
  workflow_dispatch:
jobs:
  mutation:
    uses: eiyanproject/homelab/.github/workflows/mutation.yml@main
    with: { language: rust }
```

**This repo is private.** Other repos can call its workflows only after
GitHub → eiyanproject/homelab → Settings → Actions → General → **Access** is
set to "Accessible from repositories owned by the user 'eiyanproject'".

## Integration tests (HOME-17)

`integration-command` runs after the unit tests. Docker is available in the
job on GitHub-hosted runners and on the self-hosted runner (the CT's Docker
socket), so Testcontainers works: `examples/python/tests/test_db.py` starts a
real PostgreSQL. Mark such tests (`@pytest.mark.integration`,
`#[ignore]` + `cargo test -- --ignored`, a Go build tag) so the unit stage
skips them.

## Tested on the samples

`samples.yml` runs every workflow on `examples/` on each push that touches
them. Its manual cases are **supposed to fail**, proving each gate works:

| Case | Expected | 2026-12-09, GitHub-hosted |
|---|---|---|
| passing | green | green: Python (incl. Testcontainers PostgreSQL), Rust, Go, TypeScript (incl. Playwright) |
| python-lint-error | red at Lint | red at Lint |
| python-coverage-below-gate | red at the coverage gate | red at "Unit tests and coverage gate" |
| rust-clippy-warning | red at Lint | red at Lint |
| go-unformatted | red at Format | red at Format |

Weekly mutation run on the samples, same day: cargo-mutants 12 caught / 1
missed; mutmut 11 killed / 7 survived / 21 not covered by unit tests;
gremlins 5 killed / 3 lived. Survivors are listed in each run's summary.

Still to prove on the platform box once it is up: start **Samples**
by hand with `runs-on` = `["self-hosted","homelab"]`.

The Go mutation tool is gremlins (HOME-3: the last answer on the decision).
