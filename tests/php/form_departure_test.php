<?php
// Leaving CLARA after a form submission (User_Interface_Design.md §3.2). `form-action 'self'`
// covers a form's redirect chain in Chromium and WebKit, so a POST that redirects off this site
// is answered with a page that navigates on. What must hold: every such POST becomes that page,
// everything else is left alone, and the policy itself does not widen.

declare(strict_types=1);

use Clara\FormDeparture;
use Clara\Response;

const FD_IDP = 'https://idp.example.org/as/authorization.oauth2?client_id=clara&state=s';

function fd_detach(string $to, string $method = 'POST', array $headers = [], int $status = 302): Response
{
    return FormDeparture::detach(
        http_request($method, '/admin', $headers + browser_headers()),
        Response::redirect($to, $status),
        null
    );
}

function fd_is_page(Response $response): bool
{
    return $response->status() === 200 && !isset($response->headers()['Location']);
}

describe('a form POST that leaves the site (FormDeparture)', function (): void {
    it('becomes a page that navigates on, with the same policy and no caching', function (): void {
        $response = fd_detach(FD_IDP);

        assert_true(fd_is_page($response));
        $escaped = 'https://idp.example.org/as/authorization.oauth2?client_id=clara&amp;state=s';
        assert_contains('<meta http-equiv="refresh" content="0;url=' . $escaped . '">', $response->body());
        assert_contains('<a href="' . $escaped . '">', $response->body());
        assert_same(Response::CSP, $response->headers()['Content-Security-Policy']);
        assert_contains("form-action 'self';", Response::CSP);
        assert_same('no-store', $response->headers()['Cache-Control']);
    });

    it('covers a 303, and the pages of ours that may redirect on', function (): void {
        assert_true(fd_is_page(fd_detach(FD_IDP, 'POST', [], 303)));
        foreach (['/login', '/login?next=%2Fp%2F1', '/sso/authorize?client_id=fiona', '/sso/logout?client_id=fiona'] as $to) {
            assert_true(fd_is_page(fd_detach($to)), $to);
        }
    });

    it('escapes the address', function (): void {
        $body = fd_detach('https://idp.example.org/?a="><script>')->body();

        assert_not_contains('<script>', $body);
        assert_not_contains('a="', $body);
    });

    it('leaves every other redirect alone', function (): void {
        foreach (['/', '/admin?section=auth', '/loginx', '/auth/callback?handoff=h'] as $to) {
            assert_same($to, fd_detach($to)->headers()['Location'] ?? null, $to);
        }
        foreach (['javascript:alert(1)', '//evil.example.org/'] as $to) {
            assert_same(302, fd_detach($to)->status(), $to);
        }
        assert_same(FD_IDP, fd_detach(FD_IDP, 'GET')->headers()['Location'] ?? null);
    });

    it('leaves a script its redirect, and a page its body', function (): void {
        assert_same(302, fd_detach(FD_IDP, 'POST', ['sec-fetch-mode' => 'cors'])->status());
        assert_true(fd_is_page(fd_detach(FD_IDP, 'POST', ['sec-fetch-mode' => 'navigate'])));
        assert_same(302, FormDeparture::detach(
            http_request('POST', '/admin', json_headers()),
            Response::redirect(FD_IDP),
            null
        )->status());
        $page = Response::html('<p>x</p>');
        assert_true(FormDeparture::detach(http_request('POST', '/admin', browser_headers()), $page, null) === $page);
    });

    it('applies to the Authentication Test sign-in', function (): void {
        sign_in(['is_admin' => 1]);
        queue_shell();
        api_route('/api/v1/auth/oauth/start', [
            'authorize_url' => FD_IDP, 'state' => 's', 'code_verifier' => 'v', 'nonce' => 'n',
        ]);
        $request = http_request('POST', '/admin', browser_headers(), [
            'csrf_token' => str_repeat('a', 64), 'provider' => '1',
        ], ['action' => 'test_oauth']);
        $config = test_config([
            'OAUTH2_1_ISSUER' => 'https://idp.example.org', 'OAUTH2_1_CLIENT_ID' => 'csms',
        ]);

        assert_true(fd_is_page(FormDeparture::detach($request, router_for($request, $config)->dispatch(), null)));
    });
});
