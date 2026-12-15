# Data Export and Anonymization — Design

**Project:** CLARA — Clinical Logbook for Automated Research Assistance (REDCap API Replacement)\
**Implements:** `Requirements/Data_Export_Anonymization_Requirements.md` (REQ-EXP-…, which consolidates the distributed area requirements REQ-API-013/016/017/024…030/075/076/092, REQ-AUTH-017…019/023/045, REQ-DB-013/014/023, REQ-CFG-015/016/021/022, REQ-AUD-004/011/013/014/015, REQ-VAL-022/032, REQ-TECH-011, and charter BR-008/BR-009, success criterion 4) — seeded from the retired area plan `Plan/Data_Export_Anonymization.md` (`git show 2b0c371:Plan/Data_Export_Anonymization.md`), which the "plan" citations below quote (full traceability: §10)\
**Created:** 2026-09-23

## 1. Purpose

Fixes the normative export pipeline and the anonymization semantics that the other design documents delegate to this area: what exactly changes at each export level (REQ-API-026/075, REQ-AUTH-018, success criterion 4), the field-hash and date-shift algorithms, the free-text rule, and the end-provision execution (BR-009).

The surrounding machinery is fixed elsewhere and is not repeated here:

| Concern | Fixed in |
|---|------|
| transport, row shape, `filterLogic`, error format | `API_Endpoints_Design.md` §3.1/§3.6 |
| `anon_offsets` table, offset derivation | `Database_Schema_Design.md` §8 (REQ-DB-023) |
| `ANON_SALT`, shift range, startup and redaction rules | `System_Configuration_Design.md` §3.6/§4.1/§4.4 |
| `export` event and record-view rows | `Audit_Logging_Design.md` §3.5/§4 |
| CSV formula-injection neutralization | `Data_Validation_Design.md` §5.3 |

This document is normative for the level pipeline (§4), the algorithms (§5), and the end-provision action (§7); any deviation is a requirements-level change.

> **Key constraints** — a summary for quick orientation; the cited IDs and sections are normative.
>
> - **This document is normative for the level pipeline (§4), the algorithms (§5), and the end-provision action (§7).** Any deviation is a requirements-level change.
> - **Direct identifiers are fail-safe**: never output untransformed below `export_full` (D-1, REQ-EXP-021).
> - **Every export format reuses this pipeline.** ODM goes through the same steps and must not re-implement them (REQ-ODM-021).

## 2. Export Surfaces

Two surfaces, one pipeline (§4):

| Surface | Entry | Level source |
|---|---|---|
| data API (Fiona and any external caller) | `POST /api/` `content=record` without `data` (REQ-API-012) | the token holder's export level **for the (instrument, event) pair of each exported column** (REQ-API-026/075, GD-2, REQ-AUTH-069) |
| administration API (web UI) | `GET /api/v1/projects/{id}/export?format=csv\|json&arm=N&rawOrLabel=…&rawOrLabelHeaders=…&csvDelimiter=…` (REQ-API-075; full parameter table in `API_Endpoints_Design.md` §4.14) | the acting user's export level **per (instrument, event) pair** — `arm=N` narrows the scope, never the sensitivity (GD-2, REQ-API-075) |

Common to both (normative):

- the level is ordered on the GD-2 ladder `export_none < export_de_identified < export_no_identifiers < export_full` (REQ-AUTH-017/018) and applies **per (instrument, event) pair**: a pair at `export_none` contributes no columns, and a request whose scope holds no permitted pair at all is 403 `Permission denied` with nothing written to either audit table (REQ-AUD-004, `API_Endpoints_Design.md` §3.2);
- per-pair level resolution per §4.3;
- record scope per the data-access-group rule — the level governs the transformation, the group governs the records (REQ-API-092, REQ-AUTH-045);
- streaming (REQ-TECH-011);
- audit per §8.

`is_admin` users hold every level on every arm (REQ-AUTH-023) and are never blocked by the level. No implicit access (REQ-AUTH-019).

## 3. Formats and Row Shape

### 3.1 CSV and JSON (REQ-API-013, REQ-API-075, master spec \"Export formats\")

The master spec's \"CSV raw / CSV labels\" pair is the `rawOrLabel` axis on the data API (REQ-API-027) and is available on both surfaces — the same-named parameters on the data API (§3.1) and on the administration export (`rawOrLabel`, `rawOrLabelHeaders`, `csvDelimiter` on `GET /api/v1/projects/{id}/export`, `API_Endpoints_Design.md` §4.14, REQ-EXP-010/013); `format`/`returnFormat` selects the encoding (`json`/`csv`). Stored values remain choice codes (REQ-VAL-022); `rawOrLabel=label` renders dropdown/radio/matrix-row values as their labels, `rawOrLabelHeaders` renders the column names the same way (`raw`/`label`; `both` reads each header `<Field Label> (field_name)`, the bare name where the field carries no label — REQ-API-027).

### 3.2 Row layout (REQ-API-028, `API_Endpoints_Design.md` §3.6.2)

- `type=flat` is normative — one row per (record, event); `type=wide` is the compatibility mode of DEV-API-1.
- Each row carries the record identifier's value under its field name (GD-8), `redcap_event_name` for projects with events (flat), and empty strings for missing values.
- `description`/`header` fields carry no values and never appear.
- Multi-valued fields: a `checkbox` field exports one column per choice in the three-underscore notation — `<field_name>___<choice_code>` directly after the parent's dictionary position (REQ-DB-042, REQ-EXP-053). Raw encoding writes `1` for a checked box and `0` for an unchecked one; `rawOrLabel=label` writes REDCap's `Checked` / `Unchecked` on both surfaces, or — when a data-API call carries `exportCheckboxLabel=true` — the choice's text when checked and nothing otherwise; a `rawOrLabelHeaders=label|both` header reads `<Field Label>, <Choice Label>`. The `fields[]` filter matches the parent name (every choice column) or a derived name. Choice columns inherit the parent's sensitivity but are never hashed — the stored value carries nothing beyond checked/unchecked (§4.1). (The historic reading of the master spec's per-choice example via matrix rows with `1/0` choices stands for existing projects, D-6; an unselected matrix row stays an empty string.)

### 3.3 CSV mechanics (REQ-API-029, REQ-TECH-011)

Streamed (never fully materialized; full flat export < 10 s on the reference hardware of `Technology_Stack_Design.md` §7), quoted per standard CSV rules (Go `encoding/csv`: a field holding the delimiter, `"`, CR or LF — or starting with a space — is enclosed in double quotes, an embedded `"` doubled; with `;` a comma inside a field stays unquoted), and formula-triggering leading characters neutralized per `Data_Validation_Design.md` §5.3 (REQ-VAL-032) in every cell, the header row included — a `rawOrLabelHeaders=label|both` header is the designer's text. The stored value is unaffected, only the CSV cell.

The spreadsheet options (REQ-EXP-013/015/016, DEV-EXP-6), the same on both surfaces:

| Option | Values | Effect |
|---|---|---|
| `csvDelimiter` | `,` (also empty/absent) · `;` · `\|` · `^` · tab, as the character or the name `tab` | the column separator; any other value → 400 on both surfaces, never cut down to its first character (`dataapi.ParseDelimiter`) |
| `decimalCharacter` | empty/absent · `.` · `,` | the decimal separator written into a value of a `calculated` field or a `floating point`-validated text field that matches the §4 floating-point grammar (`validate.WithDecimal`); integers, text and every other type are untouched; any other value → 400 (`dataapi.ParseDecimal`). Applied to the value in **either** encoding, as REDCap does, and **last** in the cell pipeline — after the §4.2 transformation and label rendering — so a personal field is hashed from its stored value and no hash depends on the option. §5.3 neutralization reads `-1,5` as the number it is |
| byte-order mark | on / off (UI only) | the PHP route writes `EF BB BF` ahead of the first proxied byte of a CSV download when the user ticks it (`ExportController`); neither API surface ever emits one, so REDCap clients, R and pandas never read it into the first column name |

Import is unchanged: it accepts the period form only (REQ-VAL-016), so a comma-decimal file is a copy for reading, not an import source.

### 3.4 Parameters accepted and ignored (REQ-API-016/017, DEV-API-2)

`exportSurveyFields`, `exportDataAccessGroups` and any other unknown parameter are accepted and ignored, never rejected; `exportCheckboxLabel` is honored (§3.2, REQ-EXP-053) — existing callers keep working (REQ-API-017, REQ-API-037).

## 4. Sensitivity Levels and the Transformation Pipeline (normative)

### 4.1 Field categories

Given the data dictionary of `Database_Schema_Design.md` §5 (REQ-DB-013), the pipeline classifies every exportable field exactly once, in this priority order (D-1, D-3):

| Category | Definition |
|---|------|
| **direct identifier field** | the record identifier field (GD-8 — first field of the earliest instrument with fields) **or** a field whose user-set `direct_identifier` flag is set (REQ-DB-013, REQ-EXP-020; preset by the API for `email`, `MRN`, `international phone` and `national phone` validation types — DEV-EXP-5) |
| **personal field** | `personal_information = 1` (REQ-DB-013) and not a direct identifier field (removal wins over hashing) |
| **free text field** | `field_type = text` or `notes` (REQ-DB-013, REQ-DB-044) and neither of the above; its export approval is `export_approved` (DEV-DB-2) |
| **structured field** | everything else (dropdown, radio, yesno, matrix rows, calculated, numeric, non-text) |

A field with `validation_type ∈ {date, datetime}` is **date-bearing** — an orthogonal property: a surviving date-bearing field is shifted at the `export_de_identified` level (§5.2).

Fail-safe property (D-1): the value of a direct identifier field can never leave the system untransformed at any level below `export_full`, even if the data manager never flagged the field as personal. The preset keeps this fail-safe for identifier-shaped data: a field with an `email`/`MRN`/phone validation type starts out flagged as a direct identifier, and clearing the flag requires an explicit action plus a designer warning (REQ-EXP-021) — identifier status otherwise travels with whatever field the user marks (DEV-EXP-5).

### 4.2 Per-level pipeline

Applied to the selected rows/columns after filtering (§6), in this order (D-2):

| Step | `export_de_identified` | `export_no_identifiers` | `export_full` |
|---|---|---|---|
| 1. direct identifier fields | **column removed** | **column removed** | kept |
| 2. personal fields | **value → field hash** (§5.1) | kept | kept |
| 3. free text fields | **column removed** unless `export_approved = 1` | kept | kept |
| 4. date-bearing survivors | **date part shifted** by the record's persisted offset (§5.2) | kept | kept |

This realizes REQ-AUTH-018 verbatim — `export_de_identified`: \"direct identifiers removed, personal fields hashed, dates shifted\"; `export_no_identifiers`: \"all identifier fields removed\" (and nothing else) — and success criterion 4: the `export_de_identified` output contains no direct identifiers and hashed personal fields; the `export_no_identifiers` output contains the same data with all identifier fields removed. The ordering (higher level includes everything below, GD-2) is honored: each weaker level applies a strict subset of the steps.

Removed means the column is absent from the output (no empty column); hashing and shifting replace values in place.

### 4.3 Per-pair level (normative)

Each exported column carries the transformation of **its own (instrument, event) pair's** export level (REQ-EXP-003, REQ-AUTH-069). Consequences:

- a pair at `export_none` contributes no columns and the rest of the request proceeds normally; the call is rejected 403 only when its scope holds no permitted pair at all, and that rejection writes nothing to either audit table (REQ-AUD-004);
- a member holding `export_full` on one instrument and `export_de_identified` on another receives both forms in one file, each column transformed at its own level;
- columns belonging to no pair — the record identifier (GD-8), `redcap_event_name`, the repeat markers — follow the **most protective** export level among the pairs actually in scope, so nothing leaves the system less protected than the weakest part of the request;
- the `sensitivity` recorded in the audit event is that most protective level, together with the count of pairs dropped for want of a level (`Audit_Logging_Design.md` §3.5); the UI badge shows the same (REQ-UI-020).

No level is shared across columns: a member with mixed levels is never downgraded as a whole, because each column carries its own pair's level (D-4). The `arm` parameter of the administration endpoint (`API_Endpoints_Design.md` §4.14) is a scope selector only.

### 4.4 What the pipeline does not touch

- **Stored values are unchanged** by an export — the pipeline transforms the output only. The in-place exception is the end-provision `anonymize` action (§7.4).
- **Branching logic never affects exports** (GD-13: display-only; `API_Endpoints_Design.md` §3.6.3: `filterLogic` \"never changes the sensitivity level\").
- **The levels reach the filter, not just the columns.** A transformation is only a boundary if reading stays inside it: what a `filterLogic` expression may reference is exactly the set of values this response carries untransformed (§6, REQ-EXP-054). "Never changes the sensitivity level" therefore reads both ways — the filter takes the level as it finds it, and the level limits what the filter can ask about.
- **Audit carries no values** (REQ-AUD-014): the `export` event and the record-view row record only the applied level, the filters, and the records/instruments accessed — never the exported or transformed values. `ANON_SALT` is a redacted secret and never appears in logs or audit details (REQ-CFG-021/022, `System_Configuration_Design.md` §4.4).

## 5. Anonymization Algorithms (normative)

### 5.1 Field hash (D-5)

```
hash(project, field, value) = HEX( SHA-256( ANON_SALT ‖ ':' ‖ project_id ‖ ':' ‖ field_name ‖ ':' ‖ value ) )
```

- Full 64-character hex digest — no truncation (no collision risk; the hash stays joinable).
- Deterministic: the same (project, field, value) always yields the same hash — two exports of the same record agree, and cohort/group analysis on the exported data remains possible (the plan's consistency intent, the same purpose as the persisted date offset).
- Salted and scoped: `ANON_SALT` is a production-required redacted secret (REQ-CFG-015, `System_Configuration_Design.md` §3.6/§4.1/§4.4) — the hash is not reversible without the salt and is not linkable across projects or fields. Changing the salt invalidates linkage to earlier exports (documented consequence, not an error).
- Applied to the stored value; the output cell is the hex string.

### 5.2 Date shift

Fixed by `Database_Schema_Design.md` §8 (normative) and `System_Configuration_Design.md` §3.6; restated for the completeness of the pipeline:

1. On the first anonymized export of a record (or by the §7.4 action), compute and persist:
   `offset_days = ANON_DATE_SHIFT_MIN + SHA-256(project_id ‖ ':' ‖ record_id ‖ ':' ‖ ANON_SALT) mod (ANON_DATE_SHIFT_MAX − ANON_DATE_SHIFT_MIN + 1)` in `anon_offsets` (REQ-DB-023, DEV-DB-3).
2. Every later shift of that record uses the persisted offset — consistent per record across time and across exports (REQ-EXP-033).
3. The shift applies to the **date part** of the value only; the time part and the collection offset `±HH:MM` are preserved (GD-16, REQ-VAL-041). The REDCap data-API record export then writes the shifted value without its offset, as it writes every date (DEV-VAL-14, `API_Endpoints_Design.md` §3.6.1); the administration download and ODM keep it.
4. Deterministic (salted hash), not random (DEV-EXP-2): a random offset per export would break that consistency.

## 6. Filters and Record Scope

- `records[]`, `events[]` and the change window `dateRangeBegin`/`dateRangeEnd` (REQ-API-181) narrow the rows; `fields[]` and `forms[]` select the columns as their union — the named fields plus every field of the named instruments, as in REDCap (REQ-API-024, DEV-API-37, `API_Endpoints_Design.md` §3.6.1); with no filters, all records visible to the holder are returned.
- `filterLogic` filters which **records** are returned; it never changes the sensitivity level (`API_Endpoints_Design.md` §3.6.3; grammar per `Data_Validation_Design.md` §7, REQ-API-025).
- A `fields[]` entry naming a column that **its pair's** level removes (§4.2, steps 1/3) is silently absent from the output — the level governs the transformation, the filter governs the selection (REQ-API-092); a filter never escalates sensitivity.
- **A filter that leaves no value column in scope answers with no rows** (REQ-API-028). Where `fields[]`/`forms[]` together select nothing that carries a value — a form name the project does not have, an instrument mapped to no event, a field that carries no values, with nothing the other filter adds — no pair is in scope: the identifier follows the floor (§4.3), which with no pair to protect leaves the columns empty, and the rows go with them rather than surviving as lines that name only an event — the reading §4.3 suppresses for an event whose every pair was refused. REDCap's empty result: 200 with `[]` (both layouts), or a CSV header and no data row; the call audits as an export returning no records (§8). Naming the identifier itself in `fields[]` is not this case — it brings its own instrument's pairs into scope, and those rows are kept (REQ-API-028).
- **A `fields[]` entry naming no field of the project is refused** before any record is read: HTTP 400 with REDCap's error naming the values, nothing audited (REQ-API-024, DEV-API-41, `API_Endpoints_Design.md` §3.6.1).
- **A `filterLogic` expression reads only what the response delivers verbatim** (REQ-EXP-054, master spec finding F6). The expression is compiled once per request (`API_Endpoints_Design.md` §3.6.3) and every reference it holds is then resolved to a pair — its own event, or the project's first event for `[field]` (GD-15) — and checked against that pair's level **before any record is read**: the value must reach the file untransformed. So a reference fails when the pair is `export_none` or unmapped at that event (the per-pair form first written here), when §4.2 removes the column (a direct identifier below `export_full`, unapproved free text at `export_de_identified`), and when §4.2 transforms it — a hashed personal field (step 2) or a date shifted for the record (step 4). The reason is that the filter runs over stored values while the columns do not: which records survive answers one bit per guess about a withheld value, and does so quietly, since the call audits as an ordinary export. A reference to something carrying no values at all (`description`, `header`, `transfer`, a checkbox's own row) stays acceptable — it discloses nothing — and the record identifier, belonging to no pair, reads only where its column appears (GD-8, §4.3). The bound comes from the level, never from `fields[]`/`forms[]`: filtering on a value the caller may export but did not request stays available, as in REDCap. A refusal answers 400 with the body an unparseable expression answers — one answer for every reason, so no unreadable field becomes enumerable (REQ-API-039) — and writes nothing to either audit table (REQ-AUD-004).
- The data-access-group rule scopes the records (REQ-API-092, REQ-AUTH-045): a holder with an active group receives only that group's records; a holder without a group receives all records of the project.

## 7. End-of-Project Provision and Project Deletion (BR-009, REQ-EXP-044)

### 7.1 Semantics and trigger (D-7)

The provision (delete or anonymize) is **not** system state (GD-17, REQ-DB-006/032): the operator reads it from project data (e.g. a `DataTransferProjects` instrument) or from outside the system, at the REK end date (`projects.rek_end_date`, `Database_Schema_Design.md` §4). Execution is an explicit one-shot operator action — the stack has no scheduler component (`Technology_Stack_Design.md` §4), so nothing runs automatically at the REK end date. The project summary already displays `rek_end_date` (`User_Interface_Design.md` §5.2) as the operator's cue.

### 7.2 Action (normative)

`POST /api/v1/projects/{id}/end-provision`

| Aspect | Rule |
|---|------|
| body | `{ \"provision\": \"delete\" \\| \"anonymize\" }`; any other value → 400 |
| gating | `is_admin` — destroying or irrevocably anonymizing clinical data exceeds `project_admin` (\"modify project structure and metadata\", REQ-AUTH-018); 403 otherwise |
| one-shot | a second execution for the same project → 409; the idempotency state is the `project_ended` audit event of §8 or a pending `delete` (`project_purges` row, §7.3) |
| atomicity | `anonymize`: the audit row and the data change are written by the same-transaction writer (`Technology_Stack_Design.md` §4) — no partial state on failure. `delete`: the request, each batch, and the completion are each one transaction (§7.3, REQ-EXP-056); the data is unavailable while it is partly removed |
| result | `anonymize`: 200 with `{ \"provision\", \"records_affected\", \"values_affected\" }`. `delete`: 202 with `{ \"provision\": \"delete\", \"status\": \"deleting\", \"records\" }` — `records` counts the project's `record_entities` rows at the request; the removed counts arrive in `project_ended` |

### 7.3 `provision=delete`

Removes the project's stored record data: all EAV rows of the `data` table, `record_entities`, `survey_links`, `anon_offsets`, and the completion assignments in `instrument_completion` — every data-plane table keyed by `project_id` (`Database_Schema_Design.md` §6–§8). A completion row outliving its record would reappear on a later record given the same id. Kept: project metadata, structure (arms, events, instruments, fields, mapping), roles/memberships/tokens, and the audit trail — the project remains administrable and the action itself is auditable. The removal reports `records_affected` (the project's `record_entities` rows) and `values_affected` (the `data` rows removed) in its `project_ended` entry.

**In the background** (REQ-EXP-056, for the reason given in §7.5). The request commits, in one transaction, a `project_purges` row (`Database_Schema_Design.md` §4, REQ-DB-061) and the `project_end_started` audit row (§8, REQ-AUD-041), and answers 202. The Go API's deleter then removes the data with the batches of §7.5 — each one transaction over a few records, adding what it removed to the row's counts — and completes with one transaction that deletes what the batches did not reach (the statement above), deletes the `project_purges` row and writes `project_ended` with the summed counts and the requesting administrator. A pending removal resumes when the API restarts.

**Data unavailable meanwhile.** The project stays administrable, but while its `project_purges` row exists its record data answers 409 `conflict` instead of showing or taking a partly removed set: on the data API `content=record` (export, import, delete), `generateNextRecordName` and every survey-link call; a transfer naming the project as its target; and on the administration API `GET …/export`, `GET …/export/odm` with `odm_content=project_and_data`, `GET …/completeness`, `GET …/record-completeness`, `GET …/record-status` and every route under `…/records/{record}/`. A record written partway would otherwise be removed by a later batch, and an export would look complete without being so.

**Deleted meanwhile.** A project deletion (§7.5) of a project with a pending removal takes it over: the deletion's batches remove the same rows, the `projects` row's cascade takes the `project_purges` row, and the trail closes with `project_deleted` — no `project_ended` follows.

### 7.4 `provision=anonymize` (in-place)

Applies the §4.2 `export_de_identified` pipeline **in place** to the stored values, in one transaction:

1. values of direct identifier fields (§4.1) → cleared;
2. values of personal fields → replaced by the §5.1 hash;
3. values of free text fields with `export_approved = 0` → cleared (approved ones kept);
4. date-bearing values → shifted by the §5.2 offset (each record's offset computed and persisted in the same transaction before its dates shift).

A value already in its target form is left alone and counts as unchanged. The action reports `records_affected` — records with at least one rewritten value — and `values_affected` — the values rewritten (`API_Endpoints_Design.md` §4.20). Afterwards, every read and export of that project — including `export_full` — returns the anonymized form. Irreversible; both provision branches close the action (one-shot, §7.2).

### 7.5 Project deletion (REQ-EXP-044, normative)

`DELETE /api/v1/projects/{id}` (contract `API_Endpoints_Design.md` §4.20, REQ-API-187) removes the whole project. It is a separate action from the provision: the provision closes a project that stays administrable, while deletion leaves nothing of it in the system except its audit trail.

| Aspect | Rule |
|---|------|
| gating | `is_admin` — removing a project with its structure and memberships exceeds `project_admin` as the provision does (§7.2); 403 otherwise |
| mode | any of GD-20's three; an open staging set is discarded with the project rather than blocking it |
| scope | the `projects` row and every row belonging to the project: first the data plane, removed explicitly with the §7.3 statement, then the project row, whose `ON DELETE CASCADE` foreign keys remove structure (arms, events, instruments, fields, `instrument_events`, `calculated_dependencies`), roles with their arm defaults and pair grants, memberships (`user_projects` — every project token stops working), data access groups and their memberships, and the staging set (`Database_Schema_Design.md` §4). User accounts, other projects and both audit tables are untouched. |
| one-shot | not applicable — from the request on the project is out of use, so a repeated call answers 404 |
| request | one short transaction (REQ-EXP-055): a `project_deletions` row records the deletion as pending with the project's name and mode and the requester (`Database_Schema_Design.md` §4, REQ-DB-060); the project's name gives way to a placeholder, so the name is free at once; its memberships and their tokens (`user_projects`) are deleted; and the `project_deletion_started` audit row (§8, REQ-AUD-040) is written. From that commit on, every read that resolves or lists projects leaves the project out, so it answers 404 everywhere, as it will once it is gone |
| removal | in the Go API, after the answer (below): batches of the project's records, each one short transaction that deletes their rows from the §7.3 tables and adds what it removed to the counts in `project_deletions`. The batch size adapts so that a batch takes about a quarter second, and the worker pauses between batches at least as long as the batch took, so other writers — SQLite has one writer at a time — wait at most one batch. A final transaction deletes whatever the batches did not reach (the §7.3 statement), then the `projects` row with its `ON DELETE CASCADE` children and the `project_deletions` row, and writes `project_deleted` (REQ-AUD-038) with the summed counts |
| restart | a pending deletion outlives the process: the API resumes every `project_deletions` row at startup, and a batch cut short rolls back on its own. A deletion is therefore always completed, never undone, and the project stays out of use until it is |
| atomicity | the request with its `project_deletion_started` row, each batch, and the final removal with its `project_deleted` row are each one transaction; the batches in between commit no audit row of their own (REQ-AUD-003's exception) |
| result | 202 with `{ "project_id", "project_name", "status": "deleting", "records" }` — `records` counts the project's `record_entities` rows at the request; the removed counts arrive in the `project_deleted` entry |
| ids | the deleted project's id is never given to a later project (REQ-DB-055, `Database_Schema_Design.md` §4), so its audit entries cannot be read as another project's history |

**Why in the background** (REQ-EXP-055). Removal time grows with the stored values: on SQLite a measured 6–9 µs per value, about 1.6 s for 500 records of 550 values and about 95 s for 20,000, so a 100,000-record project needs some ten minutes. As one transaction that held the write lock throughout and outlived the web layer's 15-second API timeout, whose cancellation rolled the deletion back. The batches keep every transaction short; the pending row keeps the deletion durable.

**No undo.** No copy is kept (DEV-EXP-7). The way back is a CDISC ODM export with `odm_content=project_and_data` taken before the deletion (`ODM_Interchange_Design.md`), imported through the Control Panel as a new project: it gets a new id and a trail that starts at the import, while the deleted project's entries stay under the old id. The web interface states this and asks for the typed word `DELETE` before it sends the call (`User_Interface_Design.md` §6.5).

## 8. Audit Integration (REQ-AUD-011/013…015, BR-008)

- Every export on either surface → an `export` event in `audit_events`: acting user/token, project, the **applied** sensitivity level (§4.3), and the filters supplied — the shape of `Audit_Logging_Design.md` §3.5.
- Every data-API invocation additionally → a record-view row (`audit_record_views`, `Audit_Logging_Design.md` §4) regardless of initiator (external caller such as Fiona, or the PHP layer; REQ-AUD-013, ASM-API-3/ASM-AUD-2).
- Rejected invocations (invalid token, `export_none`, no visibility) write no `export` event and no record-view row (REQ-AUD-004); security-relevant rejections are logged per `Audit_Logging_Design.md` §3.1.
- Reads that return no record values write no record-view row (REQ-AUD-015).
- The `end-provision` action (§7.2) → a `project_ended` event (details: `{\"provision\":\"delete\"|\"anonymize\",\"records_affected\":…,\"values_affected\":…}`) — registered in the `Audit_Logging_Design.md` §3.3 catalog.
- Project deletion (§7.5) → a `project_deleted` event in the same transaction, keyed by the deleted project's id (details: `{"project_name":…,"mode":…,"records_deleted":…,"values_deleted":…}`) — registered in the `Audit_Logging_Design.md` §3.3 catalog.

## 9. Configuration

No new variables — the canonical inventory is `System_Configuration_Design.md` §3 (REQ-CFG-003):

| Variable | Role here | Default |
|---|---|---|
| `ANON_SALT` | hash salt (§5.1) and offset derivation (§5.2); production-required (REQ-CFG-015; startup matrix `System_Configuration_Design.md` §4.1); redacted secret (REQ-CFG-021) | dev-only default |
| `ANON_DATE_SHIFT_MIN` / `ANON_DATE_SHIFT_MAX` | offset range (§5.2; REQ-CFG-016) | `0` / `364` |

## 10. Design Decisions and Traceability

### 10.1 Local design decisions

| ID | Decision |
|---|------|
| D-1 | field categories with the fail-safe property (§4.1): the record identifier (GD-8) and every `email`/`MRN` validation-type field is a direct identifier — removed at both non-full levels, flagged as personal or not |
| D-2 | the fixed four-step pipeline (§4.2); \"removed\" = the column is absent from the output; personal fields are hashed, not removed |
| D-3 | free text = `field_type = text`; gated by `export_approved` at `export_de_identified` (DEV-DB-2, plan \"free text … unless explicitly approved for export\") |
| D-4 | export applies **per (instrument, event) pair** — each column at its own level, an unpermitted pair contributes no columns, 403 only when nothing in scope is permitted, and pair-less columns take the most protective level in scope (§4.3) |
| D-5 | the field hash is the full 64-character SHA-256 hex over salt, project, field, value — deterministic, untruncated, salted (§5.1) |
| D-6 | the master spec's per-choice 1/0 columns: a `checkbox` field exports one column per choice in the three-underscore notation (REQ-EXP-053); a matrix exports one column per expanded row field (REQ-DB-014), 1/0-coded only where the row choices are defined as 1/0 (§3.2, DEV-EXP-3) |
| D-7 | the end provision is an explicit one-shot `is_admin` action, not a scheduled job (§7) |
| D-8 | a `filterLogic` reference outside what the response delivers verbatim is **refused at the reference** (§6, REQ-EXP-054) rather than evaluated over the permitted values only: reading a hidden value as blank would fail open for a predicate like `is_blank([hidden])` and silently restate a cohort definition, which in an EDC is worse than a 400. The refusal carries the unparseable expression's body, so it adds no field enumeration |

### 10.2 Requirement traceability

| Requirement / decision | Fixed here |
|---|------|
| `Requirements/Data_Export_Anonymization_Requirements.md` (REQ-EXP-001…054) | §2–§9 |
| REQ-API-013/016/017 (encodings, ignored parameters) | §3.1, §3.4 |
| REQ-API-024/025 (filters, `filterLogic`, what a filter may read) | §6 |
| REQ-API-026/075/076 (sensitivity per level, both surfaces) | §4 |
| REQ-API-027/028 (raw/label, row shape) | §3.1, §3.2 |
| REQ-API-029 (CSV streaming, delimiter, formula injection) | §3.3 |
| REQ-EXP-013/015/016, DEV-EXP-6 (delimiter set, decimal character, byte-order mark) | §3.3 |
| REQ-API-030 (record-view audit on every pull) | §8 |
| REQ-API-092 (DAG scope vs. level) | §4.3, §6 |
| REQ-AUTH-017/018 (export levels, semantics) | §4.2, §4.3 |
| REQ-AUTH-019 (no implicit access) | §2 |
| REQ-AUTH-023 (administrator holds all levels) | §2 |
| REQ-AUTH-045 (DAG visibility) | §6 |
| REQ-DB-013 (`personal_information`, `export_approved`) | §4.1, D-3 |
| REQ-DB-014 (matrix expansion) | §3.2, D-6 |
| REQ-DB-023 (`anon_offsets`) | §5.2 |
| REQ-CFG-015 (`ANON_SALT`) | §5.1, §9 |
| REQ-CFG-016 (shift range) | §5.2, §9 |
| REQ-CFG-021/022 (redaction) | §4.4, §5.1 |
| REQ-AUD-004 (no rows on rejection) | §8 |
| REQ-AUD-011 (export events) | §8 |
| REQ-AUD-013 (record-view rows, any initiator) | §8 |
| REQ-AUD-014 (audit carries no values) | §4.4, §8 |
| REQ-AUD-015 (structure reads write no row) | §8 |
| REQ-VAL-022 (stored choice codes) | §3.1 |
| REQ-VAL-032 (CSV formula injection) | §3.3 |
| REQ-TECH-011 (streaming, < 10 s) | §2, §3.3 |
| BR-008 (audit of exports) | §8 |
| BR-009 (end-provision execution) | §7 |
| GD-2 (permission model) | §2, §4 |
| GD-8 (record identifier field) | §4.1, D-1 |
| GD-13 (branching is display-only) | §4.4 |
| GD-16 (collection timezone) | §5.2 |
| GD-17 (provision is not project state) | §7.1 |
| DEV-DB-2 (`export_approved`) | §4.1, D-3 |
| DEV-DB-3 (`anon_offsets`) | §5.2 |
| DEV-API-1 (`type=wide`) | §3.2 |
| DEV-API-2 (ignored parameters) | §3.4 |
| charter success criterion 4 | §4.2, §5 |
| retired area plan `Data_Export_Anonymization.md` at `2b0c371` (formats, rules, field-level anonymization, end provision) | §3, §4, §5, §7 |

## 11. Resolved Deferred Items

| Deferred in | Resolution here |
|---|------|
| what "de-identified" exactly means (REQ-API-026/075, REQ-AUTH-018) | the per-level pipeline: §4.2, D-1…D-5 |
| "salted hash" for personal fields (plan, "Field-Level Anonymization") | exact algorithm: §5.1 (D-5) |
| date shift "consistent for each patient" (plan; REQ-DB-023) | per-record persisted offset, reused on every export: §5.2 |
| free text "excluded unless explicitly approved" (plan; REQ-DB-013) | `export_approved` gates free text at `export_de_identified`: §4.1, D-3 |
| "end-provision execution" (charter in-scope, BR-009) | one-shot `is_admin` action, delete/anonymize, idempotent, audited: §7 |
| plan's per-instrument access levels (Full/Anonymized/None) | the GD-2 export levels sit on the (instrument, event) pair of a role grant, which is per-instrument control with the event added and one more level in the ladder (REQ-AUTH-017/069); per-field control stays with the `personal_information`/`export_approved` flags (DEV-EXP-1) |
| master spec per-choice columns (`demo_habits__1/2`, 1/0) | `checkbox` per-choice columns (REQ-EXP-053) and matrix expansion (REQ-DB-014): §3.2, D-6 |

## 12. Open Items

| Item | Owner |
|---|------|
| the end-provision decision per project (delete vs. anonymize) — instrument data (e.g. `DataTransferProjects`) or an external record | operations / project owner |

## 13. Rationale and Trade-offs

Why the export pipeline works this way, and what each choice costs. The local decisions D-1…D-8 (§10.1) and the decision records DEV-EXP-1…6 (`Requirements/Data_Export_Anonymization_Requirements.md` §9) carry the full reasoning.

- **Fail-safe identifiers** (§4.1, D-1). The record identifier and every flagged field never leave untransformed below `export_full`, even when nobody marked them personal; the validation-type preset extends this to identifier-shaped data. The cost is that clearing a preset flag needs an explicit action and a designer warning.
- **One level per pair, not per export** (§4.3, D-4). Each column carries its own (instrument, event) pair's level, so a member with mixed levels is never downgraded as a whole and one pair's stricter level never weakens another's. Columns that belong to no pair take the most protective level in scope — the conservative choice for the one place where pairs meet.
- **Deterministic, persisted date shift** (§5.2, DEV-EXP-2). A salted hash gives each record one offset across all exports, so intervals stay comparable; persisting it on first use keeps it stable if the salt or range changes later. Random per-export offsets would let repeated exports narrow down the true date.
- **Untruncated salted hashes** (§5.1, D-5). The full 64-character SHA-256 over salt, project, field and value keeps hashes collision-resistant and project-scoped; it is pseudonymization, recoverable by anyone holding the salt, which is why the salt is a production-required secret (§9).
- **Filters select, levels transform** (§6). A filter can narrow what is returned but never raises sensitivity, and a `filterLogic` reference to a value the response would not deliver verbatim is refused rather than evaluated over hidden data (D-8): reading a hidden value as blank would silently change a cohort definition.
- **One pipeline for every format** (§1, REQ-ODM-021). CSV, JSON and ODM share the same steps, so a new format cannot become an untransformed path by accident.
- **End provision is a one-shot operator action** (§7, D-7). The stack has no scheduler, and destroying or irreversibly anonymizing clinical data is a decision someone takes knowingly; the cost is that nothing happens automatically at the REK end date.

## 14. Edge Cases and Failure Modes

| Situation | Behavior | Specified in |
|---|---|---|
| A pair in scope is `export_none` | It contributes no columns; the rest of the export proceeds | §4.3 |
| No pair in scope is permitted | 403; no `export` event and no record-view row | §4.3, §8 |
| A `fields[]` entry names a column its pair's level removes | Silently absent from the output; the filter never escalates sensitivity | §6, REQ-API-092 |
| `filterLogic` references a value the response does not deliver verbatim | Refused before any record is read, with the same 400 body as a malformed expression | §6, D-8, REQ-EXP-054 |
| A holder has an active data access group | Only that group's records are exported; without a group, all records | §6, REQ-AUTH-045 |
| A date-time value is shifted | Only the date part moves; time and collection offset are preserved | §5.2 |
| A record is first exported at `export_de_identified` | Its offset is computed and persisted; every later export reuses it | §5.2, REQ-DB-023 |
| `ANON_SALT` is absent in production | The API refuses to start | §9, `System_Configuration_Design.md` §4.1 |
| A cell starts with a formula-triggering character | Neutralized in every cell, header cells included | §3.3, `Data_Validation_Design.md` §5.3 |
| The end provision runs a second time | 409; the `project_ended` event is the idempotency state | §7.2 |
| The end provision fails midway | Nothing changes: the data change and its audit row share one transaction | §7.2 |
| A project after `provision=anonymize` | Every read and export, including `export_full`, returns the anonymized values; irreversible | §7.4 |
| Unknown REDCap parameters (`exportSurveyFields`, …) | Accepted and ignored | §3.4, DEV-API-2 |
