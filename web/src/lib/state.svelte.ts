// App-wide state: sign-in, the parent, live updates and connectivity.

import { tick } from 'svelte';
import { get, lastRequest, offlineFailures, settled, type Me } from './api.ts';

export const session = $state({
	checked: false,
	signedIn: false,
	setupNeeded: false,
	setupHere: false,
	me: null as Me | null
});

export async function checkAuth() {
	const st = await get<{ setup_needed: boolean; setup_here: boolean; signed_in: boolean }>('/auth');
	session.setupNeeded = st.setup_needed;
	session.setupHere = st.setup_here;
	session.signedIn = st.signed_in;
	session.me = st.signed_in ? await get<Me>('/me') : null;
	session.checked = true;
}

/**
 * live.tick grows whenever the server says something changed; pages
 * reload what they show in an $effect that reads it. live.online follows
 * the browser and the event stream.
 */
export const live = $state({ tick: 0, online: true, since: null as Date | null });

let source: EventSource | null = null;

export function connectLive() {
	if (source) return;
	live.online = navigator.onLine;
	source = new EventSource('/api/v1/events');
	source.addEventListener('hello', () => {
		live.online = true;
		live.tick++; // catch up on what changed while disconnected
	});
	source.addEventListener('change', () => {
		live.tick++;
	});
	source.addEventListener('signed_out', () => {
		disconnectLive();
		session.signedIn = false;
	});
	source.onerror = () => {
		live.online = navigator.onLine && source?.readyState === EventSource.OPEN;
	};
}

export function disconnectLive() {
	source?.close();
	source = null;
}

const sleep = (ms: number) => new Promise<void>((r) => setTimeout(r, ms));

/**
 * refresh reloads what the page shows, as pull to refresh does: it bumps
 * live.tick, reconnects a stream that is not open and waits until the
 * page's requests are done, at least minMs (so the spinner doesn't flash)
 * and at most maxMs. It resolves to false when the server could not be
 * reached; the data on screen stay as they are then.
 */
export async function refresh({ minMs = 400, maxMs = 10000 } = {}): Promise<boolean> {
	const start = Date.now();
	const failures = offlineFailures();
	const since = lastRequest();
	if (source && source.readyState !== EventSource.OPEN) {
		disconnectLive();
		connectLive();
	}
	live.tick++;
	await tick(); // the pages' effects run and start their requests
	await sleep(0);
	let timedOut = false;
	await Promise.race([settled(since), sleep(maxMs).then(() => (timedOut = true))]);
	const rest = minMs - (Date.now() - start);
	if (rest > 0) await sleep(rest);
	const ok = !timedOut && offlineFailures() === failures && navigator.onLine;
	if (!ok) live.online = false;
	return ok;
}

/** loaded records when data was last fetched (for the offline banner). */
export function loaded() {
	live.since = new Date();
}

if (typeof window !== 'undefined') {
	window.addEventListener('online', () => (live.online = true));
	window.addEventListener('offline', () => (live.online = false));
}
