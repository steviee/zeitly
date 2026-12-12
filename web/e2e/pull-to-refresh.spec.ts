import { expect, test, type Page } from '@playwright/test';

// Issue #11: pull to refresh reloads the data, not the page.

const today = {
	status: 'idle',
	used_min: 30,
	granted_min: 0,
	budget_min: 120,
	left_min: 90,
	locked: false,
	requests_off: false,
	window: { has_windows: false, open: true },
	windows_today: []
};
const persons = (n: number) =>
	Array.from({ length: n }, (_, i) => ({ id: i + 1, name: `Kind ${i + 1}`, accounts: 1, today }));

interface Server {
	overview: number;
	offline: boolean;
}

/** Mocks the API and the event stream; counts loads of /overview. */
async function serve(page: Page, kids = 2): Promise<Server> {
	const s: Server = { overview: 0, offline: false };
	await page.addInitScript(() => {
		// A stand-in for the live stream; tests set its readyState.
		class FakeES {
			static CONNECTING = 0;
			static OPEN = 1;
			static CLOSED = 2;
			readyState = 1;
			onerror = null;
			constructor(public url: string) {
				((window as any).__streams ??= []).push(this);
			}
			addEventListener() {}
			close() {
				this.readyState = 2;
			}
		}
		(window as any).EventSource = FakeES;
		(window as any).__marker = 'same page';
		localStorage.setItem('zeitly.setup.dismissed', '1');
	});
	await page.route('**/api/v1/**', async (route) => {
		const path = new URL(route.request().url()).pathname.replace('/api/v1', '');
		if (s.offline) return route.abort('internetdisconnected');
		const body: Record<string, unknown> = {
			'/auth': { setup_needed: false, setup_here: false, signed_in: true },
			'/me': { id: 1, name: 'Eltern', language: 'de', server_language: 'de', languages: ['de', 'en'], can_add_devices: true },
			'/overview': { persons: persons(kids), requests: [], problems: [] },
			'/requests': []
		};
		if (path === '/overview') {
			s.overview++;
			await new Promise((r) => setTimeout(r, 150));
		}
		await route.fulfill({ json: body[path] ?? {} });
	});
	return s;
}

/** A one-finger drag from (x, y) down by dy, in steps, via real touch events. */
async function drag(page: Page, x: number, y: number, dy: number, steps = 12) {
	const cdp = await page.context().newCDPSession(page);
	await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x, y }] });
	for (let i = 1; i <= steps; i++) {
		await cdp.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: [{ x, y: y + (dy * i) / steps }] });
	}
	await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
	await cdp.detach();
}

test.describe('on a phone', () => {
	test.skip(({ isMobile }) => !isMobile, 'touch gesture');

	test('pulling down from the top reloads the data, not the page', async ({ page }) => {
		const s = await serve(page);
		await page.goto('/');
		await expect(page.getByRole('heading', { name: 'Kind 1' })).toBeVisible();
		const before = s.overview;

		await drag(page, 200, 150, 260);
		await expect(page.getByRole('status').filter({ hasText: 'Wird aktualisiert' })).toBeAttached();
		await expect.poll(() => s.overview).toBe(before + 1);
		await expect(page.getByRole('status').filter({ hasText: 'Wird aktualisiert' })).toHaveCount(0);
		expect(await page.evaluate(() => (window as any).__marker)).toBe('same page');
	});

	test('a short pull does nothing', async ({ page }) => {
		const s = await serve(page);
		await page.goto('/');
		await expect(page.getByRole('heading', { name: 'Kind 1' })).toBeVisible();
		const before = s.overview;
		await drag(page, 200, 150, 80); // 40 px of indicator, below the threshold
		await page.waitForTimeout(500);
		expect(s.overview).toBe(before);
	});

	test('in the middle of the list, pulling down scrolls as usual', async ({ page }) => {
		const s = await serve(page, 15);
		await page.goto('/');
		await expect(page.getByRole('heading', { name: 'Kind 15' })).toBeAttached();
		await page.evaluate(() => window.scrollTo(0, 600));
		await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(600);
		const before = s.overview;

		await drag(page, 200, 200, 260);
		await page.waitForTimeout(600);
		expect(s.overview).toBe(before);
		expect(await page.evaluate(() => window.scrollY)).toBeLessThan(600);
	});

	test('offline: an error message, no endless spinner', async ({ page }) => {
		const s = await serve(page);
		await page.goto('/');
		await expect(page.getByRole('heading', { name: 'Kind 1' })).toBeVisible();
		s.offline = true;

		await drag(page, 200, 150, 260);
		await expect(page.getByText('Keine Verbindung. Die Daten konnten nicht neu geladen werden.')).toBeVisible();
		await expect(page.getByRole('status').filter({ hasText: 'Wird aktualisiert' })).toHaveCount(0);
		await expect(page.getByRole('heading', { name: 'Kind 1' })).toBeVisible(); // old data stay
	});

	test('a hanging live stream is reconnected', async ({ page }) => {
		await serve(page);
		await page.goto('/');
		await expect(page.getByRole('heading', { name: 'Kind 1' })).toBeVisible();
		await page.evaluate(() => ((window as any).__streams[0].readyState = 0));

		await drag(page, 200, 150, 260);
		await expect.poll(() => page.evaluate(() => (window as any).__streams.length)).toBe(2);
		expect(await page.evaluate(() => (window as any).__streams[0].readyState)).toBe(2);
	});

	test('no pull while a sheet is open', async ({ page }) => {
		const s = await serve(page);
		await page.goto('/');
		await expect(page.getByRole('heading', { name: 'Kind 1' })).toBeVisible();
		await page.getByRole('button', { name: 'Sperren' }).first().click();
		await expect(page.locator('dialog[open]')).toBeVisible();
		const before = s.overview;
		await drag(page, 200, 150, 260);
		await page.waitForTimeout(500);
		expect(s.overview).toBe(before);
	});
});

test.describe('on a desktop', () => {
	test.skip(({ isMobile }) => isMobile, 'side bar');

	test('the side bar button reloads the data', async ({ page }) => {
		const s = await serve(page);
		await page.goto('/');
		await expect(page.getByRole('heading', { name: 'Kind 1' })).toBeVisible();
		const before = s.overview;
		await page.getByRole('button', { name: 'Neu laden' }).click();
		await expect.poll(() => s.overview).toBe(before + 1);
		await expect(page.getByRole('button', { name: 'Neu laden' })).toBeEnabled();
		expect(await page.evaluate(() => (window as any).__marker)).toBe('same page');
	});

	test('F5 reloads the data only', async ({ page }) => {
		const s = await serve(page);
		await page.goto('/');
		await expect(page.getByRole('heading', { name: 'Kind 1' })).toBeVisible();
		const before = s.overview;
		await page.keyboard.press('F5');
		await expect.poll(() => s.overview).toBe(before + 1);
		expect(await page.evaluate(() => (window as any).__marker)).toBe('same page');
	});
});
