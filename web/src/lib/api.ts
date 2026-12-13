// The JSON API of the zeitly server (docs/api/openapi.yaml), same origin.

export class ApiError extends Error {
	status: number;
	code: string;
	body: unknown;
	constructor(status: number, code: string, message: string, body?: unknown) {
		super(message);
		this.status = status;
		this.code = code;
		this.body = body;
	}
}

type Listener = () => void;
const unauthorized = new Set<Listener>();

/** Called whenever the server answers 401 (session gone). */
export function onUnauthorized(fn: Listener): () => void {
	unauthorized.add(fn);
	return () => unauthorized.delete(fn);
}

// Loads in flight, so a manual refresh can wait until the page has its data.
// Each GET gets a number; settled(since) ignores older ones, so one request
// that hangs doesn't hold up every later refresh.
let seq = 0;
let failedOffline = 0;
const pending = new Set<number>();
const waiters = new Set<{ since: number; done: () => void }>();

/** The number of the last GET started; pass it to settled(). */
export const lastRequest = () => seq;

/** How many requests have failed so far because the server was unreachable. */
export const offlineFailures = () => failedOffline;

const busySince = (since: number) => [...pending].some((id) => id > since);

/** Resolves once no GET started after request number since is running. */
export function settled(since = 0): Promise<void> {
	if (!busySince(since)) return Promise.resolve();
	return new Promise((done) => waiters.add({ since, done }));
}

export async function api<T = unknown>(method: string, path: string, body?: unknown): Promise<T> {
	if (method !== 'GET') return request<T>(method, path, body);
	const id = ++seq;
	pending.add(id);
	try {
		return await request<T>(method, path, body);
	} finally {
		pending.delete(id);
		for (const w of waiters) {
			if (!busySince(w.since)) {
				waiters.delete(w);
				w.done();
			}
		}
	}
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
	const init: RequestInit = { method, credentials: 'same-origin', headers: { Accept: 'application/json' } };
	if (body !== undefined) {
		init.body = JSON.stringify(body);
		(init.headers as Record<string, string>)['Content-Type'] = 'application/json';
	} else if (method !== 'GET' && method !== 'DELETE') {
		init.body = '{}';
		(init.headers as Record<string, string>)['Content-Type'] = 'application/json';
	}
	let res: Response;
	try {
		res = await fetch('/api/v1' + path, init);
	} catch {
		failedOffline++;
		throw new ApiError(0, 'offline', '');
	}
	// A reverse proxy in front of a stopped server answers 502–504.
	if (res.status >= 502 && res.status <= 504) failedOffline++;
	if (res.status === 204) return undefined as T;
	const text = await res.text();
	const data = text ? JSON.parse(text) : undefined;
	if (!res.ok) {
		if (res.status === 401 && !path.startsWith('/auth')) unauthorized.forEach((fn) => fn());
		throw new ApiError(res.status, data?.error ?? 'http_' + res.status, data?.message ?? res.statusText, data);
	}
	return data as T;
}

export const get = <T>(path: string) => api<T>('GET', path);
export const post = <T>(path: string, body?: unknown) => api<T>('POST', path, body);
export const patch = <T>(path: string, body: unknown) => api<T>('PATCH', path, body);
export const put = <T>(path: string, body: unknown) => api<T>('PUT', path, body);
export const del = <T>(path: string) => api<T>('DELETE', path);

// --- Types (subset of the OpenAPI schemas the app uses) ---

export type Status = 'active' | 'locked' | 'used_up' | 'idle' | 'offline';

export interface Span {
	from: string;
	to: string;
}

export interface Today {
	status: Status;
	used_min: number;
	granted_min: number;
	budget_min: number | null;
	left_min: number | null;
	locked: boolean;
	lock_until?: string;
	requests_off: boolean;
	device?: string;
	apps?: string[];
	window: { has_windows: boolean; open: boolean; end?: string; next?: string };
	windows_today: Span[];
	window_ext_until?: string;
	ends_at?: string;
	ends_by?: 'budget' | 'window';
	note?: string;
}

export interface Person {
	id: number;
	name: string;
	accounts: number;
	today: Today;
}

export interface Rules {
	name?: string;
	budget_min?: number | null;
	reset?: string;
	net_lock?: boolean;
	no_admin?: boolean;
	updates_allowed?: boolean;
	net_grace_min?: number;
	net_countdown_min?: number;
	request_daily_max?: number;
	request_cooldown_min?: number;
}

export interface PersonDetail extends Person {
	rules: Rules;
	account_list: { device_id: number; device: string; uid: number; username: string }[];
	admin_warning: boolean;
}

export interface Request {
	id: number;
	person_id: number;
	person: string;
	device_id: number;
	device: string;
	minutes: number;
	reason: string;
	status: 'open' | 'approved' | 'denied' | 'expired';
	granted_min: number;
	decided_by?: string;
	created_at: string;
	decided_at?: string;
}

export interface Device {
	id: number;
	hostname: string;
	ssh_host: string;
	ssh_user: string;
	agent_version: string;
	last_seen: string | null;
	online: boolean;
	auto_updates: boolean;
	packaged: boolean;
	part_state: 'ok' | 'repaired' | 'error' | 'unknown';
	parts: { part: string; state: string; detail?: string }[];
	uninstall_pending: boolean;
}

export interface DeviceDetail extends Device {
	accounts: { uid: number; username: string; person_id: number | null; decided: boolean }[];
	events: { at: string; kind: string; text: string }[];
}

export interface Overview {
	persons: Person[];
	requests: Request[];
	problems: Device[];
}

export interface Me {
	id: number;
	name: string;
	language: string;
	server_language: string;
	languages: string[];
	can_add_devices: boolean;
}

export interface Grant {
	id?: number;
	minutes: number;
	window_until?: string;
}

export interface TimelineEntry {
	at: string;
	until?: string;
	kind: string;
	by?: string;
	minutes?: number;
	reason?: string;
	device?: string;
	text: string;
}

export interface Message {
	id: number;
	text: string;
	ack_required: boolean;
	sound: boolean;
	sent_by: string;
	sent_at: string;
	expires_at: string;
	state: 'sent' | 'shown' | 'read' | 'expired' | 'withdrawn';
	shown_at?: string;
	shown_on?: string;
	read_at?: string;
	read_on?: string;
}

export interface Schedule {
	days: Span[][];
}

export interface Usage {
	days: { start: string; minutes: number }[];
	/** Only with period=today: minutes per clock hour since midnight. */
	hours?: { start: string; minutes: number }[];
	apps: { key: string; name: string; minutes: number }[];
	/** Time without any named app in the period. */
	no_app_min?: number;
}
