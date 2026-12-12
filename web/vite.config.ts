/// <reference types="vitest/config" />
import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';

// The parent app (docs/specs/2026-12-07-pwa-and-web-push.md). It is built
// as a static single-page app into the Go server's embed directory and
// served at /; old /app/ links are redirected by the server.
// Node is there at build time; no @types/node just for this.
declare const process: { env: Record<string, string | undefined> };

export default defineConfig({
	plugins: [
		sveltekit({
			compilerOptions: {
				runes: ({ filename }) =>
					filename.split(/[/\\]/).includes('node_modules') ? undefined : true
			},
			adapter: adapter({
				pages: '../internal/server/webapp/dist/app',
				fallback: '200.html'
			}),
			// The Go server adds hashes of inline scripts to its CSP header.
			serviceWorker: { register: true }
		})
	],
	test: {
		// Unit tests; the gesture in a real browser is in e2e/ (Playwright).
		include: ['src/**/*.test.ts', 'src/**/*.test.svelte.ts'],
		environment: 'jsdom'
	},
	server: {
		proxy: {
			'/api': { target: process.env.ZEITLY_DEV_API ?? 'http://localhost:8080', changeOrigin: false }
		}
	}
});
