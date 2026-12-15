<?php
// The Go API's failure envelope — {error, message, status} of
// Design/API_Endpoints_Design.md §4.2 — carried into PHP as an exception so a
// controller can branch on the stable `error` code rather than parse a body
// (Plan/Web_Implementation.md §5: "Maps {error,message,status} to an exception
// carrying the stable code for Messages.php").
//
// The status alone is never enough: login answers the two-factor states with
// 401s that are not failures (§2.2 of User_Interface_Design.md), so every
// branch in Auth goes through code().

declare(strict_types=1);

namespace Clara;

final class ApiException extends \RuntimeException
{
    /**
     * @param string $errorCode the stable §4.2 code (`bad_password`, `forbidden`)
     * @param int    $status    the HTTP status the API answered with
     * @param array<string, mixed> $context
     *        the remaining fields of the response body. A few codes carry what
     *        the caller needs to act on rather than only text: `mfa_required`
     *        names the method, `tfa_enrollment_required` carries the pending
     *        identity's id so the wizard can run pre-session (§2.7).
     * @param string $endpoint the failing call as `METHOD /path`, for the developer-facing
     *                         detail of REQ-UI-050; never rendered outside development.
     */
    public function __construct(
        private readonly string $errorCode,
        string $message,
        private readonly int $status,
        private readonly array $context = [],
        private readonly string $endpoint = ''
    ) {
        // \Exception::$code is an int and unusable for a string code, so the
        // code lives beside it and is read through code().
        parent::__construct($message !== '' ? $message : $errorCode);
    }

    /** The stable machine-readable code of §4.2 (e.g. `bad_password`). */
    public function code(): string
    {
        return $this->errorCode;
    }

    /** The HTTP status the API answered with. */
    public function status(): int
    {
        return $this->status;
    }

    /** The failing call as `METHOD /path`, or '' when the throw site did not name it. */
    public function endpoint(): string
    {
        return $this->endpoint;
    }

    /** One context field as a string, or '' when the response did not carry it. */
    public function contextString(string $key): string
    {
        $value = $this->context[$key] ?? null;

        return is_scalar($value) ? (string) $value : '';
    }

    /** One context field as an integer, or 0 when it was absent or not one. */
    public function contextInt(string $key): int
    {
        $value = $this->context[$key] ?? null;

        return is_numeric($value) ? (int) $value : 0;
    }

    /**
     * One context field that is a list of objects (an ODM refusal's `problems`), keeping
     * only the entries that are arrays; [] when the response did not carry it.
     *
     * @return list<array<string, mixed>>
     */
    public function contextList(string $key): array
    {
        $value = $this->context[$key] ?? null;
        if (!is_array($value)) {
            return [];
        }

        return array_values(array_filter($value, 'is_array'));
    }

    /** Builds from a decoded error body, tolerating a missing field. */
    public static function fromBody(array $body, int $status, string $endpoint = ''): self
    {
        $code = isset($body['error']) && is_string($body['error']) ? $body['error'] : 'internal';
        $message = isset($body['message']) && is_string($body['message']) ? $body['message'] : '';

        // Everything the envelope does not define itself travels with it.
        $context = array_diff_key($body, array_flip(['error', 'message', 'status']));

        return new self($code, $message, $status, $context, $endpoint);
    }
}
