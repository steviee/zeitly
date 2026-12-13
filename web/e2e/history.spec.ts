import { expect, test } from '@playwright/test';

// The screen time history: "Heute" shows one bar per hour since midnight.

const today = {
	status: 'active',
	used_min: 45,
	granted_min: 0,
	budget_min: 120,
	left_min: 75,
	locked: false,
	requests_off: false,
	window: { has_windows: false, open: true },
	windows_today: []
};

function at(day: Date, hour: number): string {
	const d = new Date(day);
	d.setHours(hour, 0, 0, 0);
	return d.toISOString();
}

test('history for today shows minutes per hour', async ({ page }) => {
	const queries: string[] = [];
	const midnight = new Date();
	midnight.setHours(0, 0, 0, 0);
	const hours = Array.from({ length: 24 }, (_, h) => ({ start: at(midnight, h), minutes: h === 14 ? 30 : h === 15 ? 15 : 0 }));
	const week = Array.from({ length: 7 }, (_, i) => {
		const d = new Date(midnight);
		d.setDate(d.getDate() - 6 + i);
		return { start: at(d, 4), minutes: 60 };
	});

	await page.addInitScript(() => {
		class FakeES {
			readyState = 1;
			onerror = null;
			addEventListener() {}
			close() {}
		}
		(window as any).EventSource = FakeES;
		localStorage.setItem('zeitly.setup.dismissed', '1');
	});
	await page.route('**/api/v1/**', async (route) => {
		const url = new URL(route.request().url());
		const path = url.pathname.replace('/api/v1', '');
		if (path === '/persons/1/usage') {
			queries.push(url.search);
			if (url.searchParams.get('period') === 'today') {
				return route.fulfill({
					json: {
						days: [{ start: midnight.toISOString(), minutes: 45 }],
						hours,
						apps: [{ key: 'steam:1', name: 'Space Game', minutes: 30 }],
						no_app_min: 15
					}
				});
			}
			return route.fulfill({ json: { days: week, apps: [] } });
		}
		const body: Record<string, unknown> = {
			'/auth': { setup_needed: false, setup_here: false, signed_in: true },
			'/me': { id: 1, name: 'Eltern', language: 'de', server_language: 'de', languages: ['de', 'en'], can_add_devices: true },
			'/persons/1': { id: 1, name: 'Mia', accounts: 1, today, rules: {}, account_list: [], admin_warning: false },
			'/requests': []
		};
		await route.fulfill({ json: body[path] ?? {} });
	});

	await page.goto('/persons/1#history');
	await expect(page.getByText(/Im Schnitt/)).toBeVisible();
	await expect(page.getByRole('listitem')).toHaveCount(7);

	await page.getByRole('combobox', { name: 'Zeitraum' }).selectOption({ label: 'Heute' });
	await expect(page.getByText(/Heute bisher 45/)).toBeVisible();
	await expect(page.getByRole('listitem').filter({ hasText: /^14:00 bis 15:00: 30/ })).toHaveCount(1);
	await expect(page.getByText('Space Game')).toBeVisible();
	await expect(page.getByRole('listitem').filter({ hasText: 'Keine App erkannt' })).toContainText('15');
	expect(queries).toContain('?period=today');
});
