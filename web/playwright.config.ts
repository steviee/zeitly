import { defineConfig, devices } from '@playwright/test';

// The parent app in a browser against a mocked API (e2e/*.spec.ts).
// Browser: `npx playwright install chromium` once, or PW_CHANNEL=chrome
// to use an installed Google Chrome.
declare const process: { env: Record<string, string | undefined> };
const channel = process.env.PW_CHANNEL || undefined;

export default defineConfig({
	testDir: 'e2e',
	fullyParallel: true,
	reporter: 'list',
	use: {
		baseURL: 'http://localhost:5179',
		locale: 'de-DE',
		// The service worker would answer requests past page.route().
		serviceWorkers: 'block',
		trace: 'off'
	},
	projects: [
		{ name: 'phone', use: { ...devices['Pixel 7'], channel } },
		{ name: 'desktop', use: { ...devices['Desktop Chrome'], channel } }
	],
	webServer: {
		command: 'npx vite dev --port 5179 --strictPort',
		url: 'http://localhost:5179',
		reuseExistingServer: true
	}
});
