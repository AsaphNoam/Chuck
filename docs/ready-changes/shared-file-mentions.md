# Mention the project's shared files with `@`

**State:** Waiting to start
**Why:** Operator report (2026-11-30): `@` never offered files agents wrote to the project's shared
folder. The operator approved the behavior, with picks shown by file name in blue and sent
mentions opening in the file viewer.
**Relevant requirements:** FS-03.R123/R131/A97, TS-03.R96, TS-08.R182, FS-11.R1/R2/R10/R15,
TS-05.R30, INV §1, §2, §7, §11, §13, §14, §16, §17.

## Outcome

Typing `@` in desktop chat offers the project's shared files under **Shared files**, with the
newest first. A picked file shows as its name in blue and sends its absolute path. In the
transcript, that name opens the file in the viewer, including in archived chats.

## Included work

- Shared-file results on the existing `file-search` route, reusing the project-files scan.
- An extra picker group and file-name picks on the existing inline-pick seam. Think Tank rooms
  get plain-text insertion.
- Clickable shared-file mentions in desktop `user_text` rows. Search highlights and copying keep
  addressing the recorded text.
- Not included: Git-ignored checkout files, phone file search, links for working-directory
  mentions, and a new session field.

## How we will know it works

FS-03.A97: HTTP-boundary tests for TS-03.R96, Composer and transcript component tests, and a
rendered desktop check of picking, sending, and opening a shared file.

## Implementation direction

Two slices: (1) the server `shared_files` result with its client schema; (2) the picker group,
file-name pick and transcript mention button. The pick reuses R180's blue and the shared file
viewer. It adds no new visual treatment or motion.
