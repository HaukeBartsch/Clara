<?php
// M4 — Setup and the Instrument Designer (Plan/Web_Implementation.md §6): §6.2 Setup, §7 the
// designer, §6.6 the mode card, §6.7 staging, §6.8 analysis-mode acknowledgement. What is
// asserted here is what review would otherwise check by hand: the project_admin gate, each
// write's exact attribute set (§12 rule 1), the full ordered lists the order endpoints take,
// staging controls by mode, the breaking-change replay, and the mode card's is_admin gate.

declare(strict_types=1);

use Clara\Controllers\DesignController;
use Clara\Controllers\SetupController;
use Clara\Controllers\StructureController;

const M4_CSRF = 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa';

function m4_detail(bool $projectAdmin = true, ?string $naming = null): array
{
    return [
        'id' => 3, 'project_name' => '8DISC', 'organization' => 'NAT EU', 'record_count' => 1,
        // The record naming mode the detail carries (REQ-API-151), default manual.
        'record_naming' => $naming ?? 'manual',
        'arms' => [['arm_num' => 1, 'name' => '', 'events' => []]],
        'instruments' => [['id' => 7, 'name' => 'intake', 'position' => 1, 'field_count' => 2]],
        'permissions' => ['project_admin' => $projectAdmin,
            'arms' => [['arm_num' => 1, 'data_access_level' => $projectAdmin ? 'edit_survey_responses' : 'view_edit',
                'export_level' => 'export_full']]],
    ];
}

function m4_arms(): array
{
    return [['id' => 5, 'arm_num' => 1, 'name' => '', 'events' => [
        ['id' => 4, 'event_name' => 'baseline', 'unique_event_name' => 'baseline_arm_1', 'period' => 0,
            'safe_region_start' => null, 'safe_region_end' => null, 'position' => 1],
        ['id' => 8, 'event_name' => 'follow_up', 'unique_event_name' => 'follow_up_arm_1', 'period' => 90,
            'safe_region_start' => -2, 'safe_region_end' => 3, 'position' => 2],
        ['id' => 9, 'event_name' => 'screening', 'unique_event_name' => 'screening_arm_1', 'period' => null,
            'safe_region_start' => null, 'safe_region_end' => null, 'position' => 3],
        ['id' => 10, 'event_name' => 'extra', 'unique_event_name' => 'extra_arm_1', 'period' => null,
            'safe_region_start' => null, 'safe_region_end' => null, 'position' => 4],
    ]]];
}

function m4_instruments(): array
{
    return [
        ['id' => 7, 'name' => 'intake', 'position' => 1, 'field_count' => 2, 'is_survey' => false, 'branching_logic' => ''],
        ['id' => 12, 'name' => 'scores', 'position' => 2, 'field_count' => 1, 'is_survey' => true, 'branching_logic' => '[baseline_arm_1][age] > 18'],
    ];
}

function m4_fields(): array
{
    return [
        ['id' => 11, 'field_name' => 'record_id', 'field_label' => 'Record', 'field_type' => 'text', 'section_header' => '',
            'choices' => '', 'field_note' => '', 'validation_type' => '', 'validation_format' => null, 'validation_min' => null,
            'validation_max' => null, 'required' => false, 'branching_logic' => '', 'calculation' => '', 'matrix_group' => '',
            'personal_information' => false, 'direct_identifier' => false, 'position' => 1],
        ['id' => 14, 'field_name' => 'bmi', 'field_label' => 'BMI <b>', 'field_type' => 'calculated', 'section_header' => '',
            'choices' => '', 'field_note' => '', 'validation_type' => '', 'validation_format' => null, 'validation_min' => null,
            'validation_max' => null, 'required' => false, 'branching_logic' => '', 'calculation' => '[baseline_arm_1][w] / 2',
            'matrix_group' => '', 'personal_information' => false, 'direct_identifier' => false, 'position' => 2],
    ];
}

/** The reads a structure page spends besides its own, in fake-transport match order. */
function m4_queue(string $mode = 'development', bool $stagingOpen = false, bool $projectAdmin = true, ?array $instruments = null, ?string $naming = null): void
{
    queue_shell();
    api_route('/api/v1/projects/3/mode', ['mode' => $mode, 'staging_open' => $stagingOpen]);
    api_route('/api/v1/projects/3/staging', ['open' => true, 'opened_at' => '2026-10-03 08:00:00', 'opened_by' => 1, 'changes' => [
        ['kind' => 'field_added', 'object' => 'intake.age', 'breaking' => false],
        ['kind' => 'field_deleted', 'object' => 'intake.old_score', 'breaking' => true, 'reason' => 'deleting a field makes its stored values inaccessible'],
    ]]);
    api_route('/api/v1/projects/3/arms', m4_arms());
    api_route('/api/v1/projects/3/instruments/7/fields', m4_fields());
    api_route('/api/v1/projects/3/instruments/12/fields', [m4_fields()[0]]);
    api_route('/api/v1/projects/3/instruments/-1/fields', []);
    api_route('/api/v1/projects/3/instruments', $instruments ?? m4_instruments());
    api_route('/api/v1/projects/3/instrument-event-mapping', [['arm_num' => 1, 'mapping' => [
        'intake' => ['baseline_arm_1', 'follow_up_arm_1'], 'scores' => []]]]);
    api_route('/api/v1/projects/3/record-status', [['record_id' => '8DISC001', 'events' => []], ['record_id' => '8DISC<2>', 'events' => []]]);
    api_route('/api/v1/validationTypes', [['name' => 'integer', 'regex' => '', 'builtin' => true], ['name' => 'email', 'regex' => '.+@.+', 'builtin' => false]]);
    api_route('/api/v1/projects/3', m4_detail($projectAdmin, $naming));
}

function m4_get(string $path, array $query = []): \Clara\Response
{
    return router_for(http_request('GET', $path, browser_headers(), [], $query))->dispatch();
}

function m4_post(string $path, array $fields, string $action): \Clara\Response
{
    // The flashed line of a mutation is translated, which reads the bundle once.
    queue_shell();

    return router_for(http_request('POST', $path, browser_headers(), ['csrf_token' => M4_CSRF] + $fields, ['action' => $action]))->dispatch();
}

/** The decoded JSON body of the last call with this method whose path ends with the suffix. */
function m4_body(string $method, string $pathSuffix): ?array
{
    $found = null;
    foreach ($GLOBALS['api_calls'] as $call) {
        $path = (string) parse_url($call['url'], PHP_URL_PATH);
        if ($call['method'] === $method && str_ends_with($path, $pathSuffix)) {
            $found = $call;
        }
    }
    if ($found === null) {
        throw new TestFailure("no {$method} call to …{$pathSuffix}");
    }

    return $found['body'] === null ? null : json_decode($found['body'], true);
}

function m4_count(string $method, string $pathSuffix): int
{
    return count(array_filter($GLOBALS['api_calls'], static fn (array $c): bool =>
        $c['method'] === $method && str_ends_with((string) parse_url($c['url'], PHP_URL_PATH), $pathSuffix)));
}

describe('Setup page (§6.2, REQ-UI-018)', function (): void {
    it('is a project_admin page: a member without it gets the refusal page, and no structure read', function (): void {
        sign_in();
        m4_queue(projectAdmin: false);

        $response = m4_get('/projects/3/setup');

        assert_contains('You do not have permission', $response->body());
        assert_not_contains('clara-arms', $response->body());
        assert_same(0, m4_count('GET', '/arms'));
    });

    it('renders its blocks with arm tabs, arm 1 active, and Setup/Design in the panel', function (): void {
        sign_in();
        m4_queue();

        $body = m4_get('/projects/3/setup')->body();

        assert_contains('table table-sm align-middle clara-arms', $body);
        assert_contains('id="arm-pane-1"', $body);
        assert_contains('class="tab-pane fade show active" id="arm-pane-1"', $body);
        assert_contains('name="map[7][]" value="4"', $body);
        assert_contains('href="/projects/3/setup"', $body);
        assert_contains('href="/projects/3/design"', $body);
        // Instruments are managed on the Design page (§7.1, REQ-UI-067): Setup reads the list
        // for the matrix rows and offers no control that writes to it.
        assert_not_contains('action=add_instrument', $body);
        assert_not_contains('action=move_instrument', $body);
        // Development: edits apply directly — no staging controls (§6.7).
        assert_not_contains('Start staging', $body);
        assert_not_contains('clara-staging-banner', $body);
        assert_same(0, m4_count('GET', '/staging'));
    });

    it('checks exactly the mapped pairs of the matrix (§6.2 D)', function (): void {
        sign_in();
        m4_queue();

        $body = m4_get('/projects/3/setup')->body();

        assert_contains('data-pair="intake|follow_up_arm_1" checked', $body);
        assert_not_contains('data-pair="scores|baseline_arm_1" checked', $body);
    });

    it('offers reorder controls only where the canonical order leaves a choice (GD-15)', function (): void {
        $flags = SetupController::withMoveFlags(m4_arms()[0]['events']);

        // baseline (period 0) and follow_up (90) are fixed by their timepoints…
        assert_same([false, false], [$flags[0]['can_move_up'], $flags[0]['can_move_down']]);
        assert_same([false, false], [$flags[1]['can_move_up'], $flags[1]['can_move_down']]);
        // …the two no-timepoint events can trade places.
        assert_same([false, true], [$flags[2]['can_move_up'], $flags[2]['can_move_down']]);
        assert_same([true, false], [$flags[3]['can_move_up'], $flags[3]['can_move_down']]);
    });

    it('adds an event with exactly the §4.9 attributes, a blank timepoint as null', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/events', ['id' => 20], 201);

        $response = m4_post('/projects/3/setup', ['arm_num' => '1', 'event_name' => 'visit', 'period' => '',
            'safe_region_start' => '-2', 'safe_region_end' => '3'], 'add_event');

        assert_same(302, $response->status());
        assert_same('/projects/3/setup?arm=1', $response->headers()['Location']);
        assert_same(['arm_num' => 1, 'event_name' => 'visit', 'period' => null, 'safe_region_start' => -2,
            'safe_region_end' => 3], m4_body('POST', '/projects/3/events'));
    });

    it('moves a no-timepoint event by sending the arm\'s full ordered id list', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/arms', m4_arms());
        api_route('/api/v1/projects/3/events/order', ['ok' => true]);

        m4_post('/projects/3/setup', ['event_id' => '10', 'arm_num' => '1', 'direction' => 'up'], 'move_event');

        assert_same(['arm_num' => 1, 'order' => [4, 8, 10, 9]], m4_body('PUT', '/events/order'));
    });

    it('refuses to move an event whose place its timepoint fixes — no write at all', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/arms', m4_arms());

        m4_post('/projects/3/setup', ['event_id' => '8', 'arm_num' => '1', 'direction' => 'down'], 'move_event');

        assert_same(0, m4_count('PUT', '/events/order'));
    });

    it('applies the tabbed arm\'s full matrix by name, every instrument present (§4.12)', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/arms', m4_arms());
        api_route('/api/v1/projects/3/instruments', m4_instruments());
        api_route('/api/v1/projects/3/instrument-event-mapping', ['ok' => true]);

        m4_post('/projects/3/setup', ['arm_num' => '1', 'map' => ['7' => ['4', '9', '999']]], 'save_mapping');

        assert_same(['arm_num' => 1, 'mapping' => ['intake' => ['baseline_arm_1', 'screening_arm_1'], 'scores' => []]],
            m4_body('PUT', '/instrument-event-mapping'));
    });

    it('offers the record naming block with the project mode checked (REQ-UI-052)', function (): void {
        sign_in();
        m4_queue(naming: 'auto');

        $body = m4_get('/projects/3/setup')->body();

        assert_contains('action=save_naming', $body);
        assert_contains('value="auto" checked', $body);
        assert_not_contains('value="manual" checked', $body);
    });

    it('saves the naming mode as exactly record_naming on the project (REQ-API-151)', function (): void {
        sign_in();
        m4_queue();

        m4_post('/projects/3/setup', ['record_naming' => 'auto'], 'save_naming');

        assert_same(['record_naming' => 'auto'], m4_body('PUT', '/api/v1/projects/3'));
    });

    it('states the naming mode without controls while production has no open set (§6.7)', function (): void {
        sign_in();
        m4_queue('production', false, naming: 'auto');

        $body = m4_get('/projects/3/setup')->body();

        assert_not_contains('action=save_naming', $body);
        assert_contains('clara-naming-mode', $body);
    });

    it('says when the last event was reset to baseline instead of deleted (REQ-API-133)', function (): void {
        sign_in();
        api_route('/api/v1/events/4', ['id' => 4, 'event_name' => 'baseline']);

        m4_post('/projects/3/setup', ['event_id' => '4', 'arm_num' => '1', 'name' => 'visit'], 'delete_event');

        assert_same(null, m4_body('DELETE', '/api/v1/events/4'));
        assert_contains('reset to baseline', json_encode($_SESSION['_flash']));
    });

    it('serves the active references as its data region, never a page (REQ-UI-044)', function (): void {
        sign_in();
        m4_queue();

        $response = router_for(http_request('GET', '/projects/3/setup', json_headers()))->dispatch();
        $data = json_decode($response->body(), true);

        assert_same(200, $response->status());
        $refs = array_column($data['references'], 'reference');
        // intake is mapped to two events; scores to none, so none of its fields is active.
        assert_same(['[baseline_arm_1][record_id]', '[baseline_arm_1][bmi]', '[follow_up_arm_1][record_id]', '[follow_up_arm_1][bmi]'], $refs);
        assert_same(0, m4_count('GET', '/instruments/12/fields'));
    });

    it('refuses the data region to a member without project_admin', function (): void {
        sign_in();
        m4_queue(projectAdmin: false);

        $response = router_for(http_request('GET', '/projects/3/setup', json_headers()))->dispatch();

        assert_same(403, $response->status());
        assert_same('forbidden', json_decode($response->body(), true)['error']);
    });
});

describe('staging in production (§6.7, REQ-UI-034)', function (): void {
    it('offers Start staging and no edit control while no set is open', function (): void {
        sign_in();
        m4_queue('production', false);

        $body = m4_get('/projects/3/setup')->body();

        assert_contains('action=staging_start', $body);
        assert_not_contains('action=add_event', $body);
        assert_not_contains('action=save_mapping', $body);
        assert_not_contains('name="map[', $body);
    });

    it('shows the banner and a commit dialog that requires the acknowledgement for breaking changes', function (): void {
        sign_in();
        m4_queue('production', true);

        $body = m4_get('/projects/3/setup')->body();

        assert_contains('clara-staging-banner', $body);
        assert_contains('action=staging_discard', $body);
        assert_contains('action=add_event', $body);
        assert_contains('intake.old_score', $body);
        assert_contains('deleting a field makes its stored values inaccessible', $body);
        assert_contains('name="acknowledge_breaking" value="1" required', $body);
        assert_contains('Its 2 staged changes are thrown away', $body);
    });

    it('commits with the acknowledgement only when it was ticked', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/staging/commit', ['applied' => ['instruments' => 0, 'fields' => 1, 'events' => 0, 'mapping_pairs' => 0]]);

        m4_post('/projects/3/setup', [], 'staging_commit');
        assert_same([], m4_body('POST', '/staging/commit'));

        m4_post('/projects/3/setup', ['acknowledge_breaking' => '1'], 'staging_commit');
        assert_same(['acknowledge_breaking' => true], m4_body('POST', '/staging/commit'));
    });

    it('reopens the commit dialog after a 409', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/staging/commit', ['error' => 'conflict', 'message' => 'the staged set contains breaking changes', 'status' => 409], 409);

        m4_post('/projects/3/design', [], 'staging_commit');
        m4_queue('production', true);
        $body = m4_get('/projects/3/design')->body();

        assert_contains('id="clara-commit" tabindex="-1" aria-labelledby="clara-commit-title" aria-hidden="true"
         data-clara-autoshow', $body);
    });

    it('starts staging with an empty JSON object, never an array', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/staging', ['opened_at' => 'x', 'opened_by' => 1], 201);

        m4_post('/projects/3/design', [], 'staging_start');

        $calls = array_values(array_filter($GLOBALS['api_calls'], static fn (array $c): bool => $c['method'] === 'POST'));
        assert_same('{}', $calls[0]['body']);
    });
});

describe('analysis-mode acknowledgement (§6.8, REQ-UI-037)', function (): void {
    it('turns a breaking 409 into a question that replays the identical request with the acknowledgement', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/instruments/7/fields/11', ['error' => 'conflict', 'status' => 409,
            'message' => 'breaking change: field_deleted on intake.age (deleting a field makes its stored values inaccessible) — resend with acknowledge_breaking true to apply it'], 409);

        $response = m4_post('/projects/3/design/instruments/7', ['field_id' => '11', 'name' => 'age'], 'delete_field');
        assert_same('/projects/3/design/instruments/7', $response->headers()['Location']);
        assert_true(!isset($_SESSION['_flash']), 'the question replaces the failure line');

        m4_queue('analysis');
        $body = m4_get('/projects/3/design/instruments/7')->body();

        assert_contains('id="clara-breaking"', $body);
        assert_contains('action="/projects/3/design/instruments/7?action=delete_field"', $body);
        assert_contains('name="field_id" value="11"', $body);
        assert_contains('name="acknowledge_breaking" value="1"', $body);
        assert_contains('field_deleted on intake.age (deleting a field makes its stored values inaccessible)', $body);
        assert_not_contains('resend with acknowledge_breaking', $body);
    });

    it('sends the acknowledgement on the replay and says the change is live', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/instruments/7/fields/11', '', 204);

        m4_post('/projects/3/design/instruments/7', ['field_id' => '11', 'name' => 'age', 'acknowledge_breaking' => '1'], 'delete_field');

        assert_same(['acknowledge_breaking' => true], m4_body('DELETE', '/fields/11'));
        assert_contains('The change is live now.', json_encode($_SESSION['_flash']));
    });

    it('replays nested fields exactly as posted', function (): void {
        assert_same([['arm_num', '1'], ['map[7][]', '4'], ['map[7][]', '9'], ['map[12][]', '8']],
            StructureController::flattenFields(['arm_num' => '1', 'map' => ['7' => ['4', '9'], '12' => ['8']]]));
    });
});

describe('Design page — the instrument list (§7.1, REQ-UI-067)', function (): void {
    it('lists the instruments with the controls that make and change them', function (): void {
        sign_in();
        m4_queue();

        $body = m4_get('/projects/3/design')->body();

        assert_contains('action="/projects/3/design?action=add_instrument"', $body);
        assert_contains('id="instrument-name"', $body);
        assert_contains('href="/projects/3/design?edit_instrument=7#instrument-edit"', $body);
        assert_contains('action="/projects/3/design?action=delete_instrument"', $body);
        // Two instruments: the first offers only down, the last only up.
        assert_same(1, substr_count($body, 'name="direction" value="up"'));
        assert_same(1, substr_count($body, 'name="direction" value="down"'));
        // The confirmation names what goes with it (REQ-API-127).
        assert_contains('with its 1 fields', $body);
    });

    it('opens one instrument\'s edit form from ?edit_instrument, filled in', function (): void {
        sign_in();
        m4_queue();

        $body = m4_get('/projects/3/design', ['edit_instrument' => '12'])->body();

        assert_contains('id="instrument-edit"', $body);
        assert_contains('action="/projects/3/design?action=update_instrument"', $body);
        assert_contains('value="scores"', $body);
        assert_contains('[baseline_arm_1][age] &gt; 18', $body);
        // scores is the survey instrument: its box is checked.
        assert_true(preg_match('/name="is_survey" value="1"\s+checked/', $body) === 1, 'the survey box is checked');
    });

    it('offers no instrument control while production has no open set (§6.7)', function (): void {
        sign_in();
        m4_queue('production', false);

        $body = m4_get('/projects/3/design')->body();

        assert_contains('clara-design-instruments', $body);
        assert_not_contains('action=add_instrument', $body);
        assert_not_contains('action=delete_instrument', $body);
    });

    it('adds an instrument by name and returns to the list', function (): void {
        sign_in();
        m4_queue();

        $response = m4_post('/projects/3/design', ['name' => 'visits'], 'add_instrument');

        assert_same(['name' => 'visits'], m4_body('POST', '/instruments'));
        assert_same('/projects/3/design', $response->headers()['Location']);
        assert_contains('Instrument \"visits\" added.', json_encode($_SESSION['_flash']));
    });

    it('shows a duplicate-name refusal as the API\'s reason (§3.4)', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/instruments', ['error' => 'conflict', 'message' => "instrument 'intake' already exists in this project", 'status' => 409], 409);

        m4_post('/projects/3/design', ['name' => 'intake'], 'add_instrument');

        assert_contains("instrument 'intake' already exists", json_encode($_SESSION['_flash']));
        assert_true(!isset($_SESSION['_stash']['breaking']), 'a plain conflict is not a breaking change');
    });

    it('updates an instrument with exactly name, is_survey and branching_logic (§4.10)', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/instruments/12', ['id' => 12]);
        m4_queue();

        $response = m4_post('/projects/3/design', ['instrument_id' => '12', 'name' => 'scores', 'is_survey' => '1',
            'branching_logic' => ' [baseline_arm_1][age] > 18 '], 'update_instrument');

        assert_same(['name' => 'scores', 'is_survey' => true, 'branching_logic' => '[baseline_arm_1][age] > 18'],
            m4_body('PUT', '/instruments/12'));
        assert_same('/projects/3/design', $response->headers()['Location']);
    });

    it('moves an instrument by sending the full ordered id list (§4.10)', function (): void {
        sign_in();
        m4_queue();

        m4_post('/projects/3/design', ['instrument_id' => '7', 'direction' => 'down'], 'move_instrument');

        assert_same([12, 7], m4_body('PUT', '/instruments/order')['order']);
    });

    it('removes an instrument and returns to the list', function (): void {
        sign_in();
        // Queued before m4_queue: its `/instruments` fragment is a prefix of this URL, and the
        // fake transport answers with the first fragment that matches. An empty answer is a
        // real delete; the reset of the last instrument answers with the renamed object.
        api_route('/api/v1/projects/3/instruments/12', []);
        m4_queue();

        $response = m4_post('/projects/3/design', ['instrument_id' => '12', 'name' => 'scores'], 'delete_instrument');

        assert_same('/projects/3/design', $response->headers()['Location']);
        assert_same('Instrument "scores" removed.', $_SESSION['_flash'][0]['text']);
    });

    it('says the last instrument was reset to "instrument" instead of removed (REQ-API-127)', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/instruments/7', ['id' => 7, 'name' => 'instrument']);
        m4_queue(instruments: [m4_instruments()[0]]);

        m4_post('/projects/3/design', ['instrument_id' => '7', 'name' => 'intake'], 'delete_instrument');

        assert_same('The last instrument cannot be removed — its fields were deleted and it was renamed to "instrument".',
            $_SESSION['_flash'][0]['text']);
    });
});

describe('Instrument Designer (§7, REQ-UI-021…023)', function (): void {
    it('lists the instruments with links into the field editor', function (): void {
        sign_in();
        m4_queue();

        $body = m4_get('/projects/3/design')->body();

        assert_contains('href="/projects/3/design/instruments/12"', $body);
        assert_contains('clara-design-instruments', $body);
    });

    it('renders the field table escaped, and the add form on ?field=new', function (): void {
        sign_in();
        m4_queue();

        $body = m4_get('/projects/3/design/instruments/7', ['field' => 'new'])->body();

        assert_contains('BMI &lt;b&gt;', $body);
        assert_contains('id="field-form"', $body);
        assert_contains('<option value="email">email</option>', $body);
        // A new field reads no records: the test panel belongs to a stored calculated field.
        assert_same(0, m4_count('GET', '/record-status'));
    });

    it('answers 404 for an instrument the project does not have', function (): void {
        sign_in();
        m4_queue();

        $response = m4_get('/projects/3/design/instruments/99');

        assert_contains('does not exist', $response->body());
        assert_not_contains('clara-fields', $response->body());
    });

    it('accepts a provisional (negative) instrument id while staging is open (§12 rule 3)', function (): void {
        sign_in();
        m4_queue('production', true, instruments: array_merge(m4_instruments(),
            [['id' => -1, 'name' => 'staged', 'position' => 3, 'field_count' => 0]]));

        $response = m4_get('/projects/3/design/instruments/-1');

        assert_same(200, $response->status());
        assert_contains('Fields of &quot;staged&quot;', $response->body());
    });

    it('creates a field with exactly the §4.11 attributes, choices encoded', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/instruments/7/fields', ['id' => 30], 201);

        $response = m4_post('/projects/3/design/instruments/7', [
            'field_id' => '0', 'field_name' => 'sex', 'field_label' => 'Sex', 'field_type' => 'radio',
            'section_header' => '', 'field_note' => '', 'validation_type' => '', 'validation_format' => '',
            'validation_min' => '', 'validation_max' => '', 'required' => '1', 'branching_logic' => '',
            'calculation' => 'ignored', 'matrix_group' => 'ignored',
            'choice_code' => ['1', '2', ''], 'choice_label' => ['Male', 'Female', ''],
        ], 'save_field');

        assert_same('/projects/3/design/instruments/7', $response->headers()['Location'], 'a saved field closes the form');
        $body = m4_body('POST', '/instruments/7/fields');
        assert_same(['field_name', 'field_label', 'field_type', 'section_header', 'choices', 'field_note',
            'validation_type', 'validation_format', 'validation_min', 'validation_max', 'required',
            'branching_logic', 'calculation', 'matrix_group', 'field_annotation', 'personal_information', 'direct_identifier'], array_keys($body));
        assert_same('1$Male##2$Female', $body['choices']);
        assert_same('', $body['calculation']);
        assert_same('', $body['matrix_group']);
        assert_same(true, $body['required']);
    });

    it('offers Checkboxes beside the radio buttons and sends its choices like theirs (REQ-DB-042)', function (): void {
        sign_in();
        m4_queue();
        $body = m4_get('/projects/3/design/instruments/7', ['field' => 'new'])->body();
        assert_contains('<option value="checkbox">Checkboxes</option>', $body);
        $at = static fn (string $type): int => (int) strpos($body, '<option value="' . $type . '"');
        assert_true($at('radio') < $at('checkbox') && $at('checkbox') < $at('matrix'), 'listed after the radio buttons');
        assert_contains('data-clara-for-types="dropdown|radio|checkbox|matrix"', $body);

        api_route('/api/v1/projects/3/instruments/7/fields', ['id' => 32], 201);
        m4_post('/projects/3/design/instruments/7', [
            'field_id' => '0', 'field_name' => 'habits', 'field_type' => 'checkbox',
            'choice_code' => ['1', '2', ''], 'choice_label' => ['Smoking', 'Drinking', ''],
        ], 'save_field');
        $sent = m4_body('POST', '/instruments/7/fields');
        assert_same('checkbox', $sent['field_type']);
        assert_same('1$Smoking##2$Drinking', $sent['choices']);
    });

    it('offers Notes and Yes / No without a choice editor, the API fixing their choices (REQ-DB-043/044)', function (): void {
        sign_in();
        m4_queue();
        $body = m4_get('/projects/3/design/instruments/7', ['field' => 'new'])->body();
        assert_contains('<option value="notes">Notes (multi-line text)</option>', $body);
        assert_contains('<option value="yesno">Yes / No</option>', $body);
        $at = static fn (string $type): int => (int) strpos($body, '<option value="' . $type . '"');
        assert_true($at('text') < $at('notes') && $at('notes') < $at('dropdown'), 'notes right after text');
        assert_true($at('checkbox') < $at('yesno') && $at('yesno') < $at('matrix'), 'yes/no after the checkboxes');
        assert_contains('data-clara-for-types="dropdown|radio|checkbox|matrix"', $body, 'no choice editor for either');
        assert_contains('data-clara-for-types="text|dropdown|radio|matrix"', $body, 'no validation type for either');

        api_route('/api/v1/projects/3/instruments/7/fields', ['id' => 33], 201);
        m4_post('/projects/3/design/instruments/7', [
            'field_id' => '0', 'field_name' => 'consent', 'field_type' => 'yesno',
            'choice_code' => ['1', ''], 'choice_label' => ['Left over', ''],
        ], 'save_field');
        $sent = m4_body('POST', '/instruments/7/fields');
        assert_same('yesno', $sent['field_type']);
        assert_same('', $sent['choices'], 'rows left in the hidden editor are not sent');
    });

    it('leaves direct_identifier to the API preset on a new identifier-typed field, unless cleared', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/instruments/7/fields', ['id' => 31], 201);
        $fields = ['field_id' => '0', 'field_name' => 'mail', 'field_type' => 'text', 'validation_type' => 'email'];

        m4_post('/projects/3/design/instruments/7', $fields, 'save_field');
        assert_true(!array_key_exists('direct_identifier', m4_body('POST', '/instruments/7/fields')), 'preset left to the API');

        m4_post('/projects/3/design/instruments/7', $fields + ['direct_identifier_cleared' => '1'], 'save_field');
        assert_same(false, m4_body('POST', '/instruments/7/fields')['direct_identifier']);
    });

    it('keeps the designer\'s draft and shows the validation reason when a save is refused', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/instruments/7/fields/14', ['error' => 'validation_error',
            'message' => 'calculation is not valid: unknown field [baseline_arm_1][nope]', 'status' => 400], 400);

        $response = m4_post('/projects/3/design/instruments/7', ['field_id' => '14', 'field_name' => 'bmi', 'field_type' => 'calculated',
            'calculation' => '[baseline_arm_1][nope] * 2'], 'save_field');
        assert_same('/projects/3/design/instruments/7?field=14', $response->headers()['Location'], 'a refused save re-opens the form');
        m4_queue();
        $body = m4_get('/projects/3/design/instruments/7', ['field' => '14'])->body();

        assert_contains('unknown field [baseline_arm_1][nope]', $body);
        assert_contains('[baseline_arm_1][nope] * 2</textarea>', $body);
    });

    it('moves a field with the full ordered list from GET …/fields, never GET …/fields/order', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/instruments/7/fields/order', ['ok' => true]);
        api_route('/api/v1/projects/3/instruments/7/fields', m4_fields());

        m4_post('/projects/3/design/instruments/7', ['field_id' => '14', 'direction' => 'up'], 'move_field');

        assert_same(['order' => [14, 11]], m4_body('PUT', '/fields/order'));
        assert_same(0, m4_count('GET', '/fields/order'));
    });

    it('offers the calculation test with the visible records, escaped', function (): void {
        sign_in();
        m4_queue();

        $body = m4_get('/projects/3/design/instruments/7', ['field' => '14'])->body();

        assert_contains('clara-calc-test', $body);
        assert_contains('<option value="8DISC&lt;2&gt;">8DISC&lt;2&gt;</option>', $body);
    });

    it('dry-runs the stored expression with an empty object and shows every problem (REQ-VAL-038)', function (): void {
        sign_in();
        api_route('/records/8DISC%3C2%3E/fields/14/test', ['value' => '', 'problems' => [
            ['operand' => '[baseline_arm_1][w]', 'problem' => 'missing_value'],
            ['operand' => '[baseline_arm_1][x]', 'problem' => 'division_by_zero']]]);

        m4_post('/projects/3/design/instruments/7', ['field_id' => '14', 'record' => '8DISC<2>', 'expression' => ''], 'test_calc');
        $call = array_values(array_filter($GLOBALS['api_calls'], static fn (array $c): bool => str_contains($c['url'], '/test')))[0];
        assert_same('{}', $call['body']);

        m4_queue();
        $body = m4_get('/projects/3/design/instruments/7', ['field' => '14'])->body();
        assert_contains('missing value', $body);
        assert_contains('division by zero', $body);
        assert_contains('[baseline_arm_1][x]', $body);
    });

    it('sends a draft expression to the test when one is given', function (): void {
        sign_in();
        api_route('/fields/14/test', ['value' => '9', 'problems' => []]);

        m4_post('/projects/3/design/instruments/7', ['field_id' => '14', 'record' => '8DISC001', 'expression' => '4 + 5'], 'test_calc');

        assert_same(['expression' => '4 + 5'], m4_body('POST', '/fields/14/test'));
    });

    it('round-trips the choice encoding', function (): void {
        assert_same('1$Yes##0$No', DesignController::encodeChoices(['1', '0', ' '], ['Yes', 'No', '']));
        assert_same([['code' => '1', 'label' => 'Yes'], ['code' => '0', 'label' => 'a$b']],
            DesignController::decodeChoices('1$Yes##0$a$b'));
    });
});

describe('mode card (§6.6, REQ-UI-033)', function (): void {
    $overview = static function (string $mode, bool $staging): string {
        queue_shell();
        api_route('/api/v1/projects/3/mode', ['mode' => $mode, 'staging_open' => $staging]);
        api_route('/api/v1/projects/3', m4_detail());

        return m4_get('/projects/3/overview')->body();
    };

    it('is absent for a project_admin who is not an installation administrator', function () use ($overview): void {
        sign_in();

        assert_not_contains('clara-mode-card', $overview('development', false));
    });

    it('offers only the allowed transitions to is_admin', function () use ($overview): void {
        sign_in(['is_admin' => 1]);

        $dev = $overview('development', false);
        assert_contains('Move to production — keep stored data', $dev);
        assert_contains('name="confirm_delete" value="1" required', $dev);
        assert_not_contains('Change to Analysis', $dev);

        resetApi();
        $production = $overview('production', false);
        assert_contains('Change to Development', $production);
        assert_contains('Change to Analysis', $production);
    });

    it('offers no transition while a staging set is open', function () use ($overview): void {
        sign_in(['is_admin' => 1]);

        $body = $overview('production', true);

        assert_contains('clara-mode-card', $body);
        assert_not_contains('action=set_mode', $body);
        assert_contains('href="/projects/3/setup"', $body);
    });

    it('deletes data on the way to production only with the second confirmation', function (): void {
        sign_in(['is_admin' => 1]);
        api_route('/api/v1/projects/3/mode', ['mode' => 'development', 'staging_open' => false]);

        m4_post('/projects/3/overview', ['mode' => 'production', 'keep_data' => '0'], 'set_mode');
        assert_same(0, m4_count('PUT', '/mode'));

        resetApi();
        api_route('/api/v1/projects/3/mode', ['mode' => 'development', 'staging_open' => false]);
        m4_post('/projects/3/overview', ['mode' => 'production', 'keep_data' => '0', 'confirm_delete' => '1'], 'set_mode');
        assert_same(['mode' => 'production', 'keep_data' => false], m4_body('PUT', '/mode'));
    });

    it('sends keep_data only for development → production', function (): void {
        sign_in(['is_admin' => 1]);
        api_route('/api/v1/projects/3/mode', ['mode' => 'production', 'staging_open' => false]);

        m4_post('/projects/3/overview', ['mode' => 'analysis', 'keep_data' => '1'], 'set_mode');

        assert_same(['mode' => 'analysis'], m4_body('PUT', '/mode'));
    });

    it('is refused to a non-admin by the route guard, before any API call', function (): void {
        sign_in();

        $response = m4_post('/projects/3/overview', ['mode' => 'production', 'keep_data' => '1'], 'set_mode');

        assert_true($response->status() >= 300, 'not handled');
        assert_same(0, m4_count('PUT', '/mode'));
    });
});

describe('End of project card (§6.5, REQ-UI-084)', function (): void {
    $overview = static function (): string {
        queue_shell();
        api_route('/api/v1/projects/3/mode', ['mode' => 'production', 'staging_open' => false]);
        api_route('/api/v1/projects/3', m4_detail());

        return m4_get('/projects/3/overview')->body();
    };

    it('is absent for a project_admin who is not an installation administrator', function () use ($overview): void {
        sign_in();

        $body = $overview();

        assert_not_contains('clara-end-card', $body);
        assert_not_contains('action=end_provision', $body);
        assert_not_contains('action=delete_project', $body);
    });

    it('offers is_admin the provision choice and the typed deletion with the export advice', function () use ($overview): void {
        sign_in(['is_admin' => 1]);

        $body = $overview();

        assert_contains('clara-end-card', $body);
        // The provision: a modal form with the two choices, neither pre-selected.
        assert_contains('action="/projects/3/overview?action=end_provision"', $body);
        assert_same(2, preg_match_all('/<input[^>]*type="radio" name="provision" required/', $body));
        assert_same(0, preg_match('/type="radio" name="provision"[^>]*checked/', $body), 'no provision pre-selected');
        // The deletion: export first, linked to the Export page's ODM card …
        assert_contains('Export the project first', $body);
        assert_contains('href="/projects/3/export"', $body);
        // … no way back, the typed word required by the browser, and the §3.5 confirmation.
        assert_contains('There is no way to get the project back', $body);
        assert_contains('action="/projects/3/overview?action=delete_project"', $body);
        assert_same(1, preg_match('/name="confirm_text"\s+required pattern="DELETE"/', $body));
        assert_contains('data-clara-typed-confirm="DELETE"', $body);
        assert_contains('Type DELETE to confirm', $body);
        assert_contains('data-clara-confirm="Delete the project “8DISC” with all its data? This cannot be undone."', $body);
    });

    it('sends only a known provision and reports what it changed', function (): void {
        sign_in(['is_admin' => 1]);

        $response = m4_post('/projects/3/overview', ['provision' => 'purge'], 'end_provision');
        assert_same(0, m4_count('POST', '/end-provision'));
        assert_same('/projects/3/overview', $response->headers()['Location']);
        assert_contains('Choose whether to delete or to anonymize', $_SESSION['_flash'][0]['text']);

        unset($_SESSION['_flash']);
        resetApi();
        api_route('/api/v1/projects/3/end-provision', ['provision' => 'anonymize', 'records_affected' => 2, 'values_affected' => 12]);
        $response = m4_post('/projects/3/overview', ['provision' => 'anonymize'], 'end_provision');

        assert_same(['provision' => 'anonymize'], m4_body('POST', '/end-provision'));
        assert_same('/projects/3/overview', $response->headers()['Location']);
        assert_same('End provision executed: the record data was anonymized (2 records, 12 values rewritten).', $_SESSION['_flash'][0]['text']);
    });

    it('reports a delete as running in the background', function (): void {
        sign_in(['is_admin' => 1]);
        api_route('/api/v1/projects/3/end-provision', ['provision' => 'delete', 'status' => 'deleting', 'records' => 42], 202);

        $response = m4_post('/projects/3/overview', ['provision' => 'delete'], 'end_provision');

        assert_same(['provision' => 'delete'], m4_body('POST', '/end-provision'));
        assert_same('/projects/3/overview', $response->headers()['Location']);
        assert_same('success', $_SESSION['_flash'][0]['level']);
        assert_same('End provision executed: the record data (42 records) is being deleted in the background. Until that is done, the project\'s records and exports are unavailable.', $_SESSION['_flash'][0]['text']);
    });

    it('shows the conflict of a second execution', function (): void {
        sign_in(['is_admin' => 1]);
        api_route('/api/v1/projects/3/end-provision', ['error' => 'conflict',
            'message' => 'the end-of-project provision has already been executed for this project', 'status' => 409], 409);

        m4_post('/projects/3/overview', ['provision' => 'delete'], 'end_provision');

        assert_same('danger', $_SESSION['_flash'][0]['level']);
    });

    it('deletes nothing unless DELETE was typed exactly', function (): void {
        sign_in(['is_admin' => 1]);

        foreach (['', 'delete', 'Delete', ' DELETE', 'DELETE ', 'DELETED'] as $typed) {
            unset($_SESSION['_flash']);
            $response = m4_post('/projects/3/overview', ['confirm_text' => $typed], 'delete_project');
            assert_same('/projects/3/overview', $response->headers()['Location'], "typed '{$typed}'");
            assert_same('Type DELETE to confirm the deletion — nothing was deleted.', $_SESSION['_flash'][0]['text']);
        }
        assert_same(0, m4_count('DELETE', '/api/v1/projects/3'));
    });

    it('deletes the project and leaves it for the project overview', function (): void {
        sign_in(['is_admin' => 1]);
        api_route('/api/v1/projects/3', ['project_id' => 3, 'project_name' => '8DISC', 'status' => 'deleting', 'records' => 42], 202);

        $response = m4_post('/projects/3/overview', ['confirm_text' => 'DELETE'], 'delete_project');

        assert_same(1, m4_count('DELETE', '/api/v1/projects/3'));
        assert_same(null, m4_body('DELETE', '/api/v1/projects/3'), 'the call carries no body');
        assert_same('/', $response->headers()['Location']);
        assert_same('success', $_SESSION['_flash'][0]['level']);
        assert_same('The project “8DISC” was deleted (42 records). It is no longer available; its data is being removed in the background.', $_SESSION['_flash'][0]['text']);
    });

    it('stays on Overview with the refusal when the API refuses', function (): void {
        sign_in(['is_admin' => 1]);
        api_route('/api/v1/projects/3', ['error' => 'forbidden', 'message' => 'forbidden', 'status' => 403], 403);

        $response = m4_post('/projects/3/overview', ['confirm_text' => 'DELETE'], 'delete_project');

        assert_same('/projects/3/overview', $response->headers()['Location']);
        assert_same('danger', $_SESSION['_flash'][0]['level']);
    });

    it('is refused to a non-admin by the route guard, before any API call', function (): void {
        sign_in();

        $deleting = m4_post('/projects/3/overview', ['confirm_text' => 'DELETE'], 'delete_project');
        $ending = m4_post('/projects/3/overview', ['provision' => 'delete'], 'end_provision');

        assert_true($deleting->status() >= 300 && $ending->status() >= 300, 'not handled');
        assert_same(0, m4_count('DELETE', '/api/v1/projects/3'));
        assert_same(0, m4_count('POST', '/end-provision'));
    });
});

/**
 * Posts files to the Design page the way a browser's multiple file input does: PHP's $_FILES
 * shape, each file written to a temporary path first.
 *
 * @param array<string, string> $files name → content
 */
function m4_upload(string $path, array $files, string $action): \Clara\Response
{
    queue_shell();
    $entry = ['name' => [], 'tmp_name' => [], 'size' => [], 'error' => []];
    foreach ($files as $name => $content) {
        $tmp = (string) tempnam(sys_get_temp_dir(), 'clara-import-');
        file_put_contents($tmp, $content);
        $entry['name'][] = $name;
        $entry['tmp_name'][] = $tmp;
        $entry['size'][] = strlen($content);
        $entry['error'][] = UPLOAD_ERR_OK;
    }
    $request = new \Clara\Request('POST', $path, browser_headers(), ['action' => $action],
        ['csrf_token' => M4_CSRF], [], '', ['import_files' => $entry]);
    try {
        return router_for($request)->dispatch();
    } finally {
        foreach ($entry['tmp_name'] as $tmp) {
            @unlink($tmp);
        }
    }
}

/** A dry run's answer (API §4.10) for the preview tests. */
function m4_import_result(bool $importable = true): array
{
    return [
        'dry_run' => true, 'importable' => $importable,
        'record_identifier' => ['field' => 'study_uid', 'instrument' => 'instrument', 'moved' => true],
        'instruments' => [
            ['id' => null, 'name' => 'instrument', 'renamed_from' => null, 'existing' => true, 'file' => 'Studies.zip', 'origin' => 'fiona.example.org',
                'fields' => [['id' => null, 'row' => 2, 'field_name' => 'study_uid', 'renamed_from' => null, 'source_type' => 'text', 'field_type' => 'text', 'validation_type' => '', 'validation_format' => null]]],
            ['id' => null, 'name' => 'series_2', 'renamed_from' => 'series', 'existing' => false, 'file' => 'Studies.zip', 'origin' => 'fiona.example.org',
                'fields' => [['id' => null, 'row' => 3, 'field_name' => 'series_date', 'renamed_from' => null, 'source_type' => 'text', 'field_type' => 'text', 'validation_type' => 'date', 'validation_format' => 'Y-m-d']]],
        ],
        'warnings' => [
            ['file' => 'Studies.zip', 'row' => 3, 'field' => 'series_date', 'code' => 'converted', 'message' => 'validation date_ymd becomes date'],
            ['file' => 'Studies.zip', 'row' => 4, 'field' => 'scan', 'code' => 'skipped', 'message' => 'file fields are not supported; the field is not imported'],
        ],
        'problems' => $importable ? [] : [['file' => 'dictionary.csv', 'row' => 12, 'field' => 'c', 'code' => 'form_not_contiguous',
            'message' => 'form "demographics" continues here after form "followup"']],
    ];
}

describe('instrument import (§7.6, REQ-UI-053)', function (): void {
    it('previews the chosen files in file-name order through the dry run, writing nothing', function (): void {
        sign_in();
        api_route('/api/v1/projects/3/instruments/import', m4_import_result());

        $response = m4_upload('/projects/3/design', ['Series.zip' => "PK\x03\x04series", 'IncomingStudies.zip' => "PK\x03\x04studies"], 'import_preview');

        assert_same('/projects/3/design#import', $response->headers()['Location']);
        $body = m4_body('POST', '/instruments/import');
        assert_same(true, $body['dry_run'], 'the preview is the dry run');
        assert_same(['IncomingStudies.zip', 'Series.zip'], array_column($body['files'], 'name'), 'file-name order');
        assert_same("PK\x03\x04studies", base64_decode($body['files'][0]['content']));
        assert_same(['IncomingStudies.zip', 'Series.zip'], array_column($_SESSION['_keep']['import']['files'], 'name'));
    });

    it('renders the preview: order, identifier, renames, notes, and an Import that says nothing is mapped', function (): void {
        sign_in();
        $_SESSION['_keep']['import'] = ['files' => [['name' => 'Studies.zip', 'content' => 'eA==']], 'result' => m4_import_result()];
        m4_queue();

        $body = m4_get('/projects/3/design')->body();
        assert_contains('Studies.zip', $body);
        assert_contains('fiona.example.org', $body);
        assert_contains('study_uid moves into instrument and becomes the record identifier.', $body);
        assert_contains('renamed from series', $body);
        assert_contains('receives the first field', $body);
        assert_contains('validation date_ymd becomes date', $body, 'a field\'s note stands beside its row');
        assert_contains('file fields are not supported', $body, 'a skipped field is listed below');
        assert_contains('collect no data until you assign them on the Setup page', $body);
        assert_true(preg_match('/<button class="btn btn-sm btn-primary" type="submit">Import<\/button>/', $body) === 1, 'Import is enabled');
        assert_not_contains('name="import_files[]"', $body, 'the upload form gives way to the preview');
    });

    it('keeps Import disabled while the preview lists a problem, naming its file and row', function (): void {
        sign_in();
        $_SESSION['_keep']['import'] = ['files' => [['name' => 'dictionary.csv', 'content' => 'eA==']], 'result' => m4_import_result(false)];
        m4_queue();

        $body = m4_get('/projects/3/design')->body();
        assert_contains('dictionary.csv, row 12', $body);
        assert_contains('continues here after form', $body);
        assert_true(preg_match('/type="submit" disabled>Import<\/button>/', $body) === 1, 'Import is disabled');
    });

    it('imports the held files in the shown order and drops them afterwards', function (): void {
        sign_in();
        $files = [['name' => 'a.zip', 'content' => 'YQ=='], ['name' => 'b.zip', 'content' => 'Yg==']];
        $_SESSION['_keep']['import'] = ['files' => $files, 'result' => m4_import_result()];
        api_route('/api/v1/projects/3/instruments/import', ['dry_run' => false, 'importable' => true, 'instruments' => []], 201);

        $response = m4_post('/projects/3/design', [], 'import_instruments');

        assert_same('/projects/3/design', $response->headers()['Location']);
        $body = m4_body('POST', '/instruments/import');
        assert_same($files, $body['files']);
        assert_true(!array_key_exists('dry_run', $body), 'the import itself is no dry run');
        assert_true(!isset($_SESSION['_keep']['import']), 'a done import holds nothing');
        assert_contains('instruments created: 1, fields: 2', $_SESSION['_flash'][0]['text']);
        assert_contains('collect no data until they are assigned to an event', $_SESSION['_flash'][0]['text']);
    });

    it('moves a file up and runs the dry run again; cancel drops everything', function (): void {
        sign_in();
        $_SESSION['_keep']['import'] = ['files' => [['name' => 'a.zip', 'content' => 'YQ=='], ['name' => 'b.zip', 'content' => 'Yg==']],
            'result' => m4_import_result()];
        api_route('/api/v1/projects/3/instruments/import', m4_import_result());

        m4_post('/projects/3/design', ['index' => '1', 'direction' => 'up'], 'import_reorder');
        assert_same(['b.zip', 'a.zip'], array_column(m4_body('POST', '/instruments/import')['files'], 'name'));
        assert_same(['b.zip', 'a.zip'], array_column($_SESSION['_keep']['import']['files'], 'name'));

        m4_post('/projects/3/design', [], 'import_cancel');
        assert_true(!isset($_SESSION['_keep']['import']));
    });

    it('offers the field annotation in the field editor and sends it (REQ-DB-046)', function (): void {
        sign_in();
        m4_queue();
        $body = m4_get('/projects/3/design/instruments/7', ['field' => 'new'])->body();
        assert_contains('name="field_annotation"', $body);
        assert_not_contains('inputmode="numeric" name="choice_code[]"', $body, 'choice codes may be text (REQ-VAL-022)');
    });
});
