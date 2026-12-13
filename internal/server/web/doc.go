// Package web is the parent side of the server (spec 7.2): the JSON API
// under /api/v1 that the parent app (web/, served by package webapp) talks
// to, with its live event stream, login and first setup, the "Add computer"
// wizard, the request guard for reverse proxies and login throttling, and
// the mount points for the ntfy action links. It renders no HTML itself.
//
// Texts in API answers (event descriptions, notes) use the language from
// the zeitly_lang cookie, else the browser's Accept-Language, else English.
// They live in internal/i18n under web.* keys.
package web
