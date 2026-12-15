<?php
// The route set of User_Interface_Design.md §2.1 — the complete set of
// browser-reachable routes — plus the two conventions that hang off it:
//
//   * mutations are POSTs to the page route with ?action=<name> (§2.1), and
//     every POST carries a CSRF token before its controller runs (§3.3);
//   * the JSON a page's client binds data regions from is served by that same
//     route, selected on Accept (REQ-UI-044). This file holds the only
//     implementation of that decision in the application: guard → permission
//     gate → Accept split → controller, so a data request is authorized exactly
//     like the page render it stands for and no controller or template grows an
//     `if wants_json()` branch of its own. A route with no declared region
//     answers 406 rather than HTML.
//
// Adding a page means adding one row here and one controller method: no routing
// code, and nothing to forget on the second shape.

declare(strict_types=1);

namespace Clara;

final class Router
{
    /**
     * Each route: HTTP method, path pattern with {param} placeholders,
     * controller class, handler method, guard (`public` | `login` | `admin`),
     * optional `?action=` value, and the data region the route can serve as JSON.
     *
     * Only the routes this pass implements are listed; §2.1's remainder arrives
     * with M2–M6 of Plan/Web_Implementation.md, one row each.
     *
     * A row marked `'session' => false` runs without the PHP session — no cookie, no CSRF
     * token (the public survey page, §8.8).
     *
     * A row marked `'json' => true` always answers JSON from its own handler, whatever the
     * request's Accept header says: an endpoint another application's server calls rather
     * than a page (the client endpoints of Sequence K, REQ-AUTH-093), or a mutation a page's
     * own module posts and reads the answer of (the overview's star, REQ-UI-087). It has no
     * data region.
     *
     * A row marked `'streams' => true` also serves its region as newline-delimited JSON,
     * written as it is produced, to a request preferring it — its controller's `stream()`
     * beside `data()` (REQ-UI-074, the Record Status Dashboard's rows).
     *
     * @var list<array{method: string, pattern: string, controller: class-string, handler: string, guard: string, action?: string, region?: string, streams?: bool, session?: bool, json?: bool}>
     */
    private const ROUTES = [
        ['method' => 'GET', 'pattern' => '/login', 'controller' => Controllers\LoginController::class,
            'handler' => 'index', 'guard' => 'public'],
        ['method' => 'POST', 'pattern' => '/login', 'controller' => Controllers\LoginController::class,
            'handler' => 'credentials', 'guard' => 'public', 'action' => 'credentials'],
        // The source-name picker and the OAuth2 hand-off live on the same route as the
        // credential form (§2.1): choosing a name re-renders the panel for it, and a
        // provider button leaves for the IdP (Sequence A, REQ-AUTH-066).
        ['method' => 'POST', 'pattern' => '/login', 'controller' => Controllers\LoginController::class,
            'handler' => 'chooseSource', 'guard' => 'public', 'action' => 'source'],
        ['method' => 'POST', 'pattern' => '/login', 'controller' => Controllers\LoginController::class,
            'handler' => 'authorize', 'guard' => 'public', 'action' => 'oauth'],
        // The provider's redirect back. Public by necessity — it is how a first-time
        // browser arrives with no session — and the only thing it can do is verify `state`
        // against the transaction this browser started (§2.1 step 3).
        ['method' => 'GET', 'pattern' => '/auth/callback', 'controller' => Controllers\LoginController::class,
            'handler' => 'callback', 'guard' => 'public'],
        // The same return as a provider's form_post (REQ-CFG-041): cross-site, so no session
        // cookie and no CSRF token arrive with it. It only parks the response and sends the
        // browser to the GET above with a single-use handle; it answers 405 while no provider
        // is configured for form_post.
        ['method' => 'POST', 'pattern' => '/auth/callback', 'controller' => Controllers\OauthCallbackController::class,
            'handler' => 'receive', 'guard' => 'public', 'session' => false],
        // The two-factor panel and the enrollment wizard live on the same route
        // (§2.1: "login incl. source-name picker and the two-factor step"), so
        // the pre-auth `tfa_pending` state reaches exactly these handlers and
        // nothing else — every other route's guard rejects it (§2.7).
        ['method' => 'POST', 'pattern' => '/login', 'controller' => Controllers\LoginController::class,
            'handler' => 'twoFactor', 'guard' => 'public', 'action' => 'mfa'],
        ['method' => 'POST', 'pattern' => '/login', 'controller' => Controllers\LoginController::class,
            'handler' => 'resendCode', 'guard' => 'public', 'action' => 'mfa_resend'],
        ['method' => 'POST', 'pattern' => '/login', 'controller' => Controllers\LoginController::class,
            'handler' => 'enrollTotp', 'guard' => 'public', 'action' => 'enroll_totp'],
        ['method' => 'POST', 'pattern' => '/login', 'controller' => Controllers\LoginController::class,
            'handler' => 'confirmTotp', 'guard' => 'public', 'action' => 'enroll_totp_confirm'],
        ['method' => 'POST', 'pattern' => '/login', 'controller' => Controllers\LoginController::class,
            'handler' => 'enrollEmail', 'guard' => 'public', 'action' => 'enroll_email'],
        ['method' => 'POST', 'pattern' => '/login', 'controller' => Controllers\LoginController::class,
            'handler' => 'confirmEmail', 'guard' => 'public', 'action' => 'enroll_email_confirm'],
        ['method' => 'POST', 'pattern' => '/login', 'controller' => Controllers\LoginController::class,
            'handler' => 'enrollmentDone', 'guard' => 'public', 'action' => 'enroll_done'],
        ['method' => 'POST', 'pattern' => '/login', 'controller' => Controllers\LoginController::class,
            'handler' => 'abort', 'guard' => 'public', 'action' => 'abort'],

        ['method' => 'GET', 'pattern' => '/', 'controller' => Controllers\DashboardController::class,
            'handler' => 'index', 'guard' => 'login', 'region' => 'projects'],
        // A project's star on the overview (REQ-UI-087): dashboard.js posts it and reads the
        // answer, so the row answers JSON from its handler whatever Accept says (see above).
        ['method' => 'POST', 'pattern' => '/', 'controller' => Controllers\DashboardController::class,
            'handler' => 'star', 'guard' => 'login', 'action' => 'star_project', 'json' => true],

        // The Training page (§2.7, REQ-UI-059): any signed-in user; its region is the plans
        // installed under web/assets/training/.
        ['method' => 'GET', 'pattern' => '/training', 'controller' => Controllers\TrainingController::class,
            'handler' => 'index', 'guard' => 'login', 'region' => 'plans'],

        // The project workspace (§6.1). The entry route resolves the first available
        // section and answers 303 (REQ-UI-017); its data region is the same summary the
        // Overview shows — records, instruments, fields, and the metadata block — so a
        // data request gets the object rather than the redirect (REQ-UI-044).
        ['method' => 'GET', 'pattern' => '/projects/{id}', 'controller' => Controllers\ProjectController::class,
            'handler' => 'index', 'guard' => 'login', 'region' => 'project'],
        // Overview's region is the entry's summary as one JSON body; streamed, it is the
        // project's completeness count (REQ-UI-094), whose read grows with the project.
        ['method' => 'GET', 'pattern' => '/projects/{id}/overview', 'controller' => Controllers\ProjectController::class,
            'handler' => 'overview', 'guard' => 'login', 'region' => 'project', 'streams' => true],

        // The mode card on Overview (§6.6, REQ-UI-033): is_admin only — a project's own
        // project_admin is refused by the API too (§4.21).
        ['method' => 'POST', 'pattern' => '/projects/{id}/overview', 'controller' => Controllers\ProjectController::class,
            'handler' => 'setMode', 'guard' => 'admin', 'action' => 'set_mode'],
        // The End of project card on Overview (§6.5, REQ-UI-084): the end provision and the
        // deletion of the whole project, both is_admin only, as at the API (§4.20).
        ['method' => 'POST', 'pattern' => '/projects/{id}/overview', 'controller' => Controllers\ProjectController::class,
            'handler' => 'endProvision', 'guard' => 'admin', 'action' => 'end_provision'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/overview', 'controller' => Controllers\ProjectController::class,
            'handler' => 'deleteProject', 'guard' => 'admin', 'action' => 'delete_project'],

        // M4 — Setup (§6.2) and the Instrument Designer (§7), both project_admin pages. The guard
        // here only needs a session, because project_admin is a per-project permission the API
        // discloses (REQ-API-126): each page read calls requireDesigner() so a member who may not
        // use it gets the §3.4 refusal instead of dead controls, and every structure *write* is
        // refused by the API — the authority for these routes, not a second opinion in PHP. A
        // project_admin check on the write path would need its own GET …/projects/{id} per
        // request (the POST handlers hold no detail), which the tested call sequences do not
        // budget for; adding it is a design change with a REQ id, not an implementation detail.
        // Each page's data region is the expression editor's reference list (§7.3), fetched only
        // when the picker opens.
        ['method' => 'GET', 'pattern' => '/projects/{id}/setup', 'controller' => Controllers\SetupController::class,
            'handler' => 'index', 'guard' => 'login', 'region' => 'references'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/setup', 'controller' => Controllers\SetupController::class,
            'handler' => 'addArm', 'guard' => 'login', 'action' => 'add_arm'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/setup', 'controller' => Controllers\SetupController::class,
            'handler' => 'renameArm', 'guard' => 'login', 'action' => 'rename_arm'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/setup', 'controller' => Controllers\SetupController::class,
            'handler' => 'moveArm', 'guard' => 'login', 'action' => 'move_arm'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/setup', 'controller' => Controllers\SetupController::class,
            'handler' => 'deleteArm', 'guard' => 'login', 'action' => 'delete_arm'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/setup', 'controller' => Controllers\SetupController::class,
            'handler' => 'addEvent', 'guard' => 'login', 'action' => 'add_event'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/setup', 'controller' => Controllers\SetupController::class,
            'handler' => 'updateEvent', 'guard' => 'login', 'action' => 'update_event'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/setup', 'controller' => Controllers\SetupController::class,
            'handler' => 'deleteEvent', 'guard' => 'login', 'action' => 'delete_event'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/setup', 'controller' => Controllers\SetupController::class,
            'handler' => 'moveEvent', 'guard' => 'login', 'action' => 'move_event'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/setup', 'controller' => Controllers\SetupController::class,
            'handler' => 'saveMapping', 'guard' => 'login', 'action' => 'save_mapping'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/setup', 'controller' => Controllers\SetupController::class,
            'handler' => 'saveNaming', 'guard' => 'login', 'action' => 'save_naming'],
        // Staging (§6.7) is offered on every structure page and returns to the page it came from.
        ['method' => 'POST', 'pattern' => '/projects/{id}/setup', 'controller' => Controllers\SetupController::class,
            'handler' => 'startStaging', 'guard' => 'login', 'action' => 'staging_start'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/setup', 'controller' => Controllers\SetupController::class,
            'handler' => 'commitStaging', 'guard' => 'login', 'action' => 'staging_commit'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/setup', 'controller' => Controllers\SetupController::class,
            'handler' => 'discardStaging', 'guard' => 'login', 'action' => 'staging_discard'],
        ['method' => 'GET', 'pattern' => '/projects/{id}/design', 'controller' => Controllers\DesignController::class,
            'handler' => 'index', 'guard' => 'login', 'region' => 'references'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/design', 'controller' => Controllers\DesignController::class,
            'handler' => 'startStaging', 'guard' => 'login', 'action' => 'staging_start'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/design', 'controller' => Controllers\DesignController::class,
            'handler' => 'commitStaging', 'guard' => 'login', 'action' => 'staging_commit'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/design', 'controller' => Controllers\DesignController::class,
            'handler' => 'discardStaging', 'guard' => 'login', 'action' => 'staging_discard'],
        // The repeating-instrument toggles of the instrument list (§7.1, REQ-UI-054).
        ['method' => 'POST', 'pattern' => '/projects/{id}/design', 'controller' => Controllers\DesignController::class,
            'handler' => 'saveRepeating', 'guard' => 'login', 'action' => 'save_repeating'],
        // The instrument list itself (§7.1, REQ-UI-067): add, edit (name, survey flag,
        // instrument branching), reorder and remove — the controls Setup block C gave up.
        ['method' => 'POST', 'pattern' => '/projects/{id}/design', 'controller' => Controllers\DesignController::class,
            'handler' => 'addInstrument', 'guard' => 'login', 'action' => 'add_instrument'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/design', 'controller' => Controllers\DesignController::class,
            'handler' => 'updateInstrument', 'guard' => 'login', 'action' => 'update_instrument'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/design', 'controller' => Controllers\DesignController::class,
            'handler' => 'moveInstrument', 'guard' => 'login', 'action' => 'move_instrument'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/design', 'controller' => Controllers\DesignController::class,
            'handler' => 'deleteInstrument', 'guard' => 'login', 'action' => 'delete_instrument'],
        // The instrument import (§7.6, REQ-UI-053): preview, reorder, import, cancel.
        ['method' => 'POST', 'pattern' => '/projects/{id}/design', 'controller' => Controllers\DesignController::class,
            'handler' => 'importPreview', 'guard' => 'login', 'action' => 'import_preview'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/design', 'controller' => Controllers\DesignController::class,
            'handler' => 'importReorder', 'guard' => 'login', 'action' => 'import_reorder'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/design', 'controller' => Controllers\DesignController::class,
            'handler' => 'importInstruments', 'guard' => 'login', 'action' => 'import_instruments'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/design', 'controller' => Controllers\DesignController::class,
            'handler' => 'importCancel', 'guard' => 'login', 'action' => 'import_cancel'],
        ['method' => 'GET', 'pattern' => '/projects/{id}/design/instruments/{iid}', 'controller' => Controllers\DesignController::class,
            'handler' => 'instrument', 'guard' => 'login', 'region' => 'references'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/design/instruments/{iid}', 'controller' => Controllers\DesignController::class,
            'handler' => 'saveField', 'guard' => 'login', 'action' => 'save_field'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/design/instruments/{iid}', 'controller' => Controllers\DesignController::class,
            'handler' => 'moveField', 'guard' => 'login', 'action' => 'move_field'],
        // The Move dialog of the field list (§7.2, REQ-UI-056): to another instrument or place.
        ['method' => 'POST', 'pattern' => '/projects/{id}/design/instruments/{iid}', 'controller' => Controllers\DesignController::class,
            'handler' => 'relocateField', 'guard' => 'login', 'action' => 'relocate_field'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/design/instruments/{iid}', 'controller' => Controllers\DesignController::class,
            'handler' => 'deleteField', 'guard' => 'login', 'action' => 'delete_field'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/design/instruments/{iid}', 'controller' => Controllers\DesignController::class,
            'handler' => 'testCalculation', 'guard' => 'login', 'action' => 'test_calc'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/design/instruments/{iid}', 'controller' => Controllers\DesignController::class,
            'handler' => 'startStaging', 'guard' => 'login', 'action' => 'staging_start'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/design/instruments/{iid}', 'controller' => Controllers\DesignController::class,
            'handler' => 'commitStaging', 'guard' => 'login', 'action' => 'staging_commit'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/design/instruments/{iid}', 'controller' => Controllers\DesignController::class,
            'handler' => 'discardStaging', 'guard' => 'login', 'action' => 'staging_discard'],

        // M5 — the Record Status Dashboard (§6.3) and the record view (§8). Both need data access
        // ≥ read_only on some arm, which is a per-project permission the API discloses
        // (REQ-API-126): the guard needs a session, the controllers refuse anyone else. The
        // dashboard's region is its rows, streamed as they arrive (REQ-UI-074); the record
        // view's is the per-field history (§8.3).
        ['method' => 'GET', 'pattern' => '/projects/{id}/record-status', 'controller' => Controllers\RecordStatusController::class,
            'handler' => 'index', 'guard' => 'login', 'region' => 'records', 'streams' => true],
        ['method' => 'POST', 'pattern' => '/projects/{id}/record-status', 'controller' => Controllers\RecordStatusController::class,
            'handler' => 'create', 'guard' => 'login', 'action' => 'new_record'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/record-status', 'controller' => Controllers\RecordStatusController::class,
            'handler' => 'autoName', 'guard' => 'login', 'action' => 'auto_name'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/record-status', 'controller' => Controllers\RecordStatusController::class,
            'handler' => 'createAuto', 'guard' => 'login', 'action' => 'create_auto'],
        ['method' => 'GET', 'pattern' => '/projects/{id}/records/{record}', 'controller' => Controllers\RecordController::class,
            'handler' => 'view', 'guard' => 'login', 'region' => 'history'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/records/{record}', 'controller' => Controllers\RecordController::class,
            'handler' => 'save', 'guard' => 'login', 'action' => 'save'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/records/{record}', 'controller' => Controllers\RecordController::class,
            'handler' => 'delete', 'guard' => 'login', 'action' => 'delete'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/records/{record}', 'controller' => Controllers\RecordController::class,
            'handler' => 'assignGroup', 'guard' => 'login', 'action' => 'assign_group'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/records/{record}', 'controller' => Controllers\RecordController::class,
            'handler' => 'surveyLink', 'guard' => 'login', 'action' => 'survey_link'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/records/{record}', 'controller' => Controllers\RecordController::class,
            'handler' => 'revokeLink', 'guard' => 'login', 'action' => 'revoke_link'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/records/{record}', 'controller' => Controllers\RecordController::class,
            'handler' => 'transfer', 'guard' => 'login', 'action' => 'transfer'],

        // M6 — the export action (§6.4): the page, and with `?download=1` the file it streams
        // (REQ-TECH-011). A GET like every read; the API audits each download (REQ-API-076).
        ['method' => 'GET', 'pattern' => '/projects/{id}/export', 'controller' => Controllers\ExportController::class,
            'handler' => 'index', 'guard' => 'login'],

        // M6 — the public survey page (§8.8): the URL the API issues for a survey link
        // (API §4.17). Outside the session altogether (GD-1): no session is started, no
        // cookie issued, and the link token in the path is the only credential.
        ['method' => 'GET', 'pattern' => '/s/{link}', 'controller' => Controllers\SurveyController::class,
            'handler' => 'show', 'guard' => 'public', 'session' => false],
        // Submitting is a dedicated POST rather than `?action=`: the page has no session to
        // carry an action or a CSRF token, so the link token alone addresses both the render
        // and the write (`User_Interface_Design.md` §2.1, §8.8).
        ['method' => 'POST', 'pattern' => '/s/{link}', 'controller' => Controllers\SurveyController::class,
            'handler' => 'submit', 'guard' => 'public', 'session' => false],

        // The Control Panel (§5, REQ-UI-047): one is_admin route whose `?section=` picks the
        // section shown in the right-hand panel, defaulting to the first available.
        // A JSON request receives the requested section's data region — the Translations key
        // list, the API documentation section's OpenAPI document, Monitoring's snapshots,
        // Regions' role values, and Audits' user suggestions and export estimate; every other
        // section answers 406 (§2.1, REQ-UI-044).
        ['method' => 'GET', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'index', 'guard' => 'admin', 'region' => 'translations'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'saveSettings', 'guard' => 'admin', 'action' => 'save_settings'],
        // M3 (§5.1/§5.2/§5.7): every Control Panel mutation posts to /admin with its
        // ?action=; the section to return to rides along as ?section=.
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'createUser', 'guard' => 'admin', 'action' => 'create_user'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'setUserEnabled', 'guard' => 'admin', 'action' => 'user_enabled'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'setUserValidity', 'guard' => 'admin', 'action' => 'user_validity'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'setUserPassword', 'guard' => 'admin', 'action' => 'user_password'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'inviteUser', 'guard' => 'admin', 'action' => 'user_invite'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'resetUserTfa', 'guard' => 'admin', 'action' => 'user_tfa_reset'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'setUserAdmin', 'guard' => 'admin', 'action' => 'user_admin'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'setUserIdentity', 'guard' => 'admin', 'action' => 'user_identity'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'createProject', 'guard' => 'admin', 'action' => 'create_project'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'importProject', 'guard' => 'admin', 'action' => 'import_project'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'updateProject', 'guard' => 'admin', 'action' => 'update_project'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'startMonitoringStressTest', 'guard' => 'admin', 'action' => 'monitoring_stress_test'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'saveTranslations', 'guard' => 'admin', 'action' => 'save_translations'],
        // The Regions section (§5.13, REQ-UI-078): map, add and remove provider role values.
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'mapRole', 'guard' => 'admin', 'action' => 'map_role'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'addRole', 'guard' => 'admin', 'action' => 'add_role'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'removeRole', 'guard' => 'admin', 'action' => 'remove_role'],
        // The Clara assistant's read-write switch (REQ-AI-006): a session flag only — every MCP
        // tool call is separately gated server-side against it.
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'setAssistantMode', 'guard' => 'admin', 'action' => 'assistant_mode'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'testLdap', 'guard' => 'admin', 'action' => 'test_ldap'],
        ['method' => 'POST', 'pattern' => '/admin', 'controller' => Controllers\ControlPanelController::class,
            'handler' => 'testOauth', 'guard' => 'admin', 'action' => 'test_oauth'],

        // The assistant's MCP endpoint (REQ-AI-004): same-origin JSON-RPC over POST, admin
        // session + CSRF like every mutation. The Accept split sends the request to `data()`
        // exactly as it sends a page's data region there — this route's only region is the
        // protocol itself; a POST without `Accept: application/json` reaches index() as 406.
        ['method' => 'POST', 'pattern' => '/mcp', 'controller' => Controllers\AssistantController::class,
            'handler' => 'index', 'guard' => 'admin', 'region' => 'mcp'],

        // Project-scoped administration on the project page (§5.3/§5.4/§5.5, REQ-UI-047):
        // Members and Roles are is_admin; Groups are readable by members with data access
        // and changed by project_admin — the API decides both (REQ-AUTH-033).
        // The Members page's data region is the add form's account suggestions (`?q=`, §5.3).
        ['method' => 'GET', 'pattern' => '/projects/{id}/members', 'controller' => Controllers\ProjectController::class,
            'handler' => 'members', 'guard' => 'admin', 'region' => 'candidates'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/members', 'controller' => Controllers\ProjectController::class,
            'handler' => 'addMember', 'guard' => 'admin', 'action' => 'add_member'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/members', 'controller' => Controllers\ProjectController::class,
            'handler' => 'changeRole', 'guard' => 'admin', 'action' => 'change_role'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/members', 'controller' => Controllers\ProjectController::class,
            'handler' => 'rotateToken', 'guard' => 'admin', 'action' => 'rotate_token'],
        // An existing REDCap token for a client that has it hard-coded (REQ-AUTH-090).
        ['method' => 'POST', 'pattern' => '/projects/{id}/members', 'controller' => Controllers\ProjectController::class,
            'handler' => 'adoptToken', 'guard' => 'admin', 'action' => 'adopt_token'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/members', 'controller' => Controllers\ProjectController::class,
            'handler' => 'removeMember', 'guard' => 'admin', 'action' => 'remove_member'],
        // The just-issued token's Show (audited, REQ-AUD-033) and Hide (REQ-UI-062).
        ['method' => 'POST', 'pattern' => '/projects/{id}/members', 'controller' => Controllers\ProjectController::class,
            'handler' => 'showToken', 'guard' => 'admin', 'action' => 'show_token'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/members', 'controller' => Controllers\ProjectController::class,
            'handler' => 'hideToken', 'guard' => 'admin', 'action' => 'hide_token'],
        ['method' => 'GET', 'pattern' => '/projects/{id}/roles', 'controller' => Controllers\ProjectController::class,
            'handler' => 'roles', 'guard' => 'admin'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/roles', 'controller' => Controllers\ProjectController::class,
            'handler' => 'saveRole', 'guard' => 'admin', 'action' => 'save_role'],
        ['method' => 'GET', 'pattern' => '/projects/{id}/groups', 'controller' => Controllers\ProjectController::class,
            'handler' => 'groups', 'guard' => 'login'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/groups', 'controller' => Controllers\ProjectController::class,
            'handler' => 'createGroup', 'guard' => 'login', 'action' => 'create_group'],
        ['method' => 'POST', 'pattern' => '/projects/{id}/groups', 'controller' => Controllers\ProjectController::class,
            'handler' => 'deleteGroup', 'guard' => 'login', 'action' => 'delete_group'],

        // The account page (§2.8, REQ-UI-063), reached from the header's account menu: its
        // sections are Profile, Project tokens, the second factor (§2.5) and the local
        // password (§2.6). All live in the shell with the account panel; mutations are on
        // their own route with ?action= like every other write (§2.1). Show is audited by
        // the API (REQ-API-162); Hide is a plain GET of the section.
        ['method' => 'GET', 'pattern' => '/account', 'controller' => Controllers\AccountController::class,
            'handler' => 'index', 'guard' => 'login'],
        ['method' => 'POST', 'pattern' => '/account', 'controller' => Controllers\AccountController::class,
            'handler' => 'setRegion', 'guard' => 'login', 'action' => 'set_region'],
        ['method' => 'GET', 'pattern' => '/account/tokens', 'controller' => Controllers\AccountController::class,
            'handler' => 'tokens', 'guard' => 'login'],
        ['method' => 'POST', 'pattern' => '/account/tokens', 'controller' => Controllers\AccountController::class,
            'handler' => 'showToken', 'guard' => 'login', 'action' => 'show_token'],
        ['method' => 'GET', 'pattern' => '/account/two-factor', 'controller' => Controllers\TwoFactorController::class,
            'handler' => 'index', 'guard' => 'login'],
        ['method' => 'POST', 'pattern' => '/account/two-factor', 'controller' => Controllers\TwoFactorController::class,
            'handler' => 'startTotp', 'guard' => 'login', 'action' => 'totp_start'],
        ['method' => 'POST', 'pattern' => '/account/two-factor', 'controller' => Controllers\TwoFactorController::class,
            'handler' => 'confirmTotp', 'guard' => 'login', 'action' => 'totp_confirm'],
        ['method' => 'POST', 'pattern' => '/account/two-factor', 'controller' => Controllers\TwoFactorController::class,
            'handler' => 'startEmail', 'guard' => 'login', 'action' => 'email_start'],
        ['method' => 'POST', 'pattern' => '/account/two-factor', 'controller' => Controllers\TwoFactorController::class,
            'handler' => 'confirmEmail', 'guard' => 'login', 'action' => 'email_confirm'],
        ['method' => 'POST', 'pattern' => '/account/two-factor', 'controller' => Controllers\TwoFactorController::class,
            'handler' => 'cancelEnrollment', 'guard' => 'login', 'action' => 'enroll_cancel'],
        ['method' => 'POST', 'pattern' => '/account/two-factor', 'controller' => Controllers\TwoFactorController::class,
            'handler' => 'enrollmentDone', 'guard' => 'login', 'action' => 'enroll_done'],
        ['method' => 'POST', 'pattern' => '/account/two-factor', 'controller' => Controllers\TwoFactorController::class,
            'handler' => 'disable', 'guard' => 'login', 'action' => 'disable'],
        ['method' => 'GET', 'pattern' => '/account/password', 'controller' => Controllers\AccountController::class,
            'handler' => 'password', 'guard' => 'login'],
        ['method' => 'POST', 'pattern' => '/account/password', 'controller' => Controllers\AccountController::class,
            'handler' => 'changePassword', 'guard' => 'login', 'action' => 'change'],

        // The two public password pages (§2.6, GD-23). Public means no session is
        // required and none is implied: the token in the field is the credential,
        // and these routes establish no identity (Sequence H, Authentication §2.8).
        ['method' => 'GET', 'pattern' => '/password-reset', 'controller' => Controllers\PasswordResetController::class,
            'handler' => 'requestForm', 'guard' => 'public'],
        ['method' => 'POST', 'pattern' => '/password-reset', 'controller' => Controllers\PasswordResetController::class,
            'handler' => 'request', 'guard' => 'public', 'action' => 'request'],
        ['method' => 'GET', 'pattern' => '/set-password', 'controller' => Controllers\PasswordResetController::class,
            'handler' => 'setForm', 'guard' => 'public'],
        ['method' => 'POST', 'pattern' => '/set-password', 'controller' => Controllers\PasswordResetController::class,
            'handler' => 'complete', 'guard' => 'public', 'action' => 'complete'],

        ['method' => 'POST', 'pattern' => '/logout', 'controller' => Controllers\AccountController::class,
            'handler' => 'logout', 'guard' => 'login'],
        // Single sign-out with the provider (Sequence L, Authentication §2.14). The provider sends
        // the browser back here after its own sign-out; the page only reads the pre-authentication
        // `oidc_logout_state` and chooses a line for the login page (REQ-UI-088).
        ['method' => 'GET', 'pattern' => '/auth/logged-out', 'controller' => Controllers\LoginController::class,
            'handler' => 'loggedOut', 'guard' => 'public'],
        // The retry link of an interrupted provider sign-in: through the provider's sign-out,
        // then back (REQ-UI-090). It acts only on what this browser's interrupted sign-in left
        // in its session, so a page elsewhere that links here signs nobody out.
        ['method' => 'GET', 'pattern' => '/auth/retry-signout', 'controller' => Controllers\LoginController::class,
            'handler' => 'retrySignout', 'guard' => 'public'],
        // The provider's server posts its logout token here (one segment per provider,
        // OAUTH2_N_BACKCHANNEL_LOGOUT_PATH). No browser, no cookie, no CSRF token — the signed
        // token is the credential (DEV-TECH-4) — and every other method is 405. With single
        // sign-out off, the controller answers 404 for every path.
        ['method' => 'POST', 'pattern' => '/auth/backchannel-logout/{segment}', 'controller' => Controllers\BackchannelLogoutController::class,
            'handler' => 'receive', 'guard' => 'public', 'session' => false, 'json' => true],
        ['method' => 'GET', 'pattern' => '/auth/backchannel-logout/{segment}', 'controller' => Controllers\BackchannelLogoutController::class,
            'handler' => 'methodNotAllowed', 'guard' => 'public', 'session' => false, 'json' => true],
        ['method' => 'PUT', 'pattern' => '/auth/backchannel-logout/{segment}', 'controller' => Controllers\BackchannelLogoutController::class,
            'handler' => 'methodNotAllowed', 'guard' => 'public', 'session' => false, 'json' => true],
        ['method' => 'PATCH', 'pattern' => '/auth/backchannel-logout/{segment}', 'controller' => Controllers\BackchannelLogoutController::class,
            'handler' => 'methodNotAllowed', 'guard' => 'public', 'session' => false, 'json' => true],
        ['method' => 'DELETE', 'pattern' => '/auth/backchannel-logout/{segment}', 'controller' => Controllers\BackchannelLogoutController::class,
            'handler' => 'methodNotAllowed', 'guard' => 'public', 'session' => false, 'json' => true],

        // Sign-in for registered applications (Sequence K, REQ-AUTH-092..096,
        // User_Interface_Design.md §2.1). /sso/authorize is public because it decides itself
        // what a visitor who is not signed in sees: a refusal page for a request it cannot
        // trust, the sign-in page with the whole request as `next` otherwise.
        ['method' => 'GET', 'pattern' => '/sso/authorize', 'controller' => Controllers\SsoController::class,
            'handler' => 'authorize', 'guard' => 'public'],
        // The two calls a client's server makes: no browser, no cookie, no CSRF token — the
        // client secret in the body is the credential (DEV-TECH-3), and the answer is JSON.
        ['method' => 'POST', 'pattern' => '/sso/token', 'controller' => Controllers\SsoController::class,
            'handler' => 'token', 'guard' => 'public', 'session' => false, 'json' => true],
        ['method' => 'POST', 'pattern' => '/sso/check', 'controller' => Controllers\SsoController::class,
            'handler' => 'check', 'guard' => 'public', 'session' => false, 'json' => true],
        // A client's "sign out" link: a GET only asks, the POST (with its CSRF token) signs
        // out — so no other page can sign a user out by embedding the link (REQ-AUTH-094).
        ['method' => 'GET', 'pattern' => '/sso/logout', 'controller' => Controllers\SsoController::class,
            'handler' => 'logoutForm', 'guard' => 'public'],
        ['method' => 'POST', 'pattern' => '/sso/logout', 'controller' => Controllers\SsoController::class,
            'handler' => 'logout', 'guard' => 'public'],
        // Dedicated POST routes (§2.1: `POST /lang`, `POST /theme`) — the account page's forms
        // post to the bare path, so no ?action= is required (it was, and every switch answered 404).
        ['method' => 'POST', 'pattern' => '/lang', 'controller' => Controllers\AccountController::class,
            'handler' => 'language', 'guard' => 'login'],
        ['method' => 'POST', 'pattern' => '/theme', 'controller' => Controllers\AccountController::class,
            'handler' => 'theme', 'guard' => 'login'],
    ];

    public function __construct(
        private readonly Config $config,
        private readonly Request $request,
        private readonly ApiClient $api,
        private readonly I18n $i18n,
        private readonly View $view,
        private readonly Auth $auth,
        private readonly Logger $logger
    ) {}

    /** Matches the request and produces its response. */
    public function dispatch(): Response
    {
        // --- the session's lifecycle, before anything reads identity (§3.1) ---
        if (self::needsSession($this->request)) {
            $this->applySessionLifecycle();
        }

        try {
            return $this->route();
        } catch (SessionRevoked) {
            // A revocation surfaced mid-request (REQ-AUTH-074): ApiClient has ended the
            // session, so whatever the controller was building is moot — the user signs in.
            Session::flash('warning', $this->i18n->t('session.ended.revoked'));

            return $this->shapeRefusal(Response::redirect('/login'));
        }
    }

    /**
     * Runs Session::lifecycle() and does the two parts it cannot: telling the user why they
     * are being asked to sign in, and reporting a replayed id to the API so every other
     * session of the account ends (REQ-AUTH-073). The guard that follows sends an ended
     * session to the login page, remembering the page it asked for. A page's background
     * refresh is not activity (REQ-UI-073), so it never holds an idle session open.
     */
    private function applySessionLifecycle(): void
    {
        $outcome = Session::lifecycle($this->config, time(), !$this->request->isBackgroundRefresh());

        $notice = match ($outcome['verdict']) {
            Session::IDLE => ['info', 'session.ended.idle'],
            Session::EXPIRED => ['info', 'session.ended.expired'],
            Session::REPLAYED => ['danger', 'session.ended.replayed'],
            default => null,
        };
        if ($outcome['verdict'] === Session::REPLAYED) {
            $this->auth->reportSessionReplay($outcome['user_id']);
        }
        if ($notice !== null) {
            Session::flash($notice[0], $this->i18n->t($notice[1]));
        }
    }

    /** The guard, CSRF and content negotiation of one matched request. */
    private function route(): Response
    {
        $matched = self::find($this->request);

        if ($matched === null) {
            return $this->notFound();
        }
        [$route, $pathParams] = $matched;

        // --- guard, before either shape (§3.1, REQ-UI-044) ---
        $denied = Auth::guard($route['guard'], $this->config, $this->request->path());
        if ($denied !== null) {
            return $this->shapeRefusal($denied);
        }

        // --- CSRF on every mutation, before the controller and before any API
        // call: a rejected request must not reach the write at all (§3.3). A route
        // that runs without a session has no token to check against: its credential
        // travels in its own path (the survey link, §8.8) ---
        if ($this->request->isPost() && self::usesSession($route) && !Csrf::validate($this->request)) {
            $this->logger->warn('csrf rejection', ['path' => $this->request->path()]);
            // A JSON row is read by a script, which would follow the redirect below into the
            // page's data region and take that for the answer: it is refused in its own shape.
            if (($route['json'] ?? false) === true) {
                return Response::apiError('forbidden', $this->i18n->t('error.csrf'), 403, $this->request->ref());
            }
            Session::flash('danger', $this->i18n->t('error.csrf'));

            // Back to the page the mutation was aimed at, which is also the route
            // whose guard we just passed.
            return Response::redirect($this->request->path());
        }

        // --- an endpoint for another application's server: JSON whatever Accept says ---
        if (($route['json'] ?? false) === true) {
            return $this->invoke($route, $route['handler'], $pathParams);
        }

        // --- the one Accept split (REQ-UI-044) ---
        if ($this->request->wantsJson()) {
            if (($route['region'] ?? null) === null) {
                return Response::notAcceptable();
            }
            // A region that streams answers a request preferring NDJSON as it is produced
            // (REQ-UI-074); every other data request receives the region as one JSON body.
            $streams = ($route['streams'] ?? false) && $this->request->prefersNdjson();

            return $this->invoke($route, $streams ? 'stream' : 'data', $pathParams);
        }

        return $this->invoke($route, $route['handler'], $pathParams);
    }

    /**
     * Finds the route row for this request and the values its `{name}`
     * placeholders matched. A POST whose row declares an `action` only matches when
     * `?action=` carries that value — the mutation convention of §2.1 — and a row
     * without one matches any POST to its path.
     *
     * @return array{0: array{method: string, pattern: string, controller: class-string, handler: string, guard: string, action?: string, region?: string}, 1: array<string, string>}|null
     */
    private static function find(Request $request): ?array
    {
        foreach (self::ROUTES as $route) {
            if ($route['method'] !== $request->method()) {
                continue;
            }
            $pathParams = [];
            if (!self::matchesPattern($route['pattern'], $request->path(), $pathParams)) {
                continue;
            }

            $expected = $route['action'] ?? null;
            // A row that declares an action matches only that mutation (§2.1); a
            // POST to the same path with any other `action` is not a route, and the
            // request ends as a 404 like any unknown path — the shell never offers a
            // mutation this table does not carry, so nothing else can answer it.
            if ($expected === null || hash_equals($expected, $request->action())) {
                return [$route, $pathParams];
            }
        }

        return null;
    }

    /**
     * Whether this request runs inside the PHP session — asked by the front controller
     * before it starts one. Only a route marked `'session' => false` runs without: the
     * public survey page, which GD-1 keeps outside the session altogether (§8.8) — no
     * cookie is issued and none is read. An unknown path keeps the session, so the 404
     * renders like every other page.
     */
    public static function needsSession(Request $request): bool
    {
        $matched = self::find($request);

        return $matched === null || self::usesSession($matched[0]);
    }

    /** @param array{session?: bool} $route */
    private static function usesSession(array $route): bool
    {
        return ($route['session'] ?? true) !== false;
    }

    /**
     * Path pattern matching with `{name}` placeholders (no regex from user input:
     * only the fixed placeholder syntax becomes a named group). Matched values are
     * written into `$pathParams`.
     */
    private static function matchesPattern(string $pattern, string $path, array &$pathParams): bool
    {
        $regex = preg_replace('/\{([a-zA-Z_][a-zA-Z0-9_]*)\}/', '(?P<$1>[^/]+)', $pattern);
        if ($regex === null) {
            return false;
        }

        $matches = [];
        if (preg_match('#^' . $regex . '$#', $path, $matches) !== 1) {
            return false;
        }
        // Keep the named groups only: offset 0 is the whole path.
        $pathParams = array_map('strval', array_filter(
            $matches,
            'is_string',
            ARRAY_FILTER_USE_KEY
        ));

        return true;
    }

    /**
     * Builds the controller for one route and calls its handler. The controller
     * receives the request with this route's placeholders attached, so a page reads
     * its `{id}` from the request and never re-parses the path.
     *
     * @param array{controller: class-string, handler: string, region?: string} $route
     * @param array<string, string> $pathParams
     */
    private function invoke(array $route, string $handler, array $pathParams = []): Response
    {
        $class = $route['controller'];
        $controller = new $class(
            $this->config,
            $this->request->withPathParams($pathParams),
            $this->api,
            $this->i18n,
            $this->view,
            $this->auth,
            $this->logger
        );

        try {
            return $controller->{$handler}();
        } catch (ApiException $e) {
            return $this->fromApiException($e, $route);
        }
    }

    /**
     * A failed API call becomes the page or the JSON failure the §3.4 table fixes.
     * The status passes through; the text is translated and never an internal.
     *
     * @param array{region?: string} $route
     */
    private function fromApiException(ApiException $e, array $route): Response
    {
        $wantsJson = $this->request->wantsJson() && ($route['region'] ?? null) !== null;
        $text = Messages::forApiException($this->i18n, $e, $this->request->ref(), $this->config->isDevelopment);

        if ($wantsJson) {
            return Response::apiError($e->code(), $text, $e->status(), $this->request->ref());
        }

        // A page-level failure: log the real reason, show the user the line.
        $this->logger->warn('page read failed', array_filter([
            'path' => $this->request->path(),
            'api_code' => $e->code(),
            'status' => $e->status(),
            'endpoint' => $e->endpoint(),
        ], static fn (string $value): bool => $value !== ''));

        if ($e->status() === 403 || $e->status() === 404) {
            return $this->view->render('errors/denied', [
                'title' => $e->status() === 403
                    ? $this->i18n->t('error.forbidden.page_title')
                    : $this->i18n->t('error.not_found.page_title'),
                'body' => $text,
            ], ['layout' => 'shell', 'titleKey' => '']);
        }

        return $this->serverError($e);
    }

    /**
     * The 500 page: no stack trace, no internals (REQ-CFG-005, REQ-API-006) — but the
     * request's correlation reference, so what the user sees greps back to the log
     * line that holds the real reason, and in development the reason itself
     * (REQ-UI-050).
     */
    public function serverError(?ApiException $e = null): Response
    {
        if ($this->request->wantsJson()) {
            return Response::apiError('internal', $this->i18n->t('error.generic'), 500, $this->request->ref());
        }

        try {
            return $this->view->render('errors/server', [
                'title' => $this->i18n->t('error.server.page_title'),
                'body' => $this->i18n->t('error.server.page_body'),
                'ref_line' => Messages::referenceLine($this->i18n, $this->request->ref()),
                'detail' => Messages::pageDetail($e, $this->config->isDevelopment),
            ], ['layout' => null]);
        } catch (\Throwable) {
            // The view itself failed (often a missing template): answer plainly.
            return Response::html('<!doctype html><meta charset="utf-8"><title>Error</title>'
                . '<p>The application could not complete your request.</p>', 500);
        }
    }

    private function notFound(): Response
    {
        if ($this->request->wantsJson()) {
            return Response::apiError('not_found', $this->i18n->t('error.not_found'), 404);
        }

        return Response::html('<!doctype html><meta charset="utf-8"><title>Not found</title>'
            . '<p>The page you asked for does not exist.</p>', 404);
    }

    /**
     * A guard refusal keeps its shape: a browser gets the redirect, a data
     * request gets the API's own failure envelope so the client renders the §3.4
     * line instead of feeding HTML to response.json().
     */
    private function shapeRefusal(Response $denied): Response
    {
        if (!$this->request->wantsJson()) {
            return $denied;
        }

        return match ($denied->status()) {
            403 => Response::apiError('forbidden', $this->i18n->t('error.forbidden'), 403),
            404 => Response::apiError('not_found', $this->i18n->t('error.not_found'), 404),
            // An unauthenticated data request: the client treats a redirect to
            // login as "session over, go sign in" — so answer it as 403 rather
            // than let fetch() follow to an HTML page.
            default => Response::apiError('forbidden', $this->i18n->t('error.forbidden'), 403),
        };
    }
}
