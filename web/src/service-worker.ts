/// <reference types="@sveltejs/kit" />
/// <reference no-default-lib="true"/>
/// <reference lib="esnext" />
/// <reference lib="webworker" />

// Caches the app shell so zeitly opens offline (showing "Keine Verbindung").
// The API is never cached: what a parent sees must be live or marked stale.
// Web Push joins in phase 4.

import { assets, immutable } from '$app/manifest';
import { version } from '$app/env';
import { resolve } from '$app/paths';
import { self as sw } from '$app/service-worker';

const CACHE = `zeitly-${version}`;
const ROOT = resolve('/'); // "/"
const at = (p: string) => ROOT + p.replace(/^\//, '');
const SHELL = [...immutable, ...assets].map((f) => at(f.path)).concat(at('200.html'));

sw.addEventListener('install', (event) => {
	event.waitUntil(
		caches
			.open(CACHE)
			.then((c) => c.addAll(SHELL))
			.then(() => sw.skipWaiting())
	);
});

sw.addEventListener('activate', (event) => {
	event.waitUntil(
		caches
			.keys()
			.then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
			.then(() => sw.clients.claim())
	);
});

sw.addEventListener('fetch', (event) => {
	const req = event.request;
	const url = new URL(req.url);
	if (req.method !== 'GET' || url.origin !== sw.location.origin || !url.pathname.startsWith(ROOT)) return;
	// The API and the notification action links belong to the server.
	if (url.pathname.startsWith('/api/') || url.pathname.startsWith('/a/')) return;

	// Pages: the network first (new versions), the cached shell when offline.
	if (req.mode === 'navigate') {
		event.respondWith(fetch(req).catch(async () => (await caches.match(at('200.html'))) ?? Response.error()));
		return;
	}
	// Built assets and static files: the cache first, they are versioned.
	if (SHELL.includes(url.pathname)) {
		event.respondWith(caches.match(req).then((hit) => hit ?? fetch(req)));
	}
});
