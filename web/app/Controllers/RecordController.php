<?php
// Data entry and the record view (`User_Interface_Design.md` §8, REQ-UI-025…027): one
// (record, event, instrument) form at a time — the instrument's fields in position order
// (§8.2), prefilled with the record's current values (§8.3), the completion control as the
// last field (§8.5), and the record actions beside it (§8.7).
//
// Reads per render (§12 rule 13): the project detail (permissions, arms and events), the
// mode, the instruments (survey flag, instrument branching), the mapping, this record's own
// row of the record-status read (its completion states, and whether it exists yet) and of the
// completeness count (REQ-API-180), the selected instrument's fields, and the record history
// walked newest-first until every value the form shows or its branching needs is settled
// (§8.3, REQ-API-137). The registry patterns and the data access groups are read only when
// the form or the member needs them.
//
// Above the form, the record's instrument table (§8.1, REQ-UI-082) — instruments as rows,
// events as columns — carries the dashboard's completeness marker per (event, instrument),
// each one opening that form of this record.
//
// A repeating instrument (REQ-UI-055) is filled out once per instance: `?instance=n` selects
// one, the instance pills above the form switch between them, and "+" in the instrument's cell
// of the table opens the next. Its values travel with REDCap's `redcap_repeat_instrument`
// and `redcap_repeat_instance` (REQ-API-155); its completion, its history and its delete name the instance (REQ-API-156).
//
// Writes go through the data API with the member's own token (§8.6): values by
// `content=record&action=import` under the submission policy of GD-14, deletions by
// `action=delete` (§8.7). The completion state, the record's group and the survey link are
// administration-API calls. Gating is presentation (REQ-UI-003): a `read_only` member gets
// the values without a submit control, analysis mode closes data entry for everyone
// (REQ-UI-035), and the API re-checks every call (REQ-AUTH-033).

declare(strict_types=1);

namespace Clara\Controllers;

use Clara\ApiException;
use Clara\DataEntry;
use Clara\Navigation;
use Clara\Permissions;
use Clara\Piping;
use Clara\Response;

final class RecordController extends DataEntryController
{
    /** Validation types with dedicated checks (Data_Validation_Design.md §4); the rest are registry patterns. */
    private const BUILTIN_TYPES = ['', 'integer', 'floating point', 'date', 'datetime'];

    /** Default input formats when a date field names none (§4.1). */
    private const DEFAULT_FORMATS = ['date' => 'Y-m-d', 'datetime' => 'Y-m-d H:i'];

    private const SCRIPTS = ['/assets/app.js', '/assets/js/admin.js', '/assets/js/record.js'];

    /** A repeating cell of the instrument table lists at most this many instances, as the dashboard's (REQ-UI-055). */
    private const MAX_MARKERS = 5;

    private const JS_KEYS = [
        'admin.confirm.title', 'action.cancel', 'admin.confirm.ok', 'tfa.copied',
        'js.loading', 'js.load_failed', 'js.retry', 'action.close',
        'record.history.title', 'record.history.when', 'record.history.who', 'record.history.change',
        'record.history.empty', 'record.history.more', 'record.history.action.create',
        'record.history.action.update', 'record.history.action.delete', 'record.history.nobody',
        'record.history.action.transfer', 'record.history.transfer_record', 'record.history.transfer_project',
        'record.history.transfer_created', 'record.history.transfer_updated',
        'record.hint.integer', 'record.hint.float', 'record.hint.min', 'record.hint.max',
        'record.hint.format', 'record.hint.pattern', 'record.hint.choice',
        'record.required_missing', 'record.save_anyway',
        // Piping (REQ-UI-093): how a box and a yes/no answer read in a field text.
        'record.pipe.checked', 'record.pipe.unchecked', 'record.yes', 'record.no',
    ];

    /** GET /projects/{id}/records/{record} — the record view on one (event, instrument). */
    public function view(): Response
    {
        return $this->renderRecord(null, []);
    }

    /**
     * The `history` data region (REQ-UI-044): the per-field history of §8.3 — who entered or
     * changed each value, when (UTC as returned) and old → new — read newest-first and paged
     * with the API's cursor. `?field=` narrows it to one field (REQ-API-080), `?event=` to one
     * event. Gated like the page; the API applies its own per-arm and record visibility
     * checks on top (REQ-AUTH-045), so this discloses nothing the record view would not.
     */
    public function data(): Response
    {
        $detail = $this->projectDetail();
        $this->requireDataAccess($detail);
        $projectId = $this->projectIdOf($detail);
        $record = $this->recordFromPath();

        $field = $this->request->query('field');
        $event = $this->request->query('event');
        $instance = $this->request->query('instance');
        $cursor = $this->request->query('cursor');
        if (($field !== '' && preg_match('/^[a-z0-9_]{1,100}$/', $field) !== 1)
            || ($event !== '' && preg_match('/^[a-z0-9_]{1,100}$/', $event) !== 1)
            || ($instance !== '' && preg_match('/^[1-9]\d{0,8}$/', $instance) !== 1)
            || preg_match('/^[A-Za-z0-9_\-=]{0,512}$/', $cursor) !== 1) {
            return Response::apiError('invalid_request', $this->i18n->t('error.invalid_request'), 400);
        }

        // `?instance=` narrows the history to one instance of a repeating instrument (REQ-API-156).
        $query = array_filter(['order' => 'newest', 'limit' => '50', 'field' => $field, 'event' => $event,
            'instance' => $instance, 'cursor' => $cursor], static fn (string $v): bool => $v !== '');
        $page = $this->api->get('/api/v1/projects/' . $projectId . '/records/' . rawurlencode($record) . '/history', $query);

        $entries = [];
        foreach ((is_array($page['entries'] ?? null) ? $page['entries'] : []) as $entry) {
            if (!is_array($entry)) {
                continue;
            }
            foreach ((is_array($entry['fields'] ?? null) ? $entry['fields'] : []) as $change) {
                // A checkbox's history is that of its boxes (REQ-DB-042): the API matches them
                // for its name, and they are kept here under their own.
                $changed = is_array($change) ? (string) ($change['field'] ?? '') : '';
                if (!is_array($change) || ($field !== '' && $changed !== $field && !DataEntry::isChoiceColumnOf($changed, $field))) {
                    continue;
                }
                $row = [
                    'created_at' => (string) ($entry['created_at'] ?? ''),
                    'user' => is_string($entry['user_display_name'] ?? null) ? $entry['user_display_name'] : '',
                    'action' => (string) ($entry['action'] ?? ''),
                    'event' => (string) ($entry['event'] ?? ''),
                    'instance' => max(1, (int) ($entry['instance'] ?? 1)),
                    'field' => (string) ($change['field'] ?? ''),
                    'old' => is_scalar($change['old'] ?? null) ? (string) $change['old'] : null,
                    'new' => is_scalar($change['new'] ?? null) ? (string) $change['new'] : null,
                ];
                // A transfer field's run names its target instead of a value (REQ-API-193).
                if (is_array($entry['transfer'] ?? null)) {
                    $row['transfer'] = [
                        'target_project' => (string) ($entry['transfer']['target_project'] ?? ''),
                        'target_record' => (string) ($entry['transfer']['target_record'] ?? ''),
                        'created' => !empty($entry['transfer']['created']),
                    ];
                }
                $entries[] = $row;
            }
        }
        $next = $page['next_cursor'] ?? null;

        return Response::json(['entries' => $entries, 'next_cursor' => is_string($next) && $next !== '' ? $next : null]);
    }

    /**
     * What the evaluator needs to know about the references outside this form beyond their
     * values (§7.3), read from the dictionary in one call when such a reference exists:
     * which name a checkbox box (REQ-DB-042) — an unchecked box reads 0 (REQ-VAL-044), and only
     * the dictionary tells a box from a field whose own name contains `___` — and the choices of
     * each referenced choice field, so a label constant resolves to its code and a bare
     * reference is 1 whenever a choice is selected, whatever its code (REQ-VAL-029). The form's
     * own fields carry both in their markup. When the dictionary cannot be read, nothing is
     * announced: an unchecked box reads as empty and a label compares as plain text.
     *
     * The same read tells piping (§8.2, REQ-UI-093) which referenced names are fields — `fields`,
     * the definition of each field a key names, itself or one of its boxes. Unread, no reference
     * outside the form is piped: its text stays as written.
     *
     * @param list<string> $keys `<event>|<field>` references
     * @return array{boxes: list<string>, choices: array<string, string>, fields: array<string, array<string, mixed>>} by field name
     */
    private function referenceDictionary(int $projectId, array $keys): array
    {
        $names = [];
        foreach ($keys as $key) {
            $names[substr($key, (int) strpos($key, '|') + 1)] = true;
        }
        if ($names === []) {
            return ['boxes' => [], 'choices' => [], 'fields' => []];
        }
        try {
            $rows = $this->dataCall($projectId, ['content' => 'metadata']);
        } catch (ApiException $e) {
            $this->logger->info('metadata for outside references unavailable', ['api_code' => $e->code()]);

            return ['boxes' => [], 'choices' => [], 'fields' => []];
        }
        $boxes = [];
        $choices = [];
        $fields = [];
        foreach (SurveyController::fieldsFromMetadata($rows) as $field) {
            $name = (string) ($field['field_name'] ?? '');
            if (isset($names[$name])) {
                $fields[$name] = $field;
            }
            if (($field['field_type'] ?? '') === 'checkbox') {
                foreach (DataEntry::valueNames($field) as $box) {
                    if (isset($names[$box])) {
                        $boxes[] = $box;
                        $fields[$name] = $field;
                    }
                }
            } elseif (isset($names[$name]) && ($field['choices'] ?? '') !== '') {
                $choices[$name] = (string) $field['choices'];
            }
        }

        return ['boxes' => $boxes, 'choices' => $choices, 'fields' => $fields];
    }

    // --- writes -------------------------------------------------------------------------

    /**
     * POST …?action=save — the data-API import of §8.6 under the submission policy of GD-14,
     * then the completion state of §8.5 when the user changed it. A row the API rejects
     * (`import_record_id` 0) re-renders the form as the user left it with the per-field
     * detail beside each offending input — rendered, not redirected, so no record value has
     * to outlive the request in the session.
     */
    public function save(): Response
    {
        $projectId = $this->projectIdFromPath();
        $record = $this->recordFromPath();
        $event = $this->request->field('event');
        $instrument = $this->request->field('instrument');
        $iid = $this->objectId('iid');
        // A repeating instrument's form names its instance (REQ-UI-055); 0 for any other form.
        $instance = self::postedInstance($this->request->field('repeating'), $this->request->field('instance'));
        $back = Response::redirect(self::recordUrl($projectId, $record, $event, $instrument, $instance));

        if (!self::isEventName($event) || !self::isInstrumentName($instrument)) {
            $this->flashDanger($this->invalidRequest(
                ...(self::isEventName($event) ? [] : ['event']),
                ...(self::isInstrumentName($instrument) ? [] : ['instrument'])
            ));

            return $back;
        }

        $values = $this->request->fieldMap('value');
        $was = $this->request->fieldMap('was');
        $fields = [];
        try {
            $identifier = $this->identifierName($projectId);
            // A field annotated @READONLY never reaches the import from this form, whatever the
            // browser posted (REQ-DB-046) — the data API can still write it.
            if ($iid !== 0) {
                $fields = self::listOf($this->api->get('/api/v1/projects/' . $projectId . '/instruments/' . $iid . '/fields'));
                $values = DataEntry::withoutReadonly($values, $fields);
                $was = DataEntry::withoutReadonly($was, $fields);
            }
        } catch (ApiException $e) {
            $this->flashDanger($this->apiFailureMessage($e));

            return $back;
        }
        // The date controls of §8.2 post the browser's value form; a field the member did not
        // change goes back as stored, collection offset included (REQ-UI-072).
        $row = self::identifierKey($identifier, $record) + ['form_name' => $instrument, 'event_name' => $event]
            + ($instance > 0 ? ['redcap_repeat_instrument' => $instrument, 'redcap_repeat_instance' => (string) $instance] : [])
            + DataEntry::submission(DataEntry::nativeDateValues($values, $was, $fields), $was, $identifier);
        $params = ['content' => 'record', 'action' => 'import', 'data' => [$row]];
        $tz = $this->request->field('tz');
        if (DataEntry::validTimezone($tz)) {
            $params['tz'] = $tz;
        }

        try {
            $result = $this->dataCall($projectId, $params);
        } catch (ApiException $e) {
            $this->flashDanger($this->dataApiFailure($e));

            return $back;
        }

        $outcome = is_array($result[0] ?? null) ? $result[0] : [];
        $code = (int) ($outcome['import_record_id'] ?? 0);
        if ($code !== 1 && $code !== 2) {
            // Nothing of the row was stored (REQ-API-035): show the reasons per field.
            $this->flashDanger($this->i18n->t('record.save.invalid'));

            return $this->renderRecord($values, DataEntry::importErrors((string) ($outcome['import_form_name'] ?? '')));
        }

        $this->flashSuccess($this->i18n->t($code === 1 ? 'record.save.created' : 'record.save.updated',
            ['record' => $record, 'instrument' => $instrument, 'event' => $event]));
        $this->applyCompletion($projectId, $record, $event, $iid, $instance);

        return $back;
    }

    /**
     * The instance a repeating instrument's form posted (REQ-UI-055): its number, or 0 when the
     * form is not one of a repeating instrument — such a row names no instance and fills the
     * form's only one.
     */
    private static function postedInstance(string $repeating, string $instance): int
    {
        return $repeating === '1' && preg_match('/^[1-9]\d{0,8}$/', $instance) === 1 ? (int) $instance : 0;
    }

    /**
     * POST …?action=delete — the data API's delete (§8.7, GD-3, REQ-API-036) in one of the
     * scopes the confirmation names: the whole record, its values at one event, one
     * instrument's values at one event — or, for a repeating instrument, one instance of it
     * (`repeat_instance`, REQ-UI-055). The record identifier is kept by the instrument and
     * instance scopes — deleting a form's data is not deleting the participant. Deleted values
     * are written to the audit trail by the API (REQ-AUD-009).
     */
    public function delete(): Response
    {
        $projectId = $this->projectIdFromPath();
        $record = $this->recordFromPath();
        $scope = $this->request->field('scope');
        $event = $this->request->field('event');
        $instrument = $this->request->field('instrument');
        $iid = $this->objectId('iid');
        $back = Response::redirect(self::recordUrl($projectId, $record, $event, $instrument));

        $instance = self::postedInstance($this->request->field('repeating'), $this->request->field('instance'));
        if (!in_array($scope, ['record', 'event', 'instrument', 'instance'], true)
            || ($scope !== 'record' && !self::isEventName($event))
            || ($scope === 'instance' && $instance === 0)) {
            $this->flashDanger($this->invalidRequest(
                ...(in_array($scope, ['record', 'event', 'instrument', 'instance'], true) ? [] : ['scope']),
                ...($scope !== 'record' && !self::isEventName($event) ? ['event'] : []),
                ...($scope === 'instance' && $instance === 0 ? ['instance'] : [])
            ));

            return $back;
        }

        $params = ['content' => 'record', 'action' => 'delete', 'records' => [$record]];
        if ($scope !== 'record') {
            $params['events'] = [$event];
        }
        if ($scope === 'instance') {
            $params['repeat_instance'] = (string) $instance;
        }

        try {
            if ($scope === 'instrument' || $scope === 'instance') {
                $params['fields'] = $this->instrumentValueFields($projectId, $iid);
                if ($params['fields'] === []) {
                    $this->flashSuccess($this->i18n->t('record.delete.nothing'));

                    return $back;
                }
            }
            $result = $this->dataCall($projectId, $params);
        } catch (ApiException $e) {
            $this->flashDanger($this->dataApiFailure($e));

            return $back;
        }

        $deleted = 0;
        foreach ($result as $row) {
            $deleted += is_array($row) ? (int) ($row['deleted'] ?? 0) : 0;
        }
        $this->flashSuccess($this->i18n->t('record.delete.done.' . $scope,
            ['record' => $record, 'event' => $event, 'instrument' => $instrument, 'count' => (string) $deleted,
                'instance' => (string) $instance]));

        return $scope === 'record'
            ? Response::redirect('/projects/' . $projectId . '/record-status')
            : $back;
    }

    /**
     * POST …?action=assign_group — `PUT …/records/{record}/data-access-group` (§8.7,
     * REQ-API-091; `project_admin`). "No group" unassigns the record. This is the record
     * half of REQ-API-094; the active-group switch (REQ-UI-010) is not built yet.
     */
    public function assignGroup(): Response
    {
        $projectId = $this->projectIdFromPath();
        $record = $this->recordFromPath();
        $back = Response::redirect(self::recordUrl($projectId, $record,
            $this->request->field('event'), $this->request->field('instrument')));
        $raw = $this->request->field('group_id');
        if ($raw !== 'none' && preg_match('/^\d{1,18}$/', $raw) !== 1) {
            $this->flashDanger($this->i18n->t('record.group.choose'));

            return $back;
        }

        try {
            $this->api->put('/api/v1/projects/' . $projectId . '/records/' . rawurlencode($record) . '/data-access-group',
                ['group_id' => $raw === 'none' ? null : (int) $raw]);
        } catch (ApiException $e) {
            $this->logger->info('record group change rejected', ['api_code' => $e->code(), 'status' => $e->status()]);
            $this->flashDanger($this->apiFailureMessage($e));

            return $back;
        }
        $this->flashSuccess($this->i18n->t($raw === 'none' ? 'record.group.unassigned' : 'record.group.assigned',
            ['record' => $record]));

        return $back;
    }

    /**
     * POST …?action=survey_link — issue a fresh public link for a (record, survey instrument,
     * event) (§8.7, REQ-API-146). It replaces any live link of that pair, and the API refuses it
     * with 409 while the instrument still holds values for this record at this event: those go
     * first, through the delete action beside it (REQ-UI-027), and `linkCall` surfaces that
     * message instead of swallowing it (REQ-UI-028). The URL itself comes from the state report
     * the next render reads — issuing here writes no session copy of it.
     *
     * A participant the dashboard opened but nothing has stored yet (§6.3) is stored first:
     * the API holds no link for a record it does not have (§4.17), so the form of a new record
     * carries `create_record` and the identifier-only import runs before the link (REQ-UI-051).
     */
    public function surveyLink(): Response
    {
        $create = $this->request->field('create_record') === '1';
        if ($create && ($refused = $this->storeForLink()) !== null) {
            return $refused;
        }

        return $this->linkCall(function (int $projectId, string $record, int $iid, string $event): void {
            $this->api->post($this->linkPath($projectId, $record, $iid), [], ['event' => $event]);
        }, $create ? 'record.survey.issued_new' : 'record.survey.issued');
    }

    /** POST …?action=revoke_link — `DELETE …/survey-link`, effective immediately (REQ-AUTH-040). */
    public function revokeLink(): Response
    {
        return $this->linkCall(function (int $projectId, string $record, int $iid, string $event): void {
            $this->api->delete($this->linkPath($projectId, $record, $iid), ['event' => $event]);
        }, 'record.survey.revoked');
    }

    /**
     * POST …?action=transfer — run one transfer field's copy instructions (REQ-UI-065,
     * REQ-API-165): the browser never calls the API directly (REQ-UI-002), and the Go
     * executor re-checks everything — target access at every written pair, both dictionaries
     * — whatever an earlier availability probe said. The flash names the record in the other
     * project that was created or updated; failures carry the API's own user line (REQ-UI-050).
     */
    public function transfer(): Response
    {
        $projectId = $this->projectIdFromPath();
        $record = $this->recordFromPath();
        $event = $this->request->field('event');
        $instrument = $this->request->field('instrument');
        $field = $this->request->field('field');
        $back = Response::redirect(self::recordUrl($projectId, $record, $event, $instrument));

        // The source event may be empty only for an event-less project; the names must be real.
        if (!self::isInstrumentName($instrument) || !self::isFieldName($field)
            || ($event !== '' && !self::isEventName($event))) {
            $this->flashDanger($this->invalidRequest(
                ...(!self::isInstrumentName($instrument) ? ['instrument'] : []),
                ...($event !== '' && !self::isEventName($event) ? ['event'] : []),
                ...(!self::isFieldName($field) ? ['field'] : [])
            ));

            return $back;
        }

        try {
            $result = $this->api->post('/api/v1/projects/' . $projectId . '/records/' . rawurlencode($record) . '/transfers',
                [], ['event' => $event, 'instrument' => $instrument, 'field' => $field]);
        } catch (ApiException $e) {
            $this->logger->info('transfer rejected', ['api_code' => $e->code(), 'status' => $e->status()]);
            $this->flashDanger($this->apiFailureMessage($e));

            return $back;
        }

        $project = (string) ($result['target_project'] ?? '');
        if ((string) ($result['target_record'] ?? '') === '') {
            $this->flashSuccess($this->i18n->t('record.transfer.project_done', [
                'project' => $project,
                'created' => !empty($result['created'])
                    ? $this->i18n->t('record.transfer.project_created')
                    : $this->i18n->t('record.transfer.project_exists'),
            ]));
        } else {
            $this->flashSuccess($this->i18n->t('record.transfer.done', [
                'project' => $project,
                'record' => (string) $result['target_record'],
            ]));
        }

        return $back;
    }

    // --- rendering ----------------------------------------------------------------------

    /**
     * Renders the record view; `$draft` and `$errors` carry a rejected submission back into
     * the form (the user's values, the API's per-field reasons).
     *
     * @param array<string, string>|null $draft
     * @param array<string, string>      $errors
     */
    private function renderRecord(?array $draft, array $errors): Response
    {
        $detail = $this->projectDetail();
        $permissions = $this->requireDataAccess($detail);
        $projectId = $this->projectIdOf($detail);
        $record = $this->recordFromPath();
        $base = '/api/v1/projects/' . $projectId;
        $mode = $this->projectMode($projectId);

        $instruments = self::byPosition(self::listOf($this->api->get($base . '/instruments')));
        $mapping = $this->mapping($projectId);
        $arms = self::structure($detail, $permissions, $mapping, $instruments);
        [$armNum, $event, $instrument] = $this->selection($arms);
        $status = $this->recordStates($projectId, $record);
        $exists = $status !== null;
        $uen = $event['unique_event_name'] ?? '';
        // A repeating instrument shows one instance at a time (REQ-UI-055): the requested one,
        // the first when none is named. Any other form has only its first.
        $repeats = $instrument !== null && in_array($uen, is_array($instrument['repeating_events'] ?? null)
            ? $instrument['repeating_events'] : [], true);
        $instance = $repeats ? max(1, self::postedInstance('1',
            $this->request->query('instance') ?: $this->request->field('instance'))) : 1;
        // Values of a further instance are keyed `<event>|<field>#<n>` (DataEntry::currentValues).
        $suffix = $instance > 1 ? '#' . $instance : '';

        // Opening a stored record is recorded before its values are shown (REQ-AUD-035,
        // REQ-API-167): one `record_read` entry naming the record and this displayed pair, no
        // value. An ApiException here ends the page at §3.4 instead — a read that could not be
        // recorded is never displayed, the order the token reveal keeps (REQ-AUD-033). Nothing is
        // recorded where the render holds nothing to disclose: a record that does not exist yet
        // (the new-participant form) or one with no instrument to show it on (REQ-AUD-004). The
        // pull through the data API stays in audit_record_views (REQ-AUD-013).
        if ($exists && $instrument !== null) {
            $this->api->post($base . '/records/' . rawurlencode($record) . '/read', [], array_filter([
                'event' => $uen,
                'instrument' => (string) $instrument['name'],
                'instance' => $instance > 1 ? (string) $instance : '',
            ], static fn (string $value): bool => $value !== ''));
        }

        $fields = [];
        if ($instrument !== null) {
            $fields = self::listOf($this->api->get($base . '/instruments/' . (int) $instrument['id'] . '/fields'));
        }
        // The record identifier is the first field of the earliest instrument with fields
        // (GD-8): show the record's name in that field, but never accept it as an edit here.
        [$identifierName, $identifierInstrument] = $this->identifierDetails($projectId, $instruments,
            $instrument === null ? [] : [(int) $instrument['id'] => $fields]);
        $identifier = $identifierInstrument !== 0 && $identifierInstrument === (int) ($instrument['id'] ?? 0)
            ? $identifierName : '';

        // A reason keyed on a name this render has no input for — a framing key the API names
        // (`event_name`, `form_name`, or the record identifier away from its own field), or a field of
        // another instrument or one the design dropped since this form was opened — would show
        // nowhere, leaving the page promising reasons it hides; it joins the general line beside
        // the form instead (§8.6; the survey page states the same rule in §8.8). Headers and
        // descriptions carry no error slot, so their names do not count as inputs here.
        $inputs = $identifier === '' ? [] : [$identifier];
        foreach ($fields as $field) {
            // A transfer button (REQ-UI-065) is no input either — its name never keys a value.
            if (in_array((string) ($field['field_type'] ?? ''), ['header', 'description', 'transfer'], true)) {
                continue;
            }
            $inputs[] = (string) ($field['field_name'] ?? '');
            foreach (DataEntry::valueNames($field) as $valueName) {
                $inputs[] = $valueName;
            }
        }
        $visible = array_flip($inputs);
        $general = (string) ($errors[''] ?? '');
        foreach (array_diff_key($errors, $visible) as $key => $reason) {
            if ($key === '') {
                continue; // the general line already carries itself
            }
            $line = $key . ': ' . $reason;
            $general = $general === '' ? $line : $general . '; ' . $line;
        }
        $errors = array_intersect_key($errors, $visible);
        if ($general !== '') {
            $errors[''] = $general;
        }

        // The values this render needs: the form's own fields at the selected event, and every
        // reference the field and instrument branching logic of this event reads (§8.4).
        $own = [];
        $refs = [];
        $ownNames = [];
        foreach ($fields as $field) {
            if (DataEntry::isEnterable($field) || ($field['field_type'] ?? '') === 'calculated') {
                foreach (DataEntry::valueNames($field) as $valueName) {
                    $own[] = $uen . '|' . $valueName . $suffix;
                    $ownNames[$uen . '|' . $valueName] = true;
                }
            }
            $refs = array_merge($refs, DataEntry::references((string) ($field['branching_logic'] ?? ''), $uen));
        }
        foreach ($event['instruments'] ?? [] as $candidate) {
            $refs = array_merge($refs, DataEntry::references((string) ($candidate['branching_logic'] ?? ''), $uen));
        }
        $outside = array_values(array_filter(array_unique($refs), static fn (string $key): bool => !isset($ownNames[$key])));

        // Piping (§8.2, REQ-UI-093): the references in this form's field texts. One with no event,
        // or with this event, that names a field of the form is the form's own — the page shows
        // it from the inputs. Every other one is read here with the page.
        $formFields = [];
        foreach ($fields as $field) {
            $formFields[(string) ($field['field_name'] ?? '')] = $field;
        }
        $pipeKeys = [];
        foreach ($fields as $field) {
            foreach (Piping::texts($field) as $text) {
                foreach (Piping::references($text) as $ref) {
                    $atEvent = $ref['event'] ?? $uen;
                    if ($atEvent !== $uen || Piping::fieldOf($formFields, $ref['field']) === null) {
                        $pipeKeys[$atEvent . '|' . $ref['field']] = true;
                    }
                }
            }
        }
        $dictionary = $this->referenceDictionary($projectId, array_merge($outside, array_keys($pipeKeys)));
        // A whole checkbox reads as its checked boxes, so its boxes are what is read.
        $pipeReads = [];
        foreach (array_keys($pipeKeys) as $key) {
            [$atEvent, $valueName] = explode('|', $key, 2);
            $field = Piping::fieldOf($dictionary['fields'], $valueName);
            if ($field === null) {
                continue; // names no field: the text keeps it as written
            }
            foreach ($valueName === ($field['field_name'] ?? '') ? DataEntry::valueNames($field) : [$valueName] as $read) {
                $pipeReads[] = $atEvent . '|' . $read;
            }
        }
        $values = $exists ? $this->currentValues($projectId, $record,
            array_values(array_unique(array_merge($own, $refs, $pipeReads)))) : [];
        $pipedOutside = [];
        foreach (array_keys($pipeKeys) as $key) {
            [$atEvent, $valueName] = explode('|', $key, 2);
            $field = Piping::fieldOf($dictionary['fields'], $valueName);
            if ($field !== null) {
                $pipedOutside[$key] = Piping::show($field, $valueName,
                    static fn (string $name): string => (string) ($values[$atEvent . '|' . $name] ?? ''),
                    fn (string $k): string => $this->i18n->t($k));
            }
        }

        $prefill = [];
        foreach ($fields as $field) {
            foreach (DataEntry::valueNames($field) as $valueName) {
                $prefill[$valueName] = $values[$uen . '|' . $valueName . $suffix] ?? '';
            }
        }
        // The form's own fields at this event are read from its inputs; the context carries
        // the rest — first instances everywhere else (REQ-VAL-045).
        $context = [];
        foreach ($outside as $key) {
            if (isset($values[$key])) {
                $context[$key] = $values[$key];
            }
        }

        $analysis = $mode === 'analysis';
        // Entry is decided on the selected pair, not on the arm (REQ-AUTH-069).
        $instrumentName = (string) ($instrument['name'] ?? '');
        $instances = $status['instances'] ?? [];
        $states = $status['states'] ?? [];
        $state = $states[$uen . '|' . $instrumentName] ?? 'no_data';
        if ($instance > 1) {
            $state = 'no_data';
            foreach ($instances[$uen . '|' . $instrumentName] ?? [] as [$n, $instanceState]) {
                if ($n === $instance) {
                    $state = $instanceState;
                }
            }
        }
        // The record's instrument table (§8.1, REQ-UI-082): the dashboard's markers for this one
        // record, its count read beside its states (REQ-API-180) — not for a record nothing has
        // stored yet, nor where there is no instrument to show. "+" in a repeating cell opens the
        // instance after the highest that holds anything (REQ-UI-055); offered where entry is.
        $counts = $exists && $instrument !== null ? $this->recordCounts($projectId, $record) : null;
        $table = self::instrumentTable($arms, $instruments, $status, $counts,
            static fn (string $atEvent, string $name, int $arm): bool => !$analysis && $permissions->canEditPair($atEvent, $name, $arm));
        $canEdit = !$analysis && $instrument !== null
            && $permissions->canEditPair($uen, $instrumentName, $armNum);
        $isSurvey = $instrument !== null && !empty($instrument['is_survey']);
        $iid = (int) ($instrument['id'] ?? 0);
        // Survey-link actions: survey-marked instruments, data access ≥ view_edit on this pair
        // (REQ-API-082). The report then says which of the three the link's state offers (§8.7,
        // REQ-UI-028) — reading it is free, so the view shows the state instead of remembering
        // that a button was pressed. A participant not stored yet has no link to report; getting
        // one stores it first, which analysis mode refuses like any import (REQ-UI-051/035).
        $canLink = $isSurvey && ($exists || !$analysis) && $permissions->canEditPair($uen, $instrumentName, $armNum);
        $link = !$canLink ? null : ($exists ? $this->linkReport($projectId, $record, $iid, $uen)
            : ['state' => 'none', 'url' => '', 'collected_at' => '']);

        // Transfer buttons (REQ-UI-065): one availability probe per render — the API answers
        // per transfer field whether this member may run it right now (REQ-API-166). The view
        // renders a button only where the probe says yes; anything else — no record yet, no
        // rights on the target, an unreadable answer — leaves the map empty and the button
        // absent rather than disabled (REQ-UI-003). The executing call re-checks everything.
        $transferAccess = [];
        if ($canEdit && $exists && $fields !== []) {
            foreach ($fields as $field) {
                if (($field['field_type'] ?? '') === 'transfer') {
                    try {
                        $probe = $this->api->get('/api/v1/projects/' . $projectId . '/records/'
                            . rawurlencode($record) . '/transfers', ['instrument' => $instrumentName]);
                        foreach (is_array($probe['transfers'] ?? null) ? $probe['transfers'] : [] as $status) {
                            if (is_array($status) && !empty($status['enabled'])) {
                                $transferAccess[(string) ($status['field_name'] ?? '')] = true;
                            }
                        }
                    } catch (ApiException $e) {
                        // Fail closed: a probe that cannot be read discloses nothing.
                        $this->logger->info('transfer availability failed', ['api_code' => $e->code(), 'status' => $e->status()]);
                    }
                    break; // one call covers every transfer field of this instrument
                }
            }
        }
        // Before the first save there is no record to probe: a member who may edit the form
        // sees each transfer button disabled, its tooltip saying to save first — the one
        // disabled state REQ-UI-065 allows. Saving reloads the form and the probe decides.
        $transferPending = [];
        if ($canEdit && !$exists) {
            foreach ($fields as $field) {
                if (($field['field_type'] ?? '') === 'transfer') {
                    $transferPending[(string) ($field['field_name'] ?? '')] = true;
                }
            }
        }

        return $this->renderSection($detail, 'project/record', 'record.title', [
            'record' => $record,
            'exists' => $exists,
            'recordUrl' => self::recordUrl($projectId, $record),
            'statusUrl' => '/projects/' . $projectId . '/record-status',
            'arms' => $arms,
            'armNum' => $armNum,
            'event' => $event,
            'instrument' => $instrument,
            'items' => DataEntry::layout($fields),
            'identifier' => $identifier,
            // How the identifier presents (REQ-UI-052): auto mode shows it as text, manual
            // mode as a read-only input — presentation only, never editable either way.
            'recordNaming' => (string) ($detail['record_naming'] ?? 'manual'),
            'prefill' => $prefill,
            'draft' => $draft,
            'errors' => $errors,
            'states' => $states,
            'state' => $state,
            // The record's instrument table (REQ-UI-082), and whether its counts failed to load
            // — the markers then show the states only, and the page says so (REQ-UI-081).
            'table' => $table,
            'countsFailed' => $exists && $instrument !== null && $counts === null,
            // Repeating (REQ-UI-055): whether this form is one instance of several, which one,
            // and the instances to switch between.
            'repeats' => $repeats,
            'instance' => $instance,
            'instanceList' => self::instancePills($instances[$uen . '|' . $instrumentName] ?? [], $instance),
            'analysis' => $analysis,
            'canEdit' => $canEdit,
            // Which of the three delete scopes this user may carry out (REQ-API-036/070).
            'deleteScopes' => !$analysis && $exists
                ? self::deleteScopes($permissions, $mapping, $armNum, $uen, $instrumentName, $repeats) : [],
            'isSurvey' => $isSurvey,
            'canLink' => $canLink,
            'link' => $link,
            // Transfer fields whose button may render (REQ-UI-065); empty map = no buttons.
            'transferAccess' => $transferAccess,
            // Transfer fields shown disabled because the record is not saved yet (REQ-UI-065).
            'transferPending' => $transferPending,
            'groups' => $permissions->projectAdmin && $exists ? self::listOf($this->api->get($base . '/data-access-groups')) : null,
            'patterns' => $this->patternsFor($fields),
            'formats' => self::DEFAULT_FORMATS,
            // Piping (REQ-UI-093): the display text of every reference outside the form.
            'piping' => ['event' => $uen, 'anyEvent' => false, 'outside' => $pipedOutside],
            'clientContext' => ['event' => $uen, 'values' => (object) $context,
                'boxes' => $dictionary['boxes'], 'choices' => (object) $dictionary['choices']],
            // The record view belongs to the Record Status Dashboard's entry of the left panel.
            'nav' => [
                'headingKey' => 'nav.project_sections',
                'items' => array_map(static fn (array $item): array => $item + ['active' => $item['key'] === 'record_status'],
                    Navigation::projectSections($projectId, $permissions)),
            ],
        ], ['scripts' => self::SCRIPTS, 'jsKeys' => self::JS_KEYS], $mode);
    }

    /**
     * The delete scopes the acting user really holds: the API removes an event's or a
     * record's values only when **every** pair in scope carries the delete right
     * (REQ-API-036/070), so a control that would come back 403 is absent rather than
     * offered (REQ-UI-003). The instrument scope names exactly one pair; the wider ones
     * walk the unfiltered mapping, because values may exist on a pair this member cannot
     * read — and those hold the whole delete back.
     *
     * @param array<int, array<string, list<string>>> $mapping arm_num => instrument => events
     * @return list<string> any subset of instrument (or instance) / event / record, in that order
     */
    private static function deleteScopes(Permissions $permissions, array $mapping,
        int $armNum, string $uen, string $instrumentName, bool $repeats = false): array
    {
        if ($instrumentName !== '' && $permissions->canDeleteValues($uen, $instrumentName, $armNum)) {
            // A repeating instrument's form is one instance: deleting it deletes that instance
            // (REQ-UI-055); the event scope still takes all of them.
            $scopes = [$repeats ? 'instance' : 'instrument'];
        } else {
            $scopes = [];
        }

        $eventPairs = 0;
        $eventHeld = true;
        $projectPairs = 0;
        $projectHeld = true;
        foreach ($mapping as $arm => $byInstrument) {
            foreach ($byInstrument as $name => $events) {
                foreach ($events as $event) {
                    $held = $permissions->canDeleteValues((string) $event, (string) $name, (int) $arm);
                    $projectPairs++;
                    $projectHeld = $projectHeld && $held;
                    if ((string) $event === $uen) {
                        $eventPairs++;
                        $eventHeld = $eventHeld && $held;
                    }
                }
            }
        }
        if ($eventPairs > 0 && $eventHeld) {
            $scopes[] = 'event';
        }
        if ($projectPairs > 0 && $projectHeld) {
            $scopes[] = 'record';
        }

        return $scopes;
    }

    /**
     * The (arm, event, instrument) the form shows: the requested ones when they name a mapped
     * pair the member may read, otherwise the first event — of the requested arm, when one is
     * named (a new participant opened from the dashboard) — that has an instrument, and its
     * first instrument. A re-render after a rejected save reads the pair from the body.
     *
     * @param list<array<string, mixed>> $arms
     * @return array{0: int, 1: array<string, mixed>|null, 2: array<string, mixed>|null}
     */
    private function selection(array $arms): array
    {
        $wantEvent = $this->request->query('event') ?: $this->request->field('event');
        $wantInstrument = $this->request->query('instrument') ?: $this->request->field('instrument');
        $wantArm = (int) $this->request->query('arm');

        $fallback = null;
        foreach ($arms as $arm) {
            foreach ($arm['events'] as $event) {
                if ($event['unique_event_name'] === $wantEvent) {
                    return [$arm['arm_num'], $event, self::pickInstrument($event, $wantInstrument)];
                }
                $preferred = $wantArm === 0 || $wantArm === $arm['arm_num'];
                if ($event['instruments'] !== [] && ($fallback === null || (!$fallback[3] && $preferred))) {
                    $fallback = [$arm['arm_num'], $event, $event['instruments'][0], $preferred];
                }
            }
        }
        if ($fallback !== null) {
            return [$fallback[0], $fallback[1], self::pickInstrument($fallback[1], $wantInstrument)];
        }
        $first = $arms[0]['events'][0] ?? null;

        return [(int) ($arms[0]['arm_num'] ?? 0), $first, null];
    }

    /** @param array<string, mixed> $event */
    private static function pickInstrument(array $event, string $name): ?array
    {
        foreach ($event['instruments'] as $instrument) {
            if (($instrument['name'] ?? '') === $name) {
                return $instrument;
            }
        }

        return $event['instruments'][0] ?? null;
    }

    /**
     * This record's completion states from the record-status read (§4.13), keyed
     * `<event>|<instrument>` — the first instance's — with a repeating instrument's instances
     * as `[instance, state]` pairs under the same key (REQ-API-156); or null when the read does
     * not list the record: it has not been stored yet (a new participant, §6.3) or is outside
     * the member's group.
     *
     * @return array{states: array<string, string>, instances: array<string, list<array{0: int, 1: string}>>}|null
     */
    private function recordStates(int $projectId, string $record): ?array
    {
        // The record's own row (REQ-API-180): opening one record never reads the whole project.
        foreach ($this->api->get('/api/v1/projects/' . $projectId . '/record-status', ['record' => $record]) as $row) {
            if (!is_array($row) || (string) ($row['record_id'] ?? '') !== $record) {
                continue;
            }
            $states = [];
            $instances = [];
            foreach ((is_array($row['events'] ?? null) ? $row['events'] : []) as $event) {
                foreach ((is_array($event['instruments'] ?? null) ? $event['instruments'] : []) as $instrument) {
                    $key = (string) ($event['unique_event_name'] ?? '') . '|' . (string) ($instrument['name'] ?? '');
                    $states[$key] = (string) ($instrument['state'] ?? 'no_data');
                    if (is_array($instrument['instances'] ?? null)) {
                        $instances[$key] = RecordStatusController::instanceStates($instrument['instances']);
                    }
                }
            }

            return ['states' => $states, 'instances' => $instances];
        }

        return null;
    }

    /**
     * This record's completeness count from its own row of the count read (REQ-API-171/180):
     * `[filled, visible]` per `<event>|<instrument>` cell the read lists, and a repeating cell's
     * instances by number; null when the read fails — the table then shows the states only and
     * says so (REQ-UI-081) — and empty when it does not list the record. Like the read, it
     * carries no value.
     *
     * @return array{cells: array<string, array{0: int, 1: int}>, instances: array<string, array<int, array{0: int, 1: int}>>}|null
     */
    private function recordCounts(int $projectId, string $record): ?array
    {
        try {
            $rows = $this->api->get('/api/v1/projects/' . $projectId . '/record-completeness', ['record' => $record]);
        } catch (ApiException $e) {
            $this->logger->info('record completeness unavailable', ['api_code' => $e->code(), 'status' => $e->status()]);

            return null;
        }
        $cells = [];
        $instances = [];
        foreach (self::listOf($rows) as $row) {
            if ((string) ($row['record_id'] ?? '') !== $record) {
                continue;
            }
            foreach (self::listOf($row['events'] ?? null) as $event) {
                foreach (self::listOf($event['instruments'] ?? null) as $instrument) {
                    $key = (string) ($event['unique_event_name'] ?? '') . '|' . (string) ($instrument['name'] ?? '');
                    $cells[$key] = [max(0, (int) ($instrument['filled'] ?? 0)), max(0, (int) ($instrument['visible'] ?? 0))];
                    foreach (RecordStatusController::instanceCounts(is_array($instrument['instances'] ?? null)
                        ? $instrument['instances'] : []) as [$n, $filled, $visible]) {
                        $instances[$key][$n] = [$filled, $visible];
                    }
                }
            }
        }

        return ['cells' => $cells, 'instances' => $instances];
    }

    /**
     * The record's instrument table (§8.1, REQ-UI-082): the columns — every event of the
     * structure that has an instrument, in its arm and event order — and a row per instrument
     * mapped and readable at one of them, in position order, with a cell per column. A cell is
     * null where the instrument is not at that event; otherwise it holds the pair's state and
     * its markers as the dashboard's cell draws them (record-status.js) — one for the pair, or
     * one per instance the read lists for a repeating pair (the first MAX_MARKERS, the rest
     * counted in `more`; instance 1 alone when none is listed) — and in `add` the instance after
     * the highest where "+" is offered (REQ-UI-055).
     *
     * A marker's count is `[filled, visible]` as the count read lists it, `[0, 0]` for a cell it
     * leaves out — none of its counted fields holds a value — and null when there is no count:
     * the record is not stored yet, or the read failed.
     *
     * @param list<array<string, mixed>> $arms        DataEntryController::structure
     * @param list<array<string, mixed>> $instruments in position order
     * @param array{states: array<string, string>, instances: array<string, list<array{0: int, 1: string}>>}|null $status
     * @param array{cells: array<string, array{0: int, 1: int}>, instances: array<string, array<int, array{0: int, 1: int}>>}|null $counts
     * @param callable(string, string, int): bool $canAdd whether "+" is offered on (event, instrument, arm)
     * @return array{columns: list<array<string, mixed>>, rows: list<array{instrument: array<string, mixed>, repeats: bool, cells: list<array<string, mixed>|null>}>}
     */
    public static function instrumentTable(array $arms, array $instruments, ?array $status, ?array $counts, callable $canAdd): array
    {
        $columns = [];
        foreach ($arms as $arm) {
            foreach ($arm['events'] as $event) {
                if ($event['instruments'] !== []) {
                    $columns[] = ['unique_event_name' => (string) $event['unique_event_name'],
                        'event_name' => (string) $event['event_name'], 'arm_num' => (int) $arm['arm_num'],
                        'arm_name' => (string) $arm['name'],
                        'mapped' => array_column($event['instruments'], null, 'name')];
                }
            }
        }

        $rows = [];
        foreach ($instruments as $instrument) {
            $name = (string) ($instrument['name'] ?? '');
            $cells = [];
            $repeatsSomewhere = false;
            foreach ($columns as $column) {
                $uen = $column['unique_event_name'];
                if (!isset($column['mapped'][$name])) {
                    $cells[] = null;
                    continue;
                }
                $repeats = in_array($uen, is_array($instrument['repeating_events'] ?? null) ? $instrument['repeating_events'] : [], true);
                $repeatsSomewhere = $repeatsSomewhere || $repeats;
                $cells[] = self::tableCell($uen . '|' . $name, $repeats, $status, $counts,
                    $repeats && $canAdd($uen, $name, $column['arm_num']));
            }
            if (array_filter($cells) !== []) {
                $rows[] = ['instrument' => $instrument, 'repeats' => $repeatsSomewhere, 'cells' => $cells];
            }
        }

        return ['columns' => array_map(static function (array $column): array {
            unset($column['mapped']);

            return $column;
        }, $columns), 'rows' => $rows];
    }

    /**
     * One mapped cell of the instrument table (instrumentTable).
     *
     * @param array{states: array<string, string>, instances: array<string, list<array{0: int, 1: string}>>}|null $status
     * @param array{cells: array<string, array{0: int, 1: int}>, instances: array<string, array<int, array{0: int, 1: int}>>}|null $counts
     * @return array{state: string, repeats: bool, markers: list<array{instance: int, state: string, count: array{0: int, 1: int}|null}>, more: int, add: int|null}
     */
    private static function tableCell(string $key, bool $repeats, ?array $status, ?array $counts, bool $offerAdd): array
    {
        $known = static fn (string $state): string => in_array($state, DataEntry::STATES, true) ? $state : 'no_data';
        // A first instance's count is the cell's; a further one's its own (record-status.js countOf).
        $countOf = static fn (int $n): ?array => $counts === null ? null
            : (($n > 1 ? ($counts['instances'][$key][$n] ?? null) : ($counts['cells'][$key] ?? null)) ?? [0, 0]);
        $state = $known((string) ($status['states'][$key] ?? 'no_data'));
        if (!$repeats) {
            return ['state' => $state, 'repeats' => false,
                'markers' => [['instance' => 0, 'state' => $state, 'count' => $countOf(1)]], 'more' => 0, 'add' => null];
        }

        $listed = $status['instances'][$key] ?? [];
        $shown = $listed !== [] ? $listed : [[1, 'no_data']];
        $markers = [];
        foreach (array_slice($shown, 0, self::MAX_MARKERS) as [$n, $instanceState]) {
            $markers[] = ['instance' => (int) $n, 'state' => $known((string) $instanceState), 'count' => $countOf((int) $n)];
        }
        $top = 0;
        foreach ($listed as [$n]) {
            $top = max($top, (int) $n);
        }

        return ['state' => $state, 'repeats' => true, 'markers' => $markers,
            'more' => max(0, count($shown) - self::MAX_MARKERS), 'add' => $offerAdd ? $top + 1 : null];
    }

    /**
     * The instance pills of a repeating instrument's form (REQ-UI-055): every instance that
     * holds something, the first one when none does, and the open one — a new instance has no
     * state yet — in ascending order.
     *
     * @param list<array{0: int, 1: string}> $listed
     * @return list<array{instance: int, state: string, current: bool}>
     */
    public static function instancePills(array $listed, int $current): array
    {
        $pills = [];
        foreach ($listed as [$n, $state]) {
            $pills[$n] = $state;
        }
        $pills += [1 => 'no_data'];
        $pills += [$current => 'no_data'];
        ksort($pills);
        $out = [];
        foreach ($pills as $n => $state) {
            $out[] = ['instance' => $n, 'state' => $state, 'current' => $n === $current];
        }

        return $out;
    }

    /**
     * Current values for the wanted `<event>|<field>` keys (§8.3), from the record history read
     * most-recent-first. The history is not narrowed by instrument or event: branching may
     * read values of other instruments and events, and the API filters within the
     * record-scoped page, so the filter would not make the walk any shorter.
     *
     * @param list<string> $wanted
     * @return array<string, string>
     */
    private function currentValues(int $projectId, string $record, array $wanted): array
    {
        $path = '/api/v1/projects/' . $projectId . '/records/' . rawurlencode($record) . '/history';
        $walk = DataEntry::currentValues(function (?string $cursor) use ($path): array {
            $query = ['order' => 'newest', 'limit' => (string) DataEntry::HISTORY_PAGE];
            if ($cursor !== null) {
                $query['cursor'] = $cursor;
            }

            return $this->api->get($path, $query);
        }, $wanted);
        if ($walk['truncated']) {
            // Values older than the walk's ceiling would show as empty: say so in the log, where
            // an operator measuring §12 rule 14 will look.
            $this->logger->warn('record history walk truncated', ['project' => $projectId, 'pages' => DataEntry::HISTORY_MAX_PAGES]);
        }

        return $walk['values'];
    }

    /**
     * Advisory patterns for registry validation types on this form (§8.2, REQ-VAL-002) —
     * read only when a field uses one; the API remains the authority.
     *
     * @param list<array<string, mixed>> $fields
     * @return array<string, string>
     */
    private function patternsFor(array $fields): array
    {
        $needed = false;
        foreach ($fields as $field) {
            if (DataEntry::isEnterable($field) && !in_array((string) ($field['validation_type'] ?? ''), self::BUILTIN_TYPES, true)) {
                $needed = true;
            }
        }
        if (!$needed) {
            return [];
        }

        $patterns = [];
        foreach ($this->api->get('/api/v1/validationTypes') as $type) {
            if (is_array($type) && empty($type['builtin']) && is_string($type['regex'] ?? null) && isset($type['name'])) {
                $patterns[(string) $type['name']] = $type['regex'];
            }
        }

        return $patterns;
    }

    // --- helpers ------------------------------------------------------------------------

    /**
     * Sets or clears the user's completion assignment when the dropdown changed (§8.5,
     * REQ-UI-036):
     * "unverified" or "finished" sets that state; leaving either for a derived state clears
     * it, after which record-status derives no data / some data from the values
     * (REQ-API-110). Moving between the two derived states is not an assignment and makes no
     * call.
     */
    private function applyCompletion(int $projectId, string $record, string $event, int $iid, int $instance = 0): void
    {
        $now = $this->request->field('completion');
        $was = $this->request->field('completion_was');
        $assigns = in_array($now, DataEntry::ASSIGNED_STATES, true);
        if ($iid === 0 || !in_array($now, DataEntry::STATES, true) || $now === $was
            || (!$assigns && !in_array($was, DataEntry::ASSIGNED_STATES, true))) {
            return;
        }

        try {
            $this->api->put('/api/v1/projects/' . $projectId . '/records/' . rawurlencode($record)
                . '/events/' . rawurlencode($event) . '/instruments/' . $iid . '/completion',
                ['state' => $assigns ? $now : 'unfinished']
                    + ($instance > 0 ? ['instance' => $instance] : []));
        } catch (ApiException $e) {
            $this->logger->info('completion change rejected', ['api_code' => $e->code(), 'status' => $e->status()]);
            $this->flashDanger($this->apiFailureMessage($e));
        }
    }

    /**
     * The value-carrying fields of one instrument for a scoped delete: every field that holds
     * values (calculated ones included), but not the record identifier.
     *
     * @return list<string>
     */
    private function instrumentValueFields(int $projectId, int $iid): array
    {
        $base = '/api/v1/projects/' . $projectId;
        $first = self::byPosition(self::listOf($this->api->get($base . '/instruments')))[0]['id'] ?? 0;
        $fields = self::listOf($this->api->get($base . '/instruments/' . $iid . '/fields'));

        $names = [];
        foreach ($fields as $i => $field) {
            if ($iid === (int) $first && $i === 0) {
                continue; // the record identifier (GD-8) stays with the participant
            }
            if (DataEntry::isEnterable($field) || ($field['field_type'] ?? '') === 'calculated') {
                $names[] = (string) $field['field_name'];
            }
        }

        return $names;
    }

    /**
     * The record identifier's name and instrument (GD-8), using fields already fetched for the
     * selected instrument where possible. An empty earlier instrument is skipped.
     *
     * @param list<array<string, mixed>> $instruments
     * @param array<int, list<array<string, mixed>>> $knownFields
     * @return array{string, int}
     */
    private function identifierDetails(int $projectId, array $instruments, array $knownFields = []): array
    {
        $base = '/api/v1/projects/' . $projectId;
        foreach (self::byPosition($instruments) as $instrument) {
            $iid = (int) ($instrument['id'] ?? 0);
            if ($iid === 0) {
                continue;
            }
            $fields = $knownFields[$iid] ?? self::listOf($this->api->get($base . '/instruments/' . $iid . '/fields'));
            if (isset($fields[0]['field_name'])) {
                return [(string) $fields[0]['field_name'], $iid];
            }
        }

        return ['', 0];
    }

    /**
     * The record identifier's field name under which an import row carries the record name
     * (§3.7.1); '' while the project has no fields yet.
     */
    private function identifierName(int $projectId): string
    {
        $base = '/api/v1/projects/' . $projectId;
        [$name] = $this->identifierDetails($projectId, self::listOf($this->api->get($base . '/instruments')));

        return $name;
    }

    /**
     * The import row's record key: the record name under the identifier's own field name. A
     * project without fields has no such key, and the API names the missing identifier.
     *
     * @return array<string, string>
     */
    private static function identifierKey(string $identifier, string $record): array
    {
        return $identifier === '' ? [] : [$identifier => $record];
    }

    /** One survey-link call, then back to the instrument it was made for. */
    private function linkCall(callable $call, string $successKey): Response
    {
        $projectId = $this->projectIdFromPath();
        $record = $this->recordFromPath();
        $iid = $this->objectId('iid');
        $event = $this->request->field('event');
        $back = Response::redirect(self::recordUrl($projectId, $record,
            $event, $this->request->field('instrument')));

        try {
            $call($projectId, $record, $iid, $event);
        } catch (ApiException $e) {
            $this->logger->info('survey link call rejected', ['api_code' => $e->code(), 'status' => $e->status()]);
            $this->flashDanger($this->apiFailureMessage($e));

            return $back;
        }
        if ($successKey !== '') {
            $this->flashSuccess($this->i18n->t($successKey, ['record' => $record]));
        }

        return $back;
    }

    /**
     * Stores a participant the record view opened but nothing has saved yet, so that its survey
     * link has a record to belong to (REQ-UI-051). It is the import a save of the empty form
     * sends — the record identifier alone, at the selected event (GD-8) — which creates the
     * record in the member's active data access group and audits it like any first save
     * (REQ-API-033/093). Answers the redirect that ends the request when the import was
     * refused, so no link is issued for a record that is not there; null once it is stored.
     */
    private function storeForLink(): ?Response
    {
        $projectId = $this->projectIdFromPath();
        $record = $this->recordFromPath();
        $event = $this->request->field('event');
        $instrument = $this->request->field('instrument');
        $back = Response::redirect(self::recordUrl($projectId, $record, $event, $instrument));

        if (!self::isEventName($event) || !self::isInstrumentName($instrument)) {
            $this->flashDanger($this->invalidRequest(
                ...(self::isEventName($event) ? [] : ['event']),
                ...(self::isInstrumentName($instrument) ? [] : ['instrument'])
            ));

            return $back;
        }

        try {
            $row = self::identifierKey($this->identifierName($projectId), $record)
                + ['form_name' => $instrument, 'event_name' => $event];
            $result = $this->dataCall($projectId, ['content' => 'record', 'action' => 'import', 'data' => [$row]]);
        } catch (ApiException $e) {
            $this->flashDanger($this->dataApiFailure($e));

            return $back;
        }

        $outcome = is_array($result[0] ?? null) ? $result[0] : [];
        $code = (int) ($outcome['import_record_id'] ?? 0);
        if ($code !== 1 && $code !== 2) {
            // The row-level reasons, as a save shows them beside its fields (§8.6).
            $this->flashDanger($this->i18n->t('record.survey.store_failed', ['record' => $record,
                'reason' => implode('; ', DataEntry::importErrors((string) ($outcome['import_form_name'] ?? '')))]));

            return $back;
        }

        return null;
    }

    private function linkPath(int $projectId, string $record, int $iid): string
    {
        return '/api/v1/projects/' . $projectId . '/records/' . rawurlencode($record) . '/instruments/' . $iid . '/survey-link';
    }

    /**
     * The link of one (record, survey instrument, event) and its state — `none`, `live`,
     * `submitted` or `revoked` (REQ-API-082). Reporting mints nothing, which is what lets the
     * record view read it on every render: a link is spent by a submission, not by being looked
     * at (REQ-API-145/146).
     *
     * @return array{state: string, url: string, collected_at: string}
     */
    private function linkReport(int $projectId, string $record, int $iid, string $event): array
    {
        $answer = $this->api->get($this->linkPath($projectId, $record, $iid), ['event' => $event]);
        // One of the four states §4.17 defines; anything else renders as "never issued", because
        // the view picks its message by state and an unknown word there would be a page error.
        $state = (string) ($answer['state'] ?? 'none');

        return [
            'state' => in_array($state, ['none', 'live', 'submitted', 'revoked'], true) ? $state : 'none',
            // The URL arrives only while the link is live; a spent one has nothing to copy.
            'url' => (string) ($answer['url'] ?? ''),
            'collected_at' => (string) ($answer['collected_at'] ?? ''),
        ];
    }

    /**
     * An event's unique name as the forms carry it: up to 100 characters of `[A-Za-z0-9_]`.
     */
    private static function isEventName(string $value): bool
    {
        return preg_match('/^[A-Za-z0-9_]{1,100}$/', $value) === 1;
    }

    /** An instrument name follows the designer/import contract (REQ-DB-011). */
    private static function isInstrumentName(string $value): bool
    {
        return strlen($value) <= 255
            && trim($value) !== ''
            && preg_match('/^[A-Za-z0-9_ ]+$/', $value) === 1;
    }

    /** Field names retain the data-dictionary syntax (REQ-DB-013). */
    private static function isFieldName(string $value): bool
    {
        return preg_match('/^[a-z0-9_]{1,100}$/', $value) === 1;
    }
}
