import { expect, test } from '@playwright/test';

// One-command spec: paste one command on the new computer, the app notices.

const command = "curl -sSk --pinnedpubkey 'sha256//cGlu' 'https://zeitly.example:8443/install/abcd-efgh' | sudo sh";

for (const decided of [false, true]) {
	test(decided ? 'a known computer keeps its accounts' : 'a new computer: command, then assign accounts', async ({ page }) => {
		let state = 'waiting';
		await page.addInitScript(() => {
			class FakeES {
				readyState = 1;
				onerror = null;
				addEventListener() {}
				close() {}
			}
			(window as any).EventSource = FakeES;
			// As over plain HTTP in the home network.
			Object.defineProperty(navigator, 'clipboard', { value: undefined });
			document.addEventListener('copy', () => ((window as any).copied = (document.activeElement as HTMLTextAreaElement).value));
		});
		await page.route('**/api/v1/**', async (route) => {
			const path = new URL(route.request().url()).pathname.replace('/api/v1', '');
			const body: Record<string, unknown> = {
				'/auth': { setup_needed: false, setup_here: false, signed_in: true },
				'/me': { id: 1, name: 'Eltern', language: 'de', server_language: 'de', languages: ['de', 'en'], can_add_devices: true },
				'/settings': { ssh_key: 'ssh-ed25519 AAAA zeitly-server' },
				'/persons': [],
				'/devices/enroll': { code: 'abcd-efgh', command, package_command: 'sudo zeitly-agent enroll x', expires_at: '' },
				'/devices/enroll/abcd-efgh': state === 'waiting' ? { state } : { state, device_id: 7 },
				'/devices/7': { id: 7, hostname: 'pc-mia', accounts: [{ uid: 1000, username: 'mia', person_id: null, decided }], events: [], parts: [] }
			};
			await route.fulfill({ json: body[path] ?? {} });
		});
		await page.goto('/devices/new');
		await expect(page.getByTestId('command')).toHaveText(command);
		await expect(page.getByLabel('Rechnername oder IP-Adresse')).toBeHidden(); // SSH is folded away
		await page.getByRole('button', { name: 'Befehl kopieren' }).click();
		await expect(page.getByRole('button', { name: 'Kopiert' })).toBeVisible();
		expect(await page.evaluate(() => (window as any).copied)).toBe(command);
		state = 'connected';
		await expect(page.getByText('pc-mia ist verbunden.')).toBeVisible({ timeout: 8000 });
		const link = page.getByRole('link', { name: decided ? 'Details' : 'Konten zuordnen' });
		await expect(link).toHaveAttribute('href', /devices\/7$/);
	});
}

test('SSH: a reinstalled computer needs the parent to confirm', async ({ page }) => {
	const sent: any[] = [];
	await page.addInitScript(() => {
		(window as any).EventSource = class {
			addEventListener() {}
			close() {}
		};
	});
	await page.route('**/api/v1/**', async (route) => {
		const path = new URL(route.request().url()).pathname.replace('/api/v1', '');
		if (path === '/wizard') {
			const body = route.request().postDataJSON();
			sent.push(body);
			return body.forget_host_key
				? route.fulfill({ status: 201, json: { id: 'w', host: 'pc-mia', user: 'papa', hostname: 'pc-mia', accounts: [] } })
				: route.fulfill({ status: 409, json: { error: 'wizard_host_key', message: 'Neuer SSH-Schlüssel.' } });
		}
		const body: Record<string, unknown> = {
			'/auth': { setup_needed: false, setup_here: false, signed_in: true },
			'/me': { id: 1, name: 'Eltern', language: 'de', server_language: 'de', languages: ['de', 'en'], can_add_devices: true },
			'/persons': [],
			'/devices/enroll': { code: 'abcd-efgh', command, package_command: 'x', expires_at: '' },
			'/devices/enroll/abcd-efgh': { state: 'waiting' }
		};
		await route.fulfill({ json: body[path] ?? {} });
	});
	await page.goto('/devices/new');
	await page.getByText('Stattdessen per SSH').click();
	await page.getByLabel('Rechnername oder IP-Adresse').fill('pc-mia');
	await page.getByRole('button', { name: 'Verbinden', exact: true }).click();
	await page.getByRole('button', { name: 'Neu installiert, verbinden' }).click();
	await expect(page.getByRole('heading', { name: 'pc-mia' })).toBeVisible();
	expect(sent.map((s) => !!s.forget_host_key)).toEqual([false, true]);
});
