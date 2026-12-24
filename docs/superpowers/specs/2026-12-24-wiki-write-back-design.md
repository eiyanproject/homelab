# Outline edits saved to the vaults

Status: approved by the owner, 2026-12-24. Replaces the one-way rule of
`2026-12-11-outline-wiki-design.md` for vaults where it is switched on.

## Why

The owner edits a page in Outline and wants the change in the Obsidian note.
Today the page is overwritten by the vault (on its next change, and nightly).

## Goals

- A text edit to an existing page reaches the vault note a minute or two after
  the typing stops, and the hub (CT 107) from there.
- Only the edited passages change. Properties, `%% comments %%`, `[[links]]`,
  list markers and spacing elsewhere stay byte for byte.
- Edits on both sides: different parts are merged; the same part keeps the
  Obsidian version and saves the Outline version as a conflict note.
- No edit is silently lost: one that cannot be placed is *held* - the page is
  left alone and listed on the status page until edited again or discarded.
- The old note is kept 30 days on the wiki box before each write.

## Non-goals

Creating, renaming, moving or deleting pages from Outline; pictures or files
added in Outline (held, with that reason); text on a folder page with no note.

## Approaches

- **Write the edit into the note (chosen).** One source of truth stays.
- Only stop overwriting: the two copies drift, and a rebuilt box loses the
  edits (Outline has no backup).
- Replace the note by Outline's Markdown: loses properties, comments, links.

## The design

- **Base.** After each write to Outline, wiki-sync keeps the note's source and
  the text Outline returned (`/var/lib/wiki-sync/base/<page id>.json`), and
  the page's `updatedAt`. A page is edited when `updatedAt` moved and the text
  differs from the base. Edits younger than 60 s wait.
- **Placing an edit.** Rendering records which source bytes each output byte
  came from. Words that are the same in our text, Outline's base and the edited
  page are anchors; what changed between two anchors replaces the source
  between them. Links to pages become `[[links]]` again. Then the new source is
  rendered and must match the edited page as well as the old one matched its
  base; if not, the edit is held.
- **Both changed:** a line-level three-way merge.
- **Conflict notes** go in `Outline conflicts/` at the vault's top, not beside
  the note: vault-loop files a ticket for every note that appears in its
  ticket folders.
- **Before any overwrite** (nightly too) the page is read and compared first.
- **Switch:** per vault on the status page, or all vaults (future ones too).
  Off by default. Saved in `/etc/wiki-sync/write-back`. On turns the wiki box's
  Syncthing folder from receive-only to send-and-receive, only when it is idle,
  complete and has no local changes; off turns it back.
- The status page's buttons accept same-origin requests only.
- Metrics: `wiki_sync_writes_total{op="saved"|"conflict"}`, `wiki_sync_held_pages`.

## Rollout

Dev copy, then the owner updates CT 118 and switches on one vault, then all.
