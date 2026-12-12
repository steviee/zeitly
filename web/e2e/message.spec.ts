import { expect, test } from '@playwright/test';

// Issue #12: a message to a kid's PC, from the card on "Heute".

const today = {
	status: 'active',
	used_min: 30,
	granted_min: 0,
	budget_min: 120,
	left_min: 90,
	locked: false,
	requests_off: false,
	window: { has_windows: false, open: true },
	windows_today: []
};

test('send a message with read receipt and sound', async ({ page }) => {
	const sent: unknown[] = [];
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
		const path = new URL(route.request().url()).pathname.replace('/api/v1', '');
		if (path === '/persons/1/messages' && route.request().method() === 'POST') {
			sent.push(route.request().postDataJSON());
			return route.fulfill({ status: 201, json: { id: 1, state: 'sent' } });
		}
		const body: Record<string, unknown> = {
			'/auth': { setup_needed: false, setup_here: false, signed_in: true },
			'/me': { id: 1, name: 'Eltern', language: 'de', server_language: 'de', languages: ['de', 'en'], can_add_devices: true },
			'/overview': { persons: [{ id: 1, name: 'Elijah', accounts: 1, today }], requests: [], problems: [] },
			'/requests': []
		};
		await route.fulfill({ json: body[path] ?? {} });
	});
	await page.goto('/');
	await page.getByRole('button', { name: 'Nachricht an Elijah' }).click();
	const sheet = page.getByRole('dialog', { name: 'Nachricht an Elijah' });
	await expect(sheet).toBeVisible();
	await expect(sheet.getByRole('checkbox', { name: /Lesebestätigung/ })).not.toBeChecked();
	await sheet.getByRole('button', { name: 'Bitte in 10 Minuten Schluss machen.' }).click();
	await expect(sheet.getByRole('checkbox', { name: /Lesebestätigung/ })).toBeChecked();
	await expect(sheet.getByRole('checkbox', { name: 'Mit Ton' })).toBeChecked();
	await sheet.getByRole('button', { name: 'Senden' }).click();
	await expect(page.getByText('Nachricht an Elijah gesendet.')).toBeVisible();
	await expect(sheet).toBeHidden();
	expect(sent).toEqual([{ text: 'Bitte in 10 Minuten Schluss machen.', ack_required: true, sound: true }]);
});
