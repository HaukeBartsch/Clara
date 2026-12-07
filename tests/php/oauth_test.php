<?php
// The web layer owns browser-session state; the Go API owns OIDC discovery,
// authorization URL creation, PKCE exchange and ID-token verification.

declare(strict_types=1);

use Clara\ApiClient;
use Clara\Config;
use Clara\Logger;
use Clara\Oauth;
use Clara\Request;
use Clara\Session;

function oauth_config(array $overrides = []): Config
{
    return test_config(array_merge([
        'OAUTH2_1_ISSUER' => 'https://idp.example.org',
        'OAUTH2_1_CLIENT_ID' => 'csms',
        'OAUTH2_1_NAMES' => 'Hospital 1',
    ], $overrides));
}

function oauth_flow_response(array $overrides = []): array
{
    return array_merge([
        'authorize_url' => 'https://idp.example.org/as/authorization.oauth2?response_type=code&state=state-123',
        'state' => 'state-123',
        'code_verifier' => str_repeat('v', 64),
        'nonce' => 'nonce-123',
    ], $overrides);
}

function oauth_client(Config $config): Oauth
{
    $logger = new Logger('error', true);
    $request = http_request('GET', '/login', browser_headers());
    $api = new ApiClient($config, $logger, $request, new FakeTransport());

    return new Oauth($api, $config, $logger);
}

describe('OAuth2 authorization code through the Go API (Sequence A)', function (): void {
    it('asks the API for the provider redirect and stores one browser-bound transaction', function (): void {
        api_route('/api/v1/auth/oauth/start', oauth_flow_response());
        $config = oauth_config();
        $oauth = oauth_client($config);

        $url = $oauth->begin($config->oauthProviders[0], 'Hospital 1');

        assert_same(oauth_flow_response()['authorize_url'], $url);
        assert_same(1, api_request_body('/api/v1/auth/oauth/start')['provider']);
        assert_same('state-123', $_SESSION['_oauth_txn']['state']);
        assert_same(str_repeat('v', 64), $_SESSION['_oauth_txn']['code_verifier']);
        assert_same('nonce-123', $_SESSION['_oauth_txn']['nonce']);
        assert_same('Hospital 1', $_SESSION['_oauth_txn']['source_name']);
        assert_same('login', $_SESSION['_oauth_txn']['purpose']);
    });

    it('passes only the code, PKCE verifier and nonce to the API callback login', function (): void {
        api_route('/api/v1/auth/oauth/start', oauth_flow_response());
        api_route('/api/v1/auth/login', [
            'id' => 12, 'email' => 'member@example.org', 'display_name' => 'Member',
            'is_admin' => false, 'auth_source' => 'oauth2', 'ui_language' => 'en', 'ui_theme' => null,
        ]);
        $config = oauth_config();
        $oauth = oauth_client($config);
        $oauth->begin($config->oauthProviders[0], 'Hospital 1');

        $result = $oauth->complete('the-code', 'state-123');
        $body = api_request_body('/api/v1/auth/login');

        assert_same('member@example.org', $result['user']['email']);
        assert_same('Hospital 1', $result['source_name']);
        assert_same('oauth2', $body['source']);
        assert_same('https://idp.example.org', $body['provider']);
        assert_same('the-code', $body['authorization_code']);
        assert_same(str_repeat('v', 64), $body['code_verifier']);
        assert_same('nonce-123', $body['assertion_nonce']);
        assert_true(!isset($body['email']), 'PHP does not choose the authenticated email');
        assert_true(!isset($body['assertion']), 'PHP does not inspect or forward an ID token');
    });

    it('consumes state before rejecting a forged or replayed callback', function (): void {
        api_route('/api/v1/auth/oauth/start', oauth_flow_response());
        $config = oauth_config();
        $oauth = oauth_client($config);
        $oauth->begin($config->oauthProviders[0], 'Hospital 1');

        $error = assert_throws(
            Clara\ApiException::class,
            static fn () => $oauth->complete('a-code', 'forged-state')
        );
        assert_same('state_mismatch', $error->code());
        $again = assert_throws(
            Clara\ApiException::class,
            static fn () => $oauth->complete('a-code', 'state-123')
        );
        assert_same('state_mismatch', $again->code());
        assert_same(0, api_calls_to('/api/v1/auth/login'));
    });

    it('establishes the PHP session only after the API completes OIDC verification and login', function (): void {
        api_route('/api/v1/auth/oauth/start', oauth_flow_response());
        api_route('/api/v1/auth/login', [
            'id' => 12, 'email' => 'member@example.org', 'display_name' => 'Member',
            'is_admin' => false, 'auth_source' => 'oauth2', 'ui_language' => 'en', 'ui_theme' => null,
        ]);
        $config = oauth_config();
        $oauth = oauth_client($config);
        $oauth->begin($config->oauthProviders[0], 'Hospital 1');

        $response = router_for(
            http_request('GET', '/auth/callback', browser_headers(), [], ['code' => 'the-code', 'state' => 'state-123']),
            $config
        )->dispatch();

        assert_same(302, $response->status());
        assert_same('/', $response->headers()['Location']);
        assert_true(Session::isAuthenticated());
        assert_same('member@example.org', Session::email());
        assert_same('Hospital 1', Session::selectedSourceName());
    });

    it('runs Control Panel diagnostics through the API without calling login', function (): void {
        api_route('/api/v1/auth/oauth/start', oauth_flow_response());
        api_route('/api/v1/auth/oauth/test', [
            'ok' => true, 'issuer' => 'https://idp.example.org',
            'discovery_status' => 200, 'token_status' => 200, 'userinfo_status' => 0,
            'userinfo_claims' => [], 'id_token_claims' => ['provider_subject' => 'subject-7'],
        ]);
        $config = oauth_config();
        $oauth = oauth_client($config);
        $oauth->begin($config->oauthProviders[0], '', 'auth_test');

        $report = $oauth->completeTest('test-code', 'state-123');
        $body = api_request_body('/api/v1/auth/oauth/test');

        assert_same(true, $report['ok']);
        assert_same('test-code', $body['code']);
        assert_same('nonce-123', $body['nonce']);
        assert_same(0, api_calls_to('/api/v1/auth/login'));
    });

    it('consumes the browser transaction when the provider returns an authorization error', function (): void {
        api_route('/api/v1/auth/oauth/start', oauth_flow_response());
        api_route('/api/v1/i18n/bundle', ['language' => 'en', 'strings' => []]);
        $config = oauth_config();
        $oauth = oauth_client($config);
        $oauth->begin($config->oauthProviders[0], 'Hospital 1');
        sign_in(['is_admin' => 1]);

        $response = router_for(
            http_request('GET', '/auth/callback', browser_headers(), [], [
                'error' => 'access_denied', 'state' => 'state-123',
            ]),
            $config
        )->dispatch();

        assert_same(200, $response->status());
        assert_true(!isset($_SESSION['_oauth_txn']), 'the callback transaction is single-use');
        assert_same(0, api_calls_to('/api/v1/auth/login'));
    });

    /** A provider test's return to the callback, then the section the browser is sent on to (REQ-AUTH-105). */
    $returnFromTest = static function (array $query): string {
        api_route('/api/v1/auth/oauth/start', oauth_flow_response());
        api_route('/api/v1/i18n/bundle', ['language' => 'en', 'strings' => []]);
        $config = oauth_config();
        sign_in(['is_admin' => 1]);
        oauth_client($config)->begin($config->oauthProviders[0], '', 'auth_test');

        $callback = router_for(http_request('GET', '/auth/callback', browser_headers(), [], $query), $config)->dispatch();
        assert_same(302, $callback->status());
        assert_true(!isset($_SESSION['_oauth_txn']), 'the callback transaction is single-use');
        assert_same(0, api_calls_to('/api/v1/auth/oauth/test'));
        queue_shell();

        return router_for(http_request('GET', '/admin', browser_headers(), [], ['section' => 'auth']), $config)->dispatch()->body();
    };

    it('shows the provider\'s own error and description when a test comes back with one', function () use ($returnFromTest): void {
        $body = $returnFromTest([
            'error' => 'invalid_request', 'state' => 'state-123',
            'error_description' => "Invalid redirect_uri <b>x</b>\x01",
        ]);

        assert_contains('Provider answer', $body);
        assert_contains('The provider returned an error instead of an authorization code', $body);
        assert_contains('<code>invalid_request</code>', $body);
        assert_contains('<code>Invalid redirect_uri &lt;b&gt;x&lt;/b&gt;</code>', $body, 'escaped, control characters dropped');
        assert_not_contains('never completed as one flow', $body);
    });

    it('says the answer belongs to another flow when its state is not this test\'s', function () use ($returnFromTest): void {
        $body = $returnFromTest(['code' => 'the-code', 'state' => 'state-from-another-tab']);

        assert_contains('belongs to a different sign-in or test', $body);
        assert_not_contains('the-code', $body);
    });

    it('says the provider came back without a code', function () use ($returnFromTest): void {
        $body = $returnFromTest(['state' => 'state-123']);

        assert_contains('without an authorization code or an error', $body);
    });

    /** The provider's test button, then the section as the browser finds it when it comes back (REQ-AUTH-101). */
    $testThenRender = static function (Clara\Config $config): array {
        queue_shell();
        $start = router_for(http_request('POST', '/admin', browser_headers(), [
            'csrf_token' => str_repeat('a', 64), 'provider' => '1',
        ], ['action' => 'test_oauth']), $config)->dispatch();
        queue_shell();

        return [$start, router_for(http_request('GET', '/admin', browser_headers(), [], ['section' => 'auth']), $config)->dispatch()->body()];
    };

    it('shows that the API has loaded a provider once its test reached the redirect', function () use ($testThenRender): void {
        sign_in(['is_admin' => 1]);
        api_route('/api/v1/auth/oauth/start', [
            'authorize_url' => 'https://idp.example.org/as/authorization.oauth2?client_id=csms-x&state=state-123&nonce=nonce-123',
        ] + oauth_flow_response());

        [$start, $body] = $testThenRender(oauth_config());

        assert_same(302, $start->status());
        assert_contains('The API has loaded this provider (OAUTH2_1)', $body);
        assert_contains('<code>https://idp.example.org/as/authorization.oauth2</code>', $body);
        assert_contains('<code>csms-x</code>', $body);
        assert_not_contains('state-123', json_encode($_SESSION['_auth_test_starts']));
        assert_not_contains('nonce-123', json_encode($_SESSION['_auth_test_starts']));
        assert_true(Session::authTestStart(1, 'https://other.example.org') === null, 'another issuer does not inherit it');
    });

    it('warns when the API sent a different client ID than the web layer reads from .env', function () use ($testThenRender): void {
        sign_in(['is_admin' => 1]);
        api_route('/api/v1/auth/oauth/start', [
            'authorize_url' => 'https://idp.example.org/as/authorization.oauth2?client_id=stale-id&state=s',
        ] + oauth_flow_response());

        [, $body] = $testThenRender(oauth_config());

        assert_contains('The API sent client ID &quot;stale-id&quot; to the provider, but this page reads client ID &quot;csms&quot;', $body);
        assert_contains('systemctl restart clara-api &amp;&amp; systemctl reload php-fpm', $body);
    });

    it('does not warn when the API and the web layer name the same client ID', function () use ($testThenRender): void {
        sign_in(['is_admin' => 1]);
        api_route('/api/v1/auth/oauth/start', [
            'authorize_url' => 'https://idp.example.org/as/authorization.oauth2?client_id=csms&state=s',
        ] + oauth_flow_response());

        [, $body] = $testThenRender(oauth_config());

        assert_contains('The API has loaded this provider (OAUTH2_1)', $body);
        assert_not_contains('The API sent client ID', $body);
    });

    it('shows the redirect URI the API sent, apart from the authorization endpoint', function () use ($testThenRender): void {
        sign_in(['is_admin' => 1]);
        api_route('/api/v1/auth/oauth/start', [
            'authorize_url' => 'https://idp.example.org/as/authorization.oauth2?client_id=csms'
                . '&redirect_uri=' . rawurlencode('http://localhost:8000/auth/callback') . '&state=s',
        ] + oauth_flow_response());

        [, $body] = $testThenRender(oauth_config());

        assert_contains('sent first to the provider&#039;s authorization endpoint', $body);
        assert_contains('return it to the redirect URI', $body);
        assert_contains('<code>http://localhost:8000/auth/callback</code></div>', $body);
        assert_not_contains('The API sent redirect URI', $body);
    });

    it('warns when the API sent a different redirect URI than the card lists to register', function () use ($testThenRender): void {
        sign_in(['is_admin' => 1]);
        api_route('/api/v1/auth/oauth/start', [
            'authorize_url' => 'https://idp.example.org/as/authorization.oauth2?client_id=csms'
                . '&redirect_uri=' . rawurlencode('https://old.example.org/auth/callback') . '&state=s',
        ] + oauth_flow_response());

        [, $body] = $testThenRender(oauth_config());

        assert_contains('The API sent redirect URI &quot;https://old.example.org/auth/callback&quot; to the provider, but this page lists &quot;http://localhost:8000/auth/callback&quot;', $body);
    });

    it('reads a record kept before the redirect URI was as one without it', function (): void {
        $_SESSION['_auth_test_starts'][1] = ['issuer' => 'https://idp.example.org', 'endpoint' => 'https://idp.example.org/a', 'client_id' => 'c', 'at' => 1];

        assert_same('', Session::authTestStart(1, 'https://idp.example.org')['redirect_uri']);
    });

    /** The Authentication Test section as an administrator sees it under one configuration. */
    $renderAuthSection = static function (Clara\Config $config): string {
        sign_in(['is_admin' => 1]);
        queue_shell();

        return router_for(http_request('GET', '/admin', browser_headers(), [], ['section' => 'auth']), $config)->dispatch()->body();
    };

    it('warns about a configured address that is not under WEB_PUBLIC_URL', function () use ($renderAuthSection): void {
        $body = $renderAuthSection(oauth_config([
            'WEB_PUBLIC_URL' => 'https://clara.example.org:4444',
            'OAUTH2_1_REDIRECT_URI' => 'http://localhost:8000/auth/callback',
            'OAUTH2_1_POST_LOGOUT_REDIRECT_URI' => 'https://clara.example.org/auth/logged-out',
        ]));

        assert_contains('OAUTH2_1_REDIRECT_URI is set to &quot;http://localhost:8000/auth/callback&quot;, which is not under', $body);
        assert_contains('WEB_PUBLIC_URL (&quot;https://clara.example.org:4444&quot;)', $body);
        // Same host, default port 443 — not CLARA's 4444.
        assert_contains('OAUTH2_1_POST_LOGOUT_REDIRECT_URI is set to &quot;https://clara.example.org/auth/logged-out&quot;', $body);
    });

    it('does not warn about an address under WEB_PUBLIC_URL, however its default port or case is written', function () use ($renderAuthSection): void {
        $body = $renderAuthSection(oauth_config([
            'WEB_PUBLIC_URL' => 'https://clara.example.org',
            'OAUTH2_1_REDIRECT_URI' => 'HTTPS://Clara.Example.org:443/auth/callback',
        ]));

        assert_not_contains('which is not under', $body);
    });

    it('does not warn about an address left to its default', function () use ($renderAuthSection): void {
        $body = $renderAuthSection(oauth_config(['WEB_PUBLIC_URL' => 'https://clara.example.org:4444']));

        assert_contains('<code>https://clara.example.org:4444/auth/callback</code>', $body);
        assert_not_contains('which is not under', $body);
    });

    it('says nothing of the kind before a test, or after one the API refused', function () use ($testThenRender): void {
        sign_in(['is_admin' => 1]);
        $config = oauth_config();
        queue_shell();
        $before = router_for(http_request('GET', '/admin', browser_headers(), [], ['section' => 'auth']), $config)->dispatch()->body();
        assert_not_contains('The API has loaded this provider', $before);

        Session::setAuthTestStart(1, $config->oauthProviders[0]['issuer'], 'https://idp.example.org/a?client_id=c', 1);
        api_route('/api/v1/auth/oauth/start', ['error' => 'unknown_provider', 'message' => '', 'status' => 400], 400);
        [$start, $body] = $testThenRender($config);

        assert_contains('This provider is not configured.', $start->body());
        assert_not_contains('The API has loaded this provider', $start->body());
        assert_not_contains('The API has loaded this provider', $body);
    });

    /**
     * Renders the Control Panel's authentication section around one stored diagnostic report,
     * which is what the callback leaves behind (§2.11). The page is where a report becomes an
     * explanation — and where fields the API had already computed used to be dropped.
     */
    $renderAuthReport = static function (array $report): string {
        sign_in(['is_admin' => 1]);
        queue_shell();
        Session::setAuthTestReport(array_merge(['kind' => 'oauth'], $report));

        $response = router_for(http_request('GET', '/admin', browser_headers(), [], ['section' => 'auth']))->dispatch();

        return $response->body();
    };

    it('names the stage and reason a provider test failed at, and keeps showing what userinfo answered', function () use ($renderAuthReport): void {
        $body = $renderAuthReport([
            'ok' => false, 'issuer' => 'https://idp.example.org',
            'stage' => 'assertion', 'error' => 'email_unverified',
            'discovery_status' => 200, 'token_status' => 200, 'userinfo_status' => 200,
            'endpoints' => [
                'authorize' => 'https://idp.example.org/as/authorization.oauth2',
                'token' => 'https://idp.example.org/as/token.oauth2',
                'userinfo' => 'https://idp.example.org/idp/userinfo.openid',
            ],
            // The split claim release REQ-AUTH-078 admits: the address came from userinfo, and
            // that answer is the evidence about the provider configuration an administrator is
            // reading a failed run for.
            'userinfo_claims' => ['sub' => 'subject-42', 'email' => 'split@example.org', 'groups' => ['nephrology']],
            'id_token_claims' => [],
        ]);

        assert_contains('ID-token verification', $body);
        assert_contains('No verified e-mail address came back', $body);
        assert_contains('/idp/userinfo.openid', $body);
        assert_contains('split@example.org', $body, 'claims render on a failed run too');
        assert_contains('nephrology', $body);
    });

    it('reports the status each endpoint answered with, so a 404 is not read as an outage', function () use ($renderAuthReport): void {
        $body = $renderAuthReport([
            'ok' => false, 'issuer' => 'https://idp.example.org/idp',
            'stage' => 'discovery', 'error' => 'provider_unavailable',
            'discovery_status' => 404, 'token_status' => 0, 'userinfo_status' => 0,
            'userinfo_claims' => [], 'id_token_claims' => [],
        ]);

        assert_contains('Discovery HTTP 404', $body);
        // A host that never answers is the same report with 0, which is what the status line now
        // says out loud beside this sentence.
        assert_contains('not be reached', $body);
        assert_contains('A 0 means no response arrived', $body);
    });

    it('names an issuer mismatch as configuration rather than as an outage', function () use ($renderAuthReport): void {
        $body = $renderAuthReport([
            'ok' => false, 'issuer' => 'https://idp.example.org',
            'stage' => 'discovery', 'error' => 'provider_issuer_mismatch',
            'discovery_status' => 200, 'token_status' => 0, 'userinfo_status' => 0,
            'userinfo_claims' => [], 'id_token_claims' => [],
        ]);

        assert_contains('Discovery HTTP 200', $body);
        assert_contains('Copy the value from that document into OAUTH2_n_ISSUER', $body);
    });

    it('shows both claim sets of a successful run, each under its own heading', function () use ($renderAuthReport): void {
        $body = $renderAuthReport([
            'ok' => true, 'issuer' => 'https://idp.example.org',
            'discovery_status' => 200, 'token_status' => 200, 'userinfo_status' => 200,
            'endpoints' => ['authorize' => 'https://idp.example.org/as/authorization.oauth2'],
            'userinfo_claims' => ['sub' => 'subject-42', 'email' => 'sso@example.org'],
            'id_token_claims' => ['provider_subject' => 'subject-42', 'address_source' => 'id_token'],
        ]);

        assert_contains('Discovery HTTP 200; token endpoint HTTP 200; userinfo endpoint HTTP 200', $body);
        assert_contains('Claims from the userinfo endpoint', $body);
        assert_contains('Identity from the verified ID token', $body);
        assert_contains('subject-42', $body);
        // Nothing on an unsuccessful run's page, and nothing here either: the report is the
        // only thing rendered, stage and statuses aside.
        assert_not_contains('did not complete', $body);
    });

    it('renders a stage or reason this page has never seen as itself instead of failing the page', function () use ($renderAuthReport): void {
        // Development mode throws on a missing UI string, so an untranslated identifier reaching
        // t() would take the whole Control Panel down on a newer API.
        $body = $renderAuthReport([
            'ok' => false, 'stage' => 'revoked_gracefully', 'error' => 'provider_sent_a_twist',
            'discovery_status' => 200, 'token_status' => 200, 'userinfo_status' => 0,
            'userinfo_claims' => [], 'id_token_claims' => [],
        ]);

        assert_contains('revoked_gracefully', $body);
        assert_contains('provider_sent_a_twist', $body);
    });
});

describe('a provider round trip that cannot start (§2.2)', function (): void {
    $unavailable = [
        'error' => 'provider_unavailable', 'message' => 'the authentication provider could not be reached', 'status' => 502,
    ];

    it('forgets the chosen name, so the next visit shows the picker instead of the same failure', function () use ($unavailable): void {
        // A name whose only source is one provider starts its round trip from GET /login itself
        // (REQ-AUTH-066). Remembered after a failed start, it would fail every later visit too.
        api_route('/api/v1/auth/oauth/start', $unavailable, 502);
        api_route('/api/v1/i18n/bundle', ['language' => 'en', 'strings' => []]);
        $config = oauth_config(['OAUTH2_1_NAMES' => 'PingFed', 'LOCAL_LOGIN_NAMES' => 'Local']);
        Session::selectSourceName('PingFed');

        $response = router_for(new Request('GET', '/login', browser_headers(), [], [], [], 'a3f9c21e'), $config)->dispatch();

        assert_same(503, $response->status());
        assert_contains('The sign-in service could not be reached', $response->body());
        // What the generic 500 page showed for debugging (REQ-UI-050); test_config is development.
        assert_contains('Reference: a3f9c21e', $response->body());
        assert_contains(
            'Clara\ApiException: the authentication provider could not be reached at POST /api/v1/auth/oauth/start'
                . ' (OAUTH2_1_ISSUER=https://idp.example.org)',
            $response->body()
        );
        assert_contains('<a class="btn btn-primary btn-sm mt-3" href="/login">Back to sign-in</a>', $response->body());
        assert_same('', Session::selectedSourceName());
        assert_true(!isset($_SESSION['_oauth_txn']), 'a failed start leaves no transaction behind');

        $again = router_for(http_request('GET', '/login', browser_headers()), $config)->dispatch();

        assert_same(200, $again->status());
        assert_contains('data-clara-source-picker', $again->body());
        assert_same(1, api_calls_to('/api/v1/auth/oauth/start'));
    });

    it('keeps the provider address and the failing call off the page in production (REQ-UI-050)', function () use ($unavailable): void {
        api_route('/api/v1/auth/oauth/start', $unavailable, 502);
        api_route('/api/v1/i18n/bundle', ['language' => 'en', 'strings' => []]);
        $config = oauth_config([
            'OAUTH2_1_NAMES' => 'PingFed', 'LOCAL_LOGIN_NAMES' => 'Local',
            'APP_ENV' => 'production', 'WEB_PUBLIC_URL' => 'https://csms.example.org',
        ]);
        Session::selectSourceName('PingFed');

        $body = router_for(new Request('GET', '/login', browser_headers(), [], [], [], 'a3f9c21e'), $config)
            ->dispatch()->body();

        assert_contains('The sign-in service could not be reached', $body);
        assert_contains('Reference: a3f9c21e', $body);
        assert_not_contains('idp.example.org', $body);
        assert_not_contains('/api/v1/', $body);
    });

    it('answers a provider button whose start fails with the same page', function () use ($unavailable): void {
        api_route('/api/v1/auth/oauth/start', $unavailable, 502);
        api_route('/api/v1/i18n/bundle', ['language' => 'en', 'strings' => []]);
        $config = oauth_config([
            'OAUTH2_2_ISSUER' => 'https://idp2.example.org',
            'OAUTH2_2_CLIENT_ID' => 'csms',
            'OAUTH2_2_NAMES' => 'Hospital 1',
            'LOCAL_LOGIN_NAMES' => 'Local',
        ]);
        $_SESSION = ['csrf_token' => str_repeat('c', 64)];
        Session::selectSourceName('Hospital 1');

        $response = router_for(http_request(
            'POST', '/login', browser_headers(),
            ['csrf_token' => str_repeat('c', 64), 'provider' => '2'],
            ['action' => 'oauth']
        ), $config)->dispatch();

        assert_same(503, $response->status());
        assert_contains('href="/login">Back to sign-in</a>', $response->body());
        assert_same(2, api_request_body('/api/v1/auth/oauth/start')['provider']);
        assert_same('', Session::selectedSourceName());
    });
});

describe('the provider buttons of the login page (§2.2)', function (): void {
    it('names a provider by its OAUTH2_n_NAMES, with a padlock icon', function (): void {
        api_route('/api/v1/i18n/bundle', ['language' => 'en', 'strings' => []]);
        $config = oauth_config(['OAUTH2_1_NAMES' => 'Hospital 1', 'LOCAL_LOGIN_NAMES' => 'Hospital 1, Local']);
        Session::selectSourceName('Hospital 1');

        $body = router_for(http_request('GET', '/login', browser_headers()), $config)->dispatch()->body();

        assert_contains('<span>Sign in with Hospital 1</span>', $body);
        assert_not_contains('Sign in with idp.example.org', $body);
        assert_contains('stroke="currentColor"', $body);
        assert_contains('aria-hidden="true"', $body);
    });

    it('tells two providers of one name apart by their hosts', function (): void {
        api_route('/api/v1/i18n/bundle', ['language' => 'en', 'strings' => []]);
        $config = oauth_config([
            'OAUTH2_1_NAMES' => 'Hospital 1',
            'OAUTH2_2_ISSUER' => 'https://idp2.example.org',
            'OAUTH2_2_CLIENT_ID' => 'csms',
            'OAUTH2_2_NAMES' => 'Hospital 1',
        ]);
        Session::selectSourceName('Hospital 1');

        $body = router_for(http_request('GET', '/login', browser_headers()), $config)->dispatch()->body();

        assert_contains('Sign in with Hospital 1 (idp.example.org)', $body);
        assert_contains('Sign in with Hospital 1 (idp2.example.org)', $body);
    });
});

describe('the local-account form beside provider buttons (§2.2)', function (): void {
    it('keeps the form behind "Sign in with a local account" until asked for', function (): void {
        api_route('/api/v1/i18n/bundle', ['language' => 'en', 'strings' => []]);
        $config = oauth_config(['OAUTH2_1_NAMES' => 'Hospital 1', 'LOCAL_LOGIN_NAMES' => 'Hospital 1, Local']);
        Session::selectSourceName('Hospital 1');

        $body = router_for(http_request('GET', '/login', browser_headers()), $config)->dispatch()->body();

        assert_contains('<details class="clara-local-login">', $body);
        assert_contains('Sign in with a local account</summary>', $body);
        assert_contains('action="/login?action=credentials"', $body);
    });

    it('opens it again when a credential attempt comes back', function (): void {
        $_SESSION = ['csrf_token' => str_repeat('c', 64)];
        api_route('/api/v1/i18n/bundle', ['language' => 'en', 'strings' => []]);
        api_route('/auth/verify-password', ['error' => 'bad_password', 'message' => 'invalid email or password', 'status' => 401], 401);
        api_route('/auth/login', ['error' => 'bad_password', 'message' => 'invalid email or password', 'status' => 401], 401);
        $config = oauth_config(['OAUTH2_1_NAMES' => 'Hospital 1', 'LOCAL_LOGIN_NAMES' => 'Hospital 1, Local']);
        Session::selectSourceName('Hospital 1');

        $body = router_for(http_request(
            'POST', '/login', browser_headers(),
            ['csrf_token' => str_repeat('c', 64), 'email' => 'a@example.org', 'password' => 'wrong'],
            ['action' => 'credentials']
        ), $config)->dispatch()->body();

        assert_contains('not recognised', $body);
        assert_contains('<details class="clara-local-login" open>', $body);
    });

    it('shows the form as before when no provider is on offer', function (): void {
        api_route('/api/v1/i18n/bundle', ['language' => 'en', 'strings' => []]);
        $config = oauth_config(['OAUTH2_1_NAMES' => 'Hospital 1', 'LOCAL_LOGIN_NAMES' => 'Local']);
        Session::selectSourceName('Local');

        $body = router_for(http_request('GET', '/login', browser_headers()), $config)->dispatch()->body();

        assert_contains('action="/login?action=credentials"', $body);
        assert_not_contains('clara-local-login', $body);
    });
});
