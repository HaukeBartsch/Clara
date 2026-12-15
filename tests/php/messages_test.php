<?php
// Every row of User_Interface_Design.md §3.4: API code → translated line. The API's
// own message is shown only where the table says so, and 403/404 stay indistinguishable
// for protected resources (REQ-API-006, REQ-API-007).

declare(strict_types=1);

use Clara\ApiClient;
use Clara\ApiException;
use Clara\I18n;
use Clara\Logger;
use Clara\Messages;
use Clara\Request;

function translator(): I18n
{
    $config = test_config();
    $logger = new Logger('error', true);
    $request = new Request('GET', '/', [], [], []);

    return new I18n(new ApiClient($config, $logger, $request, new FakeTransport()), $logger, false);
}

function failure(string $code, string $message = '', int $status = 400): ApiException
{
    return new ApiException($code, $message, $status);
}

describe('API errors → user messages (§3.4)', function (): void {
    it('leads with the form line and appends the attribute for invalid_request', function (): void {
        $text = Messages::forApiException(translator(), failure('invalid_request', 'project_name is required'));

        assert_contains('The form contains invalid values', $text);
        assert_contains('project_name is required', $text);
    });

    it('shows a validation_error message verbatim — it is the design-time reason (REQ-VAL-029)', function (): void {
        $text = Messages::forApiException(translator(), failure('validation_error', 'field "age" has an unknown validation format'));

        assert_same('field "age" has an unknown validation format', $text);
    });

    it('says the same thing for every forbidden, whatever the API said', function (): void {
        $text = Messages::forApiException(translator(), failure('forbidden', 'project 7 is not visible to user 3', 403));

        assert_same('You do not have permission for this action', $text);
        assert_not_contains('project 7', $text, 'internals never reach the screen (REQ-API-006)');
    });

    it('keeps the conflict reason — a duplicate name is actionable', function (): void {
        $text = Messages::forApiException(translator(), failure('conflict', 'an instrument with this name exists', 409));

        assert_contains('an instrument with this name exists', $text);
    });

    it('answers not_found uniformly with forbidden', function (): void {
        assert_same(
            'The object does not exist or you do not have access',
            Messages::forApiException(translator(), failure('not_found', '', 404))
        );
    });

    it('falls back to the generic line for an internal failure', function (): void {
        $text = Messages::forApiException(translator(), failure('internal', 'sql: no such table', 500));

        assert_contains('Something went wrong', $text);
        assert_not_contains('sql', $text);
    });

    it('names the backend service when it could not be reached — never the form', function (): void {
        $text = Messages::forApiException(translator(), failure('unreachable', 'the API is not reachable', 502));

        assert_contains('could not reach its backend service', $text);
        assert_not_contains('form', $text, 'a transport failure blames the service, not the page');
    });

    it('carries the reference on the unreachable line too (REQ-UI-050)', function (): void {
        $text = Messages::forApiException(translator(), failure('unreachable', '', 502), 'a3f9c21e');

        assert_contains('could not reach its backend service', $text);
        assert_contains('Reference: a3f9c21e', $text);
    });

    it('carries the request reference on the generic line (REQ-UI-050)', function (): void {
        $text = Messages::forApiException(translator(), failure('internal', 'boom', 500), 'a3f9c21e');

        assert_contains('Something went wrong', $text);
        assert_contains('Reference: a3f9c21e', $text);
    });

    it('shows the technical detail on the generic line in development only (REQ-UI-050)', function (): void {
        $e = new ApiException('internal', 'sql: no such table', 500, [], 'GET /api/v1/projects');

        $dev = Messages::forApiException(translator(), $e, 'a3f9c21e', true);
        assert_contains('internal', $dev);
        assert_contains('500', $dev);
        assert_contains('GET /api/v1/projects', $dev);
        assert_contains('sql: no such table', $dev);

        // The same failure in production keeps its internals out of the screen.
        $prod = Messages::forApiException(translator(), $e, 'a3f9c21e', false);
        assert_not_contains('sql', $prod);
        assert_not_contains('/api/v1/', $prod);
        assert_contains('Reference: a3f9c21e', $prod);
    });

    it('gives an error page its reference always and its technical detail in development only (REQ-UI-050)', function (): void {
        $e = new ApiException('provider_unavailable', 'the authentication provider could not be reached', 502, [], 'POST /api/v1/auth/oauth/start');

        assert_same('Reference: a3f9c21e', Messages::referenceLine(translator(), 'a3f9c21e'));
        assert_same('', Messages::referenceLine(translator(), ''));
        assert_same(
            'Clara\ApiException: the authentication provider could not be reached at POST /api/v1/auth/oauth/start',
            Messages::pageDetail($e, true)
        );
        assert_same('', Messages::pageDetail($e, false), 'production keeps the internals off the page');
        assert_same('', Messages::pageDetail(null, true));
    });

    it('omits the reference from the generic line when the request has none', function (): void {
        $text = Messages::forApiException(translator(), failure('internal', '', 500));

        assert_not_contains('Reference:', $text);
    });

    it('names the wait when the caller is rate limited (REQ-AUTH-035)', function (): void {
        $text = Messages::forApiException(translator(), failure('rate_limited', 'retry after 42 seconds', 429));

        assert_contains('42', $text);
    });

    it('treats the two-factor states as flow, not failure', function (): void {
        assert_true(Messages::isFlowState('mfa_required'));
        assert_true(Messages::isFlowState('tfa_enrollment_required'));
        assert_true(!Messages::isFlowState('bad_mfa_code'));

        // Rendered anywhere outside login, a flow state says nothing specific.
        assert_contains('Something went wrong', Messages::forApiException(translator(), failure('mfa_required', '', 401)));
    });

    it('says why an ODM document was refused and which field it concerns (REQ-ODM-054)', function (): void {
        // The API's refusal body as ApiClient decodes it: a warning collected first, then
        // the fatal problem the message repeats.
        $refused = ApiException::fromBody([
            'error' => 'odm_import_rejected',
            'message' => "no project named 'Target Study'",
            'status' => 400,
            'problems' => [
                ['file' => 'project.xml', 'field' => 'old name', 'code' => 'name_renamed', 'message' => 'renamed'],
                ['file' => 'project.xml', 'field' => 'xfer', 'code' => 'validation_error', 'message' => "no project named 'Target Study'"],
            ],
        ], 400);

        $text = Messages::forApiException(translator(), $refused, 'abc12345');

        assert_same("The CDISC ODM XML file cannot be imported (field xfer): no project named 'Target Study'", $text);
        assert_not_contains('Something went wrong', $text, 'a refused document is not a server fault');
    });

    it('shows an ODM refusal reason without a field when no problem names one', function (): void {
        $refused = ApiException::fromBody([
            'error' => 'odm_import_rejected',
            'message' => 'the root element is not ODM',
            'status' => 400,
            'problems' => [['file' => 'project.xml', 'code' => 'not_odm', 'message' => 'the root element is not ODM']],
        ], 400);

        assert_same(
            'The CDISC ODM XML file cannot be imported: the root element is not ODM',
            Messages::forApiException(translator(), $refused)
        );
        assert_same(
            'The CDISC ODM XML file cannot be imported.',
            Messages::forApiException(translator(), failure('odm_import_rejected'))
        );
    });
});

describe('web log hygiene (REQ-API-005, REQ-UI-050)', function (): void {
    $redact = static function (array $context): array {
        $method = new ReflectionMethod(Logger::class, 'redact');

        return $method->invoke(new Logger('debug', false), $context);
    };

    it('keeps an API error code in the log and still drops one-time codes', function () use ($redact): void {
        $out = $redact(['api_code' => 'odm_import_rejected', 'status' => 400, 'code' => '123456']);

        assert_same('odm_import_rejected', $out['api_code'], 'the API code is what an operator greps a reference for');
        assert_same('[redacted]', $out['code'], 'a key named code may hold an OTP or an OAuth code');
    });

    it('never logs an API error code under the redacted key', function (): void {
        // A log call that passes `'code' => $e->code()` writes "[redacted]" where the
        // operator needs the reason a request failed.
        $offenders = [];
        $files = new RecursiveIteratorIterator(new RecursiveDirectoryIterator(__DIR__ . '/../../web/app'));
        foreach ($files as $file) {
            if ($file->isFile() && $file->getExtension() === 'php'
                && str_contains((string) file_get_contents($file->getPathname()), "'code' => \$e->code()")) {
                $offenders[] = $file->getFilename();
            }
        }

        assert_same([], $offenders);
    });
});

describe('login failure lines (§2.2)', function (): void {
    it('does not distinguish an unknown account from a wrong password', function (): void {
        $i18n = translator();

        assert_same(
            Messages::loginFailure($i18n, failure('bad_password')),
            Messages::loginFailure($i18n, failure('account_not_found'))
        );
    });

    it('points a disabled account at an administrator', function (): void {
        $text = Messages::loginFailure(translator(), failure('account_disabled', '', 403));

        assert_contains('disabled', $text);
        assert_contains('administrator', $text);
    });

    it('explains an expired validity period separately', function (): void {
        $text = Messages::loginFailure(translator(), failure('account_expired', '', 403));

        assert_contains('validity period', $text);
    });

    it('keeps the two-factor code line on the challenge panel', function (): void {
        assert_contains('code is wrong', Messages::loginFailure(translator(), failure('bad_mfa_code', '', 401)));
    });
});
