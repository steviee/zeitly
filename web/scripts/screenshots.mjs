// The README screenshots of the parent app, in English, with made-up demo
// data against a mocked API (no server, no real names or hosts). The status
// window on the PC has its own demo mode: ZEITLY_WINDOW_DEMO and
// ZEITLY_WINDOW_SHOT in internal/agent/window/status-window.js.
//
//   cd web && npm ci && node scripts/screenshots.mjs
//
// Starts `vite dev` on port 5181, writes docs/screenshots/app-*.png at a
// phone size (390×844, 2×) and stops vite again. PW_EXECUTABLE points at a
// Chromium binary when the one of @playwright/test isn't installed.

import { spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { chromium } from '@playwright/test';

const port = 5181;
const base = `http://localhost:${port}`;
const out = fileURLToPath(new URL('../../docs/screenshots/', import.meta.url));

// Monday, 14 December 2026, 17:47 in Berlin.
const NOW = new Date('2026-12-14T16:47:00Z');
const at = (hhmm, dayOffset = 0) => {
	const [h, m] = hhmm.split(':').map(Number);
	const d = new Date(Date.UTC(2026, 11, 14 - dayOffset, h - 1, m));
	return d.toISOString();
};

const windows = [
	{ from: '07:00', to: '08:00' },
	{ from: '14:00', to: '20:00' }
];
const weekend = [{ from: '09:00', to: '20:00' }];
const school = [
	{ from: '07:00', to: '08:00' },
	{ from: '14:00', to: '20:00' }
];

function data(lang) {
	const de = lang === 'de';
	const L = (en, g) => (de ? g : en);
	const ben = {
		id: 1,
		name: 'Ben',
		accounts: 2,
		today: {
			status: 'used_up',
			used_min: 90,
			granted_min: 0,
			budget_min: 90,
			left_min: 0,
			locked: false,
			requests_off: false,
			device: 'living-room-pc',
			window: { has_windows: true, open: true, end: at('20:00') },
			windows_today: windows
		}
	};
	const lotta = {
		id: 3,
		name: 'Lotta',
		accounts: 1,
		today: {
			status: 'locked',
			used_min: 55,
			granted_min: 0,
			budget_min: 60,
			left_min: 5,
			locked: true,
			lock_until: at('19:00'),
			requests_off: false,
			window: { has_windows: true, open: true, end: at('20:00') },
			windows_today: windows
		}
	};
	const mia = {
		id: 2,
		name: 'Mia',
		accounts: 2,
		today: {
			status: 'active',
			used_min: 74,
			granted_min: 15,
			budget_min: 105,
			left_min: 46,
			locked: false,
			requests_off: false,
			device: 'gaming-pc',
			apps: ['Krita'],
			window: { has_windows: true, open: true, end: at('20:00') },
			windows_today: windows,
			ends_at: at('18:33'),
			ends_by: 'budget'
		}
	};
	const persons = [ben, lotta, mia];
	const reason = L('Just let me finish the tournament, please!', 'Nur noch das Turnier zu Ende spielen, bitte!');
	const open = [
		{
			id: 41,
			person_id: 1,
			person: 'Ben',
			device_id: 2,
			device: 'living-room-pc',
			minutes: 30,
			reason,
			status: 'open',
			granted_min: 0,
			created_at: at('17:44')
		}
	];
	const done = [
		{
			id: 40,
			person_id: 2,
			person: 'Mia',
			device_id: 1,
			device: 'gaming-pc',
			minutes: 15,
			reason: L('Almost done with my drawing', 'Mein Bild ist fast fertig'),
			status: 'approved',
			granted_min: 15,
			decided_by: 'Mama',
			created_at: at('17:45'),
			decided_at: at('17:47')
		},
		{
			id: 39,
			person_id: 3,
			person: 'Lotta',
			device_id: 3,
			device: 'laptop',
			minutes: 30,
			reason: L('One more episode', 'Noch eine Folge'),
			status: 'denied',
			granted_min: 0,
			decided_by: 'Papa',
			created_at: at('16:58'),
			decided_at: at('17:02')
		}
	];
	const detail = (p) => ({
		...p,
		rules: { name: p.name, budget_min: p.today.budget_min, reset: '04:00', net_lock: true, no_admin: true },
		account_list: [{ device_id: 1, device: 'gaming-pc', uid: 1001, username: p.name.toLowerCase() }],
		admin_warning: false
	});
	const timeline = {
		entries: [
			{ at: at('17:47'), kind: 'grant', text: L('+15 minutes from Mama', '+15 Minuten von Mama') },
			{ at: at('17:45'), kind: 'request', text: L('Asks for 15 minutes: “Almost done with my drawing”', 'Bittet um 15 Minuten: „Mein Bild ist fast fertig“') },
			{ at: at('17:31'), kind: 'message_read', text: L('Message read (gaming-pc)', 'Nachricht gelesen (gaming-pc)') },
			{ at: at('17:30'), kind: 'message', text: L('Message from Papa: “Dinner is ready!”', 'Nachricht von Papa: „Essen ist fertig!“') },
			{ at: at('16:33'), kind: 'used', text: L('16:33–17:47 on the PC (1 h 14 min)', '16:33–17:47 am PC (1 h 14 min)') }
		]
	};
	const messages = [
		{
			id: 7,
			text: L('Dinner is ready!', 'Essen ist fertig!'),
			ack_required: true,
			sound: true,
			sent_by: 'Papa',
			sent_at: at('17:30'),
			expires_at: at('20:00'),
			state: 'read',
			shown_at: at('17:30'),
			shown_on: 'gaming-pc',
			read_at: at('17:31'),
			read_on: 'gaming-pc'
		}
	];
	const minutes7 = [95, 120, 80, 150, 110, 135, 89];
	const usage = (days) => ({
		days: Array.from({ length: days }, (_, i) => ({
			start: at('04:00', days - 1 - i),
			minutes: days === 7 ? minutes7[i] : 60 + ((i * 37) % 90)
		})),
		apps: [
			{ key: 'minecraft', name: 'Minecraft', minutes: 312 },
			{ key: 'krita', name: 'Krita', minutes: 188 },
			{ key: 'firefox', name: 'Firefox', minutes: 141 },
			{ key: 'steam:stardew', name: 'Stardew Valley', minutes: 97 },
			{ key: 'tuxpaint', name: 'Tux Paint', minutes: 41 }
		]
	});
	// Index 0 is Sunday, as in the API.
	const schedule = { days: [weekend, school, school, school, school, [{ from: '07:00', to: '08:00' }, { from: '14:00', to: '21:00' }], weekend] };
	return {
		'/auth': { setup_needed: false, setup_here: false, signed_in: true },
		'/me': { id: 1, name: 'Mama', language: lang, server_language: lang, languages: ['de', 'en'], can_add_devices: true },
		'/overview': { persons, requests: open, problems: [] },
		'/persons': persons,
		'/requests': open,
		'/requests?state=done': done,
		'/persons/1': detail(ben),
		'/persons/2': detail(mia),
		'/persons/3': detail(lotta),
		'/persons/2/timeline': timeline,
		'/persons/2/messages': messages,
		'/persons/2/usage?days=7': usage(7),
		'/persons/2/usage?days=30': usage(30),
		'/persons/2/schedule': schedule
	};
}

async function waitForVite() {
	for (let i = 0; i < 100; i++) {
		try {
			if ((await fetch(base)).ok) return;
		} catch {}
		await new Promise((r) => setTimeout(r, 300));
	}
	throw new Error('vite did not start');
}

const vite = spawn('npx', ['vite', 'dev', '--port', String(port), '--strictPort'], { stdio: 'ignore', detached: true });
try {
	await waitForVite();
	const browser = await chromium.launch(process.env.PW_EXECUTABLE ? { executablePath: process.env.PW_EXECUTABLE } : {});

	async function shot(lang, path, file, act) {
		const ctx = await browser.newContext({
			viewport: { width: 390, height: 844 },
			deviceScaleFactor: 2,
			isMobile: true,
			hasTouch: true,
			locale: lang === 'de' ? 'de-DE' : 'en-GB',
			timezoneId: 'Europe/Berlin',
			serviceWorkers: 'block'
		});
		const page = await ctx.newPage();
		await page.clock.setFixedTime(NOW);
		await page.addInitScript((lang) => {
			class FakeES {
				static OPEN = 1;
				readyState = 1;
				onerror = null;
				onopen = null;
				addEventListener() {}
				close() {}
			}
			window.EventSource = FakeES;
			localStorage.setItem('zeitly.setup.dismissed', '1');
			localStorage.setItem('zeitly.lang', lang);
		}, lang);
		const body = data(lang);
		await page.route('**/api/v1/**', (route) => {
			const u = new URL(route.request().url());
			const key = u.pathname.replace('/api/v1', '') + u.search;
			route.fulfill({ json: body[key] ?? body[u.pathname.replace('/api/v1', '')] ?? {} });
		});
		await page.goto(base + path);
		await page.waitForLoadState('networkidle');
		if (act) await act(page);
		await page.waitForTimeout(400);
		await page.screenshot({ path: out + file });
		await ctx.close();
		console.log('wrote', file);
	}

	await shot('en', '/', 'app-today.png');
	await shot('en', '/persons/2', 'app-kid.png');
	await shot('en', '/persons/2#schedule', 'app-schedule.png');
	await shot('en', '/persons/2#history', 'app-history.png');
	await shot('en', '/', 'app-message.png', async (page) => {
		await page.getByRole('button', { name: 'Message to Mia' }).click();
		const sheet = page.getByRole('dialog', { name: 'Message to Mia' });
		await sheet.getByRole('button', { name: 'Dinner is ready!' }).click();
		await sheet.getByText('Ask for a read receipt').click();
	});
	await browser.close();
} finally {
	process.kill(-vite.pid);
}
