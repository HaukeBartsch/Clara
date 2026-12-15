# Data Export and Anonymization — Requirements Analysis

**Project:** CLARA — Clinical Logbook for Automated Research Assistance (REDCap API Replacement)\
**Source:** `VISION_AND_REQUIREMENTS.md` (master spec); seeded from the area plan `Plan/Data_Export_Anonymization.md`, retired 2026-10-28 and kept in history (`git show 2b0c371:Plan/Data_Export_Anonymization.md`)\
**Status:** Approved for development handoff\
**Created:** 2026-09-23

## 1. Purpose

Defines the requirements for the export and anonymization area: the export surfaces and formats, the sensitivity levels and their transformation semantics, the anonymization rules (direct-identifier removal, personal-field hashing, free-text approval, date shifting), the end-of-project provision (BR-008/BR-009, success criterion 4), and the deletion of a whole project (REQ-EXP-044). This document is the home for the export/anonymization semantics that the area requirements reference by name (REQ-API-026/075, REQ-AUTH-018, REQ-DB-013/023).

The surrounding machinery is specified in the area documents this one complements, and is not restated here:

| Concern | Specified in |
|---|------|
| transport, filters, `filterLogic`, row shape, error format | `API_Endpoints_Requirements.md` (REQ-API-024…029, 075/076) — except where a filter meets a sensitivity level, which is this document's (REQ-EXP-054) |
| export levels and their ordering | `Authentication_Authorization_Requirements.md` (REQ-AUTH-017/018) |
| `personal_information`, `export_approved`, offset persistence | `Database_Schema_Requirements.md` (REQ-DB-013/023) |
| salt and shift-range configuration | `System_Configuration_Requirements.md` (REQ-CFG-015/016) |
| export events and record-view rows | `Audit_Logging_Requirements.md` (REQ-AUD-011/013) |
| streaming and performance | `Technology_Stack_Requirements.md` (REQ-TECH-011) |

`Design/Data_Export_Anonymization_Design.md` contains the normative pipeline, the field categories, and the algorithms (D-1…D-7).

> **Key constraints** — a summary for quick orientation; the cited IDs and sections are normative.
>
> - **Direct identifiers never leave untransformed** at any level below `export_full`, whatever the field's other flags (REQ-EXP-021).
> - **Levels apply per (instrument, event) pair.** Each column is transformed at its own pair's level, and one pair's level never weakens another's (REQ-EXP-002, REQ-EXP-003).
> - **`filterLogic` reads only what the response delivers as stored**, so a filter cannot re-identify records in a de-identified export (REQ-EXP-054; master spec finding F6).
> - **Every export is audited** with the level applied (REQ-AUD-011).

## 2. Export Surfaces

| ID | Requirement |
|---|------|
| REQ-EXP-001 | Project data MUST be exportable through two surfaces: the REDCap-compatible data API (`POST /api/` `content=record&action=export`) and the administration API (`GET /api/v1/projects/{id}/export`) (BR-008, REQ-API-024…030, REQ-API-075/076). |
| REQ-EXP-002 | The applied sensitivity MUST be determined by the token holder's (data API) or acting user's (administration API) export level **per (instrument, event) pair** — each exported column carries its own transformation (GD-2, REQ-API-026/075, REQ-AUTH-017/018/069); a pair at `export_none` contributes no columns, and a call whose scope leaves no permitted pair in scope MUST be rejected with 403 (nothing written to either audit table, REQ-AUD-004). |
| REQ-EXP-003 | The export applies its transformation **per (instrument, event) pair**: an export spanning several arms or instruments delivers each column at its own pair's level, and one pair's stricter level never weakens another's; a pair the caller may not export contributes no columns (REQ-AUTH-069, REQ-API-026). Columns belonging to no pair — the record identifier (GD-8) and the `redcap_*` framing columns — MUST follow the most protective level among the pairs in scope. A weaker transformation for one instrument is obtained by exporting that pair's data on its own (D-4). |
| REQ-EXP-004 | A filter (`records[]`, `fields[]`, `forms[]`, `events[]`, `filterLogic`) MUST govern selection only and MUST NOT escalate the applied sensitivity: the level governs the transformation, the filter governs the selection (REQ-API-024/025/092). Selection is not licence to read: what a `filterLogic` expression may reference is bounded by the level, which REQ-EXP-054 states. |

## 3. Formats and Row Shape

| ID | Requirement |
|---|------|
| REQ-EXP-010 | Project data MUST be exportable in two formats — CSV and JSON (BR-008, plan "Export Formats"); the raw/label axis (choice codes vs. labels) and the header variant MUST be available (REQ-API-027), and stored values MUST remain choice codes (REQ-VAL-022). |
| REQ-EXP-011 | Export rows MUST follow the REDCap-compatible row shape: the record identifier's value under its field name (GD-8), `redcap_event_name` per row for projects with events (flat), and empty strings for missing values (REQ-API-028). `type=flat` is normative; `type=wide` is a compatibility mode (DEV-API-1). |
| REQ-EXP-012 | Multi-valued (matrix) fields MUST export one column per expanded row field (REQ-DB-014); the master spec's per-choice 1/0 coding applies only where the row choices are defined as 1/0 (D-6). |
| REQ-EXP-013 | CSV exports MUST be streamed (REQ-TECH-011) and quoted per standard CSV rules: a field holding the delimiter, a double quote, or a line break is enclosed in double quotes, and an embedded double quote is doubled. Both surfaces MUST honor `csvDelimiter` with REDCap's value set — `,` (also when empty or absent), `;`, `\|`, `^`, and tab, given either as the character itself or by the name `tab`; any other value MUST be rejected with 400, never reduced to its first character. Formula-triggering leading characters MUST be neutralized in every cell, header cells included — label headers carry user-authored text (REQ-API-029, REQ-VAL-032). (DEV-EXP-6) |
| REQ-EXP-014 | The REDCap parameters `exportSurveyFields` and `exportDataAccessGroups`, and any other unknown parameter, MUST be accepted and ignored, never rejected (`exportCheckboxLabel` is honored, REQ-EXP-053) — existing callers keep working (REQ-API-016/017, REQ-API-037). |
| REQ-EXP-015 | **Decimal character.** Both surfaces MUST honor REDCap's `decimalCharacter` parameter: empty or absent exports numbers in their stored form (a period, REQ-VAL-016); `.` or `,` writes that character as the decimal separator of every value of a calculated field or a `floating point`-validated text field; any other value MUST be rejected with 400. The option applies to the exported value in either format, and only to a value that is a number in the stored grammar — an integer carries no separator and is unchanged. The conversion MUST run after the sensitivity transformation and MUST NOT feed into it: a personal field is hashed from its stored value, so a hash never depends on the option (REQ-EXP-030). Formula neutralization MUST recognize a converted negative number (`-1,5`) as a number and leave it unprefixed (REQ-VAL-032). The stored value is never altered, and import keeps accepting the period form only (REQ-VAL-016): a comma-decimal file is a copy for reading, not an import source (DEV-EXP-6). |
| REQ-EXP-016 | **Byte-order mark.** A CSV download from the web UI MAY begin with a UTF-8 byte-order mark at the user's choice (REQ-UI-020), so that spreadsheet software opening the file directly reads non-ASCII text (`æ`, `ø`, `å`) as UTF-8. The mark belongs to the browser download only: neither API surface emits one, so programmatic callers — REDCap clients, R, pandas, which would otherwise read the mark into the first column name — always receive the file without it (DEV-EXP-6). |

## 4. Sensitivity Levels and Transformation Semantics

This section is the de-identification semantics referenced by REQ-API-026/075 and REQ-AUTH-018.

| ID | Requirement |
|---|------|
| REQ-EXP-020 | A **direct identifier field** MUST be classified as: the record identifier field (GD-8), or a field whose user-set `direct_identifier` flag is set (REQ-DB-013). The flag is offered on **any field** in the designer and MUST default to set when the field's validation type is `email`, `MRN`, `international phone` or `national phone` (REQ-VAL-043); the user MAY change it. Direct identifier fields MUST be removed — the column absent from the output — at both `export_de_identified` and `export_no_identifiers` (D-1). |
| REQ-EXP-021 | **Fail-safe:** the value of a direct identifier field MUST NOT leave the system untransformed at any level below `export_full`, regardless of the field's personal-information flag (D-1). Clearing the `direct_identifier` flag on a field whose validation type is `email`, `MRN`, `international phone` or `national phone` MUST require an explicit user action and MUST be warned about in the designer (the preset exists so identifier-shaped data is never exported untransformed by omission — DEV-EXP-5). |
| REQ-EXP-022 | A **personal field** is one flagged `personal_information` (REQ-DB-013) and not a direct identifier. At `export_de_identified`, the value of a personal field MUST be replaced by a salted hash (§5); at `export_no_identifiers` and `export_full` it is kept (D-2). |
| REQ-EXP-023 | **Free text fields** (`field_type = text` or `notes` — REQ-DB-044 —, not a personal or direct-identifier field) MUST be excluded from `export_de_identified` output unless the field's `export_approved` flag is set (REQ-DB-013, DEV-DB-2, plan "Anonymization Rules"); at the other levels they are kept (D-3). |
| REQ-EXP-024 | The per-level transformation MUST apply exactly the steps of the design pipeline (`Design/Data_Export_Anonymization_Design.md` §4.2): each weaker level MUST apply a strict subset of the stronger level's steps, honoring the GD-2 ordering (higher includes lower, REQ-AUTH-018) — `export_de_identified`: direct identifiers removed, personal fields hashed, unapproved free text removed, dates shifted; `export_no_identifiers`: direct identifiers removed and nothing else transformed (D-2). |

## 5. Anonymization Rules

### 5.1 Field Hash

| ID | Requirement |
|---|------|
| REQ-EXP-030 | The personal-field hash MUST be salted with the deployment salt (REQ-CFG-015), MUST be deterministic — the same (project, field, value) always yields the same hash — and MUST be scoped so that identical values in different projects or fields do not collide (D-5). |
| REQ-EXP-031 | The hash MUST be one-way for anyone without the salt: the salt MUST be a redacted secret (REQ-CFG-021/022) and MUST NOT appear in logs, audit details, or be derivable from a hash (REQ-TECH-017). |
| REQ-EXP-032 | Hashing MUST be a transformation of the output value only; the stored value MUST NOT be altered by an export (the sole in-place exception is the end-provision `anonymize` action, §7). |

### 5.2 Date Shifting

This section is the date-shift consistency semantics referenced by REQ-DB-023.

| ID | Requirement |
|---|------|
| REQ-EXP-033 | At `export_de_identified`, the date part of a surviving date/date-time value MUST be shifted by a per-record offset; the shift MUST be consistent for a given record across time and across exports (plan "consistent for each patient"; REQ-DB-023). |
| REQ-EXP-034 | The per-record offset MUST be persisted on first use (REQ-DB-023) and MUST be derived from the deployment salt and a configured range (REQ-CFG-015/016); the derivation is normative in the design document (D-5). |
| REQ-EXP-035 | The shift MUST apply to the date part only and MUST preserve the time part and the collection timezone offset (GD-16, REQ-VAL-041); chronological comparisons MUST use absolute instants (GD-16). |

## 6. End-of-Project Provision and Project Deletion (BR-009)

| ID | Requirement |
|---|------|
| REQ-EXP-040 | The system MUST provide a mechanism to execute a project's end provision at the REK end date: `delete` (removes the project's stored record data, keeping structure, metadata, memberships, and the audit trail) or `anonymize` (applies the `export_de_identified` transformation in place to the stored values, after which every level — including `export_full` — returns the anonymized form) (charter in-scope "end-provision execution"). |
| REQ-EXP-041 | The provision itself MUST NOT be system state (GD-17, REQ-DB-006/032): the system executes the provision supplied by the operator — from project data such as a `DataTransferProjects` instrument, or from outside the system — and the REK end date remains project metadata (REQ-DB-006). |
| REQ-EXP-042 | Execution MUST be one-shot (a second execution MUST be rejected), atomic (no partial state on failure), and audit-logged with the provision and the affected scope (REQ-AUD-003); the action MUST be restricted to `is_admin` (D-7). |
| REQ-EXP-043 | Execution MUST NOT be an automatic background job: it is an explicit operator action, since the stack has no scheduler component (D-7, `Technology_Stack_Requirements.md` §4). |
| REQ-EXP-044 | **Project deletion** (master spec "Ability to export and clean up projects from the system"). The system MUST let an installation administrator delete a whole project in any mode (GD-20): its metadata, structure, roles, memberships and their tokens, data access groups, an open staging set, and every stored record value go with it. The project's audit trail MUST be kept (REQ-AUD-002) and its id MUST NOT be given to a later project (REQ-DB-055), so the entries stay attributable to the deleted project alone. Deletion MUST take the whole project out of use at the moment it is requested, MUST remove its rows in the background without leaving it partly usable (REQ-EXP-055), MUST be audit-logged when it is requested and when it completes (`project_deletion_started`, REQ-AUD-040; `project_deleted`, REQ-AUD-038), restricted to `is_admin` (REQ-API-187), and — like the provision — an explicit operator action, never automatic (REQ-EXP-043). It is irreversible: the system keeps no copy, and the one way back is a CDISC ODM export taken beforehand (`project_and_data`, REQ-ODM-005/066) imported as a new project (REQ-ODM-006); the web interface MUST say so before it deletes (REQ-UI-084). |

## 7. Audit and Privacy Boundaries

| ID | Requirement |
|---|------|
| REQ-EXP-050 | Every export on either surface MUST be audit-logged with the applied sensitivity level and the filters supplied (REQ-AUD-011, BR-008); data-API invocations MUST additionally write a record-view row regardless of initiator (REQ-AUD-013). |
| REQ-EXP-051 | The audit trail and the application logs MUST NOT contain exported or transformed values, or the anonymization salt (REQ-AUD-014, REQ-CFG-021/022, REQ-TECH-017). |
| REQ-EXP-052 | Branching logic MUST NOT affect export (GD-13): it is display-only and MUST NOT change which values are returned or how they are transformed. |
| REQ-EXP-053 | A `checkbox` field (REQ-DB-042) exports as one column per choice, named `<field_name>___<choice_code>` in choice order directly after the field's dictionary position. Raw export writes `1` for a checked box and `0` for an unchecked one; label export writes REDCap's `Checked` / `Unchecked` — on every export surface — and, when the data-API call carries `exportCheckboxLabel=true`, the choice's text when checked and nothing otherwise (REQ-API-016). A row that carries nothing of the checkbox's pair (another instrument's instance row, an event the instrument is not mapped to) leaves its cells empty in every mode. The `fields[]` filter matches either the parent name (selecting every choice column) or an individual derived name. Choice columns inherit the parent field's sensitivity: they are never hashed (the stored value carries no information beyond checked/unchecked). Data-dictionary exports (`content=metadata`, `exportFieldNames`) show the checkbox as its single parent row with its choices, not as derived rows. |
| REQ-EXP-054 | **A `filterLogic` expression reads only what the response delivers verbatim.** Every field reference MUST name a value this call delivers as stored: at the pair the reference resolves to — its own event, or the project's first event for a single-segment reference (GD-15) — the export level MUST carry that value untransformed. A reference to a value the caller may not export (`export_none`, or an instrument the event holds no pair for), one removed below `export_full` (REQ-EXP-020/021), one that leaves hashed (`personal_information` at `export_de_identified`, REQ-EXP-022), one removed as unapproved free text (REQ-EXP-023) or one that leaves date-shifted (REQ-EXP-033) MUST be refused before any record is read: which records a filter keeps would otherwise disclose the hidden value one guess at a time — and for a whole instrument the caller may not export at all — while every column of the file stays compliant. The record identifier belongs to no pair and reads where its column appears, following the most protective level in scope (GD-8, REQ-EXP-003). A reference to something that carries no values at all (a `description`, `header` or `transfer` field, a checkbox's own row) discloses nothing and stays acceptable. The bound is the level and never the `fields[]`/`forms[]` selection: a value the caller may export but did not request stays filterable, as in REDCap (REQ-API-025). A refusal MUST answer 400 with the same body an unparseable expression answers — one answer for every reason, so the refusal carries no field enumeration — and MUST write nothing to either audit table (REQ-AUD-004). Both export surfaces behave alike (REQ-EXP-001), and neither the row layout nor the raw/label axis changes the bound. *(Master spec finding F6.)* |
| REQ-EXP-055 | **Project deletion runs in the background** (REQ-EXP-044; owner decision 2026-12-15 after a measurement: on SQLite one transaction removes about 150,000 stored values a second, so a 100,000-record project of 550 values a record would hold the database's write lock for about ten minutes, and the web layer's 15-second API timeout would cancel and roll back every deletion above about 2,000 such records). The deletion request MUST, in one short transaction, record the deletion as pending (REQ-DB-060), take the project out of use — from then on every call naming it answers as for a project that never existed, its memberships and tokens are gone, and its name is free for a new project — and write `project_deletion_started` (REQ-AUD-040). The Go API MUST then remove the project's record data in batches, each its own short transaction, so that other writers are not held up for longer than one batch, and finish with one transaction that removes what is left together with the `projects` row and writes `project_deleted` (REQ-AUD-038). A pending deletion MUST survive a restart of the API, which resumes it at startup; a deletion interrupted partway leaves the project out of use and is completed, never undone. The work runs inside the Go API and its state is a database row: it adds no scheduler, queue or broker component (`Project_Charter_Design.md` §2.1), and it is started only by the operator's request, never automatically (REQ-EXP-043). |

## 8. Assumptions

| ID | Assumption |
|---|------|
| ASM-EXP-1 | The `personal_information` and `export_approved` flags are set by the data manager in the instrument designer at design time; the system defines no default beyond `0` (REQ-DB-013). |
| ASM-EXP-2 | Anonymization transforms the export output (or the one-time in-place execution, REQ-EXP-040); there is no continuous or background anonymization process and no re-identification capability. |
| ASM-EXP-3 | An export's only write side effect is the persistence of the anonymization offset (REQ-DB-023); it never creates or updates a record, value, or structure. |

## 9. Decision Records

Each record states a decision this area made where the master spec, another requirement, or a common default points elsewhere, and why. The IDs are stable anchors cited by the requirements above; a retired record keeps its row so that citations still resolve.

| ID | Decision | Rationale |
|---|---|---|
| DEV-EXP-1 | Export access is the export level of a role grant on an (instrument, event) pair, with a per-arm default, on the four-step ladder (REQ-AUTH-017/069). Per-field control stays with the `personal_information` and `export_approved` flags (REQ-EXP-022/023). | GD-2 defines access per arm with explicit per-pair grants (master spec "Role adjustment"). A separate per-instrument level beside the grant would be a second, conflicting source of the same decision; access finer than the pair is out of scope (charter §4). |
| DEV-EXP-2 | The date shift is a deterministic salted offset persisted per record (REQ-EXP-033/034), not a random number of days drawn per export. | The shift must be consistent for each patient across time and across exports (REQ-EXP-033). A fresh random offset per export would give one record different dates in different exports, so they could not be compared, and every further export would narrow the window in which the true date lies. The offset is persisted on first use (REQ-DB-023), so it does not change when the salt or the configured range does. |
| DEV-EXP-3 | The master spec's per-choice 1/0 columns come from two field types: a `checkbox` field exports one column per choice, `<field_name>___<choice_code>` (REQ-EXP-053, REQ-DB-042); a matrix exports one column per expanded row field, 1/0-coded only where the row choices are defined as 1/0 (REQ-EXP-012). | Checkbox columns follow REDCap's three-underscore notation, so existing scripts read them unchanged. Matrix rows are already individual fields (REQ-DB-014), so each row is its own column and its stored codes are exported as defined rather than re-coded. |
| DEV-EXP-4 | Retired — superseded by DEV-EXP-5. | — |
| DEV-EXP-5 | Direct-identifier status is a user-set `direct_identifier` flag on any field, preset for the `email`/`MRN`/`international phone`/`national phone` validation types (REQ-EXP-020/021). | Owner decision (master spec "Field validation"): identifier status is a choice the owner makes per field. Deriving it from the validation type alone missed identifiers in plain text fields, such as a name or an address; the preset keeps identifier-shaped data fail-safe while the flag covers the rest. |
| DEV-EXP-6 | The CSV export offers spreadsheet-locale options the master spec's format list does not name: REDCap's `decimalCharacter` (REQ-EXP-015), an optional byte-order mark on the UI download (REQ-EXP-016), and UI defaults that follow the user's language — semicolon, decimal comma and the mark for `nb`/`nn` (REQ-UI-020). The `csvDelimiter` value set is REDCap's, not "any single character" (REQ-EXP-013). | Owner question (master spec "Export features"). Norwegian spreadsheet software uses the comma as decimal separator and the semicolon as list separator, so a comma-delimited, period-decimal file opens with numbers read as text or dates (`1.5` → 1 May) and, without the mark, with garbled `æøå`. A semicolon alone does not fix the numbers, hence the decimal character. The language defaults are a pre-selection in the UI, not a silent rewrite: exports also feed R, SPSS and Stata, so every option stays visible and changeable, and the API keeps REDCap's defaults (comma, stored decimals, no mark) for existing callers. `tab` is accepted by name beside the character for callers that follow REDCap's spelling; `"`, CR and LF cannot delimit a CSV field at all. |
| DEV-EXP-7 | A whole project can be deleted (REQ-EXP-044), with no undo inside the system: no soft delete, no recycle bin, no retained copy. The audit trail of the deleted project stays. | Owner decision (master spec "Support deleting of a project in any mode, warn the user and inform about CDISC export"). Projects can now leave and re-enter the system as CDISC ODM files (REQ-ODM-005/006), so the export is the backup and a retained copy would only keep clinical data the owner meant to remove. The audit trail is append-only (REQ-AUD-002) and is the record that the project existed and was deleted, so it is the one part that does not go. |
