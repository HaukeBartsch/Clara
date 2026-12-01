<?php
// Leaving CLARA after a form submission (User_Interface_Design.md §3.2).
//
// `form-action 'self'` governs a form's whole redirect chain in Chromium and WebKit, not only
// the address it posts to: a POST answered by a redirect to an identity provider — directly, or
// through a page of ours that redirects on — is blocked before the browser leaves. Listing the
// provider in the policy would not be enough, since the provider may redirect to further hosts.
// So such a POST is answered with a page that navigates on by itself. That navigation is not a
// form submission; the policy stays as strict as it is.

declare(strict_types=1);

namespace Clara;

final class FormDeparture
{
    /** Pages of ours whose GET may itself redirect off this site. */
    private const LEAVING_PATHS = ['/login', '/sso/authorize', '/sso/logout'];

    /** The response to send: a redirect that would break in the browser becomes the page, all else is untouched. */
    public static function detach(Request $request, Response $response, ?I18n $i18n): Response
    {
        $target = $response->headers()['Location'] ?? '';
        // Only a browser's own navigation renders a page; a script reads the redirect itself.
        if (!$request->isPost() || $response->isStream() || $request->wantsJson()
            || !in_array($response->status(), [302, 303], true)
            || !in_array($request->header('Sec-Fetch-Mode') ?? 'navigate', ['', 'navigate'], true)
            || !self::mayLeave($target)) {
            return $response;
        }

        $href = View::e($target);

        return Response::html('<!doctype html><html lang="en"><head><meta charset="utf-8">'
            . '<meta name="viewport" content="width=device-width, initial-scale=1">'
            . '<meta http-equiv="refresh" content="0;url=' . $href . '">'
            . '<title>' . View::e($i18n?->t('leave.title') ?? 'One moment') . ' — CLARA</title></head><body><p>'
            . '<a href="' . $href . '">' . View::e($i18n?->t('leave.continue') ?? 'Continue') . '</a>'
            . '</p></body></html>');
    }

    /** Whether a redirect target is, or may lead to, an address off this site. */
    private static function mayLeave(string $target): bool
    {
        if (Response::isSameSitePath($target)) {
            return in_array((string) strtok($target, '?#'), self::LEAVING_PATHS, true);
        }

        return preg_match('#^https?://[^\s]+$#i', $target) === 1;
    }
}
