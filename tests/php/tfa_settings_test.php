<?php
// The self-service second factor (§2.5, REQ-UI-039): the status view, enrollment driven
// through the session identity, disable behind a fresh code — and the one property that
// makes the whole page safe to reload: a secret or a recovery code exists on exactly one
// response and in no state at all (REQ-AUTH-056).
//
// Queue order matters in this file: the fake transport answers the first fragment it finds
// in the URL, and `/users/me/tfa` is a prefix of every action under it.

declare(strict_types=1);

use Clara\Session;

const TFA_CSRF = 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa';

/** Queues the status read plus the shell's own reads (bundle, languages, sidebar). */
function queue_tfa_status(array $status = []): void
{
    queue_shell();
    queue_sidebar_projects();
    api_route('/api/v1/users/me/tfa', array_merge([
        'method' => 'off', 'enrolled_at' => null, 'recovery_codes_remaining' => 0,
    ], $status));
}

/** POSTs one of the page's mutations with a valid CSRF token. */
function tfa_post(string $action, array $fields = []): Clara\Response
{
    return router_for(http_request(
        'POST', '/account/two-factor', browser_headers(),
        array_merge(['csrf_token' => TFA_CSRF], $fields),
        ['action' => $action]
    ))->dispatch();
}

describe('two-factor settings (§2.5, REQ-UI-039)', function (): void {
    it('shows the current method and the ways to enable one', function (): void {
        sign_in();
        queue_tfa_status();

        $response = router_for(http_request('GET', '/account/two-factor', browser_headers()))->dispatch();

        assert_same(200, $response->status());
        assert_contains('Off', $response->body());
        assert_contains('authenticator app', $response->body());
        assert_contains('code by e-mail', $response->body());
    });

    it('shows the method that is on, with when it was enabled', function (): void {
        sign_in();
        queue_tfa_status(['method' => 'totp', 'enrolled_at' => '2026-09-30 12:00:00', 'recovery_codes_remaining' => 8]);

        $response = router_for(http_request('GET', '/account/two-factor', browser_headers()))->dispatch();

        assert_contains('Authenticator app', $response->body());
        assert_contains('2026-09-30 12:00:00', $response->body(), 'a system timestamp is shown as returned (§12 rule 9)');
        assert_contains('8 recovery codes left', $response->body());
    });

    it('offers the disable control only when a factor is on (§3.1)', function (): void {
        sign_in();
        queue_tfa_status();

        $response = router_for(http_request('GET', '/account/two-factor', browser_headers()))->dispatch();

        assert_not_contains('action=disable', $response->body());
    });

    it('shows the TOTP secret once and keeps it out of the session (REQ-AUTH-056)', function (): void {
        sign_in();
        queue_shell();
        api_route('/api/v1/users/me/tfa/totp/enroll', [
            'secret' => 'JBSWY3DPEHPK3PXP',
            'otpauth_uri' => 'otpauth://totp/CLARA:member@example.org?secret=JBSWY3DPEHPK3PXP',
        ]);
        queue_tfa_status();

        $response = tfa_post('totp_start');

        assert_contains('JBSWY3DPEHPK3PXP', $response->body());
        assert_true(!str_contains(serialize($_SESSION), 'JBSWY3DPEHPK3PXP'),
            'a value shown once is stored nowhere (REQ-AUTH-056)');
    });

    it('hands the otpauth URI to the QR panel, hidden until two_factor.js draws it (§2.5)', function (): void {
        sign_in();
        queue_shell();
        api_route('/api/v1/users/me/tfa/totp/enroll', [
            'secret' => 'JBSWY3DPEHPK3PXP',
            'otpauth_uri' => 'otpauth://totp/CLARA:member@example.org?issuer=CLARA&secret=JBSWY3DPEHPK3PXP',
        ]);
        queue_tfa_status();

        $body = tfa_post('totp_start')->body();

        // Escaped like every other attribute value (REQ-UI-004): the & arrives as &amp;.
        assert_contains('data-clara-qr="otpauth://totp/CLARA:member@example.org?issuer=CLARA&amp;secret=JBSWY3DPEHPK3PXP" hidden', $body);
        assert_contains('role="img" aria-label="QR code for your authenticator app"', $body);
        assert_contains('<script type="module" src="/assets/js/two_factor.js"></script>', $body);
    });

    it('enrolls through the session identity, not a pre-auth override (REQ-API-115)', function (): void {
        sign_in();
        queue_shell();
        api_route('/api/v1/users/me/tfa/totp/enroll', ['secret' => 'SECRET', 'otpauth_uri' => 'otpauth://x']);
        queue_tfa_status();

        tfa_post('totp_start');

        assert_true(in_array('X-Internal-User-Id: 7', api_headers_for('/tfa/totp/enroll'), true),
            'the signed-in user is the acting identity');
    });

    it('shows the recovery codes exactly once, on the response that created them', function (): void {
        sign_in();
        queue_shell();
        api_route('/api/v1/users/me/tfa/totp/confirm', [
            'method' => 'totp', 'recovery_codes' => ['ab12cd-ef34567890', '012345-abcdef6789'],
        ]);
        queue_tfa_status(['method' => 'totp']);

        $response = tfa_post('totp_confirm', ['code' => '492817']);

        assert_contains('ab12cd-ef34567890', $response->body());
        assert_contains('shown once', strtolower($response->body()));
        assert_true(!str_contains(serialize($_SESSION), 'ab12cd-ef34567890'));

        $body = api_request_body('/tfa/totp/confirm');
        assert_same('492817', $body['code'] ?? null);
    });

    it('re-shows the panel for a wrong code without earning the key a second showing', function (): void {
        sign_in();
        queue_shell();
        api_route('/api/v1/users/me/tfa/totp/confirm', [
            'error' => 'bad_mfa_code', 'message' => 'the code is not valid right now', 'status' => 401,
        ], 401);
        queue_tfa_status();

        $response = tfa_post('totp_confirm', ['code' => '000000']);

        assert_contains('wrong or has expired', $response->body());
        assert_not_contains('Manual-entry key', $response->body(), 'the secret is not repeated (§2.5)');
        assert_not_contains('data-clara-qr', $response->body(), 'nor is its QR code');
    });

    it('hides the e-mail method when the installation cannot deliver it (REQ-AUTH-057)', function (): void {
        sign_in();
        queue_shell();
        api_route('/api/v1/users/me/tfa/email/start', [
            'error' => 'smtp_not_configured', 'message' => 'email delivery is not configured', 'status' => 409,
        ], 409);
        queue_tfa_status();

        $response = tfa_post('email_start');

        assert_contains('cannot send e-mail', $response->body());
        assert_not_contains('action=email_start', $response->body(), 'the control is absent, not disabled (§3.1)');
    });

    it('asks for a current code before the API is told to disable anything (§2.5)', function (): void {
        sign_in();
        queue_tfa_status(['method' => 'totp']);

        $response = tfa_post('disable', ['code' => '']);

        assert_same(0, api_calls_to('/tfa/disable'), 'an empty code never reaches the write');
        assert_contains('wrong or has expired', $response->body());
    });

    it('disables with a current code and confirms on the page after', function (): void {
        sign_in();
        queue_shell();
        api_route('/api/v1/users/me/tfa/disable', ['method' => 'off']);
        queue_tfa_status();

        $response = tfa_post('disable', ['code' => '492817']);

        assert_same(302, $response->status());
        assert_same('/account/two-factor', $response->headers()['Location']);
        $flash = Session::takeFlash();
        assert_contains('Two-factor authentication is off.', $flash[0]['text'] ?? '');
    });

    it('keeps the disable form where it belongs when the code is wrong', function (): void {
        sign_in();
        queue_shell();
        api_route('/api/v1/users/me/tfa/disable',
            ['error' => 'bad_mfa_code', 'message' => 'a current code or recovery code is required', 'status' => 401], 401);
        queue_tfa_status(['method' => 'totp']);

        $response = tfa_post('disable', ['code' => '000000']);

        assert_contains('wrong or has expired', $response->body());
        // The status view with its disable form — not an enrollment panel nobody asked for.
        assert_contains('action=disable', $response->body());
        assert_not_contains('action=email_confirm', $response->body());
    });

    it('keeps offering the e-mail method after a failure that was not about delivery', function (): void {
        sign_in();
        queue_shell();
        api_route('/api/v1/users/me/tfa/totp/enroll',
            ['error' => 'conflict', 'message' => 'two-factor is already enabled — disable it first', 'status' => 409], 409);
        queue_tfa_status();

        $response = tfa_post('totp_start');

        assert_contains('already enabled', $response->body(), 'a conflict shows the API reason (§3.4)');
        assert_contains('action=email_start', $response->body());
    });

    it('refuses a mutation with no CSRF token, before any API call (§3.3)', function (): void {
        sign_in();
        queue_tfa_status();

        $response = router_for(http_request(
            'POST', '/account/two-factor', browser_headers(), [], ['action' => 'totp_start']
        ))->dispatch();

        assert_same(302, $response->status());
        assert_same(0, api_calls_to('/tfa/totp/enroll'), 'a rejected request must not reach the write');
    });

    it('sends an anonymous visitor to the login page, remembering where they meant to go', function (): void {
        $response = router_for(http_request('GET', '/account/two-factor', browser_headers()))->dispatch();

        assert_same(302, $response->status());
        assert_same('/login?next=%2Faccount%2Ftwo-factor', $response->headers()['Location']);
    });

    // --- the single sign-on note (REQ-UI-085, DEV-UI-27) ----------------------

    it('tells an administrator which single sign-on providers it does not guard, and what each must prove', function (): void {
        sign_in(['is_admin' => 1]);
        queue_tfa_status();
        $config = test_config([
            'OAUTH2_1_ISSUER' => 'https://idp.example.org/idp',
            'OAUTH2_1_CLIENT_ID' => 'clara',
            'OAUTH2_1_NAMES' => 'Hospital 1',
            'OAUTH2_1_MIN_ACR' => ' mfa , ,otp',
            'OAUTH2_3_ISSUER' => 'https://ping.example.org/idp',
            'OAUTH2_3_CLIENT_ID' => 'clara',
        ]);

        $body = router_for(http_request('GET', '/account/two-factor', browser_headers()), $config)->dispatch()->body();

        assert_contains('Single sign-on is not covered', $body);
        assert_contains('PingFederate', $body);
        assert_contains('AUTH_REQUIRE_2FA', $body);
        assert_contains('Hospital 1', $body);
        assert_contains('names mfa, otp (OAUTH2_1_MIN_ACR)', $body, 'the values as the API splits and trims them');
        assert_contains('Provider 3', $body, 'a provider with no source name is named by its index');
        assert_contains('https://ping.example.org/idp', $body);
        assert_contains('No check: CLARA accepts any sign-in this provider accepts. Set OAUTH2_3_MIN_ACR', $body);
    });

    it('says the note does not apply when no single sign-on provider is configured', function (): void {
        sign_in(['is_admin' => 1]);
        queue_tfa_status();

        $body = router_for(http_request('GET', '/account/two-factor', browser_headers()))->dispatch()->body();

        assert_contains('Single sign-on is not covered', $body);
        assert_contains('No single sign-on provider is configured', $body);
    });

    it('keeps the note in every step, the recovery codes included', function (): void {
        sign_in(['is_admin' => 1]);
        queue_shell();
        api_route('/api/v1/users/me/tfa/totp/confirm', ['recovery_codes' => ['aaaa-bbbb']]);
        queue_tfa_status(['method' => 'totp', 'enrolled_at' => '2026-11-03 09:00:00', 'recovery_codes_remaining' => 1]);

        $body = tfa_post('totp_confirm', ['code' => '123456'])->body();

        assert_contains('aaaa-bbbb', $body);
        assert_contains('Single sign-on is not covered', $body);
    });

    it('shows the note to nobody but an administrator (§3.1)', function (): void {
        sign_in();
        queue_tfa_status();
        $config = test_config([
            'OAUTH2_1_ISSUER' => 'https://idp.example.org/idp',
            'OAUTH2_1_CLIENT_ID' => 'clara',
        ]);

        $body = router_for(http_request('GET', '/account/two-factor', browser_headers()), $config)->dispatch()->body();

        assert_not_contains('Single sign-on is not covered', $body);
        assert_not_contains('idp.example.org', $body);
        assert_not_contains('MIN_ACR', $body);
    });
});

describe('two-factor settings of an OAuth2 account (REQ-UI-096)', function (): void {
    it('explains that the provider decides and shows the enable controls greyed out', function (): void {
        sign_in(['auth_source' => 'oauth2']);
        queue_tfa_status();

        $response = router_for(http_request('GET', '/account/two-factor', browser_headers()))->dispatch();
        $body = $response->body();

        assert_same(200, $response->status());
        assert_contains('id="clara-tfa-provider-managed"', $body);
        assert_contains('the provider decides whether a second factor is needed', $body);
        assert_contains('<fieldset disabled aria-describedby="clara-tfa-provider-managed">', $body);
        assert_contains('action=totp_start', $body, 'greyed out, not removed');
    });

    it('leaves a local account’s enable controls usable and says nothing about a provider', function (): void {
        sign_in();
        queue_tfa_status();

        $body = router_for(http_request('GET', '/account/two-factor', browser_headers()))->dispatch()->body();

        assert_not_contains('clara-tfa-provider-managed', $body);
        assert_not_contains('<fieldset disabled', $body);
    });

    it('refuses every enrollment step before the API is asked', function (): void {
        foreach (['totp_start', 'totp_confirm', 'email_start', 'email_confirm'] as $action) {
            resetApi();
            sign_in(['auth_source' => 'oauth2']);
            queue_tfa_status();

            $response = tfa_post($action, ['code' => '123456']);

            assert_same(302, $response->status(), $action);
            assert_same('/account/two-factor', $response->headers()['Location'] ?? '', $action);
            assert_same(0, api_calls_to('/tfa/totp'), $action);
            assert_same(0, api_calls_to('/tfa/email'), $action);
        }
    });

    it('still lets a factor left from before be disabled', function (): void {
        sign_in(['auth_source' => 'oauth2']);
        queue_shell();
        api_route('/api/v1/users/me/tfa/disable', ['method' => 'off']);
        queue_tfa_status(['method' => 'totp', 'enrolled_at' => '2026-09-30 12:00:00', 'recovery_codes_remaining' => 8]);

        $page = router_for(http_request('GET', '/account/two-factor', browser_headers()))->dispatch()->body();
        assert_contains('action=disable', $page);

        tfa_post('disable', ['code' => '492817']);
        assert_same(1, api_calls_to('/tfa/disable'));
    });
});
