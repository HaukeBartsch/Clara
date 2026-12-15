# ODM Interchange — Design

**Project:** CLARA — Clinical Logbook for Automated Research Assistance (REDCap API Replacement)\
**Implements:** `Requirements/ODM_Interchange_Requirements.md` (REQ-ODM-…), on top of the export pipeline of `Design/Data_Export_Anonymization_Design.md` §4 and the write path of `Design/Data_Validation_Design.md`\
**Created:** 2026-10-23

## 1. Purpose and Normative Scope

Fixes the element-level mapping between CLARA's project structure / record data and CDISC ODM XML in both directions, the CLARA extension namespace, the way this format reaches the sensitivity pipeline without re-implementing it, and the import build order. It is normative for the mapping tables (§3, §4), the extension vocabulary (§5), the integration points (§6), the problem codes (§7) and the loss list (§8).

Element and attribute spellings below follow **CDISC ODM 1.3.2** (`ODM1-3-2-foundation.xsd`, namespace `http://www.cdisc.org/ns/odm/v1.3`) for the 1.3 dialect, notably where later editions or common paraphrase differ: the root carries `FileOID` (not `ODID`), an item is referenced by `ItemData/@ItemOID` (not `@Name`), a codelist attaches through the child `CodeListRef` (there is no `codelistOID` attribute on `ItemDef`), 1.3.2 has no `NullFlavor`, and a method's body is `FormalExpression` (not `Formulation`). The same mapped content is emitted in the ODM 2.0 namespace with `ODMVersion="2.0"`; import chooses the dialect from the root namespace. A deviation from this document is a requirements-level change (AGENTS.md).

> **Key constraints** — a summary for quick orientation; the cited IDs and sections are normative.
>
> - **Reuse the export pipeline; never re-implement anonymization** (§6, REQ-ODM-021).
> - **`is_admin` only, administration API only** (REQ-ODM-002, REQ-ODM-003).
> - **Element and attribute names follow the CDISC ODM 1.3.2 schema** (`tools/odm_schema/`), not common paraphrase (§1).

## 2. Document Envelope

```xml
<ODM xmlns="http://www.cdisc.org/ns/odm/v1.3"
     FileOID="CLARA-<projectID>-<YYYYMMDDTHHMMSSZ>"
     CreationDateTime="2026-10-23T14:03:11Z"
     FileType="Snapshot"
     ODMVersion="1.3.2"
     SourceSystem="CLARA"
     SourceSystemVersion="<build>">
  <Study OID="CLARA-<projectID>">
    <GlobalVariables>
      <StudyName>…</StudyName>
      <StudyDescription>…</StudyDescription>
      <ProtocolName>…</ProtocolName>
    </GlobalVariables>
    <MetaDataVersion OID="CLARA-<projectID>-MDV" Name="…" Description="…">
      <!-- Protocol, StudyEventDef, FormDef, ItemGroupDef, ItemDef, CodeList, MethodDef
           in the order §3.1 fixes -->
    </MetaDataVersion>
  </Study>
  <ClinicalData StudyOID="CLARA-<projectID>" MetaDataVersionOID="CLARA-<projectID>-MDV">
    <!-- one SubjectData per record, §4 -->
  </ClinicalData>
</ODM>
```

The **2.0** dialect is not 1.3 under another namespace: it renamed, re-typed or removed much of what the sections below spell out, and CLARA writes each dialect the way **its own** schema defines it (REQ-ODM-015). What differs, and where each spelling lives:

| 1.3 writes | 2.0 writes | why (§) |
|---|---|---|
| `Study/@OID` + `GlobalVariables/StudyName`, `StudyDescription`, `ProtocolName` | `Study/@OID,@StudyName,@ProtocolName` — the last two `use="required"` — plus optional `Study/Description`; **no `GlobalVariables`** | §3.1 |
| `<TranslatedText xml:lang="en">` | `<TranslatedText xml:lang="en" Type="text/plain">` — 2.0 requires the media type and says a `text/plain` one must be present | §3.4, §3.5, §3.8 |
| `FormDef` per instrument, referenced by `StudyEventDef/FormRef` | **no form element exists**: the instrument is a top-level `ItemGroupDef @Type="Form"`, its matrix groups are `@Type="Section"` referenced from it, and the event references them with `ItemGroupRef` (whose `@Mandatory` is required) | §3.2, §3.3 |
| `Protocol/StudyEventRef/@OrderNumber` | **no `Protocol`** — 2.0 allows only `StudyEventGroupRef` there; events stand in their declaration order, arm on `@Category` plus `clara:Event` | §3.2 |
| `ItemGroupDef/@Repeating="Yes"` | `@Repeating="Simple"` — the type 2.0 substituted is `No\|Simple\|Dynamic\|Static`, and `Yes` is not in it | §3.3 |
| `@SASDatasetName`, `@SASFieldName` | `@DatasetName`; nothing at item level, where `@Name` carries the machine name | §3.3, REQ-ODM-028 |
| `FormalExpression` text | `FormalExpression/Code` — and a `MethodDef` gains its now-mandatory `MethodSignature` child in both dialects' terms | §3.8 |
| `ItemData/@Value="…"` | `<ItemData …><Value>…</Value></ItemData>` | §4 |

Writing one dialect's shape under the other's `ODMVersion` fails that schema outright rather than degrading quietly: 2.0 refuses `GlobalVariables`, `FormDef`, `FormRef`, `Protocol/StudyEventRef`, `ItemGroupDef/@Repeating="Yes"`, the SAS attributes and `ItemData/@Value`, and demands `StudyName`, `ProtocolName`, `TranslatedText/@Type` and `MethodSignature`; 1.3.2 refuses what 2.0 invented. Two documents that share a shape and differ only in their root namespace — which is what this exporter first wrote — is not a two-dialect export but a broken one, and only the offline check of §10 (REQ-ODM-055) can see it, since CLARA's own importer agrees with its own exporter about any shape they both use (O-7).

Rules:

- **Attribute values.** `FileOID` = `CLARA-<project_id>-<UTC creation stamp>` (unique per download, not reused); `CreationDateTime` UTC with the `Z` suffix (GD-7); `FileType="Snapshot"` always (ASM-ODM-1); `ODMVersion="1.3.2"` in the v1.3 namespace or `"2.0"` in the v2.0 namespace; `SourceSystem="CLARA"`. No `Granularity`, `Archival` or `PriorFileOID` is written. The export choice defaults to 1.3; `odm_version=1.3|2.0` selects the namespace and matching envelope version. Import accepts both namespaces.
- **Contents (REQ-ODM-066).** `odm_content` says whether the file carries records. `project_and_data` — the default, an omitted value included — writes the envelope above. `project_only` stops after `</Study>`: ODM makes `ClinicalData` optional in both dialects, so a study definition is a complete document rather than one holding an empty element that promises values it does not have (the same reading REQ-ODM-020 asks of a project with no records). Nothing else about the document changes — same envelope, same metadata mapping, same §3.9 filtering by level, same filenames — except what cannot survive the absence of data: no `ClinicalData`, and no `X-CLARA-ODM-Key` response header, which speaks of record keys this file has none of. A project-only export reads no record, so it asks no data-access-group question (that scope bounds records, never columns) and cannot answer 403 for want of a readable one; §6.1 says how it is audited instead.
- **OID scheme (O-1).** Every OID is derived from the CLARA name it stands for, never from a database id, so two exports of the same project agree and a partner's mappings survive a reload:

  | Object | OID | Name |
  |---|---|---|
  | Study | `CLARA-<project_id>` | — |
  | MetaDataVersion | `CLARA-<project_id>-MDV` | the project name |
  | event | `EVT_<unique_event_name>` | `unique_event_name` (GD-15) |
  | instrument | 1.3: `FRM_<instrument_name>`; 2.0 has no separate OID — the instrument *is* its item group | `instrument_name` |
  | instrument's item group | `IG_<instrument_name>` | `instrument_name` |
  | matrix group | `IG_<matrix_group>` | `matrix_group` |
  | field | `IT_<field_name>` | `field_name` |
  | checkbox choice | `IT_<field_name>___<choice_code>` | the derived column name (REQ-EXP-053) |
  | codelist | `CL_<field_name>` | `field_name` |
  | method (calculated) | `MTH_<field_name>` | `field_name` |

  CLARA names are already lower-case alnum plus underscore per field, so an OID is well-formed NMTOKEN; a name that is not (an event label with punctuation, imported from elsewhere) is sanitized by replacing every run of non-`[A-Za-z0-9._-]` with `_`, and the original travels in the extension (§5), which is also what import restores. OID length is capped at 200 characters with the tail replaced by a hash of the full name, keeping it inside the schema's 256 and collision-free in practice.
- **Text.** Every `Description`/`Question`/`Decode` holds `<TranslatedText xml:lang="…">`; the language is the catalog language of the label the field carries today (English source of truth, REQ-UI-008) and one element per item — CLARA stores one label per field, not a per-language matrix.
- **Escaping** is `encoding/xml`'s own; nothing builds XML by string concatenation (§9).

## 3. Metadata Mapping (export direction, normative)

Order inside `MetaDataVersion` follows the schema's sequence — 1.3.2: `Protocol`, `StudyEventDef`*, `FormDef`*, `ItemGroupDef`*, `ItemDef`*, `CodeList`*, `MethodDef`*; 2.0 the same minus `FormDef` (it declares none) and with no `Protocol`, which it does not use for events (§3.2).

### 3.1 Study and project metadata

| CLARA (`projects`) | ODM |
|---|---|
| `project_name` | 1.3: `GlobalVariables/StudyName`; 2.0: `Study/@StudyName` with `@ProtocolName` repeated (REQ-ODM-015). Also `MetaDataVersion/@Name` in both dialects |
| `organization`, `pi_name`, `dm_name` | `clara:Project` extension (§5) — ODM 1.3.2's `Protocol` carries no sponsor/investigator element, and inventing an `AdminData/UserRef` for a person would model a study user that does not exist |
| `rek_number` | `clara:Project/@rekNumber` |
| `rek_start_date`, `rek_end_date`, `start_date`, `end_date` | `clara:Project` attributes (dates as `YYYY-MM-DD`) |
| `record_naming` | `clara:Project/@recordNaming` |
| `description` (REQ-DB-059) | `clara:Project/@description` — the round-trip carrier: the attribute keeps line breaks as `&#xA;`, so the text returns as stored. It is also the study's prose: 1.3 `GlobalVariables/StudyDescription`, 2.0 `Study/Description`. A project without a description writes the project name there, as before. Import reads the description from the extension only; a partner's `StudyDescription` — REDCap writes a sentence naming the export — is not taken for one |
| — | `ProtocolName` repeats the project name (required by nothing, useful to readers that show it) |

### 3.2 Events and arms

CLARA's arm/event pair (REQ-DB-011, GD-15) has no arm element in ODM, so the arm travels twice — visibly for a human reader, machine-readably in the extension:

| CLARA (`events`) | ODM |
|---|---|
| one event | `<StudyEventDef OID="EVT_<unique_event_name>" Name="<unique_event_name>" Repeating="No" Type="Scheduled" Category="Arm <arm_num> — <arm name>">` |
| canonical event order (GD-15: `period`, then `position`) | 1.3: `Protocol/StudyEventRef/@OrderNumber`, assigned by that ordering, with `Mandatory="No"` (CLARA does not mark a visit mandatory). 2.0: **no `Protocol` at all** — it allows only `StudyEventGroupRef` there, and a CLARA project has no event groups to define — so the order is the declaration order of the `StudyEventDef`s, which is that same ordering (REQ-ODM-015) |
| `event_name` label, `arm_num`, `period`, `safe_region_start`, `safe_region_end` | `clara:Event` extension (§5) |

`Type` is `Scheduled` for every CLARA event: ODM 1.3.2's enumeration is `Scheduled \| Unscheduled \| Common` and CLARA has no unscheduled-visit notion; a repeating *event* is not a thing here either, so `Repeating="No"` (an imported `Repeating="Yes"` or `Type="Unscheduled"` is accepted, converted to No/Scheduled, and warned as `event_flattened`).

The instrument↔event mapping (`instrument_events`, REQ-DB-012) is the event's own reference list — spelled differently by each dialect, since 2.0 removed the form element it was made of (§3.3):

- **1.3** lists the mapped instruments: `<StudyEventDef …><FormRef FormOID="FRM_<instrument>" Mandatory="No" OrderNumber="<position>"/></StudyEventDef>`.
- **2.0** lists the item groups their data holds: `<StudyEventDef …><ItemGroupRef ItemGroupOID="IG_<instrument>" Mandatory="No" OrderNumber="<n>"/><ItemGroupRef ItemGroupOID="IG_<matrix_group>" …/></StudyEventDef>` — one reference per group of every mapped instrument, in instrument order and with `@OrderNumber` unique among the event's siblings. It names the matrix groups beside the instrument's own because §4 nests their `ItemGroupData` there, flat under `StudyEventData`, rather than inside the instrument's group (REQ-ODM-015).

`@Mandatory` stays `No` on every reference either way: CLARA's required-ness lives on fields, not on a form being collected at an event. Import reads `FormRef` where a document declares them and `ItemGroupRef` otherwise, keeping only the references that name an instrument (§6.2).

A pair that repeats (REQ-DB-047) is marked in the extension, because **neither** dialect can carry it on the reference a pair is made of (REQ-ODM-029): 1.3.2's `FormRefAttributeDefinition` is `FormOID` alone plus the shared `Mandatory`/`OrderNumber`, and 2.0 has no `FormRef` at all while its `ItemGroupRef` carries no `Repeating` either — in both, a `Repeating` on a reference fails validation, the attribute belonging to the definitions (`StudyEventDef`, `ItemGroupDef`) alone. Since §3.3's group-level mark cannot say *which* of an instrument's events repeats, and REQ-ODM-050 requires the distinction to survive, a CLARA document lists the event's repeating instruments in `clara:Event/@repeatingForms` (the instrument's OID in this dialect: `FRM_…` under 1.3, `IG_…` under 2.0). Import takes the most specific statement it finds — a `FormRef/@Repeating` that carries one, which no CLARA document writes and a partner's 1.3 file may, then that extension attribute, then the group's own mark — so each kind of file resolves correctly.

### 3.3 Instruments and item groups

| CLARA | ODM |
|---|---|
| instrument | 1.3: `<FormDef OID="FRM_<name>" Name="<name>" Repeating="No">` with one `ItemGroupRef` to `IG_<name>`, and `clara:Form` inside it. 2.0 declares **no form element**, so the instrument *is* its item group: `<ItemGroupDef OID="IG_<name>" Name="<name>" Repeating="No\|Simple" Type="Form">`, with `clara:Form` carried on that group instead — same extension element, different host, because 2.0 has nothing else to put it in (REQ-ODM-015) |
| instrument's fields, in `position` order | `<ItemGroupDef OID="IG_<name>" Name="<name>" Repeating="No"…>` (`Type="Form"` under 2.0) and one `ItemRef ItemOID="IT_<field>" Mandatory="Y\|N" OrderNumber="<position>"` per exportable field (REQ-DB-013). The dataset name is written only when the instrument name satisfies ODM's `sasName` type (≤8 characters, `[A-Za-z_][A-Za-z0-9_]*`) and omitted otherwise — `@SASDatasetName` in 1.3, `@DatasetName` in 2.0, which declares no SAS attribute (REQ-ODM-028) |
| pair is repeating (`instrument_events.is_repeating`, REQ-DB-047) | `@Repeating="Yes"` — **`"Simple"` in 2.0**, whose substituted type is `No\|Simple\|Dynamic\|Static` and admits no `Yes` — on the referenced `ItemGroupDef`, plus `@ItemGroupRepeatKey` on each data row (§4): ODM marks the group repeating, not the form. The per-pair flag is §3.2's extension attribute |
| matrix group (`matrix_group`, REQ-DB-014) | its own `ItemGroupDef IG_<matrix_group>` (non-repeating; `Type="Section"` under 2.0), referenced after the main group — from the instrument's `FormDef` in 1.3, and from the instrument's **own item group** in 2.0, which is what tells a reader which instrument a Section belongs to when the event references every group side by side (§3.2); each row field is an `ItemRef` of that group with its own `OrderNumber` |
| record identifier (GD-8) | `ItemRef/@KeySequence="1"` on the identifier field, plus `Mandatory="Y"` — import restores GD-8 from it (§6.2) |

`checkbox`, `description`, `header` and `transfer` fields are handled by §3.6 and §3.7; every other field type gets one `ItemDef`.

### 3.4 Fields → ItemDef

`ItemDef/@Name` is the CLARA machine name (round-trip anchor, O-1); the human-readable label goes to `Description/TranslatedText`, the field note to `Question/TranslatedText` — under 2.0 each with `@Type="text/plain"`, the media type that schema requires and 1.3.2 does not declare (REQ-ODM-015). `@SASFieldName` repeats the machine name **only where it fits** — 8 characters or fewer matching `[A-Za-z_][A-Za-z0-9_]*` — and is omitted otherwise, because truncating to eight would collide across fields and break the round trip `@Name` guarantees (REQ-ODM-028). It is a 1.3 attribute: 2.0 declares no SAS attribute at item level, so there `@Name` carries the machine name alone. Import reads `@Name` and never a SAS name, so omission loses nothing CLARA needs.

| CLARA `field_type` / validation | `ItemDef/@DataType` | Extras |
|---|---|---|
| `text`, no validation | `text` | — |
| `text`, `integer` | `integer` | `@Length` from the digit count of `validation_max` when both bounds are integers, else none |
| `text`, `floating point` | `float` | `@SignificantDigits` left unset (CLARA stores no scale) |
| `text`, `date` | `date` | format in `clara:Field/@format` (`validation_format`) |
| `text`, `datetime` | `datetime` | as above |
| `text`, `email` / `MRN` / `international phone` / `national phone` (REQ-VAL-043) | `text` | `clara:Field/@validation` carries the registry name — ODM has no identifier-type vocabulary, and a `Role="Identifier"` would not survive a partner's import |
| any other registry validation type (REQ-VAL-042) | `text` | `clara:Field/@validation`, warned as `validation_dropped` |
| `notes` | `text` | — |
| `dropdown`, `radio` | `text` + `CodeListRef` | one `CodeList` per field (§3.5) |
| `yesno` | `text` + `CodeListRef` → shared `CL_BOOLEAN` | choices are fixed `1$Yes##0$No` (REQ-DB-043) |
| `matrix` row | as the row's own validation, with the field's own `CodeListRef` when it has choices | lives in its matrix group (§3.3) |
| `calculated` | by validation type (`integer`/`float`/`text`) | `ItemRef/@MethodOID="MTH_<field>"` and one `MethodDef` (§3.8) |
| `checkbox` | *not* an `ItemDef` for the parent — see §3.6 | |
| `description`, `header`, `transfer` | no `ItemDef` at all — §3.7 | |

`validation_min` / `validation_max` of a numeric or date field become `<RangeCheck SoftHard="Hard" Comparator="GE"><CheckValue><min></CheckValue></RangeCheck>` and the `LE` twin — the bound is `CheckValue`'s **character content**, since neither dialect declares any attribute on it (1.3.2 types it as text, 2.0 copies that), and 1.3.2 puts bounds in `CheckValue` rather than in `LowerBound`/`UpperBound` attributes (REQ-ODM-065). `required=1` → `ItemRef/@Mandatory="Y"`.

### 3.5 Choices → CodeList

One `CodeList OID="CL_<field_name>" Name="<field_name>" DataType="text"` per field with choices, holding one `<CodeListItem CodedValue="<code>" OrderNumber="<n>"><Decode><TranslatedText xml:lang="…"><label></TranslatedText></Decode></CodeListItem>` per choice in stored order (the `code$label##` grammar of REQ-DB-013). `EnumeratedItem` is not used: it carries no `Decode`, and every CLARA choice has a label. A codelist shared by nothing is not emitted; the shared `CL_BOOLEAN` (`1`/`Checked`, `0`/`Unchecked`, matching REQ-EXP-053's words) is emitted once per document when any checkbox field exists. `@SASFormatName` is left unset — CLARA has no format-name concept.

### 3.6 Checkbox expansion

Per REQ-EXP-053/REQ-DB-042 the export works on derived columns, and so does ODM: a `checkbox` field contributes **no** `ItemDef` of its own but one per choice — `<ItemDef OID="IT_<field>___<code>" Name="<field>___<code>" DataType="integer">` with `Description` = `"<field label>, <choice label>"`, referenced from the instrument's `ItemGroupDef` in choice order directly after the parent's dictionary position, and sharing `CL_BOOLEAN`. A document that has both a checkbox parent item and its derived items would describe a column the data never carries; the parent row is display metadata and stays in the extension (§5).

### 3.7 Fields with no value of their own

`description`, `header` and `transfer` fields carry no data row (REQ-DB-050) and ODM has no display-only item, so they are **not** emitted as `ItemDef`s — a phantom item would advertise a variable no consumer will ever receive. They travel in the extension (§5) with their `OrderNumber`, which is what preserves them and their position across a CLARA→CLARA round trip; a standard consumer sees an instrument without static text, which is the honest reading (REQ-ODM-053).

### 3.8 Calculated fields

`<MethodDef OID="MTH_<field_name>" Name="<field_name>" Type="Computation">`, referenced from the field's `ItemRef/@MethodOID`. `Type` is `Computation`, which both dialects enumerate — **not** `"Calculation"`, a word neither schema admits (REQ-ODM-065). Its children are each dialect's own, and both schemas make the first two mandatory:

```xml
<!-- 1.3 -->                                                     <!-- 2.0 -->
<MethodDef … Type="Computation">                                 <MethodDef … Type="Computation">
  <Description><TranslatedText xml:lang="en">…                   <Description><TranslatedText xml:lang="en" Type="text/plain">…
                </TranslatedText></Description>                                   </TranslatedText></Description>
  <FormalExpression><calculation as stored>                      <MethodSignature/>                    <!-- required in 2.0, empty:
  </FormalExpression>                                                                            no parameters -->
</MethodDef>                                                     <FormalExpression>                   <!-- text is not allowed
                                                                   <Code><calculation as stored></Code> here; 2.0 moved the body -->
                                                                 </FormalExpression>                 <!-- into a Code child -->
                                                                 </MethodDef>
```

The expression is carried **as text**: import stores it after grammar validation and never evaluates it (REQ-ODM-047), reading it from `Code`, `TranslatedText` or bare character content, and consuming the signature it cannot use. Its dependencies (`calculated_dependencies`) are recomputed by the ordinary write path, not read from the file. A method body is exactly the kind of shape a fixture without a calculated field hides: the exporter wrote an invalid `Type` and a prose element neither schema accepts there, and every round trip passed (REQ-ODM-055).

### 3.9 What the metadata leaves out

Columns the applied level removes (§4.2 steps 1 and 3 of `Data_Export_Anonymization_Design.md`) get **no** `ItemDef`, no `ItemRef` and no `CodeList`: the document describes exactly what it can deliver, so a consumer never reads an item whose values are absent because a level withheld them. The field *names* of removed columns still appear in the data dictionary export to anyone with design access (REQ-API-153), so omitting their items is not what protects a value — but a self-consistent document is, and ODM has no "declared, never populated" state worth inventing.

## 4. Clinical Data Mapping

```xml
<ClinicalData StudyOID="CLARA-7" MetaDataVersionOID="CLARA-7-MDV">
  <SubjectData SubjectKey="1042">
    <StudyEventData StudyEventOID="EVT_screening_arm_1">
      <FormData FormOID="FRM_demographics">            <!-- ODM 1.3 only -->
        <ItemGroupData ItemGroupOID="IG_demographics">
          <ItemData ItemOID="IT_age" Value="57"/>
        </ItemGroupData>
      </FormData>
    </StudyEventData>
  </SubjectData>
</ClinicalData>
```

The `FormData` line is what the **1.3** dialect writes and the **2.0** dialect does not: 2.0 removed the level and lets `ItemGroupData` sit directly under `StudyEventData`, while 1.3.2 restricts `StudyEventData` to `AuditRecord`, `Signature`, `Annotation` and `FormData` and gives `ItemGroupData` no clinical parent besides `FormData`. One shared shape therefore cannot be valid in both dialects, and the 1.3 default is the one that has to carry the extra element (REQ-ODM-027, DEV-ODM-7).

| CLARA (`data` EAV, REQ-DB-015…020) | ODM |
|---|---|
| one record | one `SubjectData/@SubjectKey` (§4.1) |
| `(record, unique_event_name)` | one `StudyEventData/@StudyEventOID` (`EVT_…`) |
| one instance of a repeating instrument (REQ-DB-047) | one `ItemGroupData/@ItemGroupRepeatKey` = `repeating_instance_number`; the non-repeating case omits the attribute entirely rather than writing `1` |
| one stored value | 1.3: `<ItemData ItemOID="IT_<field_name>" Value="<stored value>"/>`; 2.0: `<ItemData ItemOID="IT_<field_name>"><Value><stored value></Value></ItemData>` (REQ-ODM-015) — codes, not labels either way (REQ-ODM-022) |
| no stored value | **no element** (REQ-ODM-023): 1.3.2's `@IsNull` stays unwritten and nothing is invented for a cleared value |
| instrument completion (`<form>_complete`) | dropped with notice — ODM has no per-form completion state; `FormData` is the nearest carrier and it models collection instances, not a review status, so 1.3 writes the element (REQ-ODM-027) without putting completion in it (REQ-ODM-053) |
| DAG of the record | dropped in this step: `AdminData/UserRef` names study users, which CLARA's DAG groups are not; carried later only if an owner asks (REQ-ODM-053) |

The `FormData` level is **written in the 1.3 dialect and not in 2.0** (REQ-ODM-027). Its rules:

- `@FormOID` names the owning `FormDef` (`FRM_<instrument>`); a matrix group's `ItemGroupData` belongs inside its instrument's `FormData`, since the matrix `ItemGroupDef` is referenced from that `FormDef` (§3.3).
- `@FormRepeatKey` carries the repeating instance when one applies and is omitted otherwise — the same "omit rather than write `1`" rule `@ItemGroupRepeatKey` follows, which stays on the group unchanged (REQ-DB-047).
- One `FormData` per (form, instance) inside a `StudyEventData`. Groups are emitted in declared order, so a form's own group and its matrix groups are adjacent and share one element; an instrument's later instance row opens a fresh `FormData`, which 1.3.2 permits (`FormData` is unbounded under `StudyEventData`) and streaming requires.
- Import accepts **both** nestings — `ItemGroupData` under `FormData` and directly under `StudyEventData` — so 2.0 documents and partner files read the same either way (REQ-ODM-052). Nothing in CLARA's own reader depends on which shape it met, and the round-trip test covers both directions.

### 4.1 SubjectKey

`SubjectKey` is the record identifier value when the pipeline delivered that column (REQ-ODM-030) — every level an `is_admin` holds (REQ-AUTH-023). Where the level removed it, the exporter assigns `S1`, `S2`, … in first-appearance order and never a hash or any derived form of the stored id (REQ-ODM-031, O-5): §5.1's hash is a salt-recoverable pseudonym, which a level that deletes the identifier does not license, and a surrogate cannot collide with a real record id in a mixed file. The consequence — surrogates do not identify a record across exports — is stated in the response header `X-CLARA-ODM-Key: surrogate` so an operator cannot mistake one file's `S17` for another's.

### 4.2 Streaming order (O-2)

The exporter writes `<ODM>`, `<Study>` and the whole `MetaDataVersion` first (it comes from the cached dictionary, one pass), then opens `ClinicalData` and emits one `<SubjectData>` per record as its rows arrive, closing the element after each; it closes the document only after the last record. Nothing is buffered beyond one record's rows, which keeps REQ-TECH-011 true of a format that has a mandatory closing tag. A client disconnect leaves a truncated document — deliberately not repaired with a synthesized close, so a partial file cannot pass as complete (REQ-ODM-025).

## 5. CLARA Extension Namespace

Namespace `urn:x-clara:odm-ext:v1`, nested in the element the data belongs to. A conforming ODM reader ignores it; a CLARA reader restores what ODM cannot express (REQ-ODM-051). "Inside the schema's extension hook" needs one qualification: 1.3.2 declares no `xs:any` anywhere, and its hooks are empty named groups (`ItemDefElementExtension` and friends) that only a **redefining** site schema can fill — so an extension-bearing document is invalid against vanilla ODM wherever the extension sits, and CLARA publishes that wrapper schema alongside the format — `tools/odm_schema/clara_odm_ext.xsd`, filling the six hooks this section writes into (REQ-ODM-055). Readers that do not validate, which is what partners run, ignore the namespace exactly as intended either way. Only these elements exist:

| Element | Where | Attributes / content | Carries |
|---|---|---|---|
| `clara:Project` | `Study` | `organization`, `piName`, `piEmail`, `dmName`, `dmEmail`, `rekNumber`, `rekStartDate`, `rekEndDate`, `startDate`, `endDate`, `recordNaming`, `description` | §3.1 |
| `clara:Event` | each `StudyEventDef` | `armNum`, `eventName`, `period`, `safeRegionStart`, `safeRegionEnd`, `oidSource` (the unsanitized name when the OID was rewritten, O-1), `repeatingForms` (the OIDs repeating at this event — the per-pair flag's only home in **either** dialect, REQ-ODM-029) | §3.2 |
| `clara:Arm` | `MetaDataVersion` | `armNum`, `name`, `position` | arms that have no events of their own |
| `clara:Form` | each `FormDef` in 1.3; the instrument's Form-typed `ItemGroupDef` in 2.0, which has no form element to hold it (REQ-ODM-015) | `isSurvey`, `branchingLogic`, `position` | GD-9, GD-13 |
| `clara:Field` | each `ItemDef` | `fieldType`, `validationType`, `validationFormat`, `matrixGroup`, `sectionHeader`, `personalInformation`, `directIdentifier`, `exportApproved`, `annotation`, `branchingLogic`, `position` | REQ-DB-013/042/044, REQ-EXP-020/023, GD-13, DEV-DB-2 |
| `clara:StaticField` | the instrument's `ItemGroupDef` | `fieldName`, `fieldType` (`description` \| `header` \| `transfer`), `label`, `instructions`, `position`, plus the sensitivity attributes of `clara:Field` | §3.7, REQ-DB-050 |
| `clara:Choice` | a checkbox parent's extension point | `fieldName`, `choices` (the stored grammar), plus its sensitivity attributes | §3.6's parent row |

Rules: the extension **adds**, never contradicts — where both spell a value (a field's `position` against `ItemRef/@OrderNumber`), the ODM spelling wins on import and the extension is a hint; booleans are `0`/`1`; text attributes hold raw text, escaped by the encoder. An importer treats a missing extension as "not stated" and applies CLARA's own creation defaults — a field is *not* personal, *not* a direct identifier, *not* export-approved (REQ-ODM-052, fail-safe per REQ-EXP-021).

## 6. Integration

### 6.1 Export reuses the pipeline (O-6)

The ODM writer never reads the `data` table and never transforms a value. It consumes the **same row stream** the CSV and JSON exports produce, obtained from `dataapi`:

```go
// dataapi: RunExportRows streams an export as transformed rows in the flat
// layout (one JSON object per row to w) for a writer that is neither csv nor
// json — the ODM exporter. Values pass the whole §4.2 pipeline exactly as they
// would for the tabular formats; nothing here transforms anything.
func (h *Handler) RunExportRows(w io.Writer, r *http.Request, s ExportSpec) error
```

It is `streamExport` with `Enc="json"`, `Type=flat`, driven through a header-discarding writer: the level resolution, per-pair ranks, column selection, filterLogic gate (REQ-EXP-054), DAG scope, checkbox expansion, hashing and date shifting all stay where they are. The ODM exporter reads row objects as a token stream (`json.Decoder` over an `io.Pipe`, constant memory) and maps each row's keys: the record identifier key → `SubjectKey` (or the surrogate, §4.1), `redcap_event_name` → `StudyEventOID`, `redcap_repeat_instrument`/`redcap_repeat_instance` → the repeating group and its `@ItemGroupRepeatKey` (`record_export.go:685-689` writes exactly these), every other key → one `ItemData` under `IT_<key>` when the value is non-empty. Keys with no item in the metadata (a column the level kept but this document does not describe) are skipped and counted in the audit line, never guessed at.

`RunExportRows` returns the status the pipeline chose **before** any byte was forwarded, so a 403 for a scope with no permitted pair (REQ-AUTH-069) becomes the administration API's own error shape instead of an XML document that starts `<?xml`. After the first byte the stream is the answer: a mid-stream store failure truncates (as CSV does, §4.2).

The audit row is written by the pipeline (`writeExportAudit`, `record_export.go:1235`) with one extra detail key the spec carries (§9), so an ODM download appears as `odm_export` and not as an anonymous `export`.

**A document with no records audits itself.** `odm_content=project_only` (§2) starts no pipeline, so there is no pipeline row to carry it: the export handler inserts the same `odm_export` entry once the bytes are out — `records`, `items` and `skipped_columns` at 0, `content` naming the choice, and `sensitivity` naming the most protective level among the items the document declares (§3.9 still removes an item a level withholds, so the ladder shapes a design-only file too). It is written after the write rather than before it for the reason REQ-ODM-025 gives: a client that vanished mid-download still made a download.

**Equivalence guard.** Because the format reaches the same data through a second door, a test asserts that for one fixture project the value under each `ItemData` equals the JSON export's value for the same (record, event, instance, column) — including hashed personal fields and shifted dates at a de-identified rank — so the two doors cannot drift apart unnoticed.

### 6.2 Import build order

1. **Parse** (§9 limits first): decode into an intermediate model — the `Study` (its name from `GlobalVariables` under 1.3 or its own `@StudyName` under 2.0), one `MetaDataVersion` (events, forms, groups, items, codelists, methods), and `ClinicalData` grouped by `SubjectKey`. Unknown elements are recorded as problems, not errors (REQ-ODM-053). A second `MetaDataVersion` in the document is a problem (`mdv_ignored`) and only the first builds. A document that declares no `FormDef` — every ODM 2.0 file, since 2.0 has no such element — gets one form per `ItemGroupDef @Type="Form"`, holding the groups nested inside it as its references and each of its event's group references that names it as a pair: the translation happens once at the end of the parse so both dialects resolve through one path, and a document that declares any `FormDef` is left exactly as it arrived (REQ-ODM-015).
2. **Resolve** the design against CLARA's rules: valid instrument names per REQ-DB-011 are preserved; invalid or overlong external names are normalized to the allowed 255-character set and reported as `name_renamed`. Names are de-duplicated, with `field_name` uniqueness per project enforced (a name used twice across instruments is renamed with a suffix and warned, since `fields(project_id, field_name)` is unique); matrix groups are collected — taking the name the document gives their `ItemGroupDef`, and inventing `<instrument>_group` only when it names nothing (§5: ODM first) — checkbox parents reconstructed from derived items when no parent extension row exists, and GD-8 taken from `KeySequence="1"` or the first field of the earliest form with fields.
3. **Validate** the design through the existing design path: the same `stagedDesign` snapshot and validation view the instrument import uses (`admin/staged_design.go`, REQ-API-152), so calculation expressions, branching references, choice grammars and the record-identifier rule are checked by the code that owns them rather than a second implementation. One rule is relaxed here only: a `transfer` field whose `create_project` names a template project this installation does not hold is kept with its instructions verbatim and reported `transfer_template_missing` instead of failing the structure (REQ-ODM-069). The design context the import validates against collects those fields; the field designer and the instrument import leave it unset, so REQ-DB-050's template check still refuses them there. A missing `create_record`/`copy` target stays fatal.
4. **Build** — one transaction: project row (name from `project_name` or `StudyName`, 409 on collision, REQ-ODM-044), arms, events, instruments, fields, mapping, repeat flags, then `MaterializePairGrants`. Request-supplied project metadata overrides the corresponding values from the CLARA extension before the row is built (REQ-ODM-006); omitted parameters preserve the document values/defaults. Any failure here rolls the whole thing back and answers 400 with the problem list (REQ-ODM-040).
5. **Load records** — after commit, one transaction per record in file order: resolve event → `unique_event_name`, instrument → owning form, instance number, then per value run `validate.ValidateValue` against the field's spec and `validate.ApplyContentPolicy` (the same calls `dataapi/record_import.go:501-520` makes), canonicalize dates, and write with `Store.UpsertDataValueTx` / clear with `DeleteDataValueTx`. A value that fails fails **its record** and the rest continue (REQ-ODM-041); an unknown item is a per-record problem, not a failure, matching how the data import reports unknown keys.
6. **Report** — §7's counts plus problems, and audit (§9).

`dry_run=1` stops after step 3 and answers the same report with nothing written (REQ-ODM-046).

### 6.3 Import validation is shared, not re-decided (O-7)

Value semantics live in `validate`, storage in `db`, and the ODM importer orchestrates: it decides *which* (event, instrument, instance, field) a value belongs to and then asks the same questions the record-import path asks. What this means concretely — an invalid choice code, a malformed date, an over-long value — is decided by `validate` and reported with its existing codes, so "ODM accepts something the API refuses" is structurally prevented rather than tested into agreement (REQ-ODM-042). The guard test asserts that one bad value produces the same `CODE` string here as on `POST /api/`.

### 6.4 REDCap exports (REQ-ODM-067)

REDCap writes ODM 1.3.1 with its own namespace (`xmlns:redcap="https://projectredcap.org"`) and puts what its API calls things there, while the standard attributes carry display labels: `FormDef Name="R-MEQ" redcap:FormName="rmeq_87db54"`, `StudyEventDef Name="Dag 1 " redcap:UniqueEventName="dag_1_arm_1"`. A REDCap project moving to CLARA keeps being addressed by those names (FIONA's `forms`/`events` parameters, `redcap_event_name` in rows), so the importer reads them wherever they are present:

- **Instruments** are named by `redcap:FormName`; CLARA has one name per instrument, so the REDCap label is not kept. `name_renamed` appears only if that name breaks CLARA's rules.
- **Events** take `redcap:UniqueEventName` as the unique name (already `<name>_arm_<n>`, so no suffix is added), `redcap:EventName` trimmed as the label, `redcap:ArmNum`/`redcap:ArmName` as the arm. REDCap types every event `Common`; that alone is not flattening — `event_flattened` names only an event REDCap repeats.
- **Repeating instruments.** REDCap's ODM keeps every `FormDef`/`FormRef` at `Repeating="No"` and lists the repeating pairs in `GlobalVariables/redcap:RepeatingInstrumentsAndEvents/redcap:RepeatingInstruments`. Each `RepeatingInstrument` (`UniqueEventName`, `RepeatInstrument`) designates that pair repeating, after the mapping is built from the `FormRef`s. A REDCap project **without events** still names the event its records live at (`event_1_arm_1`); CLARA designates repetition per (instrument, event) pair, so when that list names anything the import creates that event ("Event 1", arm 1) and maps every instrument to it — the shape FIONA's Incoming project has in CLARA, and the event a row without `redcap_event_name` fills (API design §3.7). Without repetition such a project stays without events. A listed form or event the document does not declare is `element_ignored`. Repeating *events* remain flattened (§3.2).
- **Form status.** REDCap exports each form's status as an item `<form>_complete` in a "Form Status" group. CLARA keeps completion itself and answers `<form>_complete` from it (REQ-API-134), so those items are left out of the design (`element_ignored`) and their record values are skipped.

- **Fields (REQ-ODM-068).** A REDCap `ItemDef` states its data-dictionary row in `redcap:*` attributes, so it is converted by the instrument import's own row converter (`import_redcap.go`, API design §4.10) and a REDCap field becomes the same CLARA field whichever REDCap export carried it. The ODM spelling is translated first: `select` → `dropdown`, `textarea` → `notes`, validation `int` → `integer`, `float` → `number`; the label is `Question` (CLARA's own files put it in `Description`), the note `redcap:FieldNote`; the section header, matrix group (a radio matrix becomes a `matrix` field), branching logic, annotation (`@READONLY` included), required and identifier flags come from their attributes; choices come from the `CodeList`, and for a checkbox from its `redcap:CheckboxChoices`. A checkbox arrives as one item per box (`<field>___<code>`, `redcap:Variable` naming the field): one checkbox field is built and each box is its value column. `descriptive` becomes a `description` field; a `file` field is not imported (`element_ignored`) and its values are passed over; a type the converter refuses becomes `text` (`type_mapped`). REDCap writes min/max as soft `RangeCheck`s with an `ErrorMessage`; the bound is kept. What the converter drops (alignment, a validation the registry lacks) is reported `attribute_ignored` once per field.
- **Sections are not matrices.** REDCap writes one `ItemGroupDef` per form section; §3.3's rule that every further group of a form is a matrix group does not apply to a REDCap form — its matrices are marked on the items.
- **Branching that names no field.** REDCap logic may refer to a form status (`[form_complete]`) or another item CLARA does not import. Branching is display-only (GD-13), so on a REDCap field logic the design check cannot resolve is dropped from that field (`attribute_ignored`, with the reason) instead of failing the import; every other design rule stays fatal.
- **Records of a project without events** arrive under REDCap's `Event.event_1_arm_1`, which the metadata does not declare; they land on the project's no-event rows, or on the event created for repetition.

Repeating instances in REDCap record data (`FormData/@FormRepeatKey`) are not read: the files this was built for carry no records. A document without REDCap's namespace imports exactly as before.

## 7. Routes, Report and Problem Codes

| Route | Contract |
|---|---|
| `GET /api/v1/projects/{id}/export/odm` | `is_admin`; streamed `application/xml; charset=utf-8`, `Content-Disposition: attachment; filename="<project-slug>_odm_<YYYY-MM-DD>.xml"` (the dictionary export's sanitizer, REQ-API-153); two query options — `odm_version=1.3\|2.0` (§2) and `odm_content=project_and_data\|project_only` (REQ-ODM-066) — each defaulting when omitted and answering 400 to any other value; the file is the project, at the caller's level (REQ-ODM-026) |
| `POST /api/v1/projects/import/odm` | `is_admin`; body `application/xml` (the document itself, not base64 in JSON — an XML upload has no reason to be wrapped); query parameters `project_name`, `organization`, `pi_name`, `pi_email`, `participant_names`, `dm_name`, `dm_email`, `rek_number`, `rek_start_date`, `rek_end_date`, `start_date`, `end_date`, and `description` (each optional; supplied values override document metadata, including empty optional values), plus `dry_run=1`; answer 201 with the report on success, 200 for a dry run |

Report shape (both calls' import answer; mirrors the instrument import's `importNote` list, REQ-ODM-060):

```json
{"project_id":7,"project_name":"Cohort 2026","dry_run":false,
 "arms":1,"events":3,"instruments":4,"fields":52,
 "records_added":118,"records_updated":0,"records_failed":2,
 "problems":[{"file":"study.xml","row":"S17","field":"age","code":"value_invalid","message":"TYPE_INVALID — not an integer"}]}
```

A refused document (any fatal problem below, REQ-ODM-054) answers 400 in the §4.2 envelope of `API_Endpoints_Design.md` with error code `odm_import_rejected`. Its `message` is the first **fatal** problem's message — warnings collected before it are not why the document was refused — and the body carries the same `problems` list, so the web layer can name the field (`User_Interface_Design.md` §3.4).

| Code | Level | Meaning |
|---|---|---|
| `not_odm` | fatal | root element is not `ODM`, or namespace is neither supported ODM 1.3 nor 2.0 (REQ-ODM-011) |
| `dtd_forbidden` | fatal | a `DOCTYPE` or entity declaration is present (REQ-ODM-013) |
| `too_deep`, `too_large` | fatal | structural bound exceeded (§9, REQ-ODM-014) |
| `duplicate_oid`, `dangling_ref`, `empty_itemgroup`, `no_metadataversion` | fatal | self-contradictory document (REQ-ODM-054) |
| `name_renamed` | warn | a field/event/instrument name collided or was illegal and was rewritten, with the old→new pair |
| `type_mapped`, `validation_dropped`, `event_flattened` | warn | an ODM construct was converted (`float`→`text`, an unknown registry validation type dropped, a repeating/unscheduled event flattened) |
| `element_ignored`, `attribute_ignored` | warn | recognized ODM (or another namespace's) content CLARA does not model — the §8 list |
| `mdv_ignored` | warn | more than one `MetaDataVersion`; only the first built |
| `transfer_template_missing` | warn | a `transfer` field's `create_project` names a template project this installation does not hold; the field is imported with its instructions, and the button works once a project of that name exists (REQ-ODM-069) |
| `value_invalid`, `unknown_item`, `unknown_event`, `record_failed` | per record | the value/row problems of step 5, with `validate`'s code inside the message |

## 8. Loss List (normative summary)

Dropped **with a warning**, never silently (REQ-ODM-053): instrument completion status; DAG membership and any `AdminData`; `AuditRecord`/`TechnicalAudit` history; `Annotation`s and `Comment`s beyond a field's own note; `LogicalPageDef`, `Presentation`, `ArchiveLayout`; `Protocol` content past study name/description (`Objective`, `TimePoint`, `SubjectGroup`); `ValueListDef` and any `RangeCheck` that is not a plain min/max; `ImputationMethod`; multi-language `TranslatedText` for languages the installation does not carry (the first one wins, warned per element); `MeasurementUnitRef`; anything in a namespace CLARA does not read.

## 9. Limits, XML Safety and Audit

- **Size.** The administration API accepts up to 32 MiB (`importBodyLimit`, REQ-API-144) and answers with the same 400 as the instrument import when exceeded. The browser upload is capped at 31 MiB so its multipart framing remains within the existing 32 MiB web and reverse-proxy request bounds; no `deploy/` change is needed.
- **XML safety.** A `DOCTYPE` declaration or any entity declaration is refused before parsing (`dtd_forbidden`, REQ-ODM-013) — `encoding/xml` does not expand general entities, and refusing anyway keeps a future parser change from turning this into an expansion path. Element nesting is bounded (64) and the token count is bounded by the byte limit, so a deeply-nested or explosive document costs one request (REQ-ODM-014). Only `utf-8` is accepted; a BOM is tolerated and stripped (as the CSV reader does).
- **Output.** All XML is written with `encoding/xml` token writers (`xml.Encoder`/`Flush`), never string concatenation, so no value can escape its element or forge an attribute regardless of what a record holds.
- **Conformance is checked offline, in this repository.** CDISC's own schemas are vendored under `tools/odm_schema/` (byte-copies of the published ones; re-downloading them changes what CLARA claims conformance to and goes through review like any dependency bump), together with `tools/odm_schema/clara_odm_ext.xsd`, which redefines the extension hooks 1.3.2 leaves empty so a validator can read a CLARA document at all (REQ-ODM-055). `tools/odm_conformance.py` runs them over real exports — dumped by the Go suite when `CLARA_ODM_DUMP_DIR` is set — and `ci/run.sh` runs it as an advisory step: findings print as WARN, a machine without lxml skips with a notice. Nothing in the running program validates a schema (ASM-ODM-5).
- **Imported text is untrusted** from the moment it is stored: labels, notes and choice text pass `validate.ApplyContentPolicy` and render escaped (REQ-ODM-062).
- **Audit.** `odm_export` — `{surface:"api", sensitivity:<ladder name>, odm_version:<1.3|2.0>, content:<project_and_data|project_only>, records:N, items:N, skipped_columns:N}` (a project-only file's counts are 0 and its row is written by the exporter rather than the pipeline, §6.1); `odm_import` — `{project_id, dry_run, arms, events, instruments, fields, records_added, records_failed, problems:N}`. Never a value, a label, or any part of the document body (REQ-AUD-014); refused calls write nothing (REQ-AUD-004). Both codes join the catalog of `Audit_Logging_Design.md` §3.5.
- **No new configuration variables** — the inventory stays `System_Configuration_Design.md` §3 (REQ-CFG-003).

## 10. Decisions and Traceability

### 10.1 Local design decisions

| ID | Decision |
|---|------|
| O-1 | OIDs derive from CLARA names, not database ids, and a sanitized OID keeps its source in `clara:Event/@oidSource` / the field's own name: two exports of one project agree, so a partner's mappings survive a reload. |
| O-2 | Metadata first, then one record at a time, closing each as it goes — REQ-TECH-011 holds for a format with a mandatory close, and a truncated file stays recognizable as one. |
| O-3 | Raw codes only; the raw/label axis belongs to the tabular exports and an ODM consumer resolves `CodedValue` against the shipped `CodeList` (REQ-ODM-022). |
| O-4 | A private extension namespace for what ODM cannot express, additive and ignorable, with "missing means CLARA's default" defined (REQ-ODM-051/052, DEV-ODM-3). |
| O-5 | `SubjectKey` is the record identifier where the level delivers it; otherwise a per-file surrogate, never a hash of it (§4.1, REQ-ODM-031). |
| O-6 | The exporter consumes the shared row stream (`RunExportRows`) instead of reading storage or re-running the ladder; the importer shares `validate` and `db` rather than restating their rules (REQ-ODM-021/042). |
| O-7 | Round-trip fidelity is gated by a test — export, import into a fresh project, compare structure and values — rather than by validating against an XSD at runtime, which the pure-Go constraint rules out (ASM-ODM-5). A round trip alone cannot say whether either side is standard: CLARA exported 2.0's data nesting under `ODMVersion="1.3.2"`, imported it back, and the test passed because both ends were wrong together. Schema conformance is therefore gated separately and offline — CI validates an exported document against the published CDISC schema for its dialect plus CLARA's wrapper (REQ-ODM-055), costing the running program nothing. |
| O-8 | `DOCTYPE` refused, depth bounded, everything written through `encoding/xml`, imported text run through the content policy (§9). |

### 10.2 Requirement traceability

| Requirement | Section |
|---|---|
| REQ-ODM-001…006 (surfaces, gating, UI metadata overrides) | §7, §9; web UI §5.2 and §6.4 in `User_Interface_Design.md` |
| REQ-ODM-010…015 (dialect, per-dialect vocabulary, refusal, limits) | §2, §3.1, §4, §9 |
| REQ-ODM-020…029 (export content, per-dialect vocabulary, SAS names) | §3, §4, §6.1 |
| REQ-ODM-066 (`odm_content`: project with data, or project alone) | §2, §6.1, §7, §9 |
| REQ-ODM-065 (text-typed carriers: `CheckValue`, `FormalExpression`/`Code`, `MethodSignature`) | §3.4, §3.8 |
| REQ-ODM-030/031 (subject key) | §4.1 |
| REQ-ODM-040…047 (import effects) | §6.2 |
| REQ-ODM-067 (REDCap names, repeating instruments, form status) | §6.4 |
| REQ-ODM-068 (REDCap field attributes) | §6.4 |
| REQ-ODM-050…055 (fidelity, losses, published wrapper schema) | §5, §8, §10.1 O-7 |
| REQ-ODM-060…063 (reporting, audit, privacy) | §7, §9 |

## 11. Rationale and Trade-offs

Why the interchange works this way, and what each choice costs. The local decisions O-1…O-8 (§10.1) and the decision records DEV-ODM-1…7 (`Requirements/ODM_Interchange_Requirements.md` §9) carry the full reasoning.

- **Reuse, never re-implement** (§6, O-6). The exporter consumes the shared export row stream, and the importer goes through `validate` and the store's write path. ODM therefore cannot disagree with the tabular export about what a level removes, nor accept a value the API would refuse (§6.3); the cost is that ODM inherits every constraint of those paths.
- **Two dialects, one mapping** (§2, DEV-ODM-7). Everything CLARA models is common to ODM 1.3.2 and 2.0; only each schema's spelling differs, and those differences are forced. One shared shape would be invalid in one dialect or the other.
- **An extension namespace for what ODM cannot say** (§5, O-4, DEV-ODM-3). Branching logic, sensitivity flags and transfer instructions travel in `clara:` elements that a standards reader ignores; a file without them imports with CLARA's fail-safe defaults (§5). Forcing them into standard constructs would misrepresent them.
- **Import creates a new project** (DEV-ODM-4). ODM names no CLARA project, and diffing a document against a live study would pull stored-value re-validation into a new format. Updating an existing project through staging remains possible later.
- **Partial success per record** (§6.2). A failed design rolls the whole import back, but once the design is built a bad value fails only its own record — the same unit of consistency as the data API's import (`API_Endpoints_Design.md` §3.7.2).
- **Conformance is checked offline** (§9, O-7). The pure-Go constraint rules out XSD validation at runtime (ASM-ODM-5), so vendored CDISC schemas and a round-trip test gate fidelity in the repository instead.
- **Administrators only** (DEV-ODM-2, DEV-ODM-6). Whole-study interchange is an installation-level operation; the pipeline stays wired so that a wider gate later cannot become an untransformed path.

## 12. Edge Cases and Failure Modes

| Situation | Behavior | Specified in |
|---|---|---|
| Root is not `ODM`, or the namespace is neither supported dialect | Fatal `not_odm` | §7, REQ-ODM-011 |
| A `DOCTYPE` or entity declaration | Fatal `dtd_forbidden`, refused before parsing | §9, REQ-ODM-013 |
| Nesting deeper than 64 or a body over 32 MiB | Fatal `too_deep` / `too_large` (400) | §9, REQ-ODM-014 |
| Duplicate OIDs, dangling references, empty item groups, no `MetaDataVersion` | Fatal; the whole import rolls back with the problem list | §6.2, §7, REQ-ODM-054 |
| More than one `MetaDataVersion` | Warning `mdv_ignored`; only the first is built | §7 |
| A name that collides or is illegal in CLARA | Rewritten, with warning `name_renamed` giving old → new | §7 |
| An ODM construct CLARA does not model | Dropped with a warning, never silently (the loss list) | §8, REQ-ODM-053 |
| A value fails validation, or names an unknown item or event | That record fails (`value_invalid`, `unknown_item`, `unknown_event`); the rest continue | §6.2, §7, REQ-ODM-041 |
| A file without the CLARA extension | Imports with CLARA's defaults: not personal, not a direct identifier, not export-approved | §5, REQ-ODM-052 |
| The client disconnects mid-export | The document stays truncated — no synthesized close — so a partial file cannot pass as complete; the export is still audited | §4.2, §6.1, REQ-ODM-025 |
| A store failure after the first byte | The stream is the answer: it ends incomplete rather than switching to an error body | §6.1 |
| A 403 before any byte is sent | The administration API's JSON error shape, not an XML document | §6.1 |
| A level withholds a field | No `ItemDef`, `ItemRef` or `CodeList` for it: the file describes only what it delivers | §3.9 |
| Imported labels and notes contain markup | Passed through the content policy and rendered escaped | §9, REQ-ODM-062 |
