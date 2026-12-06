# Docklet: milestone 6 plan

Scope: the Run page and Compose templates. They come from the 6 Dec 2026 update to board 04 (`docs/design/source/RunDialog.dc.html`). Run stops being a dialog and becomes a page with two tabs, Run and Templates. Compose mode can start from a saved template, whose values are filled in on each deploy.

Status: built, 6 Dec 2026. The steps are committed one per section of the build order below. The docker run → template conversion is left out (question 1).

**Done when:**
- a Compose file pasted on Run can be saved as a template, with the suggested values turned into fill-ins;
- the template deploys to a project whose `compose.yaml` holds plain values;
- the Templates tab lists it as used once, and Edit opens it in the file editor.

**Already built.** M3 laid most of the path:
- **The run path.** Preview, checks, deploy as a background job, streamed output, Back to edit with replace, and View output from a notification already work. The page reuses all of them.
- **Compose runs with a fixed, minimal environment** (`internal/cli`). A `${VAR}` in a pasted file resolves to its default or to empty, never to Docklet's own environment. Filling values in before the file reaches the host keeps that rule.
- **Files and the editor** already open any host folder the agent offers. Adding the panel's templates folder as one more location is all Edit needs.

**What's left** (all now built):
- **Templates on the panel:** a store, the API, and activity entries.
- **Fill-ins:** read `${NAME:-default}`, write values in safely, and suggest which values to turn into fill-ins.
- **The Run page:** the dialog becomes a page, with the template picker, Template values and highlighting.
- **The Templates tab:** the table, Duplicate, Delete, Import, New template and Save as template.

**What it switches on:** Run… in the header becomes a link with an active state. The Run tab strip gains Templates.

## 1. Repo layout

New and changed parts only.

```
internal/templates/          pure Go, no new dependencies
├── vars.go                  Vars, Names, Missing, Fill: read ${…} and write values in, escaped for where they sit
├── detect.go                Detect, Apply, Services: suggest fill-ins with a line and indent scanner
└── store.go                 one folder per template: compose.yaml + template.json
internal/server/
├── template_handlers.go     /api/templates…
└── run_jobs.go              preview and run fill in values; a deploy counts a template's use
cmd/docklet/main.go          opens the store; offers DOCKLET_STATE/templates to the local agent as "templates"
web/src/
├── lib/templates.ts         API client, fill-in reading for the fields and colours, Generate
├── components/Tabs.tsx      a tab label can hold markup (the count)
└── pages/run/
    ├── RunPage.tsx          /run and /run/templates; the Run form
    ├── draft.ts             what's typed, kept across pages; pickTemplate
    ├── JobView.tsx          the running and finished views (from the dialog)
    ├── YamlEditor.tsx       the compose box, now colouring fill-ins
    ├── TemplateFields.tsx   the picker and Template values
    ├── Templates.tsx        the Templates tab
    └── SaveTemplateDialog.tsx
```

`RunDialog.tsx` and `openRun()` are gone.

## 2. How the pieces fit

**A template is a folder** in `DOCKLET_STATE/templates/<id>/`, holding two files:
- `compose.yaml`: a normal Compose file, editable in Files.
- `template.json`: name, description, each fill-in's label and secret flag, the use count, and when it was created.

The id is a slug of the name, made unique ("media-stack", "media-stack-2"). A folder with a compose.yaml but no template.json, such as one made in Files, still lists, named after the folder. Fill-ins are read from the YAML every time, so a fill-in added by hand in the editor shows up, labelled from its name.

**Fill-ins use Compose's syntax:** `${NAME}`, `${NAME:-default}`, `${NAME-default}`, `${NAME:?message}` and `${NAME?message}`. Other forms (`${NAME:+x}`, nested defaults, bare `$NAME`) are left for Compose, as are comments and `$$`.

**Values are filled in on the panel** (`templates.Fill`), before the file goes to the host. That gives three things:
- the project's saved compose.yaml holds plain values, as the board says;
- agents need no change, so an older remote agent works;
- Compose's fixed environment stays as it is.

**`Fill` writes each value for where it sits:**
- `$` becomes `$$`, so Compose doesn't interpolate it again.
- Inside double quotes, `"` and `\` are escaped. Inside single quotes, `'` is doubled.
- A plain scalar refuses a value that would change the YAML (a leading indicator, `: `, ` #`, or flow characters inside `[…]`), with a message to quote the fill-in.
- Line breaks are refused.
- An empty value takes the default. A value with no default that is still empty stops the preview and the deploy with "Fill in NAME".

**Checked against Compose itself:** a template with fill-ins in plain, double- and single-quoted scalars, filled with `p$ss#w0rd`, `say "hi" \o/` and `it's`, gives the same `docker compose config` as Compose's own interpolation with those values in the environment.

**Suggestions** (`templates.Detect`) come from a line and indent scanner, not a YAML library. It finds:
- published ports, in short syntax and in `published:`, ticked;
- bind sources in short syntax and in `source:`, ticked;
- environment values in list and map form: `TZ`, `PUID` and `PGID` ticked; secret-looking keys ticked and marked secret; the rest unticked;
- image tags other than `latest`, unticked.

Names come from the service and the target ("JELLYFIN_PORT", "MEDIA_DIR"). Two different values never get one name. `Apply` turns the chosen spans into `${NAME:-value}`, or into `${NAME}` for a secret, whose value is dropped.

**Preview** has a panel route of its own, `POST /api/hosts/{host}/run/preview`, which takes precedence over the generic host proxy:
- It fills the values in, asks the agent, and adds "All template values are filled in" above the agent's checks.
- While a required value is missing it answers alone, with one red check, and the agent isn't asked.
- A file without fill-ins passes through unchanged.

**Use count.** A compose deploy started with `template` records the template's id and name in its result. When the job succeeds, the store adds one to `used`. The activity entry reads "Deployed project media · 2 containers · from template Media stack".

**The page keeps what's typed** in a signal outside the page, so going to Templates or elsewhere and back finds it unchanged. This replaces the leave guard the first plan had. Cancel and Run another clear it.

## 3. API routes

| Route | Method | Purpose |
| --- | --- | --- |
| `/api/templates` | GET | `{templates, dir}`: each without its YAML |
| `/api/templates/{id}` | GET | One template with its `yaml` |
| `/api/templates` | POST | `{name, description, yaml, fillIns: [{id, name, secret}]}` → 201, the template. Activity "Saved template" |
| `/api/templates/detect` | POST | `{yaml}` → `{candidates, services, vars}` |
| `/api/templates/{id}/duplicate` | POST | 201, the copy. Activity "Saved template" |
| `/api/templates/{id}` | DELETE | 204. Activity "Deleted template" |
| `/api/hosts/{host}/run/preview` | POST | as before, plus `values` and `template` |
| `/api/hosts/{host}/run` | POST | as before, plus `values` and `template`; 409 `not_ready` when a value is missing or can't be written |

Template activity entries have the type `settings` and the host `panel`.

## 4. Screens and components

- **Run page** (`/run`): a header strip with Run, the tab strip and "on <host>".
  - Compose project mode: Template, Project name, Saved to, Template values, the colour-coded editor, Pull newer images, and Save as template….
  - docker run mode: the command box.
  - What will happen on the right, and a sticky footer with Cancel and Deploy project or Run container.
- **Job view:** the dialog's running, finished, failed and cancelled views, now on the page.
- **Templates tab** (`/run/templates`): the table, an empty state, Import…, New template, and the syntax hint.
- **Save as template:** a dialog over either tab.

## 5. Build order

1. `internal/templates`: Vars and Fill, with table tests.
2. Detect, Apply and Services, with tests on the board's media and Postgres samples.
3. Store, routes, activity and the templates folder in Files.
4. Fill-in on preview and run; the use count.
5. The dialog becomes a page, with the same behaviour; callers and tests moved.
6. Picker, Template values and highlighting.
7. The Templates tab, Save as template, Import and New template.
8. Docs: this plan, SPEC, design-diff, the board source.

## 6. Checking the done criteria

- `make test`: gofmt, vet, every Go package, and the web suite.
- `internal/server` TestTemplates and TestDeployFromATemplate run the done criteria through the panel's API: save with suggestions, deploy with values, check the plain compose.yaml, the use count and the activity log.
- `web/src/pages/run/*.test.tsx`:
  - pick a template, see its fields and colours, Generate a secret, send the values;
  - the Templates table and its actions;
  - the Save dialog's choices, its name check, and the panel's refusal.
- The `docker compose config` comparison in section 2.
- Not yet done: a run in a browser against `make dev-fake`, and a new PNG of board 04.

## 7. Open questions

1. **docker run → template.** The board offers Save as template in docker run mode, turning the command into a one-service Compose template. It isn't built (decided 6 Dec 2026). Doing it needs a converter for the flags people use, which refuses the rest by name.
2. **Decisions table.** The spec asks before that table changes. Rows proposed:
   - Templates live on the panel, in `DOCKLET_STATE/templates`.
   - Values are written into a plain compose.yaml at deploy time, rather than kept as a `.env` file next to it.
   - Run is a page, not a dialog.
3. **The spec on claude.ai** ("Docklet — Product & Technical Spec") still describes the Run dialog. `docs/SPEC.md` has been updated here.

## 8. Assumptions

- Secrets are filled in at deploy time and saved in the project's compose.yaml as plain values, as the board says ("saved as plain values in compose.yaml"). The template itself never holds them.
- A deploy counts as a use only when it succeeds.
- Templates are the panel's, not a host's: one list for every host, and the "templates" Files location appears on the local host only.
