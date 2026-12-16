<?php
// The assistant's toolset (AI_Assistant_Design.md §3, REQ-AI-008/009): every tool maps 1:1 onto
// a call the page controllers already make — the assistant adds no new write path to the API.
// Each definition carries the mode gate (`read` | `write`), checked here before execution
// (REQ-AI-006): the session's read-only flag is enforced at this dispatcher, never only in what
// the browser is shown. A tool result is always an MCP result object — API failures come back as
// `isError` results carrying the API's stable code so the model can see and re-plan, never as
// stack details (REQ-CFG-005).

declare(strict_types=1);

namespace Clara\Mcp;

use Clara\ApiClient;
use Clara\ApiException;
use Clara\Logger;
use Clara\Session;

final class Tools
{
    /** Rows an export-style tool hands to the model at most (design §3: bounded for context). */
    private const ROW_CAP = 200;

    /** Rows a statistics tool reads through at most. */
    private const STATS_ROW_CAP = 50_000;

    /** Project names a failed name lookup lists, so the model can pick one without another call. */
    private const ROSTER_CAP = 20;

    /** Rows one `create_records` call may import (the data API's own limit is respected too). */
    private const IMPORT_CAP = 500;

    /**
     * The attributes `create_project` knows, in the order §4.5 lists them and with
     * `project_name` first: this is `POST /api/v1/projects`' own whitelist
     * (`RejectUnknownAttrs`), restated here so an invented argument is refused by name before
     * anything is written (REQ-AI-015).
     */
    private const PROJECT_ATTRS = [
        'project_name', 'organization', 'pi_name', 'pi_email', 'dm_name', 'dm_email',
        'rek_number', 'rek_start_date', 'rek_end_date', 'start_date', 'end_date',
        'participant_names', 'record_naming', 'description',
    ];

    /**
     * @param bool $writesAllowed the installation's `ASSISTANT_ALLOW_WRITE` (REQ-AI-017): false
     *                            refuses every write tool before the session flag is consulted
     */
    public function __construct(
        private readonly ApiClient $api,
        private readonly Logger $logger,
        private readonly bool $writesAllowed = true
    ) {}

    /**
     * The tools `tools/list` offers: all of them, or only the read tools when the installation
     * switched writes off (REQ-AI-017). Offering is not permitting — `call()` gates either way.
     *
     * @return list<array<string, mixed>>
     */
    public function offered(): array
    {
        if ($this->writesAllowed) {
            return $this->definitions();
        }

        return array_values(array_filter(
            $this->definitions(),
            static fn (array $definition): bool => $definition['x_mode'] !== 'write'
        ));
    }

    /**
     * The MCP tool definitions for `tools/list`. Descriptions are written to steer a small
     * tool-calling model: what the tool answers, and what its arguments mean.
     *
     * @return list<array<string, mixed>>
     */
    public function definitions(): array
    {
        // Every per-project tool takes the project either way: by the name the administrator used,
        // which the model has from the question, or by the id an earlier result gave it. Neither is
        // `required` in the schema — one of the two is, which projectId() enforces and says.
        $project = [
            'project_id' => ['type' => 'integer', 'description' => 'Numeric project id, from list_projects or an earlier result'],
            'project_name' => ['type' => 'string', 'description' => 'The project\'s name, instead of project_id'],
        ];

        return [
            $this->def('list_projects', 'List every project the administrator can see: id, name, organization and record/instrument/field counts.', [], 'read', []),
            $this->def('get_project_setup', 'One project\'s structure: mode, arms with their events (unique_event_name identifies an event), instruments (id, name, is_survey, repeating_events) and the instrument-to-event mapping per arm.', [
                ...$project,
            ], 'read', []),
            $this->def('get_record_status', 'The Record Status Dashboard of a project: one row per record with each instrument\'s completion. Rows are capped; the result says when truncated.', [
                ...$project,
            ], 'read', []),
            $this->def('export_records', 'Export data rows of a project (REDCap semantics): pick fields by field_name, optionally one event. Returns up to 200 rows.', [
                ...$project,
                'fields' => ['type' => 'array', 'items' => ['type' => 'string'], 'description' => 'field_name values to export'],
                'event' => ['type' => 'string', 'description' => 'Optional unique_event_name filter'],
            ], 'read', ['fields']),
            $this->def('marginal_stats', 'Marginal distribution of one field across all records: value counts and shares; for numeric fields also n, mean, SD, min, max and histogram bins.', [
                ...$project,
                'field' => ['type' => 'string', 'description' => 'field_name to summarise'],
                'event' => ['type' => 'string', 'description' => 'Optional unique_event_name filter'],
            ], 'read', ['field']),
            $this->def('ttest', 'Welch two-sample t-test: compares a numeric value_field between the two groups formed by group_field (must have exactly two distinct values). Missing values are skipped.', [
                ...$project,
                'value_field' => ['type' => 'string'],
                'group_field' => ['type' => 'string'],
                'event' => ['type' => 'string', 'description' => 'Optional unique_event_name filter'],
            ], 'read', ['value_field', 'group_field']),
            // First of the write tools because it produces the project every other write acts on
            // (REQ-AI-015). One call, one project: a request for five projects is five confirmations.
            $this->def('create_project', 'Create a project. Only project_name is required; the answer carries the new project id. The other write tools then take that id as project_id, or the same name as project_name. A new project opens with arm_num 1, one event "baseline_arm_1" and one instrument named "instrument".', [
                'project_name' => ['type' => 'string', 'description' => 'Project name; must not exist yet'],
                'organization' => ['type' => 'string'],
                'pi_name' => ['type' => 'string', 'description' => 'Principal investigator, full name'],
                'pi_email' => ['type' => 'string'],
                'dm_name' => ['type' => 'string', 'description' => 'Data manager, full name'],
                'dm_email' => ['type' => 'string'],
                'rek_number' => ['type' => 'string', 'description' => 'Ethics committee reference'],
                'rek_start_date' => ['type' => 'string', 'description' => 'YYYY-MM-DD'],
                'rek_end_date' => ['type' => 'string', 'description' => 'YYYY-MM-DD'],
                'start_date' => ['type' => 'string', 'description' => 'YYYY-MM-DD'],
                'end_date' => ['type' => 'string', 'description' => 'YYYY-MM-DD'],
                'participant_names' => ['type' => 'string', 'description' => 'Record identifier pattern, e.g. "MOBA[0-9][0-9][0-9]"'],
                'record_naming' => ['type' => 'string', 'enum' => ['auto', 'manual'], 'description' => 'How record ids are assigned; manual when omitted'],
                'description' => ['type' => 'string', 'description' => 'Free-text description of the study; may span several lines'],
            ], 'write', ['project_name']),
            $this->def('create_records', 'Create or update records in bulk (REDCap import semantics): each object holds the record id field plus any field values. Up to 500 rows per call.', [
                ...$project,
                'records' => ['type' => 'array', 'items' => ['type' => 'object', 'additionalProperties' => true]],
            ], 'write', ['records']),
            $this->def('add_event', 'Add an event to an arm (Setup): arm_num plus a readable event_name.', [
                ...$project,
                'arm_num' => ['type' => 'integer'],
                'event_name' => ['type' => 'string'],
            ], 'write', ['arm_num', 'event_name']),
            $this->def('add_instrument', 'Add an instrument by name to a project (Design).', [
                ...$project,
                'name' => ['type' => 'string'],
            ], 'write', ['name']),
            $this->def('set_instrument_survey', 'Turn the survey flag of an instrument on or off (Design).', [
                ...$project,
                'instrument_id' => ['type' => 'integer'],
                'is_survey' => ['type' => 'boolean'],
            ], 'write', ['instrument_id', 'is_survey']),
            $this->def('set_instrument_repeatable', 'Set which events an instrument repeats in (empty list turns repeating off).', [
                ...$project,
                'instrument_id' => ['type' => 'integer'],
                'events' => ['type' => 'array', 'items' => ['type' => 'string'], 'description' => 'unique_event_name values'],
            ], 'write', ['instrument_id', 'events']),
            $this->def('assign_instruments_to_events', 'Replace one arm\'s instrument-to-event mapping: object of instrument name to list of unique_event_name.', [
                ...$project,
                'arm_num' => ['type' => 'integer'],
                'mapping' => ['type' => 'object', 'additionalProperties' => ['type' => 'array', 'items' => ['type' => 'string']]],
            ], 'write', ['arm_num', 'mapping']),
        ];
    }

    /**
     * Execute one tool call. The write-mode gate is this method's first act on a `write` tool
     * (REQ-AI-006); everything after it runs as the acting administrator through the same API
     * client every page uses, so the API's own permission checks and audit trail apply unchanged.
     *
     * @param array<string, mixed> $args
     * @return array{content: list<array<string, mixed>>, structuredContent?: array<string, mixed>, isError?: bool}
     */
    public function call(string $name, array $args): array
    {
        $definition = null;
        foreach ($this->definitions() as $candidate) {
            if ($candidate['name'] === $name) {
                $definition = $candidate;
                break;
            }
        }
        if ($definition === null) {
            return self::failure('unknown_tool', 'There is no tool named "' . $name . '".');
        }

        if ($definition['x_mode'] === 'write' && !$this->writesAllowed) {
            return self::failure('writes_disabled',
                'Changes through the assistant are switched off on this installation (ASSISTANT_ALLOW_WRITE=0), so this change was refused. Tell the administrator to make it in CLARA directly.');
        }
        if ($definition['x_mode'] === 'write' && !Session::assistantWriteMode()) {
            return self::failure('read_only',
                'The assistant session is in read-only mode, so this change was refused. Ask the administrator to enable read-write mode on the Assistant page first.');
        }

        try {
            return match ($name) {
                'list_projects' => $this->listProjects(),
                'get_project_setup' => $this->getProjectSetup($args),
                'get_record_status' => $this->getRecordStatus($args),
                'export_records' => $this->exportRecords($args),
                'marginal_stats' => $this->marginalStats($args),
                'ttest' => $this->ttest($args),
                'create_project' => $this->createProject($args),
                'create_records' => $this->createRecords($args),
                'add_event' => $this->addEvent($args),
                'add_instrument' => $this->addInstrument($args),
                'set_instrument_survey' => $this->setInstrumentSurvey($args),
                'set_instrument_repeatable' => $this->setInstrumentRepeatable($args),
                'assign_instruments_to_events' => $this->assignInstrumentsToEvents($args),
                default => self::failure('unknown_tool', 'unreachable'),
            };
        } catch (ApiException $e) {
            // The API's stable code travels to the model; its human-readable message is safe to
            // show (it names rejected attributes, never internals).
            $this->logger->info('assistant tool refused by api', [
                'tool' => $name, 'api_code' => $e->code(), 'status' => $e->status(),
            ]);

            $message = $e->getMessage() !== '' ? $e->getMessage() : $e->code();
            // A small model guesses project ids (seen live: 123 for a project it knew only by
            // name) and, told only "not found", gives up instead of looking the id up. The result
            // says where the id comes from, so the next round can recover.
            if ($e->code() === 'not_found' && isset($args['project_id'])) {
                $message .= ' — there may be no project ' . json_encode($args['project_id']) . '.'
                    . ' Call this tool again with the project\'s name as project_name instead, or call list_projects to find its id.';
            }

            return self::failure($e->code(), $message);
        } catch (ToolFailure $e) {
            return self::failure($e->failureCode(), $e->getMessage());
        } catch (\InvalidArgumentException $e) {
            return self::failure('invalid_request', $e->getMessage());
        }
    }

    // --- read tools (REQ-AI-008) -----------------------------------------------------------

    /** @return array<string, mixed> */
    private function listProjects(): array
    {
        $rows = [];
        foreach (self::rowsOf($this->api->get('/api/v1/projects')) as $project) {
            $rows[] = [
                'id' => (int) ($project['id'] ?? 0),
                'name' => (string) ($project['project_name'] ?? ''),
                'organization' => (string) ($project['organization'] ?? ''),
                'records' => (int) ($project['record_count'] ?? 0),
                'instruments' => (int) ($project['instrument_count'] ?? 0),
                'fields' => (int) ($project['field_count'] ?? 0),
            ];
        }

        return self::success(
            count($rows) . ' project(s): ' . implode('; ', array_map(static fn (array $r): string => $r['id'] . ' ' . $r['name'], $rows)),
            ['display' => 'table', 'columns' => ['id', 'name', 'organization', 'records', 'instruments', 'fields'], 'rows' => $rows]
        );
    }

    /** @return array<string, mixed> */
    private function getProjectSetup(array $args): array
    {
        $projectId = $this->projectId($args);
        $base = '/api/v1/projects/' . $projectId;

        $detail = $this->api->get($base);
        $arms = self::rowsOf($this->api->get($base . '/arms'));
        $instruments = self::rowsOf($this->api->get($base . '/instruments'));
        $mapping = self::rowsOf($this->api->get($base . '/instrument-event-mapping'));

        $summary = [
            'project' => [
                'id' => (int) ($detail['id'] ?? $projectId),
                'name' => (string) ($detail['project_name'] ?? ''),
                'mode' => (string) ($detail['mode'] ?? ''),
                'record_naming' => (string) ($detail['record_naming'] ?? ''),
            ],
            'arms' => array_map(static fn (array $arm): array => [
                'arm_num' => (int) ($arm['arm_num'] ?? 0),
                'name' => (string) ($arm['name'] ?? ''),
                'events' => array_map(static fn (array $event): array => [
                    'unique_event_name' => (string) ($event['unique_event_name'] ?? ''),
                    'event_name' => (string) ($event['event_name'] ?? ''),
                ], self::rowsOf($arm['events'] ?? [])),
            ], $arms),
            'instruments' => array_map(static fn (array $instrument): array => [
                'id' => (int) ($instrument['id'] ?? 0),
                'name' => (string) ($instrument['name'] ?? ''),
                'is_survey' => (bool) ($instrument['is_survey'] ?? false),
                'repeating_events' => array_values(array_map('strval', self::rowsOf($instrument['repeating_events'] ?? []))),
            ], $instruments),
            'mapping' => $mapping,
        ];

        return self::success(
            self::json($summary),
            ['display' => 'json']
        );
    }

    /** @return array<string, mixed> */
    private function getRecordStatus(array $args): array
    {
        $projectId = $this->projectId($args);
        $rows = self::rowsOf($this->api->get('/api/v1/projects/' . $projectId . '/record-status'));
        $total = count($rows);
        $truncated = $total > self::ROW_CAP;

        return self::success(
            self::json(['total' => $total, 'truncated' => $truncated, 'rows' => array_slice($rows, 0, self::ROW_CAP)]),
            ['display' => 'json']
        );
    }

    /** @return array<string, mixed> */
    private function exportRecords(array $args): array
    {
        $projectId = $this->projectId($args);
        $fields = self::stringList($args['fields'] ?? [], 'fields');
        if ($fields === []) {
            throw new \InvalidArgumentException('fields must name at least one field_name');
        }

        $params = ['content' => 'record', 'fields' => $fields];
        if (isset($args['event']) && $args['event'] !== '') {
            $params['events'] = [(string) $args['event']];
        }
        $rows = self::rowsOf($this->api->dataApi()->forMember($projectId, $params));
        $total = count($rows);
        $truncated = $total > self::ROW_CAP;
        $rows = array_slice($rows, 0, self::ROW_CAP);

        $columns = array_values(array_unique(array_merge(
            ['record_id'],
            ...array_map(static fn (array $row): array => array_keys($row), $rows === [] ? [[]] : $rows)
        )));

        return self::success(
            self::json(['total' => $total, 'truncated' => $truncated, 'rows' => $rows]),
            ['display' => 'table', 'columns' => $columns, 'rows' => $rows]
        );
    }

    /** @return array<string, mixed> */
    private function marginalStats(array $args): array
    {
        $projectId = $this->projectId($args);
        $field = self::requiredString($args, 'field');

        $params = ['content' => 'record', 'fields' => [$field]];
        if (isset($args['event']) && $args['event'] !== '') {
            $params['events'] = [(string) $args['event']];
        }
        $rows = self::rowsOf($this->api->dataApi()->forMember($projectId, $params));
        if (count($rows) > self::STATS_ROW_CAP) {
            throw new \InvalidArgumentException('the project is larger than the statistics tools can read in one call (' . self::STATS_ROW_CAP . ' rows)');
        }

        $values = array_map(static fn (array $row): ?string => isset($row[$field]) && !is_array($row[$field]) ? (string) $row[$field] : null, $rows);
        $stats = Stats::marginal($values);

        $chart = $stats['is_numeric_column']
            ? ['display' => 'histogram', 'bins' => $stats['histogram'] ?? []]
            : ['display' => 'bar_chart', 'categories' => array_map(
                static fn (array $c): array => ['label' => $c['value'], 'value' => $c['count']],
                $stats['categories']
            )];

        return self::success(
            self::json(['field' => $field] + $stats),
            // The field names the chart for assistive technology (its SVG's aria-label).
            $chart + ['display' => $stats['is_numeric_column'] ? 'histogram' : 'bar_chart', 'field' => $field]
        );
    }

    /** @return array<string, mixed> */
    private function ttest(array $args): array
    {
        $projectId = $this->projectId($args);
        $valueField = self::requiredString($args, 'value_field');
        $groupField = self::requiredString($args, 'group_field');

        $params = ['content' => 'record', 'fields' => [$valueField, $groupField]];
        if (isset($args['event']) && $args['event'] !== '') {
            $params['events'] = [(string) $args['event']];
        }
        $rows = self::rowsOf($this->api->dataApi()->forMember($projectId, $params));
        if (count($rows) > self::STATS_ROW_CAP) {
            throw new \InvalidArgumentException('the project is larger than the statistics tools can read in one call (' . self::STATS_ROW_CAP . ' rows)');
        }

        $values = array_map(static fn (array $row): ?string => isset($row[$valueField]) && !is_array($row[$valueField]) ? (string) $row[$valueField] : null, $rows);
        $groups = array_map(static fn (array $row): ?string => isset($row[$groupField]) && !is_array($row[$groupField]) ? (string) $row[$groupField] : null, $rows);

        $result = Stats::welch($values, $groups);
        if ($result === null) {
            return self::failure('not_two_groups',
                'The group field must take exactly two distinct non-empty values and each group needs at least two numeric observations.');
        }

        return self::success(
            sprintf(
                'Welch t(%s) = %s, mean difference %s, two-sided p = %s. Group "%s": n=%d mean=%s sd=%s; group "%s": n=%d mean=%s sd=%s.',
                $result['df'], $result['t'], $result['mean_difference'], $result['p_two_sided'],
                $result['group_a']['label'], $result['group_a']['n'], $result['group_a']['mean'], $result['group_a']['sd'],
                $result['group_b']['label'], $result['group_b']['n'], $result['group_b']['mean'], $result['group_b']['sd']
            ),
            ['display' => 'ttest'] + $result
        );
    }

    // --- write tools (REQ-AI-009) ------------------------------------------------------------

    /**
     * One project, one call (REQ-AI-015) — the 1:1 mapping onto `POST /api/v1/projects` of
     * REQ-API-050, so the endpoint's own checks apply: a name already taken comes back as its
     * conflict, a bad date as its format error. An attribute this tool does not list is refused by
     * name rather than dropped on the way through, because a silently discarded argument would make
     * the project that gets created answer to neither the request nor the confirmation the
     * administrator just read (REQ-AI-007).
     *
     * @return array<string, mixed>
     */
    private function createProject(array $args): array
    {
        $unknown = array_values(array_diff(array_keys($args), self::PROJECT_ATTRS));
        if ($unknown !== []) {
            throw new \InvalidArgumentException(
                'unsupported attribute(s) ' . implode(', ', $unknown)
                . '; create_project accepts ' . implode(', ', self::PROJECT_ATTRS)
            );
        }

        $body = ['project_name' => self::requiredString($args, 'project_name')];
        foreach (self::PROJECT_ATTRS as $key) {
            if ($key === 'project_name' || !isset($args[$key])) {
                continue; // an omitted optional attribute stays whatever the API defaults it to
            }
            if (!is_scalar($args[$key])) {
                throw new \InvalidArgumentException($key . ' must be a string');
            }

            $value = trim((string) $args[$key]);
            if ($value !== '') {
                $body[$key] = $value; // blank is treated as not said, the same way the name is read
            }
        }

        $answer = $this->api->post('/api/v1/projects', $body);
        $projectId = (int) ($answer['id'] ?? 0);

        // The id and the structure the endpoint created alongside it go into the text, because they
        // are what the model needs for every call that follows — and neither is guessable.
        return self::success(
            'Project "' . $body['project_name'] . '" created with id ' . $projectId
            . '. It opens with arm_num 1, one event "baseline_arm_1" and one instrument "instrument";'
            . ' pass project_id ' . $projectId . ' to the other write tools.',
            ['display' => 'json', 'project_id' => $projectId]
        );
    }

    /** @return array<string, mixed> */
    private function createRecords(array $args): array
    {
        $projectId = $this->projectId($args);
        if (!is_array($args['records'] ?? null) || $args['records'] === []) {
            throw new \InvalidArgumentException('records must be a non-empty list of objects');
        }
        if (count($args['records']) > self::IMPORT_CAP) {
            throw new \InvalidArgumentException('at most ' . self::IMPORT_CAP . ' records per call — split the import');
        }
        foreach ($args['records'] as $index => $row) {
            if (!is_array($row) || $row === []) {
                throw new \InvalidArgumentException('records[' . $index . '] must be an object of field values');
            }
        }

        $answer = $this->api->dataApi()->forMember($projectId, [
            'content' => 'record', 'action' => 'import', 'data' => array_values($args['records']),
        ]);
        $reported = is_array($answer) ? ($answer['success_count'] ?? count($args['records'])) : count($args['records']);

        return self::success(
            self::json(['imported' => $reported, 'requested' => count($args['records'])]),
            ['display' => 'json']
        );
    }

    /** @return array<string, mixed> */
    private function addEvent(array $args): array
    {
        $projectId = $this->projectId($args);
        $answer = $this->api->post('/api/v1/projects/' . $projectId . '/events', [
            'arm_num' => (int) ($args['arm_num'] ?? 0),
            'event_name' => self::requiredString($args, 'event_name'),
        ]);

        return self::success('Event created: ' . self::json($answer), ['display' => 'json']);
    }

    /** @return array<string, mixed> */
    private function addInstrument(array $args): array
    {
        $projectId = $this->projectId($args);
        $answer = $this->api->post('/api/v1/projects/' . $projectId . '/instruments', [
            'name' => self::requiredString($args, 'name'),
        ]);

        return self::success('Instrument created: ' . self::json($answer), ['display' => 'json']);
    }

    /** @return array<string, mixed> */
    private function setInstrumentSurvey(array $args): array
    {
        $projectId = $this->projectId($args);
        $instrumentId = (int) ($args['instrument_id'] ?? 0);
        if ($instrumentId <= 0) {
            throw new \InvalidArgumentException('instrument_id must be a positive integer');
        }

        // The endpoint whitelists exactly name/is_survey/branching_logic, so the current values
        // of the other two travel along unchanged (§4.10).
        $current = null;
        foreach (self::rowsOf($this->api->get('/api/v1/projects/' . $projectId . '/instruments')) as $instrument) {
            if ((int) ($instrument['id'] ?? 0) === $instrumentId) {
                $current = $instrument;
                break;
            }
        }
        if ($current === null) {
            return self::failure('not_found', 'No instrument ' . $instrumentId . ' in this project.');
        }

        $this->api->put('/api/v1/projects/' . $projectId . '/instruments/' . $instrumentId, [
            'name' => (string) ($current['name'] ?? ''),
            'is_survey' => (bool) ($args['is_survey'] ?? false),
            'branching_logic' => (string) ($current['branching_logic'] ?? ''),
        ]);

        return self::success('Survey flag set to ' . ((bool) ($args['is_survey'] ?? false) ? 'on' : 'off') . '.', ['display' => 'json']);
    }

    /** @return array<string, mixed> */
    private function setInstrumentRepeatable(array $args): array
    {
        $projectId = $this->projectId($args);
        $instrumentId = (int) ($args['instrument_id'] ?? 0);
        if ($instrumentId <= 0) {
            throw new \InvalidArgumentException('instrument_id must be a positive integer');
        }
        $events = self::stringList($args['events'] ?? [], 'events');

        $this->api->put('/api/v1/projects/' . $projectId . '/instruments/' . $instrumentId . '/repeating', [
            'events' => $events,
        ]);

        return self::success($events === []
            ? 'Repeating turned off for the instrument.'
            : 'Instrument now repeats in: ' . implode(', ', $events) . '.', ['display' => 'json']);
    }

    /** @return array<string, mixed> */
    private function assignInstrumentsToEvents(array $args): array
    {
        $projectId = $this->projectId($args);
        if (!is_array($args['mapping'] ?? null)) {
            throw new \InvalidArgumentException('mapping must be an object of instrument name to event list');
        }
        $mapping = [];
        foreach ($args['mapping'] as $instrument => $events) {
            $mapping[(string) $instrument] = self::stringList(is_array($events) ? $events : [], 'mapping[' . $instrument . ']');
        }

        $this->api->put('/api/v1/projects/' . $projectId . '/instrument-event-mapping', [
            'arm_num' => (int) ($args['arm_num'] ?? 0),
            'mapping' => (object) $mapping,
        ]);

        return self::success('Mapping saved for arm ' . (int) ($args['arm_num'] ?? 0) . '.', ['display' => 'json']);
    }

    // --- shared bits -----------------------------------------------------------------------

    /** @param list<string> $required */
    private function def(string $name, string $description, array $properties, string $mode, array $required): array
    {
        return [
            'name' => $name,
            'description' => $description,
            'inputSchema' => ['type' => 'object', 'properties' => $properties, 'required' => $required],
            'annotations' => ['readOnlyHint' => $mode === 'read'],
            // Not part of the MCP Tool shape; stripped by Server for tools/list. The mode gate
            // and the UI's confirmation prompt read it.
            'x_mode' => $mode,
        ];
    }

    /** @param array<string, mixed> $structured */
    private static function success(string $text, array $structured): array
    {
        return ['content' => [['type' => 'text', 'text' => $text]], 'structuredContent' => $structured];
    }

    private static function failure(string $code, string $message): array
    {
        return ['content' => [['type' => 'text', 'text' => $code . ': ' . $message]], 'isError' => true];
    }

    /** Compact JSON for tool text: slashes and Unicode stay readable. */
    private static function json(mixed $value): string
    {
        return (string) json_encode($value, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
    }

    /**
     * The project a per-project tool acts on, from `project_id` or `project_name`. The name is what
     * the model has from the question, and the id is what it guesses when it has no result to take it
     * from (seen live: 123 and 1234 for projects it knew only by name) — so a name is resolved here
     * against the projects this administrator can see, the list `list_projects` shows. Matching is
     * exact up to case and surrounding space: a write is confirmed against the name the model wrote
     * (REQ-AI-007), and a nearest match would change a project the administrator never saw named.
     * Given both, they must agree; a guessed id next to the right name is refused with the right id
     * rather than silently overruled either way.
     *
     * @param array<string, mixed> $args
     */
    private function projectId(array $args): int
    {
        $name = isset($args['project_name']) && is_scalar($args['project_name']) ? trim((string) $args['project_name']) : '';
        $hasId = isset($args['project_id']) && $args['project_id'] !== '';
        if ($name === '') {
            $projectId = (int) ($args['project_id'] ?? 0);
            if ($projectId <= 0) {
                throw new \InvalidArgumentException($hasId
                    ? 'project_id must be a positive integer'
                    : 'name the project: project_name (its name) or project_id (its id)');
            }

            return $projectId;
        }

        $wanted = self::nameKey($name);
        $exact = [];
        $close = [];
        $all = [];
        foreach (self::rowsOf($this->api->get('/api/v1/projects')) as $project) {
            $projectName = (string) ($project['project_name'] ?? '');
            $all[] = self::json($projectName) . ' (id ' . (int) ($project['id'] ?? 0) . ')';
            $key = self::nameKey($projectName);
            if ($key === $wanted) {
                $exact[] = $project;
            } elseif ($key !== '' && (str_contains($key, $wanted) || str_contains($wanted, $key))) {
                $close[] = self::json($projectName) . ' (id ' . (int) ($project['id'] ?? 0) . ')';
            }
        }

        if ($exact === []) {
            throw new ToolFailure('not_found', 'No project is named ' . self::json($name) . '.'
                . ($close !== []
                    ? ' Projects with a similar name: ' . implode(', ', $close) . '. If one of them is the project meant,'
                        . ' call this tool again now with that name as project_name.'
                    : self::projectRoster($all)));
        }
        if (count($exact) > 1) {
            // Names are unique as stored, but not up to case; the id tells such twins apart.
            throw new ToolFailure('ambiguous', 'More than one project is named ' . self::json($name) . ': '
                . implode('; ', array_map(static fn (array $p): string => (int) ($p['id'] ?? 0) . ' ' . (string) ($p['project_name'] ?? ''), $exact))
                . ' — call again with project_id instead.');
        }

        $resolved = (int) ($exact[0]['id'] ?? 0);
        if ($hasId && (int) $args['project_id'] !== $resolved) {
            throw new \InvalidArgumentException('project_id ' . self::json($args['project_id']) . ' and project_name '
                . self::json($name) . ' (id ' . $resolved . ') name different projects; call again with only one of them');
        }

        return $resolved;
    }

    /**
     * The projects there are, for a name that matched none: told the list, the model can pick from it
     * in its next call; told only to call list_projects, it passed that advice on to the administrator
     * instead (seen live). Long lists are cut, since every name costs context.
     *
     * @param list<string> $all
     */
    private static function projectRoster(array $all): string
    {
        if ($all === []) {
            return ' There are no projects.';
        }
        $shown = array_slice($all, 0, self::ROSTER_CAP);

        return ' The projects are: ' . implode(', ', $shown)
            . (count($all) > count($shown) ? ', and ' . (count($all) - count($shown)) . ' more (list_projects shows all)' : '')
            . '. If one of them is the project meant, call this tool again now with that name as project_name.';
    }

    /**
     * A project name as the lookup compares it: case does not count, and neither do the separators a
     * model rewrites a name with — "heart_study" for "Heart Study" was seen live. Two projects that
     * differ only there both match, which projectId() refuses as ambiguous rather than picking one.
     */
    private static function nameKey(string $name): string
    {
        return mb_strtolower(trim((string) preg_replace('/[\s_-]+/u', ' ', $name)));
    }

    /** @param array<string, mixed> $args */
    private static function requiredString(array $args, string $key): string
    {
        $value = trim((string) ($args[$key] ?? ''));
        if ($value === '') {
            throw new \InvalidArgumentException($key . ' is required');
        }

        return $value;
    }

    /** @param mixed $value */
    private static function stringList(mixed $value, string $key): array
    {
        if (!is_array($value)) {
            throw new \InvalidArgumentException($key . ' must be a list of strings');
        }
        $out = [];
        foreach ($value as $item) {
            if (!is_scalar($item)) {
                throw new \InvalidArgumentException($key . ' must contain only strings');
            }
            $out[] = (string) $item;
        }

        return $out;
    }

    /** @return list<array<string, mixed>> */
    private static function rowsOf(mixed $value): array
    {
        return is_array($value) ? array_values(array_filter($value, 'is_array')) : [];
    }
}
