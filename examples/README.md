# examples/

Tiny sample projects used to test the reusable CI workflows in
`.github/workflows/`. Each language has a clean sample that must pass, and
deliberately broken ones that must fail:

| Folder | Must |
|---|---|
| `go/`, `python/`, `rust/`, `typescript/` | pass |
| `go-unformatted/` | fail the format check |
| `python-bad-lint/` | fail the linter |
| `rust-clippy-warning/` | fail Clippy |

This proves each gate actually catches what it claims to.
