// App-wide state: sign-in, the parent, live updates and connectivity.

import { get, type Me } from './api.ts';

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

/** loaded records when data was last fetched (for the offline banner). */
export function loaded() {
	live.since = new Date();
}

if (typeof window !== 'undefined') {
	window.addEventListener('online', () => (live.online = true));
	window.addEventListener('offline', () => (live.online = false));
}
