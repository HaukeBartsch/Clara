# Audit Logging — Design

**Project:** CLARA — Clinical Logbook for Automated Research Assistance (REDCap API Replacement)
**Implements:** `Requirements/Audit_Logging_Requirements.md`
**Created:** 2026-09-21

## 1. Purpose

The normative event catalog (event codes, `details` payload schemas), the record-view entry rules, the write mechanics, and the partitioning/rollover mechanics for the two audit tables defined in `Database_Schema_Design.md` §7. The requirements document fixes the taxonomy and minimum entry content (REQ-AUD-016, ASM-AUD-3); this document fixes the codes and schemas.

> **Key constraints** — a summary for quick orientation; the cited IDs and sections are normative.
>
> - **Write in the operation's own transaction**; a failed audit write rolls the operation back (REQ-AUD-003).
> - **Read through the stable names only.** On SQLite, writes go to the current-year table because a compound view cannot take inserts (REQ-AUD-006, §6).
> - **A new index on `audit_events` must also be created by the yearly rollover** (`audit.createEventsObjects`); otherwise every new year table silently lacks it (§6.5).

## 2. Conventions

- **Event codes** (`event_type`) are stable, lowercase, `snake_case` strings; the audit UI and any downstream consumer may branch on them. Adding a code is non-breaking; changing or removing one is a breaking change.
- **Fixed columns** (per `Database_Schema_Design.md` §7) carry the fields common to every entry: `source` (`api` / `ui` / `system`), `user_id`, `email`, `token` (data-API calls and survey-link calls only — REQ-AUD-018), `project_id`, `arm_num`, `role`, `details` (JSON, §3), `created_at` (UTC, REQ-AUD-005), and `target_record` (§6.4, record-scoped events).
- **Accounts in `details`** (REQ-AUTH-106, DEV-AUTH-24): every payload below that names an account by `email`, `member_email` or `target_email` also carries `username`, `member_username` or `target_username`, and the address key is `null` for an account without an address. In `login_failure`, `email` keeps the typed identifier when it resolved to no account; when it resolved, `username` names the account. A `user_updated` change of `username` or `email` is recorded as `{"old":…,"new":…}` like `is_admin`. The fixed `email` column is the acting account's address at the time, `NULL` without one; the account's username is not a stored column — reads and exports join it from `users` by `user_id` (`API_Endpoints_Design.md` §4.23).
- **`source`** (REQ-AUD-017): `api` = direct data-API call (external callers such as Fiona, or a survey link); `ui` = administration-API call initiated by the PHP layer; `system` = system-driven write (calculated-field recomputation), with the triggering user still recorded in `user_id`.
- **Values in payloads** are the stored values (validated, canonical forms per `Data_Validation_Design.md`), never raw request bytes. The trail is a business record and MAY contain tokens and values as defined here (REQ-AUD-007); application logs MUST NOT (REQ-API-005, REQ-TECH-016).
- Rejected calls (400/401/403) and validation-failed imports produce **no** data-change, structure, export, or record-view entries (REQ-AUD-004); security-relevant rejections are logged as `admin_rejected` / `login_failure` (§3.1).

## 3. Event Catalog (normative)

### 3.1 Authentication and administration boundary (REQ-AUD-008)

| Code | When | `details` payload |
|---|---|---|
| `login_success` | every successful login | `{"source":"oauth2 or ldap or local","provider":"<issuer> or <LDAP server n>","source_name":"<name selected on the login page>","display_name":"…","mfa":"totp or email or recovery"}` — `mfa` only when the account had a second factor (GD-21, REQ-AUD-028); `source_name` when one was selected (REQ-AUTH-067) |
| `login_failure` | every failed login attempt | `{"source":"oauth2 or ldap or local","source_name":"<selected name>","email":"…","reason":"provider_unavailable or state_mismatch or bad_credentials or account_not_found or account_ambiguous or username_invalid or username_taken or account_disabled or account_expired or rate_limited or bad_mfa_code"}` — code values themselves are never in the payload (REQ-AUTH-036 extended, GD-21). For a named-source credential race there is exactly **one** entry per submission: `source`/`provider` describe nothing winning, `reason` is `bad_credentials` (or `provider_unavailable` when no source was reachable), and `attempts` lists the per-source outcomes (`{"local":"bad_password","ldap-2":"unreachable"}`) — losing attempts produce no separate events (`Authentication_Authorization_Design.md` §2.9, REQ-AUD-008) |
| `logout` | explicit logout (REQ-AUTH-015) | `{}` |
| `admin_rejected` | rejected administration-API call (missing/invalid service token, unknown or disabled user — REQ-AUTH-011…013; a session epoch that no longer matches — REQ-API-147) | `{"path":"POST /api/v1/…","reason":"service_token_invalid or user_unknown or user_disabled or session_revoked"}` |
| `account_auto_disabled` | inactivity auto-disable of the account active rule (GD-19, REQ-AUTH-053, REQ-AUD-024) — `enabled` set to `0` and the inactivity clock reset, same transaction as this entry; `source=system` | `{"email":"…","last_login_at":"…","inactivity_limit_days":180}` |
| `session_replay_detected` | a session id the web layer had rotated away was presented again after its grace window; the account's session epoch is raised in the same transaction, ending all its sessions (REQ-AUTH-073/074, REQ-AUD-030) — acting user = the account the id belonged to | `{"ip":"<presenting address>"}` — never a session id |
| `tfa_enrolled` | a user activates a two-factor method (`method`, self) — GD-21, REQ-AUD-028 | `{"method":"totp or email"}` |
| `tfa_disabled` | a user turns their own second factor off (verified by a current code, REQ-API-115) — GD-21 | `{"method":"<method that was active>"}` |
| `tfa_reset` | an administrator resets another account's two-factor authentication (`is_admin`, REQ-AUTH-059) — GD-21 | `{"target_email":"…"}` |
| `user_invited` | an administrator sends a set-password invitation email to a local account (`is_admin`, REQ-API-117) — GD-22, REQ-AUD-029 | `{"target_email":"…"}` — never the token |
| `invite_accepted` | the invited password was set through the token link (Sequence H; acting user = the invited account) — GD-22 | `{"email":"…"}` |
| `password_changed` | a user changed their own local password (self-service, REQ-AUTH-061) — GD-23 | `{}` |
| `password_reset_requested` | a forgot-password request (Sequence H; anonymous caller — recorded with the submitted address and source IP, REQ-AUTH-062) | `{"email":"…","ip":"…"}` — never a token |
| `password_reset_completed` | a reset token was redeemed and the new password stored (acting user = the account) — GD-23 | `{"email":"…"}` |
| `sso_login` | a registered client redeemed a sign-in code (Sequence K, REQ-API-183, REQ-AUD-037); acting user = the account the grant names | `{"client_id":"fiona"}` |
| `sso_logout` | a CLARA sign-out ended client grants issued under that session (REQ-API-185); acting user = the account signing out | `{"clients":["fiona"]}` |
| `sso_rejected` | a code redemption was refused (REQ-API-183), or a check presented wrong client credentials (REQ-API-184); acting user = the code's account, none when no code was found | `{"client_id":"fiona","reason":"invalid_client or unknown_code or wrong_client or code_reused or ended or code_expired or redirect_uri_mismatch or pkce_mismatch or account_not_found or account_disabled or account_expired or session_revoked"}` |
| `provider_logout` | a verified provider logout token was applied (Sequence L2, REQ-API-190, REQ-AUD-039): the account's session epoch raised and its client grants ended, in the same transaction; acting user = the account its (`iss`, `sub`) link names, none when unmatched; `source=system` | `{"provider":1,"issuer":"https://idp.example.org","provider_subject":"…","matched":true,"clients":["fiona"]}` |
| `provider_logout_rejected` | a provider logout token was refused (REQ-API-190, REQ-AUD-039); no acting user; `source=system` | `{"provider":1,"issuer":"https://idp.example.org","reason":"malformed or algorithm or unknown_key or signature or claims or events or nonce_present or subject_missing or jti_missing or replayed"}` — `issuer` only when the token's payload could be read; never the token or another claim |

No IdP tokens, LDAP passwords, or service-token values ever appear in payloads (REQ-AUD-007, REQ-API-005).

### 3.2 Data change events (REQ-AUD-009)

| Code | When | `details` payload |
|---|---|---|
| `record_created` | import creating a new record (REQ-API-035) | data-change shape below, `"action":"create"` |
| `record_updated` | import changing an existing record | shape below, `"action":"update"` |
| `record_deleted` | `content=record&action=delete` (REQ-API-036) | shape below, `"action":"delete"` |
| `calculated_recomputed` | every system-driven recomputation (REQ-AUD-023, REQ-VAL-038) | `{"record_id":"…","field":"total","old":"9","new":"11","trigger_field":"a","trigger_event":"e1_arm_1"}` |
| `instrument_completed` | the user marks a (record, event, instrument) finished — `PUT …/completion` with `state=finished` (REQ-AUD-026, REQ-API-110), or a data-API import row with `<instrument>_complete` = `2` (source `api`, REQ-API-134) | `{"record_id":"8DISC042","event":"e1_arm_1","instrument":"intake"}` |
| `instrument_unverified` | the user marks a (record, event, instrument) unverified — `PUT …/completion` with `state=unverified`, also from finished (REQ-AUD-026, REQ-API-110), or an import row with `<instrument>_complete` = `1` (source `api`) | `{"record_id":"8DISC042","event":"e1_arm_1","instrument":"intake"}` |
| `instrument_uncompleted` | the user clears either assignment (`state=unfinished`), or an import row with `<instrument>_complete` = `0` (source `api`) (REQ-AUD-026) | `{"record_id":"8DISC042","event":"e1_arm_1","instrument":"intake"}` |
| `transfer_executed` | every executed cross-project transfer (`POST …/transfers`, REQ-API-165), written on the **source** project — even one that changed nothing downstream; never with values (REQ-AUD-034, REQ-AUD-007) | `{"field":"send_to_followup","instrument":"intake","event":"baseline_arm_1","target_project":"followup","target_record":"MOBA042","created":true,"copied":["age","sex"],"skipped_empty":["notes"]}` — `instrument`/`event` name where the button was pressed (`event` empty on an event-less project; both absent from entries written before 2026-12-07); a `create_project` run has an empty `target_record` and no `copied`/`skipped_empty` content; the field's history serves these entries (REQ-API-193) |

Data-change shape (create / update / delete):

```json
{
  "action": "create | update | delete",
  "record_id": "8DISC042",
  "instrument": "intake",
  "event": "e1_arm_1",
  "fields": [
    { "field": "age", "old": null, "new": "42" },
    { "field": "mrn", "old": "00000000001", "new": null }
  ]
}
```

Rules: `old` is `null` for `create`; for `delete`, `new` is `null` and the `old` values are the deleted values (REQ-AUD-009). One entry per (record, instrument, event) group of the operation — per (record, instrument, event, instance) for a repeating instrument (REQ-DB-048): a further instance's entry carries `"instance": n` beside `event`, as do its `calculated_recomputed` and `instrument_completed`/`instrument_unverified`/`instrument_uncompleted` entries; a first instance leaves the key out, so every entry written before repeating instruments existed reads as instance 1 (REQ-API-156). The acting user, token, and arm are in the fixed columns; `target_record` is set (§6.4). A `record_created`/`record_updated` entry written into the **target** project of a cross-project transfer adds an optional `"transfer": {"source_project":"…","source_record":"…"}` reference naming its origin (REQ-AUD-034), and its recalculations ride as standard `calculated_recomputed`; every entry of one operation — both projects' — commits or rolls back in the operation's transaction (REQ-AUD-003).

### 3.3 Project structure events (REQ-AUD-010)

| Code | When | `details` payload |
|---|---|---|
| `project_created` | `POST /api/v1/projects` (REQ-API-050), and a `create_project` transfer instruction that raises one (REQ-API-168) | `{"project_name":"…"}`, plus `"template_project":"…"` when the instruction cloned a template — an empty-project creation names none. The acting user is the fixed `user_id`/`email` column, which is where a project's creator is recorded: `projects` has no creator column of its own (REQ-VAL-047) |
| `project_updated` | `PUT /api/v1/projects/{id}` (REQ-API-052) | `{"changes":{"pi_name":{"old":"…","new":"…"},"…":"…"}}` |
| `arm_created` | REQ-API-059 | `{"arm_num":2,"name":"…"}` |
| `arm_updated` | REQ-API-128 | `{"arm_num":1,"last_arm_reset":true,"changes":{"name":{"old":"…","new":"arm_1"}}}` (deleting the last remaining arm renames it) |
| `arm_deleted` | REQ-API-060 | `{"arm_num":2,"name":"…"}` |
| `arm_reordered` | `PUT …/arms/order` (REQ-API-129) | `{"order":["arm_2","arm_1"]}` |
| `event_created` | REQ-API-062 | `{"event_name":"…","unique_event_name":"…","arm_num":1}` |
| `event_updated` | REQ-API-063 | `{"event_id":7,"changes":{"label":{"old":"…","new":"…"},"period_days":{"old":0,"new":14}}}`; with `"last_event_reset":true` when deleting the last remaining event reset it to `baseline` (REQ-API-133) |
| `event_deleted` | REQ-API-133 | `{"event_id":9,"unique_event_name":"follow_up_arm_1"}` |
| `event_reordered` | `PUT …/events/order` (REQ-API-103) | `{"arm_num":1,"order":[9,4,7]}` |
| `instrument_created` | REQ-API-065, REQ-API-152 | `{"name":"intake","position":1}`; an import adds `"imported_from":{"file":"Series_2026-10-12_1141.zip","origin":"fiona.ihelse.net"}` and, after the `_2` rule, `"renamed_from":"series"` |
| `instrument_updated` | REQ-API-101, REQ-API-130 | `{"name":"…","changes":{"is_survey":{"old":0,"new":1}}}`; a rename adds `"name":{"old":"…","new":"…"}` to `changes` (REQ-API-130); with `"last_instrument_reset":true,"fields_removed":N,"values_removed":M` when deleting the last instrument deleted only its fields and renamed it to `instrument` (REQ-API-127) |
| `instrument_deleted` | REQ-API-127 | `{"instrument_id":5,"name":"…","fields_removed":3,"values_removed":42}` |
| `instrument_reordered` | REQ-API-066 | `{"order":["intake","follow_up"]}` |
| `field_created` | REQ-API-068, REQ-API-132, REQ-API-152 | `{"instrument":"intake","field":"age","type":"text"}`; an import adds `"imported_from"` as above and, after the `_2` rule, `"renamed_from":"record_id"` |
| `field_updated` | REQ-API-069 | `{"instrument":"…","field":"…","changes":{"validation_max":{"old":null,"new":"120"}}}` |
| `field_deleted` | REQ-API-070 | `{"instrument":"…","field":"…","values_removed":1234}` (DEV-API-5) |
| `field_reordered` | REQ-API-071 | `{"instrument":"…","order":["a","b","c"]}` |
| `field_moved` | REQ-API-157 | `{"field":"age","from_instrument":"intake","to_instrument":"visits","position":1,"before":"visit_note"}` — `before` is `null` for a move to the end; within one instrument `from_instrument` and `to_instrument` are the same. A move to the place the field already holds writes no entry |
| `mapping_updated` | REQ-API-073 | `{"arm_num":1,"pairs":{"intake":{"e1_arm_1":1,"e2_arm_1":0}}}` |
| `project_end_started` | an installation administrator asked for the `delete` end provision — `POST /api/v1/projects/{id}/end-provision` (REQ-EXP-056, REQ-AUD-041, `API_Endpoints_Design.md` §4.20; rules `Data_Export_Anonymization_Design.md` §7.3). Written in the request's transaction, which records the removal as pending; `records` is the record count at that moment | `{"provision":"delete","records":42}` |
| `project_ended` | the one-shot end-of-project provision action — `POST /api/v1/projects/{id}/end-provision` (BR-009, `API_Endpoints_Design.md` §4.20; rules `Data_Export_Anonymization_Design.md` §7.2). `anonymize`: in the action's transaction. `delete`: in the transaction that completes the background removal, with the requesting administrator as actor and the counts of every batch (REQ-EXP-056) | `{"provision":"delete or anonymize","records_affected":42,"values_affected":1287}` |
| `project_deletion_started` | an installation administrator asked to delete the whole project — `DELETE /api/v1/projects/{id}` (REQ-EXP-044/055, REQ-AUD-040, `API_Endpoints_Design.md` §4.20; rules `Data_Export_Anonymization_Design.md` §7.5). Written in the request's transaction, which takes the project out of use; `records` is its record count at that moment | `{"project_name":"8DISC","mode":"production","records":42}` |
| `project_deleted` | the background removal of a deleted project completed (REQ-EXP-044/055, REQ-AUD-038, `API_Endpoints_Design.md` §4.20; rules `Data_Export_Anonymization_Design.md` §7.5). Written in the transaction that removes the `projects` row, under the deleted project's id, with the requesting administrator as the actor and source `ui`; the counts sum every batch. The project's earlier entries stay | `{"project_name":"8DISC","mode":"production","records_deleted":42,"values_deleted":1287}` |

Field renames are `field_updated` with `"changes":{"name":{"old":"…","new":"…"}}` (REQ-VAL-014, DEV-VAL-4); the stored values are renamed in the same transaction (`Data_Validation_Design.md` §9).

### 3.4 Administration events (REQ-AUD-012)

| Code | When | `details` payload |
|---|---|---|
| `user_created` | REQ-API-047; a first LDAP or OAuth2 sign-in (REQ-AUTH-091) | `{"username":"…","email":"… or null","display_name":"…","re_enabled":false}` — `re_enabled:true` when a disabled account is re-enabled. The account a first sign-in creates adds `"valid_until":null,"automatic":true,"source":"ldap","provider":"ldap-N"` — on the OAuth2 path `"source":"oauth2"` and the provider's issuer as `provider` — with the new account as acting user |
| `user_updated` | REQ-API-048/136; a provider's administrator claim at sign-in (REQ-AUTH-111) | `{"username":"…","email":"…","enabled":0,"is_admin":{"old":1,"new":0}}` — a rename adds `"username":{"old":…,"new":…}`, an address change `"email":{"old":…,"new":…}` — one key per changed attribute; a grant/revoke of `is_admin` rides this event, no separate type (a rejected last-admin change writes nothing). A change made by a provider's administrator claim at sign-in (REQ-AUTH-111) adds `"automatic":true,"source":"oauth2","provider":"<issuer>"`, with the signing-in account as actor and no claim value |
| `membership_changed` | REQ-API-054 | `{"member_email":"…","action":"add or role_change or remove","role":"data-entry or null"}`, plus `"region_placeholder":"OUS"` on an add that set the member's placeholder region (REQ-API-179, REQ-AUD-036) |
| `token_issued` | first issuance via REQ-API-054 (REQ-AUTH-030) | `{"member_email":"…"}` — the token value is never in `details` (REQ-API-005) |
| `token_rotated` | REQ-API-055, REQ-AUTH-090 | `{"member_email":"…"}`, plus `"adopted": true` when an administrator set an existing REDCap token value rather than having CLARA issue one (DEV-AUTH-20) — never the value |
| `token_revoked` | member removal or explicit revocation (REQ-AUTH-030) | `{"member_email":"…","reason":"member_removed or explicit"}` |
| `token_viewed` | the administrator unmasks a just-issued token on the Members page — REQ-API-160 — or a member unmasks their own token on the account page — REQ-API-162 (REQ-AUD-033) | `{"member_email":"…"}` — one entry per Show, separate from the add's/rotation's entries, written before the value is displayed; never the value (REQ-API-005). A member's own view is the entry whose acting user's address equals `member_email` |
| `role_created` | REQ-API-057 | `{"name":"data-manager","project_admin":1,"arms":{"1":{"data":"view_edit","export":"export_full"},"2":{"data":"view_edit","export":"export_none"}},"grants":[{"event":"v1_arm_1","instrument":"intake","data":"view_edit","export":"export_de_identified","delete_values":true,"edit_surveys":false}]}` — the permission set as supplied: arm defaults plus the named pair grants (REQ-AUTH-069/070). A role copied from a template by a `create_project` transfer (REQ-API-168) is recorded the same way against the new project, under the acting user, with `"template_project":"…"` added |
| `role_updated` | REQ-API-143 | `{"role_id":7,"name":"data-manager","before":{"arms":{…},"grants":[…]},"after":{…}}` — one entry per applied edit, the whole permission set on each side so a reviewer never reconstructs it from deltas; names, levels and rights only, never record values (REQ-AUD-012) |
| `i18n_updated` | REQ-API-100 | `{"language":"nb","key":"ui.dashboard.title","action":"set or removed"}` |
| `settings_updated` | `PUT /api/v1/settings` changes at least one key (REQ-API-112, REQ-AUD-027) | `{"changes":{"rate_limit_rpm":{"old":"600","new":"300"},"rate_limit_enabled":{"old":"false","new":"true"}}}` — same old/new shape as `project_updated`; a PUT that changes nothing writes no entry (REQ-AUD-004) |
| `region_mapping_changed` | an administrator enters, maps, marks or removes a provider role value — `POST`/`PUT`/`DELETE /api/v1/provider-roles…` (REQ-API-178, REQ-AUD-036) | `{"issuer":"…","role_value":"…","action":"add or update or remove","region":{"old":"OUS or null","new":"Ahus or null"}}` — `null` on a reviewed row means "names no region"; a PUT that changes nothing writes no entry. Sign-ins that record or derive regions write no event, and role values never enter `login_success` details (REQ-AUTH-084) |
| `preferred_region_changed` | a user changes their own region — `PUT /api/v1/users/me/region` (REQ-API-175, REQ-AUD-036) | `{"old":"OUS or null","new":"Ahus or null"}` — the user's own choice on each side, `null` = Automatic; an unchanged value writes no entry |

### 3.5 Export events (REQ-AUD-011, BR-008)

| Code | When | `details` payload |
|---|---|---|
| `export` | every data export on both surfaces — data API (`content=record` without `data`, REQ-API-012) and administration API (`GET /api/v1/projects/{id}/export`) | `{"surface":"data_api or ui","sensitivity":"export_full or export_no_identifiers or export_de_identified","pairs_dropped":0,"filters":{"records":["…"],"fields":["…"],"forms":["…"],"events":["…"],"filter_logic":"[age]=\"42\""}}` — a data-API export with a change window (REQ-API-181) adds `"date_range_begin"`/`"date_range_end"` to `filters`, as sent, only when supplied |
| `audit_export` | every audit-trail export — `GET /api/v1/audit/export` (REQ-AUD-031, REQ-API-158) | `{"type":"events or views","rows":N,"truncated":false,"filters":{"project":7,"user":null,"event_type":"login_failure","from":"2026-01-01 00:00:00","to":null}}` — the filters as applied, unset ones `null`; `rows` counts the entries delivered, and `truncated` is `true` only when the stream broke off before the last row |
| `odm_export` | every ODM XML project export — `GET /api/v1/projects/{id}/export/odm` (REQ-API-169, REQ-ODM-061) | `{"surface":"api","sensitivity":"export_full","odm_version":"1.3","content":"project_and_data","records":N,"items":N,"skipped_columns":0}` — the applied level exactly as `export` records it (`Data_Export_Anonymization_Design.md` §4.3); `items` counts the `ItemData` elements written and `skipped_columns` those the pipeline delivered with no item in the document's metadata; `content` is `project_only` for a study definition exported without its records, whose three counts are then 0 and whose row the exporter writes itself because no pipeline ran (`ODM_Interchange_Design.md` §6.1, REQ-ODM-066); never a value or label |
| `odm_import` | every ODM XML import — `POST /api/v1/projects/import/odm`, dry runs included (REQ-API-170, REQ-ODM-061) | `{"project_id":7,"dry_run":false,"arms":1,"events":3,"instruments":4,"fields":52,"records_added":N,"records_updated":N,"records_failed":N,"problems":N}` — counts and the caller's own options; no imported text, field name or value appears (REQ-AUD-014) |

Rules: omitted filters are empty arrays; `sensitivity` is the ladder name of the most protective level among the (instrument, event) pairs **actually delivered** per REQ-API-026/075 — never a higher level some individual pair would have permitted (`Data_Export_Anonymization_Design.md` §4.3); `pairs_dropped` counts the pairs in scope that contributed nothing for want of a level, so a reader can see a partly refused request; a record-view row (§4) is written **in addition** to this entry for data-API exports only — the table is keyed by the call's token, which a UI export does not have, so its `export` event alone is the trail (REQ-AUD-013). `audit_export` describes a read of the trail itself rather than of record data — filters and counts, no values.

### 3.6 Survey events (REQ-AUD-021)

| Code | When | `details` payload |
|---|---|---|
| `survey_submitted` | every survey-link submission, success **and** failure (REQ-AUD-021) | `{"status":"success or failure","reason":null or "…","record_id":"…","instrument":"…","fields":[{"field":"…","old":"…","new":"…"}]}` — the link token is in the fixed `token` column (REQ-AUTH-041), never in `details` |
| `survey_link_issued` | `GET …/survey-link` (REQ-API-082) | `{"record_id":"…","instrument":"…"}` |
| `survey_link_revoked` | `DELETE …/survey-link` (REQ-API-085) | `{"record_id":"…","instrument":"…"}` |

### 3.7 Data access group events (REQ-AUD-022)

| Code | When | `details` payload |
|---|---|---|
| `dag_created` | REQ-API-087 | `{"name":"…"}` |
| `dag_deleted` | REQ-API-088 (rejected 409 while records are assigned → no entry, REQ-AUD-004) | `{"name":"…","record_count":0}` |
| `dag_membership_changed` | REQ-API-089 | `{"member_email":"…","groups":[3,7],"active_group_id":3}` |
| `dag_active_switched` | REQ-API-090 (self-service, REQ-AUTH-046) | `{"member_email":"…","group_id":7}` |
| `dag_record_assigned` | REQ-API-091 | `{"record_id":"…","group_id":3 or null}` — `null` = unassigned; `target_record` is set |

### 3.8 Project mode and staging events (REQ-AUD-025)

| Code | When | `details` payload |
|---|---|---|
| `project_mode_changed` | `PUT /api/v1/projects/{id}/mode` succeeds (GD-20, REQ-API-105; `API_Endpoints_Design.md` §4.21) | `{"old":"development","new":"production","keep_data":false,"records_deleted":42}` — `keep_data` and `records_deleted` only on development → production; omitted on the keep-all transitions |
| `staging_started` | `POST …/staging` opens a staging set (REQ-API-106) | `{}` |
| `staging_committed` | `POST …/staging/commit` succeeds (REQ-API-106) — one entry for the whole commit, in the same transaction as the applied changes | `{"applied":{"instruments":2,"fields":5},"breaking_acknowledged":[{"kind":"field_deleted","object":"intake.age"}]}` — `breaking_acknowledged` lists the classified breaking changes (`API_Endpoints_Design.md` §4.21) accepted via `acknowledge_breaking:true`; omitted (or `[]`) when none |
| `staging_discarded` | `POST …/staging/discard` discards an open set (REQ-API-106; the verb is POST — `API_Endpoints_Design.md` §4.21) | `{"opened_at":"…"}` |

Rejected transitions and rejected commits (409: disallowed transition, open staging set left behind, unacknowledged breaking change — REQ-API-105/106) write no entry (REQ-AUD-004). Staged structure edits themselves are **not** logged as `field_created`/`field_updated` and friends (§3.3 fires on the live design only); the commit's `staging_committed` entry is the audit record for the batch, and per-object detail lives in the snapshot it applied. A structure change applied **in analysis mode** under `acknowledge_breaking` logs its ordinary structure event (`field_deleted`, `mapping_updated`, … — §3.3) with `"breaking_acknowledged": true` added to `details`, so the warning the admin saw is recoverable from the trail (REQ-API-111, REQ-AUD-025).

### 3.9 Record read events (REQ-AUD-035)

| Code | When | `details` payload |
|---|---|---|
| `record_read` | every render of the record view that shows a stored record — `GET /projects/{id}/records/{record}` (`User_Interface_Design.md` §8), recorded through `POST …/records/{record}/read` (REQ-API-167) — one entry per page view, `source=ui`, `target_record` set | `{"event":"e1_arm_1","instrument":"intake","instance":2}` — `instance` only above 1, exactly as in §3.2. Every entry names the pair it displayed: a render that resolved no event/instrument discloses no values and so writes nothing at all (REQ-AUD-004) |

Rules. The PHP layer records the read **before** it renders: the entry is written, its success decides whether the form is sent, and a failed write leaves the browser with `User_Interface_Design.md` §3.4's error instead of the record — the same order `token_viewed` keeps for a token value (REQ-AUD-033). One page view is one entry: the prefill walk over `GET …/history?order=newest` (REQ-API-137) and the per-field history overlay the user may open afterwards write nothing, because that endpoint stays read-only with respect to the trail (REQ-API-079, REQ-AUD-002). So opening one form costs one row however deep its walk went, and volume follows page views rather than records.

Nothing is written for a render that discloses no stored values (REQ-AUD-004): the new-record form — PHP does not call the endpoint where the record does not exist yet — a read the actor is not entitled to (data access below `read_only`, or a record invisible under the data access group rule, REQ-AUTH-045), and a page that failed before any value arrived. The entry names no field, no value and no query string beyond the displayed triple (REQ-AUD-007, REQ-AUD-014); it is not a view row and gains no `token`, its actor being the acting account (`source=ui`, REQ-AUD-018).

Record data pulled through the data API keeps writing `audit_record_views` (§4) and gains no `record_read` entry (REQ-AUD-013): survey-link prefills and the assistant's pulls are data-API reads, so each is in the trail once, on the table its key fits. Reading a record is therefore covered on both surfaces — **Events** for a browser open, **Record views** for an API pull (`User_Interface_Design.md` §5.6) — which is the split DEV-AUD-6 chose over a nullable token key on the view log.

## 4. Record View Entries — `audit_record_views`

One row per invocation of the data API export (`content=record` without `data`, REQ-API-012) — regardless of initiator (external caller or the PHP layer, REQ-AUD-013, ASM-API-3). Rejected invocations (invalid token, `export_none`, no visibility) write no row (REQ-AUD-004). A record opened in the web interface is **not** such an invocation: it presents no token, so it writes no row here and appears as a `record_read` event instead (§3.9, REQ-AUD-035, DEV-AUD-6).

| Column | Content |
|---|------|
| `token` | the project token or link token presented (NOT NULL — the only actor a record pull has) |
| `user_id` / `email` | resolved from the token (`null` for survey-link pulls, where the respondent has no account) |
| `project_id` | the project of the pull |
| `record_ids` | JSON array of the record ids **returned** by the call (after data-access-group filtering, REQ-AUTH-045); no filters supplied → all records returned |
| `instruments` | JSON array of the instrument names present in the returned rows |
| `created_at` | UTC |

The row records **no values** — only who, when, which records, which instruments, which token (REQ-AUD-014). Reads that do not return record values (`project`, `metadata`, `event`, `formEventMapping`, `exportFieldNames`, `generateNextRecordName`, record status) write no row (REQ-AUD-015, ASM-AUD-2).

## 5. Write Mechanics

- **Same transaction** (REQ-AUD-003, DEV-AUD-1): the audit `INSERT` is issued before `COMMIT` of the operation it describes; a rollback of the operation rolls back the entry, and a failure to write the entry fails the operation. No data change commits without its audit entry. The one exception is the background batches of a project deletion (REQ-EXP-055) and of the `delete` end provision (REQ-EXP-056): the request's entry (`project_deletion_started`, `project_end_started`) has committed before the first batch, the data is out of use while they run, and the closing entry (`project_deleted`, `project_ended`) commits with the final transaction (`Data_Export_Anonymization_Design.md` §7.3, §7.5).
- **Attribution** (REQ-AUD-017/018): data-API entries carry the token in the fixed column, `source=api`; administration entries carry the acting user (from `X-Internal-User-Id`, authoritative per REQ-AUTH-013), `source=ui`; system-driven entries (calculated recomputation) carry the triggering user, `source=system`, and no token.
- **Timestamps** (REQ-AUD-005): server UTC at write time; MariaDB `DATETIME`, SQLite `TEXT` `YYYY-MM-DD HH:MM:SS` (`Database_Schema_Design.md` §2).
- **Append-only** (REQ-AUD-002): the API exposes no UPDATE/DELETE on either table; on MariaDB the application account holds `INSERT, SELECT` only (REQ-DB-024).
- **Values** in `details` are the stored (validated, canonical) values, not request bytes (REQ-AUD-007, §2).

## 6. Partitioning and Rollover (REQ-AUD-006, REQ-DB-022)

The application **reads** only the stable names `audit_events` / `audit_record_views`. Writes are dialect-dependent: MariaDB writes the stable name (a partitioned table accepts inserts and routes them itself); SQLite writes the current-year physical table, because a compound (`UNION ALL`) view is not insertable. See §6.2 and deviation DEV-AUD-3.

### 6.1 MariaDB — yearly partitions (normative DDL)

```sql
CREATE TABLE IF NOT EXISTS audit_events (
    id            INTEGER AUTO_INCREMENT,
    event_type    VARCHAR(64) NOT NULL,
    source        VARCHAR(8)  NOT NULL,
    user_id       INTEGER,
    email         VARCHAR(254),
    token         CHAR(36),
    project_id    INTEGER,
    arm_num       INTEGER,
    role          VARCHAR(255),
    target_record VARCHAR(255),
    details       TEXT,
    created_at    DATETIME NOT NULL,
    PRIMARY KEY (id, created_at)          -- must include the partition column (ER 1503)
)                                         -- and PARTITION BY follows the closing paren
PARTITION BY RANGE (YEAR(created_at)) (
    PARTITION p2026 VALUES LESS THAN (2027),
    PARTITION p2027 VALUES LESS THAN (2028)
);
```

Two constraints make this shape mandatory, and both are easy to get wrong:

- **The partitioning column MUST be part of every unique key** — MariaDB rejects a partitioned table whose primary key omits `created_at` with error 1503 (*"Table contains a partition function but has an incorrect primary key or unique index"*). So the key is composite, `(id, created_at)`; `AUTO_INCREMENT` is legal because `id` leads it. A single-column `id PRIMARY KEY` cannot be created on a range-partitioned-by-year table at all.
- **`PARTITION BY` is a table option**, written after the closing parenthesis of the column list, not inside it.

Consequence to keep in mind: because the key is composite, `id` alone is **not** guaranteed unique across partitions — an audit entry is addressed by `(id, created_at)`, and any endpoint returning or filtering an audit entry by `id` alone (§4.15, §7) must carry `created_at` with it.

Same shape for `audit_record_views` (columns per `Database_Schema_Design.md` §7). **No `MAXVALUE` partition** — a `MAXVALUE` guard would block later `ADD PARTITION`.

**Rollover check** (idempotent; runs at process startup and on the first audit write after a calendar-year change — an in-process year latch, no scheduler): inspect `information_schema.PARTITIONS`; if the current year's or the next year's partition is missing, `ALTER TABLE audit_events ADD PARTITION (PARTITION pYYYY VALUES LESS THAN (YYYY+1))` — likewise for `audit_record_views` — before the write proceeds.

**Where the check runs.** The latch is read once per request, ahead of the data-API and administration handlers (`httpapi.rolloverGuard`), and additionally by `Writer.Insert`, which has no transaction to disturb; startup covers the process before the first request lands. Reading it before the handler rather than inside `InsertTx` is a requirement of this dialect, not a convenience: `ADD PARTITION` is DDL and commits implicitly, so an issue from within an audited operation would end that operation's transaction midway and break §5's same-transaction guarantee. Because the check precedes every request, it necessarily precedes the first write of the new year. A failed check never fails the request — reads of earlier years need no new partition, and only a write of the unprovisioned year can fail, which reports itself naming the rollover — and it leaves the latch unset, so the next request retries. Concurrent processes may attempt the same `ADD PARTITION` at the same second; a loser that finds the partition present has won either way.


### 6.2 SQLite — per-year tables behind stable views (normative)

```sql
CREATE TABLE IF NOT EXISTS audit_events_2026 (
    id INTEGER PRIMARY KEY,
    event_type TEXT NOT NULL,
    source TEXT NOT NULL,
    user_id INTEGER,
    email TEXT,
    token TEXT,
    project_id INTEGER,
    arm_num INTEGER,
    role TEXT,
    target_record TEXT,
    details TEXT,
    created_at TEXT NOT NULL
);
CREATE VIEW IF NOT EXISTS audit_events AS SELECT * FROM audit_events_2026;
```

**Rollover check** (same trigger as §6.1): if `audit_events_<current year>` does not exist, create it with the same shape, then `DROP VIEW audit_events` and recreate it as `UNION ALL` over all `audit_events_*` tables in year order (same for `audit_record_views`). The audit tables carry no foreign keys — they are append-only business records — so view recreation has no integrity side effects.

The two halves are one check, not two: creating a year table without rebuilding the view would leave everything written into it invisible, since reads only ever name the stable table. On SQLite both statements are transactional DDL, so a write path that reaches this check runs it inside the caller's transaction — which is why §6.1's placement rule has no SQLite counterpart, and why an operation that rolls back leaves no half-built year behind.


**Write path (normative).** The writer resolves the target table name from the entry's own `created_at` year — `audit_events_2026`, `audit_events_2027`, … — and inserts into that physical table; it never issues `INSERT INTO audit_events`. Once a second year exists, `audit_events` is a compound view and SQLite rejects the insert — verified against SQLite: `Error: in prepare, cannot modify a because it is a view` (only views over a single table, without compounds, are updatable) — so writing the stable name would make every audit entry fail from the first day of the second year. The writer derives the year from the same UTC timestamp it stores, so an entry always lands in the partition its `created_at` reads back from, and §6.3's rollover stays invisible to callers.

Two alternatives were considered and do not work here:

- **An `INSTEAD OF INSERT` trigger on the view** — SQLite has no dynamic SQL, so a trigger body cannot compute a target table name from `NEW.created_at`; and only one `INSTEAD OF INSERT` trigger may serve a view, so there is no way to chain per-year routing. The trigger would have to be rewritten at every rollover and still could not route by year.
- **One physical table forever, partitioned logically by a column** — abandons REQ-AUD-006/REQ-DB-022's yearly rollover and the retention-by-dropping-years operation (§6.3).

Because `id` is now per-year (`INTEGER PRIMARY KEY` = rowid alias within each year table), SQLite shares MariaDB's consequence: `id` is unique **within** a year, and `(id, created_at)` addresses an entry across years. Reads from the view present years in ascending order; callers that page audit entries key on `(created_at, id)`, never on `id` alone (§7).

### 6.3 Rollover is maintenance, not migration

Year objects are created by the startup/first-write check with the shape of the current migration; `schema_version` (REQ-DB-003) tracks shape migrations only. Rollover requires no application change and no downtime (REQ-AUD-006). Retention is indefinite — no expiry logic anywhere (ASM-AUD-1); dropping old years is an operational action outside the application.

### 6.4 DDL supplement — `target_record` column and indexes

To serve the record-scoped read patterns (REQ-AUD-020, REQ-API-079/080) at the reference scale (REQ-DB-025), `audit_events` carries the `target_record` column (`VARCHAR(255)`, SQLite `TEXT`; declared in the table of `Database_Schema_Design.md` §7) and two indexes beyond the two listed there — a normative supplement to that section. Column and indexes are part of the base schema migration `0001_schema.sql` of both dialects:

```sql
CREATE INDEX IF NOT EXISTS idx_audit_events_type   ON audit_events (project_id, event_type, created_at);
CREATE INDEX IF NOT EXISTS idx_audit_events_record ON audit_events (project_id, target_record, created_at);
```

`target_record` is set for record-scoped events — `record_created`, `record_updated`, `record_deleted`, `calculated_recomputed`, `survey_submitted`, `dag_record_assigned`, `transfer_executed` — and `NULL` otherwise. The pre-existing `idx_audit_events_project (project_id, created_at)` and `idx_audit_events_user (user_id, created_at)` (`Database_Schema_Design.md` §7) cover the time-range, project, and user patterns; the two indexes above cover event type and record (REQ-AUD-020, DEV-AUD-2). `audit_record_views` keeps `idx_audit_views_project`.

### 6.5 DDL supplement — per-project recency index (migration `0017_project_recency_index.sql`)

The project overview orders its boxes by when the acting user last worked in each project (REQ-UI-071), and it asks **the trail** that question rather than keeping a "last visited" counter of its own — one more index, not a second account of what happened:

```sql
CREATE INDEX idx_audit_events_user_project ON audit_events (user_id, project_id, created_at);   -- SQLite: CREATE INDEX IF NOT EXISTS
```

`GET /api/v1/projects` reads it as `SELECT project_id, MAX(created_at) FROM audit_events WHERE user_id = ? AND project_id IS NOT NULL GROUP BY project_id` — one read for the whole list, whatever its length (`API_Endpoints_Design.md` §4.5). `idx_audit_events_user` cannot answer that cheaply: it is ordered by time *within* a user, so grouping it by project reads every row the account ever produced. Leading with `(user_id, project_id)` lets the read cost one descent per project instead — on MariaDB as a local index across the yearly partitions (§6.1), and on SQLite through the stable view, where each yearly table contributes its own descent (§6.2). The rollover therefore creates this index with the other four for every new year table (`audit.createEventsObjects`), or a fresh year would silently lose it.

The read adds no disclosure: an account's own audit history is already its own to read (§7), and `project_id IS NOT NULL` keeps project-less events (a login) out of every project's answer.

## 7. Read Access

Reads go through the three endpoints below — the two of REQ-AUD-019 plus the export path REQ-AUD-031 adds (full contracts in `API_Endpoints_Design.md`):

- `GET /api/v1/audit` — `is_admin` only; a non-admin gets the uniform 403 (REQ-API-078, finding F2). Both tables selected by `type=events|views`, reverse-chronological, `limit`/`cursor` pagination (`API_Endpoints_Design.md` §1), filters: `project`, `user`, `event_type`, `from`, `to` (UTC).
- `GET /api/v1/projects/{id}/records/{record}/history` — chronological, per record; filters `instrument`, `event`, `field`; `limit`/`cursor`. Served by `idx_audit_events_record` (§6.4); the `field` filter matches `details.fields[].field` within the record-scoped page (REQ-API-080). History is transparent across the yearly rollover because queries always use the stable name (REQ-AUD-006).
- `GET /api/v1/audit/export` — `is_admin` only, same gate as the listing (REQ-AUD-031); the same filters, no `limit`/`cursor`: every matching entry streams chronologically as CSV in a ZIP container (member `audit_events.csv` / `audit_record_views.csv`, written straight to the response — never buffered whole, REQ-TECH-011), and `estimate=1` answers `{rows, estimated_bytes}` for the > 1 GiB confirmation (REQ-AUD-032). Every export writes one `audit_export` entry (§3.5).

All three endpoints are read-only; no endpoint exists that writes, updates, or deletes audit data beyond its own trail entries (REQ-DB-024, REQ-API-077).

## 8. Resolved Deferred Items

| Deferred in | Resolution here |
|---|------|
| `details` JSON shapes per audit event type (`Database_Schema_Design.md` §12) | complete catalog with payload schemas, §3 |
| ASM-AUD-1 (retention) | no expiry; indefinite retention on yearly objects; dropping years is an operational action (§6.3) |
| ASM-AUD-2 (UI-mediated reads) | a record-view row is written when the PHP layer initiates the data API export (`content=record` without `data`, REQ-API-012); a record opened in the web interface presents no token, so it is a `record_read` event instead (§3.9, REQ-AUD-035, DEV-AUD-6); record status and structure reads return no record values and are in neither trail (§4) |
| ASM-AUD-3 (event codes and payload schemas) | §3 is the normative catalog |
| record-scoped read index (REQ-AUD-020, DEV-AUD-2) | `target_record` column + `idx_audit_events_record` (§6.4) |

## 9. Open Items

| Item | Owner |
|---|------|
| Should the Control Panel's **Events** log hide `record_read` unless it is selected? One entry per page view (§3.9) makes record reads the most numerous event type on a busy study, so the default listing of REQ-UI-016 would mostly show them | **OPEN** — web layer, once volume is observed at the reference scale (REQ-DB-025). Nothing is excluded: every event type appears unless the `event_type` filter says otherwise, which keeps the filter bar the whole truth of the page (`User_Interface_Design.md` §3.6) |

## 10. Rationale and Trade-offs

Why the trail is built this way, and what each choice costs. The decision records DEV-AUD-1…6 (`Requirements/Audit_Logging_Requirements.md` §8) carry the requirement-level reasoning.

- **The audit entry shares the operation's transaction** (§5, DEV-AUD-1). No change commits without its entry and no entry survives a rolled-back change. The cost: an audit write failure fails the operation it describes, so the trail's availability is the application's availability.
- **Two tables, two shapes** (§4, §3.9). `audit_record_views` records data-API pulls keyed by the token used; `audit_events` records everything else, keyed by the acting user. A browser read has no token, so it is an event (`record_read`, DEV-AUD-6) rather than a view row with a nullable key.
- **Year partitioning without application-visible names** (§6). Readers always use the stable names, so history is transparent across a rollover (§7). MariaDB routes inserts itself; SQLite cannot insert through a `UNION ALL` view, so its writer targets the current year's table (DEV-AUD-3). The composite key `(id, created_at)` is forced by MariaDB's partitioning rule (DEV-AUD-4): `id` alone is unique only within a year, and every reader pages on `(created_at, id)`.
- **Whole states rather than deltas** (§3.4). A role change records the complete permission set before and after, so a reviewer never reconstructs it from a chain of edits; the cost is larger detail payloads.
- **Values but never secrets** (§2). The trail is a business record and may hold stored values; it never holds a token value, a password, or a set-password link (§3.1, §3.4). Application logs hold neither (REQ-API-005).
- **Rejected calls write no business entry** (§2, REQ-AUD-004). Only security-relevant rejections are recorded (`login_failure`, `admin_rejected`); a failed import or a 403 export leaves the trail as it was, so entries describe what happened, not what was attempted.
- **Recency is asked of the trail** (§6.5). The project overview's "last worked in" order reads the trail through one more index instead of keeping a second, competing record of what the user did.

## 11. Edge Cases and Failure Modes

| Situation | Behavior | Specified in |
|---|---|---|
| The audit insert fails | The operation it describes rolls back; nothing is committed | §5, REQ-AUD-003 |
| The audited operation rolls back | Its audit entries roll back with it, including recomputation and both projects' entries of a transfer | §3.2, §5 |
| The first write of a new year (MariaDB) | The partition is added before the handler runs, because `ADD PARTITION` is DDL that commits implicitly and must not run inside an audited transaction | §6.1 |
| The first write of a new year (SQLite) | The year's table and the view are created inside the caller's transaction, so a rollback leaves no half-built year | §6.2 |
| A reader pages by `id` alone | Not supported: `id` repeats across years; pagination keys on `(created_at, id)` | §6.1, §6.2, §7 |
| A rejected call (400/401/403) or a validation-failed import | No data-change, structure, export or record-view entry; only the security events of §3.1 | §2, REQ-AUD-004 |
| A last-administrator change or a dependent-object deletion refused with 409 | Writes nothing | §3.4, §3.7, §3.8 |
| The `record_read` write fails | The record is not shown: the browser gets the error page, so a stored record is never displayed unrecorded | §3.9 |
| A named-source credential race fails on every source | Exactly one `login_failure` with the per-source outcomes in `attempts` | §3.1, DEV-AUD-5 |
| An audit export is cancelled mid-stream | The export event records the rows delivered; `truncated` says whether the stream ended early | §3.5, §7 |
| Record reads dominate a busy study's event log | Nothing is excluded by default; whether to hide `record_read` unless selected is an open item | §9 |
