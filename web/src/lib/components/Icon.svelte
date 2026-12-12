<script lang="ts">
	// A small icon set (24×24, stroked), so the app needs no icon font.
	let { name, size = 20, label }: { name: string; size?: number; label?: string } = $props();
	const paths: Record<string, string> = {
		today: 'M12 7v5l3 2M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0Z',
		inbox: 'M3 13h5l1.5 3h5L16 13h5M5 5h14l2 8v6H3v-6l2-8Z',
		monitor: 'M3 5h18v11H3zM8 20h8M12 16v4',
		settings:
			'M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6ZM19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-2.9 1.2V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-2.9-1.2l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1A1.7 1.7 0 0 0 3 14.1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.2-2.9l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1A1.7 1.7 0 0 0 10 3.1V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 2.9 1.2l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0 1.2 2.9h.1a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1Z',
		lock: 'M6 11h12v10H6zM8 11V7a4 4 0 1 1 8 0v4',
		unlock: 'M6 11h12v10H6zM8 11V7a4 4 0 0 1 7.5-2',
		plus: 'M12 5v14M5 12h14',
		check: 'M5 12.5l4.5 4.5L19 7.5',
		x: 'M6 6l12 12M18 6 6 18',
		play: 'M7 5l12 7-12 7z',
		moon: 'M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5Z',
		hourglass: 'M7 3h10M7 21h10M8 3c0 5 8 5 8 9s-8 4-8 9M16 3c0 5-8 5-8 9s8 4 8 9',
		window: 'M4 6h16v12H4zM4 10h16',
		off: 'M12 3v8M6.3 7.1a8 8 0 1 0 11.4 0',
		alert: 'M12 9v4M12 17h.01M10.3 3.9 2.4 18a2 2 0 0 0 1.7 3h15.8a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0Z',
		chevron: 'M9 6l6 6-6 6',
		back: 'M15 6l-6 6 6 6',
		user: 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8ZM4 21a8 8 0 0 1 16 0',
		share: 'M12 3v12M7 8l5-5 5 5M5 12v8h14v-8',
		bell: 'M6 16V11a6 6 0 1 1 12 0v5l2 2H4zM10 21h4',
		key: 'M14 10a4 4 0 1 0-3.9 4.9L10 15v3h3v3h3l1-1v-3l-3.1-3.1A4 4 0 0 0 14 10Z',
		download: 'M12 3v12M7 10l5 5 5-5M5 21h14',
		refresh: 'M20 12a8 8 0 1 1-2.34-5.66M20 4v5h-5',
		message: 'M4 5h16v11H9l-5 4z',
		read: 'M2 12.5l4.5 4.5L16 7.5M10 15l2 2L22 7.5'
	};
</script>

<svg
	width={size}
	height={size}
	viewBox="0 0 24 24"
	fill="none"
	stroke="currentColor"
	stroke-width="2"
	stroke-linecap="round"
	stroke-linejoin="round"
	role={label ? 'img' : undefined}
	aria-label={label}
	aria-hidden={label ? undefined : 'true'}
	class="icon"><path d={paths[name] ?? ''} /></svg
>

<style>
	.icon {
		flex: none;
		vertical-align: -0.2em;
	}
</style>
