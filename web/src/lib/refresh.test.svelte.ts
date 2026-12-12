// refresh() against a fake server: it must wait for the loads the pages
// start, report an unreachable server and reconnect a hanging stream.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync } from 'svelte';
import { get } from './api.ts';
import { connectLive, disconnectLive, live, refresh } from './state.svelte.ts';

class FakeEventSource {
	static CONNECTING = 0;
	static OPEN = 1;
	static CLOSED = 2;
	static all: FakeEventSource[] = [];
	readyState = FakeEventSource.CONNECTING;
	onerror: (() => void) | null = null;
	constructor(public url: string) {
		FakeEventSource.all.push(this);
	}
	addEventListener() {}
	close() {
		this.readyState = FakeEventSource.CLOSED;
	}
}

const json = (data: unknown, status = 200) => new Response(JSON.stringify(data), { status });
const later = <T>(ms: number, v: () => T) => new Promise<T>((r) => setTimeout(() => r(v()), ms));

let fetchMock: ReturnType<typeof vi.fn>;
let stopPage: (() => void) | null = null;

/** A page like the real ones: loads in an $effect that reads live.tick. */
function page(load: () => Promise<unknown>) {
	const runs = { started: 0, done: 0 };
	stopPage = $effect.root(() => {
		$effect(() => {
			live.tick;
			runs.started++;
			load()
				.catch(() => {})
				.finally(() => runs.done++);
		});
	});
	flushSync();
	return runs;
}

beforeEach(() => {
	fetchMock = vi.fn(() => later(5, () => json({ ok: true })));
	vi.stubGlobal('fetch', fetchMock);
	vi.stubGlobal('EventSource', FakeEventSource);
	FakeEventSource.all = [];
	live.online = true;
});

afterEach(() => {
	stopPage?.();
	stopPage = null;
	disconnectLive();
	vi.unstubAllGlobals();
});

describe('refresh', () => {
	it('reloads the page and waits until its data are there', async () => {
		fetchMock.mockImplementation(() => later(150, () => json([])));
		const runs = page(() => get('/requests'));
		await new Promise((r) => setTimeout(r, 200)); // the first load
		const tick = live.tick;

		const t0 = Date.now();
		const ok = await refresh({ minMs: 0 });
		expect(ok).toBe(true);
		expect(live.tick).toBe(tick + 1);
		expect(runs.started).toBe(2);
		expect(runs.done).toBe(2); // not before the new data arrived
		expect(Date.now() - t0).toBeGreaterThanOrEqual(140);
	});

	it('takes at least minMs, so the spinner does not flash', async () => {
		page(() => get('/x'));
		const t0 = Date.now();
		expect(await refresh({ minMs: 120 })).toBe(true);
		expect(Date.now() - t0).toBeGreaterThanOrEqual(115);
	});

	it('reports an unreachable server and marks the app offline', async () => {
		fetchMock.mockImplementation(() => Promise.reject(new TypeError('Failed to fetch')));
		page(() => get('/x'));
		expect(await refresh({ minMs: 0 })).toBe(false);
		expect(live.online).toBe(false);
	});

	it('treats a 502 from the proxy as unreachable', async () => {
		fetchMock.mockImplementation(() => later(5, () => new Response('Bad Gateway', { status: 502 })));
		page(() => get('/x'));
		expect(await refresh({ minMs: 0 })).toBe(false);
	});

	it('gives up after maxMs instead of spinning forever', async () => {
		fetchMock.mockImplementation(() => new Promise(() => {}));
		page(() => get('/x'));
		const t0 = Date.now();
		expect(await refresh({ minMs: 0, maxMs: 100 })).toBe(false);
		expect(Date.now() - t0).toBeLessThan(1000);
	});

	it('is not held up by an older request that hangs', async () => {
		fetchMock.mockImplementationOnce(() => new Promise(() => {}));
		get('/hangs').catch(() => {});
		page(() => get('/x'));
		const t0 = Date.now();
		expect(await refresh({ minMs: 0, maxMs: 2000 })).toBe(true);
		expect(Date.now() - t0).toBeLessThan(500);
	});

	it('is fine with a server error that is not about reachability', async () => {
		fetchMock.mockImplementation(() => later(5, () => json({ error: 'nope' }, 500)));
		page(() => get('/x'));
		expect(await refresh({ minMs: 0 })).toBe(true);
	});

	it('reconnects a live stream that is not open', async () => {
		connectLive();
		const first = FakeEventSource.all[0];
		first.readyState = FakeEventSource.CONNECTING; // hanging
		await refresh({ minMs: 0 });
		expect(first.readyState).toBe(FakeEventSource.CLOSED);
		expect(FakeEventSource.all).toHaveLength(2);
	});

	it('keeps an open live stream', async () => {
		connectLive();
		FakeEventSource.all[0].readyState = FakeEventSource.OPEN;
		await refresh({ minMs: 0 });
		expect(FakeEventSource.all).toHaveLength(1);
	});
});
