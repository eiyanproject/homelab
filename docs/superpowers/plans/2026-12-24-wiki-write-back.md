# Wiki write-back Implementation Plan

**Goal:** Text edits made in Outline are saved to the Obsidian vault note.

**Spec:** `docs/superpowers/specs/2026-12-24-wiki-write-back-design.md`

**Tech:** Go, stdlib only (`services/wiki-sync`); run its tools in Docker.

## Global constraints

Off by default; no pins; no secrets in git; coverage gate 70 %.

## Review focus

- Edit in a table that Outline re-padded: only the cell changes.
- Note with CRLF line ends keeps them.
- Page edited between the check and the nightly rewrite: not overwritten.
- Note deleted in Obsidian while its page was edited: page kept, held.
- Vault file changed on disk after the scan: not overwritten.

## Tasks

- [x] **1. `internal/vault/render.go`**: `RenderMapped(d, links) (Mapped, []error)`;
  `Mapped{Text string; At, End []int}` (source range per output byte).
  `Render` returns its Text; existing tests unchanged.
- [x] **2. `internal/merge`**: `Apply(Input) (string, error)` places an edit;
  `Lines3(base, a, b string) (string, bool)`. Table tests over the awkward cases
  seen in real Outline.
- [x] **3. `internal/outline`**: `Document` gains Text and UpdatedAt; `DocInfo`,
  `RecentDocs`, `UpdateCollection`. The fake normalises text like Outline.
- [x] **4. `internal/sync/writeback.go`**: base files, pull, hold, conflict
  notes, backups, `Pending`, `Discard`.
- [x] **5. `internal/syncthing`**: folder type switch with its checks, scan.
- [x] **6. `internal/web`, `cmd`**: switches, held list, discard, metrics.
- [x] **7. Dev box**: real Outline and a stand-in hub, then docs.
