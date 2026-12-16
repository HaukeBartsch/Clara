<?php
// The installation-wide write switch of the Clara assistant (ASSISTANT_ALLOW_WRITE, REQ-CFG-046,
// REQ-AI-017): with 0 the page offers no "Enable changes", the switch only ever turns writes off,
// tools/list offers the read tools only, and the dispatcher refuses every write tool whatever the
// session flag says. With the default 1, REQ-AI-006 is unchanged.

declare(strict_types=1);

use Clara\ApiClient;
use Clara\Logger;
use Clara\Mcp\Server;
use Clara\Mcp\Tools;
use Clara\Session;

const AW_CSRF = 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa';

function aw_tools(bool $writesAllowed): Tools
{
    $config = test_config(['ASSISTANT_ALLOW_WRITE' => $writesAllowed ? '1' : '0']);
    $logger = new Logger('error', true);
    $api = new ApiClient($config, $logger, http_request('POST', '/mcp', json_headers()), new FakeTransport());

    return new Tools($api, $logger, $writesAllowed);
}

/** @return list<string> */
function aw_listed(Tools $tools): array
{
    $answer = (new Server($tools))->handle((string) json_encode(['jsonrpc' => '2.0', 'id' => 1, 'method' => 'tools/list']));

    return array_map(static fn (array $tool): string => $tool['name'], $answer['payload']['result']['tools'] ?? []);
}

function aw_page(string $allow): string
{
    sign_in(['is_admin' => 1]);
    queue_shell();

    return router_for(
        http_request('GET', '/admin', browser_headers(), [], ['section' => 'assistant']),
        test_config(['ASSISTANT_ALLOW_WRITE' => $allow])
    )->dispatch()->body();
}

describe('assistant write switch — configuration (REQ-CFG-046)', function (): void {
    it('allows writes by default and reads 0 as off', function (): void {
        assert_same(true, test_config()->assistantAllowWrite);
        assert_same(true, test_config(['ASSISTANT_ALLOW_WRITE' => '1'])->assistantAllowWrite);
        assert_same(false, test_config(['ASSISTANT_ALLOW_WRITE' => '0'])->assistantAllowWrite);
    });

    it('refuses to start on anything but 0 or 1', function (): void {
        foreach (['yes', 'false', 'off', ''] as $value) {
            $error = assert_throws(Throwable::class, static fn () => test_config(['ASSISTANT_ALLOW_WRITE' => $value]));
            assert_contains('ASSISTANT_ALLOW_WRITE must be 0 or 1', $error->getMessage());
        }
    });
});

describe('assistant write switch — MCP dispatcher (REQ-AI-017)', function (): void {
    it('offers every tool when writes are allowed, and only the read tools when not', function (): void {
        $all = aw_listed(aw_tools(true));
        $readOnly = aw_listed(aw_tools(false));

        assert_true(in_array('create_records', $all, true), 'the write tools are listed by default');
        assert_true(in_array('list_projects', $readOnly, true), 'the read tools stay');
        foreach (aw_tools(true)->definitions() as $definition) {
            if ($definition['x_mode'] === 'write') {
                assert_true(!in_array($definition['name'], $readOnly, true), $definition['name'] . ' is still offered');
            }
        }
    });

    it('refuses a write tool even in a session switched to read-write', function (): void {
        sign_in(['is_admin' => 1]);
        Session::setAssistantWriteMode(true);

        $result = aw_tools(false)->call('add_event', ['project_id' => 1, 'event_name' => 'Visit 2', 'arm_num' => 1]);

        assert_same(true, $result['isError'] ?? false);
        assert_contains('writes_disabled', $result['content'][0]['text']);
        assert_same(0, api_calls_to('/api/v1/projects'), 'nothing reached the API');
    });

    it('still gates on the session flag when writes are allowed (REQ-AI-006)', function (): void {
        sign_in(['is_admin' => 1]);

        $result = aw_tools(true)->call('add_event', ['project_id' => 1, 'event_name' => 'Visit 2', 'arm_num' => 1]);

        assert_contains('read_only', $result['content'][0]['text']);
    });
});

describe('assistant write switch — Assistant page (REQ-AI-017)', function (): void {
    it('offers "Enable changes" by default', function (): void {
        $body = aw_page('1');

        assert_contains('action=assistant_mode', $body);
        assert_contains('Enable changes', $body);
        assert_not_contains('data-clara-as-writes-disabled', $body);
    });

    it('offers no switch and says why when writes are off', function (): void {
        $body = aw_page('0');

        assert_not_contains('action=assistant_mode', $body);
        assert_not_contains('Enable changes', $body);
        assert_contains('data-clara-as-writes-disabled', $body);
        assert_contains('ASSISTANT_ALLOW_WRITE=0', $body);
    });

    it('shows read-only even when the session was switched before the setting changed', function (): void {
        sign_in(['is_admin' => 1, 'assistant_write' => true]);
        queue_shell();

        $body = router_for(
            http_request('GET', '/admin', browser_headers(), [], ['section' => 'assistant']),
            test_config(['ASSISTANT_ALLOW_WRITE' => '0'])
        )->dispatch()->body();

        assert_not_contains('Read &amp; write', $body);
        assert_contains('Read-only', $body);
    });

    it('refuses to switch the session to read-write', function (): void {
        sign_in(['is_admin' => 1, 'assistant_write' => true]);
        queue_shell();

        $response = router_for(
            http_request('POST', '/admin', browser_headers(), ['csrf_token' => AW_CSRF, 'mode' => 'write'], ['action' => 'assistant_mode']),
            test_config(['ASSISTANT_ALLOW_WRITE' => '0'])
        )->dispatch();

        assert_same(302, $response->status());
        assert_same(false, Session::assistantWriteMode());
    });

    it('switches as before when writes are allowed (REQ-AI-006)', function (): void {
        sign_in(['is_admin' => 1]);
        queue_shell();

        router_for(
            http_request('POST', '/admin', browser_headers(), ['csrf_token' => AW_CSRF, 'mode' => 'write'], ['action' => 'assistant_mode'])
        )->dispatch();

        assert_same(true, Session::assistantWriteMode());
    });
});
