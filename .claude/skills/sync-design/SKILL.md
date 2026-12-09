---
name: sync-design
description: Build the pending design changes in docs/design/CHANGES.md into the Docklet app, check them against the board PNGs, and update the docs. Use when the user says "sync design", "/sync-design", or asks to implement the new designs.
---

# Sync design: build what the canvas handed off

The design canvas hands boards to this repo with its handoff skill. It adds the boards to `docs/design/` and writes an entry with `Status: pending` at the top of `docs/design/CHANGES.md`. This skill turns those entries into working code.

## 1. Find the work

1. Pull `main`.
2. Read `docs/design/CHANGES.md` and list each entry whose status is `pending` or `planned`, oldest first (the bottom of the list).
3. If there are none, say so and stop.
4. For each entry, read:
   - the entry itself. It holds the exact values, copy and behaviour;
   - every board it names, both the `.dc.html` source in `docs/design/source/` and the PNG in `docs/design/png/` or `png/mobile/`. Where they disagree, the source wins: it has the real colours, sizes and copy, while the PNGs were rendered without the real fonts;
   - the matching part of `docs/design/README.md`, `docs/SPEC.md` and `docs/design-diff.md`;
   - `CONTEXT.md`, for the words to use in code, docs and UI copy.
5. Find the code the change touches before deciding anything. Start from the routes in `web/src/app.tsx` and the page folder under `web/src/pages/`, then the API in `internal/` if the change needs data the client doesn't have yet.

## 2. Plan first when the change is big

**When to plan.** Write a plan first when an entry does any of these:
- adds a page or a flow;
- needs a new API route or agent work;
- changes a decision in `docs/SPEC.md`;
- would take more than a few commits.

**The plan file.** Call it `docs/PLAN-<NAME>.md` and copy the shape of the existing plans (`docs/PLAN-M7.md` is a good model):
- Scope, Status and Done when;
- Already built and What's left;
- then sections on repo layout, how the pieces fit, API routes, screens, build order, checks, open questions and assumptions.

**Before building.** Set the entry's status to `planned (docs/PLAN-<NAME>.md)`. Then ask the user the open questions before building, unless they already said to go ahead. In that case, pick the recommended answer for each question and say which you picked.

Small changes (a dialog's layout, copy, a new state of an existing screen) need no plan: build them straight away.

## 3. Build

Follow what the repo already does.

**Code**
- **Phone layouts:** at `narrow` (640 px and below) a page renders a `Mobile*` sibling component from the same signals and actions.
- **Phone dialogs:** open as a `Sheet`.
- **URLs:** one URL per screen on both layouts.
- **Sizing:** touch targets at least 44 px, and inputs 16 px on phones.

**Colours and copy**
- **Tokens:** use the tokens in `web/src/styles/tokens.css`. Add a named token for a new colour from the board rather than hard-coding the hex.
- **Copy:** use the board's text word for word unless it conflicts with `CONTEXT.md`. If it does, use the `CONTEXT.md` word and note it in design-diff.

**Data**
- **Live data:** comes from the existing signals and SSE topics.
- **Fake engine:** when a board needs sample data the fake engine lacks, add it to the fake engine's seed (`internal/docker/fakedocker/seed.go`, and `cmd/fakedocker/seed.go` for files), so `make dev-fake` shows the board's case.

**Tests and commits**
- **Tests:** add or extend tests with each step: vitest for components, `go test` for the API.
- **Before every commit:** run `make test`.
- **Commits:** one per step, in the repo's style (`feat(web): …`, `feat(search): …`, `docs: …`, `fix(web): …`), with the session's attribution lines. Work on the branch the user works on; this repo commits to `main` unless the user asks for a pull request.

## 4. Check against the boards

1. Run `make dev-fake`.
2. Take screenshots with Playwright:
   - at 1440 px wide for desktop boards;
   - at 390 × 844 for phone boards;
   - in the state each board shows (open a row, tick a volume, and so on).
3. Save them in `docs/screenshots/<area>/`, named like the board's PNG.
4. Look at each screenshot next to its board PNG. Fix what's wrong.
5. Record every difference you keep on purpose in `docs/design-diff.md`: add a section per screen, in the style already there, and say why.
6. At 390 px, check that no page scrolls sideways: `document.documentElement.scrollWidth <= 390`.

## 5. Close the entry

1. **Spec:** update `docs/SPEC.md` so it describes what was built: the feature table's status, the section text, and any decisions the user approved.
2. **Vocabulary:** update `CONTEXT.md` when there are new terms.
3. **Design README:** update `docs/design/README.md` if its notes about the boards changed.
4. **Status:** set the entry to `built (commit <short sha>)` in `docs/design/CHANGES.md`, using the last commit of the work.
5. **Tell the user:**
   - what was built;
   - where the screenshots are;
   - which differences you kept;
   - any questions still open.

Don't edit the files in `docs/design/source/` or `docs/design/png/`. They're the canvas's, and the next handoff overwrites them. Design feedback goes back to the canvas.
